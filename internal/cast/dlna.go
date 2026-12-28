package cast

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"xmusic/internal/domain"
	"xmusic/internal/repo"
)

const (
	ssdpMulticastAddr = "239.255.255.250:1900"
	avTransportURN    = "urn:schemas-upnp-org:service:AVTransport:1"
	renderingCtrlURN  = "urn:schemas-upnp-org:service:RenderingControl:1"
	mediaRendererURN  = "urn:schemas-upnp-org:device:MediaRenderer:1"
)

type Materializer interface {
	EnsureMaterialized(ctx context.Context, catalogID string) (*domain.TrackView, error)
}

type Prefetcher interface {
	PrefetchTracks(ctx context.Context, trackIDs []string) int
}

type Device struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Manufacturer   string `json:"manufacturer"`
	Model          string `json:"model"`
	Host           string `json:"host"`
	Location       string `json:"location"`
	AVTransportURL string `json:"-"`
	RenderingURL   string `json:"-"`
	LastSeenAt     int64  `json:"last_seen_at"`
}

type CastStatus struct {
	Active      bool              `json:"active"`
	Device      *Device           `json:"device,omitempty"`
	State       string            `json:"state"`
	Track       *domain.TrackView `json:"track,omitempty"`
	QueueIndex  int               `json:"queue_index"`
	QueueLength int               `json:"queue_length"`
	PositionSec int               `json:"position_sec"`
	DurationSec int               `json:"duration_sec"`
	Volume      int               `json:"volume"`
	LastError   string            `json:"last_error,omitempty"`
}

type Manager struct {
	store      repo.Store
	catalog    Materializer
	prefetcher Prefetcher
	port       string
	httpClient *http.Client

	mu           sync.RWMutex
	devices      map[string]*Device
	active       bool
	activeDevice *Device
	activeTrack  *domain.TrackView
	queueIDs     []string
	queueIndex   int
	state        string
	positionSec  int
	durationSec  int
	volume       int
	lastError    string
	pollCancel       context.CancelFunc
	activePlayCancel context.CancelFunc
	playSeq          atomic.Int64
	bgCtx            context.Context
	startedAtSec     int64
}

func NewManager(store repo.Store, catalog Materializer, listenAddr string) *Manager {
	port := "8095"
	if addr := strings.TrimSpace(listenAddr); addr != "" {
		if _, p, err := net.SplitHostPort(addr); err == nil && p != "" {
			port = p
		} else if strings.HasPrefix(addr, ":") && len(addr) > 1 {
			port = addr[1:]
		}
	}
	return &Manager{
		store:      store,
		catalog:    catalog,
		port:       port,
		httpClient: &http.Client{Timeout: 8 * time.Second},
		devices:    make(map[string]*Device),
		volume:     50,
	}
}

func (m *Manager) SetBackgroundContext(ctx context.Context) {
	m.mu.Lock()
	m.bgCtx = ctx
	m.mu.Unlock()
}

func (m *Manager) SetPrefetcher(p Prefetcher) {
	m.mu.Lock()
	m.prefetcher = p
	m.mu.Unlock()
}

func (m *Manager) RegisterDevice(d *Device) {
	if d == nil || d.ID == "" {
		return
	}
	cp := *d
	m.mu.Lock()
	m.devices[cp.ID] = &cp
	m.mu.Unlock()
}

func (m *Manager) CachedDevices() []Device {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Device, 0, len(m.devices))
	for _, d := range m.devices {
		out = append(out, *d)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Name < out[j].Name
	})
	return out
}

func lanLocalIPs() []net.IP {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var ips []net.IP
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		name := strings.ToLower(iface.Name)
		// Skip docker / container bridge virtual interfaces so SSDP leaves via real LAN NIC.
		if strings.HasPrefix(name, "docker") || strings.HasPrefix(name, "br-") || strings.HasPrefix(name, "veth") || strings.HasPrefix(name, "virbr") || strings.HasPrefix(name, "wg") || strings.HasPrefix(name, "tun") {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			v4 := ipNet.IP.To4()
			if v4 == nil || v4.IsLoopback() || v4.IsLinkLocalUnicast() {
				continue
			}
			ips = append(ips, v4)
		}
	}
	return ips
}

func (m *Manager) Discover(ctx context.Context, timeout time.Duration) ([]Device, error) {
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	destAddr, err := net.ResolveUDPAddr("udp4", ssdpMulticastAddr)
	if err != nil {
		return nil, err
	}

	targets := []string{mediaRendererURN, "ssdp:all"}
	bindIPs := lanLocalIPs()
	if len(bindIPs) == 0 {
		bindIPs = []net.IP{net.IPv4zero}
	}

	var locMu sync.Mutex
	locations := make(map[string]bool)
	var wg sync.WaitGroup

	for _, ip := range bindIPs {
		wg.Add(1)
		go func(localIP net.IP) {
			defer wg.Done()
			conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: localIP, Port: 0})
			if err != nil {
				return
			}
			defer conn.Close()
			deadline := time.Now().Add(timeout)
			_ = conn.SetDeadline(deadline)

			for _, st := range targets {
				pkt := fmt.Sprintf(
					"M-SEARCH * HTTP/1.1\r\nHOST: %s\r\nMAN: \"ssdp:discover\"\r\nMX: 2\r\nST: %s\r\n\r\n",
					ssdpMulticastAddr, st,
				)
				_, _ = conn.WriteToUDP([]byte(pkt), destAddr)
			}

			buf := make([]byte, 8192)
			for {
				if ctx.Err() != nil {
					return
				}
				n, _, rerr := conn.ReadFromUDP(buf)
				if rerr != nil {
					return
				}
				loc := parseSSDPHeader(string(buf[:n]), "location")
				if loc == "" {
					continue
				}
				locMu.Lock()
				locations[loc] = true
				locMu.Unlock()
			}
		}(ip)
	}
	wg.Wait()

	var fetchWG sync.WaitGroup
	discovered := make([]*Device, 0, len(locations))
	var discMu sync.Mutex

	for loc := range locations {
		fetchWG.Add(1)
		go func(location string) {
			defer fetchWG.Done()
			fctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			dev, err := m.fetchDeviceDescription(fctx, location)
			if err != nil || dev == nil {
				return
			}
			discMu.Lock()
			discovered = append(discovered, dev)
			discMu.Unlock()
		}(loc)
	}
	fetchWG.Wait()

	if len(discovered) > 0 {
		m.mu.Lock()
		for _, d := range discovered {
			m.devices[d.ID] = d
		}
		m.mu.Unlock()
	}
	return m.CachedDevices(), nil
}

func parseSSDPHeader(raw, key string) string {
	keyLow := strings.ToLower(key) + ":"
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(strings.ToLower(trim), keyLow) {
			return strings.TrimSpace(trim[len(keyLow):])
		}
	}
	return ""
}

type upnpRootXML struct {
	Device upnpDeviceXML `xml:"device"`
}

type upnpDeviceXML struct {
	DeviceType   string          `xml:"deviceType"`
	FriendlyName string          `xml:"friendlyName"`
	Manufacturer string          `xml:"manufacturer"`
	ModelName    string          `xml:"modelName"`
	UDN          string          `xml:"UDN"`
	ServiceList  []upnpService   `xml:"serviceList>service"`
	DeviceList   []upnpDeviceXML `xml:"deviceList>device"`
}

type upnpService struct {
	ServiceType string `xml:"serviceType"`
	ControlURL  string `xml:"controlURL"`
}

func (m *Manager) fetchDeviceDescription(ctx context.Context, location string) (*Device, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, location, nil)
	if err != nil {
		return nil, err
	}
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("device xml http %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	if err != nil {
		return nil, err
	}
	return ParseDeviceXML(location, body)
}

func ParseDeviceXML(location string, body []byte) (*Device, error) {
	baseURL, err := url.Parse(location)
	if err != nil {
		return nil, err
	}
	var root upnpRootXML
	if err := xml.Unmarshal(body, &root); err != nil {
		return nil, err
	}

	var findRenderer func(d *upnpDeviceXML) *Device
	findRenderer = func(d *upnpDeviceXML) *Device {
		var avURL, renURL string
		for _, svc := range d.ServiceList {
			st := strings.TrimSpace(svc.ServiceType)
			ctrl := strings.TrimSpace(svc.ControlURL)
			if ctrl == "" {
				continue
			}
			rel, err := url.Parse(ctrl)
			if err != nil {
				continue
			}
			abs := baseURL.ResolveReference(rel).String()
			if strings.Contains(st, "AVTransport:1") || strings.Contains(st, "AVTransport:2") {
				avURL = abs
			} else if strings.Contains(st, "RenderingControl:1") || strings.Contains(st, "RenderingControl:2") {
				renURL = abs
			}
		}
		if avURL != "" {
			id := strings.TrimSpace(d.UDN)
			if id == "" {
				sum := sha1.Sum([]byte(location))
				id = "dlna_" + hex.EncodeToString(sum[:8])
			}
			name := strings.TrimSpace(d.FriendlyName)
			if name == "" {
				name = baseURL.Hostname()
			}
			return &Device{
				ID:             id,
				Name:           name,
				Manufacturer:   strings.TrimSpace(d.Manufacturer),
				Model:          strings.TrimSpace(d.ModelName),
				Host:           baseURL.Hostname(),
				Location:       location,
				AVTransportURL: avURL,
				RenderingURL:   renURL,
				LastSeenAt:     time.Now().UnixMilli(),
			}
		}
		for i := range d.DeviceList {
			if found := findRenderer(&d.DeviceList[i]); found != nil {
				return found
			}
		}
		return nil
	}

	dev := findRenderer(&root.Device)
	if dev == nil {
		return nil, errors.New("device does not expose AVTransport")
	}
	return dev, nil
}

func (m *Manager) resolveLANBaseURL(deviceHost string) string {
	conn, err := net.DialTimeout("udp4", net.JoinHostPort(deviceHost, "1900"), time.Second)
	if err == nil {
		defer conn.Close()
		if ua, ok := conn.LocalAddr().(*net.UDPAddr); ok && ua.IP != nil {
			if v4 := ua.IP.To4(); v4 != nil && !v4.IsLoopback() {
				return "http://" + net.JoinHostPort(v4.String(), m.port)
			}
		}
	}
	if ips := lanLocalIPs(); len(ips) > 0 {
		return "http://" + net.JoinHostPort(ips[0].String(), m.port)
	}
	return "http://127.0.0.1:" + m.port
}

func (m *Manager) sendSOAPAction(ctx context.Context, controlURL, serviceURN, action, innerXML string) (string, error) {
	envelope := fmt.Sprintf(
		`<?xml version="1.0" encoding="utf-8"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><u:%s xmlns:u="%s">%s</u:%s></s:Body></s:Envelope>`,
		action, serviceURN, innerXML, action,
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, controlURL, bytes.NewBufferString(envelope))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header.Set("SOAPACTION", fmt.Sprintf(`"%s#%s"`, serviceURN, action))

	resp, err := m.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return string(body), fmt.Errorf("soap %s http %d", action, resp.StatusCode)
	}
	return string(body), nil
}

func xmlEscape(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func buildDIDLMeta(streamURL, coverURL, title, artist, album string, durSec int) string {
	durAttr := ""
	if durSec > 0 {
		durAttr = fmt.Sprintf(` duration="%s"`, formatDLNATime(durSec))
	}
	artTag := ""
	if coverURL != "" {
		artTag = fmt.Sprintf(`<upnp:albumArtURI>%s</upnp:albumArtURI>`, xmlEscape(coverURL))
	}
	if title == "" {
		title = "XMusic"
	}
	return fmt.Sprintf(
		`<DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/"><item id="0" parentID="-1" restricted="1"><dc:title>%s</dc:title><upnp:artist>%s</upnp:artist><upnp:album>%s</upnp:album>%s<upnp:class>object.item.audioItem.musicTrack</upnp:class><res protocolInfo="http-get:*:audio/mp4:*"%s>%s</res></item></DIDL-Lite>`,
		xmlEscape(title), xmlEscape(artist), xmlEscape(album), artTag, durAttr, xmlEscape(streamURL),
	)
}

func formatDLNATime(sec int) string {
	if sec < 0 {
		sec = 0
	}
	h := sec / 3600
	m := (sec % 3600) / 60
	s := sec % 60
	return fmt.Sprintf("%02d:%02d:%02d", h, m, s)
}

func parseDLNATime(raw string) int {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "NOT_IMPLEMENTED" {
		return 0
	}
	parts := strings.Split(raw, ":")
	if len(parts) != 3 {
		return 0
	}
	h, _ := strconv.Atoi(parts[0])
	m, _ := strconv.Atoi(parts[1])
	secF, _ := strconv.ParseFloat(parts[2], 64)
	return h*3600 + m*60 + int(secF)
}

func extractXMLTag(body, tag string) string {
	start := "<" + tag + ">"
	end := "</" + tag + ">"
	i := strings.Index(body, start)
	if i < 0 {
		return ""
	}
	j := strings.Index(body[i+len(start):], end)
	if j < 0 {
		return ""
	}
	return strings.TrimSpace(body[i+len(start) : i+len(start)+j])
}

func (m *Manager) getDevice(ctx context.Context, deviceID string) (*Device, error) {
	m.mu.RLock()
	d, ok := m.devices[deviceID]
	m.mu.RUnlock()
	if ok && d != nil {
		cp := *d
		return &cp, nil
	}
	if _, err := m.Discover(ctx, 2500*time.Millisecond); err != nil {
		return nil, err
	}
	m.mu.RLock()
	d, ok = m.devices[deviceID]
	m.mu.RUnlock()
	if !ok || d == nil {
		return nil, fmt.Errorf("cast device not found: %s", deviceID)
	}
	cp := *d
	return &cp, nil
}

func (m *Manager) Play(ctx context.Context, deviceID, trackID string, queueIDs []string) (*CastStatus, error) {
	mySeq := m.playSeq.Add(1)
	playCtx, playCancel := context.WithCancel(ctx)
	m.mu.Lock()
	if m.activePlayCancel != nil {
		m.activePlayCancel()
	}
	m.activePlayCancel = playCancel
	m.mu.Unlock()
	defer func() {
		playCancel()
		m.mu.Lock()
		if m.playSeq.Load() == mySeq {
			m.activePlayCancel = nil
		}
		m.mu.Unlock()
	}()

	dev, err := m.getDevice(playCtx, deviceID)
	if err != nil {
		return nil, err
	}
	if m.playSeq.Load() != mySeq {
		return m.Status(), nil
	}

	tv, err := m.resolveTrack(playCtx, trackID)
	if err != nil {
		return nil, err
	}
	if m.playSeq.Load() != mySeq {
		return m.Status(), nil
	}

	if len(queueIDs) == 0 {
		queueIDs = []string{tv.ID}
	}
	idx := 0
	for i, qid := range queueIDs {
		if qid == trackID || qid == tv.ID {
			idx = i
			break
		}
	}

	if err := m.pushTrackToDevice(playCtx, dev, tv); err != nil {
		if m.playSeq.Load() != mySeq || errors.Is(err, context.Canceled) {
			return m.Status(), nil
		}
		return nil, err
	}
	if m.playSeq.Load() != mySeq {
		return m.Status(), nil
	}

	m.mu.Lock()
	if m.pollCancel != nil {
		m.pollCancel()
		m.pollCancel = nil
	}
	m.active = true
	m.activeDevice = dev
	m.activeTrack = tv
	m.queueIDs = append([]string(nil), queueIDs...)
	m.queueIndex = idx
	m.state = "PLAYING"
	m.positionSec = 0
	m.durationSec = int(tv.DurationMS / 1000)
	m.lastError = ""
	m.startedAtSec = time.Now().Unix()
	baseCtx := m.bgCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	prefetcher := m.prefetcher
	pctx, cancel := context.WithCancel(baseCtx)
	m.pollCancel = cancel
	m.mu.Unlock()

	go m.pollLoop(pctx)

	// Async best-effort volume sync (never blocks initial audio start / track switch).
	if dev.RenderingURL != "" {
		devCopy := *dev
		go func() {
			if m.playSeq.Load() != mySeq {
				return
			}
			vctx, vcancel := context.WithTimeout(pctx, 3*time.Second)
			defer vcancel()
			if resp, gerr := m.sendSOAPAction(vctx, devCopy.RenderingURL, renderingCtrlURN, "GetVolume", "<InstanceID>0</InstanceID><Channel>Master</Channel>"); gerr == nil {
				if m.playSeq.Load() != mySeq {
					return
				}
				if vStr := extractXMLTag(resp, "CurrentVolume"); vStr != "" {
					if v, perr := strconv.Atoi(vStr); perr == nil && v >= 0 && v <= 100 {
						m.mu.Lock()
						m.volume = v
						m.mu.Unlock()
					}
				}
			}
		}()
	}

	// Async prefetch upcoming 2 tracks & send best-effort DLNA SetNextAVTransportURI.
	if len(queueIDs) > 1 {
		upcoming := make([]string, 0, 2)
		seen := map[string]bool{tv.ID: true, trackID: true}
		for step := 1; step <= len(queueIDs) && len(upcoming) < 2; step++ {
			cand := queueIDs[(idx+step)%len(queueIDs)]
			if cand != "" && !seen[cand] {
				seen[cand] = true
				upcoming = append(upcoming, cand)
			}
		}
		if len(upcoming) > 0 && prefetcher != nil {
			go func() {
				if m.playSeq.Load() != mySeq {
					return
				}
				prefetcher.PrefetchTracks(baseCtx, upcoming)
			}()
		}
		if len(upcoming) > 0 && !repo.IsCatalogID(upcoming[0]) {
			nextID := upcoming[0]
			devCopy := *dev
			go func() {
				if m.playSeq.Load() != mySeq {
					return
				}
				nctx, ncancel := context.WithTimeout(pctx, 3*time.Second)
				defer ncancel()
				nextTV, err := m.store.GetTrack(nctx, nextID)
				if err != nil || nextTV == nil || m.playSeq.Load() != mySeq {
					return
				}
				m.pushNextTrackToDevice(nctx, &devCopy, nextTV)
			}()
		}
	}

	return m.Status(), nil
}

func (m *Manager) resolveTrack(ctx context.Context, trackID string) (*domain.TrackView, error) {
	if repo.IsCatalogID(trackID) && m.catalog != nil {
		return m.catalog.EnsureMaterialized(ctx, trackID)
	}
	return m.store.GetTrack(ctx, trackID)
}

func (m *Manager) buildStreamAndCoverURL(dev *Device, tv *domain.TrackView) (streamURL, coverURL string) {
	lanBase := m.resolveLANBaseURL(dev.Host)
	streamURL = lanBase + "/api/v1/stream/" + url.PathEscape(tv.ID)
	if tv.IsVirtualSlice && !tv.Cached {
		streamURL += "?slice=1"
	}
	if tv.CoverURL != "" && strings.HasPrefix(tv.CoverURL, "http") {
		coverURL = lanBase + "/api/v1/proxy/image?url=" + url.QueryEscape(tv.CoverURL)
	}
	return streamURL, coverURL
}

func (m *Manager) pushTrackToDevice(ctx context.Context, dev *Device, tv *domain.TrackView) error {
	streamURL, coverURL := m.buildStreamAndCoverURL(dev, tv)
	durSec := int(tv.DurationMS / 1000)
	didl := buildDIDLMeta(streamURL, coverURL, tv.Title, tv.Artist, tv.Album, durSec)

	setArgs := fmt.Sprintf(
		"<InstanceID>0</InstanceID><CurrentURI>%s</CurrentURI><CurrentURIMetaData>%s</CurrentURIMetaData>",
		xmlEscape(streamURL), xmlEscape(didl),
	)
	// Skip unconditional Stop so DLNA renderers switch streams smoothly; fallback to Stop only on error.
	if _, err := m.sendSOAPAction(ctx, dev.AVTransportURL, avTransportURN, "SetAVTransportURI", setArgs); err != nil {
		_, _ = m.sendSOAPAction(ctx, dev.AVTransportURL, avTransportURN, "Stop", "<InstanceID>0</InstanceID>")
		if _, err2 := m.sendSOAPAction(ctx, dev.AVTransportURL, avTransportURN, "SetAVTransportURI", setArgs); err2 != nil {
			return err2
		}
	}
	_, err := m.sendSOAPAction(ctx, dev.AVTransportURL, avTransportURN, "Play", "<InstanceID>0</InstanceID><Speed>1</Speed>")
	return err
}

func (m *Manager) pushNextTrackToDevice(ctx context.Context, dev *Device, tv *domain.TrackView) {
	streamURL, coverURL := m.buildStreamAndCoverURL(dev, tv)
	durSec := int(tv.DurationMS / 1000)
	didl := buildDIDLMeta(streamURL, coverURL, tv.Title, tv.Artist, tv.Album, durSec)
	args := fmt.Sprintf(
		"<InstanceID>0</InstanceID><NextURI>%s</NextURI><NextURIMetaData>%s</NextURIMetaData>",
		xmlEscape(streamURL), xmlEscape(didl),
	)
	_, _ = m.sendSOAPAction(ctx, dev.AVTransportURL, avTransportURN, "SetNextAVTransportURI", args)
}

func (m *Manager) pollLoop(ctx context.Context) {
	ticker := time.NewTicker(4 * time.Second)
	defer ticker.Stop()
	prevState := "PLAYING"
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		m.mu.RLock()
		active := m.active
		dev := m.activeDevice
		started := m.startedAtSec
		prevPos := m.positionSec
		prevDur := m.durationSec
		m.mu.RUnlock()
		if !active || dev == nil {
			return
		}

		pctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
		tResp, tErr := m.sendSOAPAction(pctx, dev.AVTransportURL, avTransportURN, "GetTransportInfo", "<InstanceID>0</InstanceID>")
		posResp, posErr := m.sendSOAPAction(pctx, dev.AVTransportURL, avTransportURN, "GetPositionInfo", "<InstanceID>0</InstanceID>")
		cancel()
		if tErr != nil && posErr != nil {
			continue
		}
		state := prevState
		if tErr == nil {
			if st := extractXMLTag(tResp, "CurrentTransportState"); st != "" {
				state = st
			}
		}
		pos := prevPos
		dur := prevDur
		if posErr == nil {
			if rt := extractXMLTag(posResp, "RelTime"); rt != "" {
				pos = parseDLNATime(rt)
			}
			if td := extractXMLTag(posResp, "TrackDuration"); td != "" {
				if d := parseDLNATime(td); d > 0 {
					dur = d
				}
			}
		}

		m.mu.Lock()
		m.state = state
		m.positionSec = pos
		m.durationSec = dur
		m.mu.Unlock()

		trackFinished := prevState == "PLAYING" && state == "STOPPED" &&
			((dur > 0 && prevPos >= dur-6) || (time.Now().Unix()-started >= 10 && pos == 0))
		prevState = state
		if trackFinished {
			slog.Info("cast track finished, advancing queue", "device", dev.Name)
			if _, err := m.Control(ctx, "next", 0); err != nil {
				slog.Debug("cast auto-next ended", "err", err)
			}
		}
	}
}

func (m *Manager) Control(ctx context.Context, action string, value int) (*CastStatus, error) {
	m.mu.RLock()
	active := m.active
	dev := m.activeDevice
	qIDs := append([]string(nil), m.queueIDs...)
	qIdx := m.queueIndex
	m.mu.RUnlock()

	if !active || dev == nil {
		return m.Status(), errors.New("当前没有进行中的投屏会话")
	}

	switch strings.ToLower(strings.TrimSpace(action)) {
	case "pause":
		if _, err := m.sendSOAPAction(ctx, dev.AVTransportURL, avTransportURN, "Pause", "<InstanceID>0</InstanceID>"); err != nil {
			return m.Status(), err
		}
		m.mu.Lock()
		m.state = "PAUSED_PLAYBACK"
		m.mu.Unlock()
	case "resume", "play":
		if _, err := m.sendSOAPAction(ctx, dev.AVTransportURL, avTransportURN, "Play", "<InstanceID>0</InstanceID><Speed>1</Speed>"); err != nil {
			return m.Status(), err
		}
		m.mu.Lock()
		m.state = "PLAYING"
		m.mu.Unlock()
	case "stop":
		_, _ = m.sendSOAPAction(ctx, dev.AVTransportURL, avTransportURN, "Stop", "<InstanceID>0</InstanceID>")
		m.mu.Lock()
		if m.pollCancel != nil {
			m.pollCancel()
			m.pollCancel = nil
		}
		m.active = false
		m.state = "STOPPED"
		m.activeTrack = nil
		m.mu.Unlock()
	case "seek":
		if value < 0 {
			value = 0
		}
		target := formatDLNATime(value)
		if _, err := m.sendSOAPAction(ctx, dev.AVTransportURL, avTransportURN, "Seek", fmt.Sprintf("<InstanceID>0</InstanceID><Unit>REL_TIME</Unit><Target>%s</Target>", target)); err != nil {
			return m.Status(), err
		}
		m.mu.Lock()
		m.positionSec = value
		m.mu.Unlock()
	case "volume":
		if value < 0 {
			value = 0
		}
		if value > 100 {
			value = 100
		}
		if dev.RenderingURL == "" {
			return m.Status(), errors.New("该设备不支持远程音量调节")
		}
		if _, err := m.sendSOAPAction(ctx, dev.RenderingURL, renderingCtrlURN, "SetVolume", fmt.Sprintf("<InstanceID>0</InstanceID><Channel>Master</Channel><DesiredVolume>%d</DesiredVolume>", value)); err != nil {
			return m.Status(), err
		}
		m.mu.Lock()
		m.volume = value
		m.mu.Unlock()
	case "next":
		if len(qIDs) == 0 {
			return m.Status(), errors.New("队列为空")
		}
		nextIdx := qIdx + 1
		if nextIdx >= len(qIDs) {
			nextIdx = 0
		}
		return m.Play(ctx, dev.ID, qIDs[nextIdx], qIDs)
	case "prev":
		if len(qIDs) == 0 {
			return m.Status(), errors.New("队列为空")
		}
		prevIdx := qIdx - 1
		if prevIdx < 0 {
			prevIdx = len(qIDs) - 1
		}
		return m.Play(ctx, dev.ID, qIDs[prevIdx], qIDs)
	default:
		return m.Status(), fmt.Errorf("unsupported cast action: %s", action)
	}
	return m.Status(), nil
}

func (m *Manager) Status() *CastStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	st := &CastStatus{
		Active:      m.active,
		State:       m.state,
		QueueIndex:  m.queueIndex,
		QueueLength: len(m.queueIDs),
		PositionSec: m.positionSec,
		DurationSec: m.durationSec,
		Volume:      m.volume,
		LastError:   m.lastError,
	}
	if m.activeDevice != nil {
		cp := *m.activeDevice
		st.Device = &cp
	}
	if m.activeTrack != nil {
		cp := *m.activeTrack
		st.Track = &cp
	}
	return st
}

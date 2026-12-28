package cast

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"xmusic/internal/domain"
	"xmusic/internal/repo/sqlite"
)

type stubMaterializer struct {
	store repoStoreLite
	track *domain.TrackView
}

type stubPrefetcher struct {
	mu      sync.Mutex
	batches [][]string
}

func (p *stubPrefetcher) PrefetchTracks(ctx context.Context, trackIDs []string) int {
	p.mu.Lock()
	cp := append([]string(nil), trackIDs...)
	p.batches = append(p.batches, cp)
	p.mu.Unlock()
	return len(trackIDs)
}

type repoStoreLite interface {
	UpsertTrack(ctx context.Context, track *domain.Track) error
}

func (m *stubMaterializer) EnsureMaterialized(ctx context.Context, catalogID string) (*domain.TrackView, error) {
	return m.track, nil
}

func TestParseDeviceXML_AndSOAPControls(t *testing.T) {
	var mu sync.Mutex
	var actions []string
	var lastURI, lastDIDL, lastVol string

	renderer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/device.xml":
			w.Header().Set("Content-Type", "text/xml")
			_, _ = w.Write([]byte(`<?xml version="1.0"?>
<root xmlns="urn:schemas-upnp-org:device-1-0">
  <device>
    <deviceType>urn:schemas-upnp-org:device:MediaRenderer:1</deviceType>
    <friendlyName>小爱音箱-6104</friendlyName>
    <manufacturer>Mi, Inc.</manufacturer>
    <modelName>S12</modelName>
    <UDN>uuid:xiaoai-test-6104</UDN>
    <serviceList>
      <service>
        <serviceType>urn:schemas-upnp-org:service:AVTransport:1</serviceType>
        <controlURL>/ctrl/av</controlURL>
      </service>
      <service>
        <serviceType>urn:schemas-upnp-org:service:RenderingControl:1</serviceType>
        <controlURL>/ctrl/rc</controlURL>
      </service>
    </serviceList>
  </device>
</root>`))
		case "/ctrl/av":
			soap := r.Header.Get("SOAPACTION")
			body, _ := io.ReadAll(r.Body)
			mu.Lock()
			actions = append(actions, soap)
			if strings.Contains(soap, "#SetAVTransportURI") {
				lastURI = extractXMLTag(string(body), "CurrentURI")
				lastDIDL = extractXMLTag(string(body), "CurrentURIMetaData")
			}
			mu.Unlock()
			_, _ = w.Write([]byte(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body></s:Body></s:Envelope>`))
		case "/ctrl/rc":
			soap := r.Header.Get("SOAPACTION")
			body, _ := io.ReadAll(r.Body)
			mu.Lock()
			actions = append(actions, soap)
			if strings.Contains(soap, "#SetVolume") {
				lastVol = extractXMLTag(string(body), "DesiredVolume")
			}
			mu.Unlock()
			_, _ = w.Write([]byte(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><CurrentVolume>42</CurrentVolume></s:Body></s:Envelope>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer renderer.Close()

	resp, err := http.Get(renderer.URL + "/device.xml")
	if err != nil {
		t.Fatal(err)
	}
	xmlBytes, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	dev, err := ParseDeviceXML(renderer.URL+"/device.xml", xmlBytes)
	if err != nil {
		t.Fatalf("ParseDeviceXML failed: %v", err)
	}
	if dev.Name != "小爱音箱-6104" || dev.Model != "S12" || dev.ID != "uuid:xiaoai-test-6104" {
		t.Fatalf("unexpected device: %+v", dev)
	}
	if dev.AVTransportURL != renderer.URL+"/ctrl/av" || dev.RenderingURL != renderer.URL+"/ctrl/rc" {
		t.Fatalf("unexpected control URLs: av=%s rc=%s", dev.AVTransportURL, dev.RenderingURL)
	}

	ctx := context.Background()
	st, err := sqlite.Open(filepath.Join(t.TempDir(), "cast.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	mat := &stubMaterializer{
		store: st,
		track: &domain.TrackView{
			Track: domain.Track{
				ID:         "trk_cast_1",
				Title:      "晴天",
				Artist:     "周杰伦",
				Album:      "叶惠美",
				DurationMS: 269000,
				CoverURL:   "https://example.com/qingtian.jpg",
			},
		},
	}

	mgr := NewManager(st, mat, ":8095")
	mgr.RegisterDevice(dev)

	// Casting a cat_ track must materialize via stubMaterializer and push resolved track stream URL.
	status, err := mgr.Play(ctx, dev.ID, "cat_mock_1", []string{"cat_mock_1"})
	if err != nil {
		t.Fatalf("Play failed: %v", err)
	}
	if !status.Active || status.State != "PLAYING" || status.Track.ID != "trk_cast_1" {
		t.Fatalf("unexpected cast status after Play: %+v", status)
	}
	// Volume is synced asynchronously so initial Play returns immediately.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if mgr.Status().Volume == 42 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if gotVol := mgr.Status().Volume; gotVol != 42 {
		t.Fatalf("expected async volume sync to 42, got %d", gotVol)
	}
	if !strings.HasSuffix(lastURI, "/api/v1/stream/trk_cast_1") {
		t.Fatalf("expected stream URL ending with /api/v1/stream/trk_cast_1, got %q", lastURI)
	}
	if !strings.Contains(lastDIDL, "晴天") || !strings.Contains(lastDIDL, "周杰伦") {
		t.Fatalf("expected DIDL-Lite metadata containing title/artist, got %q", lastDIDL)
	}

	// Pause, Volume, Stop
	if s2, err := mgr.Control(ctx, "pause", 0); err != nil || s2.State != "PAUSED_PLAYBACK" {
		t.Fatalf("pause failed: err=%v status=%+v", err, s2)
	}
	if s3, err := mgr.Control(ctx, "volume", 65); err != nil || s3.Volume != 65 || lastVol != "65" {
		t.Fatalf("volume failed: err=%v status=%+v lastVol=%q", err, s3, lastVol)
	}
	if s4, err := mgr.Control(ctx, "stop", 0); err != nil || s4.Active || s4.State != "STOPPED" {
		t.Fatalf("stop failed: err=%v status=%+v", err, s4)
	}
}

func TestPlay_DirectSwitchFallbackAndPrefetch(t *testing.T) {
	var mu sync.Mutex
	var actions []string
	failFirstSet := true

	renderer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ctrl/av":
			soap := r.Header.Get("SOAPACTION")
			mu.Lock()
			actions = append(actions, soap)
			shouldFail := failFirstSet && strings.Contains(soap, "#SetAVTransportURI")
			if shouldFail {
				failFirstSet = false
			}
			mu.Unlock()
			if shouldFail {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			_, _ = w.Write([]byte(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body></s:Body></s:Envelope>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer renderer.Close()

	st, err := sqlite.Open(filepath.Join(t.TempDir(), "cast2.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	_ = st.UpsertCollection(ctx, &domain.Collection{ID: "c1", SourceID: "bili", ExternalID: "e1", Title: "C1"})
	_ = st.UpsertMediaAsset(ctx, &domain.MediaAsset{ID: "a1", CollectionID: "c1", SourceID: "bili", ExternalID: "e1", Title: "A1"})
	_ = st.UpsertTrack(ctx, &domain.Track{ID: "t1", AssetID: "a1", CollectionID: "c1", TrackNo: 1, Title: "Song 1", DurationMS: 180000})
	_ = st.UpsertTrack(ctx, &domain.Track{ID: "t2", AssetID: "a1", CollectionID: "c1", TrackNo: 2, Title: "Song 2", DurationMS: 180000})
	_ = st.UpsertTrack(ctx, &domain.Track{ID: "t3", AssetID: "a1", CollectionID: "c1", TrackNo: 3, Title: "Song 3", DurationMS: 180000})

	pf := &stubPrefetcher{}
	mgr := NewManager(st, nil, ":8095")
	mgr.SetPrefetcher(pf)
	dev := &Device{
		ID:             "dev1",
		Name:           "Test Speaker",
		Host:           "127.0.0.1",
		AVTransportURL: renderer.URL + "/ctrl/av",
	}
	mgr.RegisterDevice(dev)

	// 1. First Play fails initial SetAVTransportURI -> falls back to Stop + retry SetAVTransportURI + Play
	if _, err := mgr.Play(ctx, dev.ID, "t1", []string{"t1", "t2", "t3"}); err != nil {
		t.Fatalf("Play fallback failed: %v", err)
	}
	time.Sleep(150 * time.Millisecond)

	mu.Lock()
	joined := strings.Join(actions, " ")
	actions = nil
	mu.Unlock()
	if !strings.Contains(joined, "#Stop") || !strings.Contains(joined, "#SetAVTransportURI") || !strings.Contains(joined, "#Play") {
		t.Fatalf("expected Stop fallback + SetAVTransportURI + Play, got: %s", joined)
	}
	if !strings.Contains(joined, "#SetNextAVTransportURI") {
		t.Fatalf("expected best-effort SetNextAVTransportURI, got: %s", joined)
	}

	// Verify upcoming 2 tracks were prefetched
	pf.mu.Lock()
	batchCount := len(pf.batches)
	var firstBatch []string
	if batchCount > 0 {
		firstBatch = pf.batches[0]
	}
	pf.mu.Unlock()
	if batchCount == 0 || len(firstBatch) != 2 || firstBatch[0] != "t2" || firstBatch[1] != "t3" {
		t.Fatalf("expected prefetch [t2 t3], got %v", firstBatch)
	}

	// 2. Second Play succeeds SetAVTransportURI directly -> NO Stop SOAP call!
	if _, err := mgr.Play(ctx, dev.ID, "t2", []string{"t1", "t2", "t3"}); err != nil {
		t.Fatalf("Play direct switch failed: %v", err)
	}
	mu.Lock()
	joined2 := strings.Join(actions, " ")
	mu.Unlock()
	if strings.Contains(joined2, "#Stop") {
		t.Fatalf("expected NO Stop call on direct SetAVTransportURI switch, got: %s", joined2)
	}
	_, _ = mgr.Control(ctx, "stop", 0)
}

package rest

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"time"

	"xmusic/internal/cast"
	"xmusic/internal/repo"
)

var cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")

func isBlockedMeshIP(addr netip.Addr) bool {
	raw := strings.TrimSpace(os.Getenv("XMUSIC_BLOCKED_MESH_CIDRS"))
	if raw == "" {
		return false
	}
	for _, part := range strings.Split(raw, ",") {
		p, err := netip.ParsePrefix(strings.TrimSpace(part))
		if err == nil && p.Contains(addr) {
			return true
		}
	}
	return false
}

func isLocalHomeIP(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return false
	}
	if host, _, err := net.SplitHostPort(s); err == nil {
		s = host
	}
	s = strings.Trim(s, "[]")
	addr, err := netip.ParseAddr(s)
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	if cgnatPrefix.Contains(addr) || isBlockedMeshIP(addr) {
		return false
	}
	return addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast()
}

// isHomeLANRequest allows local DLNA speaker discovery/control strictly from
// the local home network, blocking public relays, reverse proxies, optional
// overlay mesh CIDRs (XMUSIC_BLOCKED_MESH_CIDRS), CGNAT, or forwarded public IPs.
func isHomeLANRequest(r *http.Request) bool {
	if strings.TrimSpace(r.Header.Get("X-XMusic-External")) != "" ||
		strings.TrimSpace(r.Header.Get("CF-Connecting-IP")) != "" ||
		strings.TrimSpace(r.Header.Get("CF-Ray")) != "" {
		return false
	}
	if !isLocalHomeIP(r.RemoteAddr) {
		return false
	}
	if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
		if !isLocalHomeIP(xri) {
			return false
		}
	}
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		for _, part := range strings.Split(xff, ",") {
			if !isLocalHomeIP(part) {
				return false
			}
		}
	}
	return true
}

func (s *Server) requireHomeLAN(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !isHomeLANRequest(r) {
			writeError(w, http.StatusForbidden, "家庭音箱投放仅限家庭局域网内使用")
			return
		}
		next(w, r)
	}
}

func (s *Server) registerCastRoutes() {
	s.mux.HandleFunc("GET /api/v1/cast/devices", s.requireHomeLAN(s.handleCastDevices))
	s.mux.HandleFunc("GET /api/v1/cast/status", s.requireHomeLAN(s.handleCastStatus))
	s.mux.HandleFunc("POST /api/v1/cast/play", s.requireHomeLAN(s.handleCastPlay))
	s.mux.HandleFunc("POST /api/v1/cast/control", s.requireHomeLAN(s.handleCastControl))
	// /api/v1/cast/prepare only resolves a catalog track into a playable track record
	// for the Android phone's own local Wi-Fi DLNA cast and never touches home NAS speakers.
	s.mux.HandleFunc("POST /api/v1/cast/prepare", s.handleCastPrepare)
}

func (s *Server) handleCastDevices(w http.ResponseWriter, r *http.Request) {
	if s.castMgr == nil {
		writeJSON(w, http.StatusOK, map[string]any{"devices": []cast.Device{}})
		return
	}
	refresh := r.URL.Query().Get("refresh") == "1" || r.URL.Query().Get("refresh") == "true"
	var devices []cast.Device
	if refresh || len(s.castMgr.CachedDevices()) == 0 {
		var err error
		devices, err = s.castMgr.Discover(r.Context(), 3*time.Second)
		if err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
	} else {
		devices = s.castMgr.CachedDevices()
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": devices})
}

func (s *Server) handleCastStatus(w http.ResponseWriter, r *http.Request) {
	if s.castMgr == nil {
		writeJSON(w, http.StatusOK, &cast.CastStatus{Active: false})
		return
	}
	writeJSON(w, http.StatusOK, s.castMgr.Status())
}

func (s *Server) handleCastPlay(w http.ResponseWriter, r *http.Request) {
	if s.castMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "投屏服务未启用")
		return
	}
	var body struct {
		DeviceID string   `json:"device_id"`
		TrackID  string   `json:"track_id"`
		QueueIDs []string `json:"queue_ids"`
	}
	if err := decodeJSON(r, &body); err != nil || body.DeviceID == "" || body.TrackID == "" {
		writeError(w, http.StatusBadRequest, "device_id and track_id are required")
		return
	}
	st, err := s.castMgr.Play(r.Context(), body.DeviceID, body.TrackID, body.QueueIDs)
	if err != nil {
		writeUpstreamError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleCastControl(w http.ResponseWriter, r *http.Request) {
	if s.castMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "投屏服务未启用")
		return
	}
	var body struct {
		Action string `json:"action"`
		Value  int    `json:"value"`
	}
	if err := decodeJSON(r, &body); err != nil || body.Action == "" {
		writeError(w, http.StatusBadRequest, "action is required")
		return
	}
	st, err := s.castMgr.Control(r.Context(), body.Action, body.Value)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleCastPrepare(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TrackID string `json:"track_id"`
	}
	if err := decodeJSON(r, &body); err != nil || strings.TrimSpace(body.TrackID) == "" {
		writeError(w, http.StatusBadRequest, "track_id is required")
		return
	}
	realID, err := s.resolveTrackID(r.Context(), strings.TrimSpace(body.TrackID), true)
	if err != nil {
		writeUpstreamError(w, http.StatusBadGateway, err)
		return
	}
	tv, err := s.store.GetTrack(r.Context(), realID)
	if err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			writeError(w, http.StatusNotFound, "track not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"track":    tv,
		"track_id": tv.ID,
	})
}

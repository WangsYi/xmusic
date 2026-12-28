package rest

import (
	"net/http"

	"xmusic/internal/ext"
	"xmusic/internal/source/extractor"
)

func (s *Server) registerExtensionRoutes() {
	s.mux.HandleFunc("GET /api/v1/extensions/status", s.handleExtensionsStatus)
	s.mux.HandleFunc("GET /api/v1/admin/extensions", s.requireAdmin(s.handleAdminGetExtensions))
	s.mux.HandleFunc("PUT /api/v1/admin/extensions", s.requireAdmin(s.handleAdminUpdateExtensions))

	// Generic user-configurable yt-dlp extractor sources & controlled plugin permissions.
	s.mux.HandleFunc("GET /api/v1/extractors/status", s.handleExtractorsStatus)
	s.mux.HandleFunc("GET /api/v1/admin/extractors", s.requireAdmin(s.handleExtractorsStatus))
	s.mux.HandleFunc("POST /api/v1/admin/extractors", s.requireAdmin(s.handleAdminUpsertExtractor))
	s.mux.HandleFunc("DELETE /api/v1/admin/extractors/{id}", s.requireAdmin(s.handleAdminDeleteExtractor))
	s.mux.HandleFunc("PUT /api/v1/admin/plugins/{id}/extractor-perm", s.requireAdmin(s.handleAdminSetPluginExtractorPerm))
	s.mux.HandleFunc("POST /api/v1/admin/plugins/reload", s.requireAdmin(s.handleAdminReloadPlugins))
	s.mux.HandleFunc("GET /api/v1/admin/plugins/{id}/code", s.requireAdmin(s.handleAdminGetPluginCode))
	s.mux.HandleFunc("PUT /api/v1/admin/plugins/{id}", s.requireAdmin(s.handleAdminUpdatePlugin))
}

func (s *Server) handleExtensionsStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, ext.CurrentStatus(s.guard != nil))
}

func (s *Server) handleAdminGetExtensions(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, ext.CurrentStatus(s.guard != nil))
}

func (s *Server) handleAdminUpdateExtensions(w http.ResponseWriter, r *http.Request) {
	var body ext.Config
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if _, err := ext.SaveConfig(r.Context(), s.store, body); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, ext.CurrentStatus(s.guard != nil))
}

func (s *Server) handleExtractorsStatus(w http.ResponseWriter, r *http.Request) {
	if s.extractorMgr == nil {
		writeJSON(w, http.StatusOK, extractor.FullStatus{Sources: []extractor.SourceConfig{}})
		return
	}
	writeJSON(w, http.StatusOK, s.extractorMgr.Status())
}

func (s *Server) handleAdminUpsertExtractor(w http.ResponseWriter, r *http.Request) {
	if s.extractorMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "extractor manager not configured")
		return
	}
	var body struct {
		extractor.SourceConfig
		UpdateCookies bool `json:"update_cookies"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	st, err := s.extractorMgr.Upsert(r.Context(), body.SourceConfig, body.UpdateCookies || body.CookiesTxt != "")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleAdminDeleteExtractor(w http.ResponseWriter, r *http.Request) {
	if s.extractorMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "extractor manager not configured")
		return
	}
	st, err := s.extractorMgr.Delete(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleAdminSetPluginExtractorPerm(w http.ResponseWriter, r *http.Request) {
	if s.pluginMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "plugin manager not configured")
		return
	}
	var body struct {
		Allow bool `json:"allow"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	id := r.PathValue("id")
	if err := s.pluginMgr.SetExtractorAllowed(r.Context(), id, body.Allow); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id, "allow_extractor": body.Allow})
}

func (s *Server) handleAdminReloadPlugins(w http.ResponseWriter, r *http.Request) {
	if s.pluginMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "plugin manager not configured")
		return
	}
	count, err := s.pluginMgr.ReloadAll(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "loaded": count, "plugins_dir": s.pluginMgr.PluginsDir()})
}

func (s *Server) handleAdminGetPluginCode(w http.ResponseWriter, r *http.Request) {
	if s.pluginMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "plugin manager not configured")
		return
	}
	rec, code, err := s.pluginMgr.GetCode(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":        rec.ID,
		"name":      rec.Name,
		"version":   rec.Version,
		"author":    rec.Author,
		"enabled":   rec.Enabled,
		"file_path": rec.FilePath,
		"code":      code,
	})
}

func (s *Server) handleAdminUpdatePlugin(w http.ResponseWriter, r *http.Request) {
	if s.pluginMgr == nil {
		writeError(w, http.StatusServiceUnavailable, "plugin manager not configured")
		return
	}
	var body struct {
		Code string `json:"code"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	rec, err := s.pluginMgr.UpdateCode(r.Context(), r.PathValue("id"), body.Code)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"plugin": rec})
}

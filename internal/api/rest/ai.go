package rest

import (
	"net/http"
	"strconv"
	"strings"

	"xmusic/internal/ai"
)

func (s *Server) registerAIRoutes() {
	// Listener-facing AI routes
	s.mux.HandleFunc("GET /api/v1/ai/status", s.handlePublicAIStatus)
	s.mux.HandleFunc("GET /api/v1/search/semantic", s.handleSemanticSearch)
	s.mux.HandleFunc("POST /api/v1/ai/dj", s.handleAIDJ)

	// Admin-only AI configuration & library enrichment routes
	s.mux.HandleFunc("GET /api/v1/admin/ai/config", s.requireAdmin(s.handleAdminGetAIConfig))
	s.mux.HandleFunc("PUT /api/v1/admin/ai/config", s.requireAdmin(s.handleAdminUpdateAIConfig))
	s.mux.HandleFunc("GET /api/v1/admin/ai/models", s.requireAdmin(s.handleAdminListAIModels))
	s.mux.HandleFunc("POST /api/v1/admin/ai/test", s.requireAdmin(s.handleAdminTestAI))
	s.mux.HandleFunc("POST /api/v1/admin/ai/clean", s.requireAdmin(s.handleAdminCleanAI))
	s.mux.HandleFunc("POST /api/v1/admin/ai/reindex", s.requireAdmin(s.handleAdminReindexAI))
	s.mux.HandleFunc("GET /api/v1/admin/ai/status", s.requireAdmin(s.handleAdminAIStatus))
	s.mux.HandleFunc("POST /api/v1/admin/ai/catalog/enrich", s.requireAdmin(s.handleAdminEnrichCatalogAI))
	s.mux.HandleFunc("POST /api/v1/admin/ai/catalog/reindex", s.requireAdmin(s.handleAdminReindexCatalogAI))
}

func (s *Server) handlePublicAIStatus(w http.ResponseWriter, r *http.Request) {
	if s.aiSvc == nil {
		writeJSON(w, http.StatusOK, ai.PublicStatus{})
		return
	}
	writeJSON(w, http.StatusOK, s.aiSvc.PublicStatus(r.Context()))
}

func (s *Server) handleSemanticSearch(w http.ResponseWriter, r *http.Request) {
	if s.aiSvc == nil || !s.aiSvc.SemanticReady() {
		writeJSON(w, http.StatusOK, map[string]any{"items": []any{}, "ready": false})
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeError(w, http.StatusBadRequest, "missing query q")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 30 {
		limit = 15
	}
	userID := s.readUserID(r)
	items, err := s.aiSvc.SemanticSearch(r.Context(), userID, q, limit)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "ready": true})
}

func (s *Server) handleAIDJ(w http.ResponseWriter, r *http.Request) {
	if s.aiSvc == nil || !s.aiSvc.DJReady() {
		writeError(w, http.StatusServiceUnavailable, "AI DJ 尚未启用或未配置对话模型")
		return
	}
	var body struct {
		Prompt string `json:"prompt"`
		Limit  int    `json:"limit"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if strings.TrimSpace(body.Prompt) == "" {
		writeError(w, http.StatusBadRequest, "请输入你想听的场景或心情")
		return
	}
	userID := s.readUserID(r)
	res, err := s.aiSvc.GenerateDJPlaylist(r.Context(), userID, body.Prompt, body.Limit)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAdminGetAIConfig(w http.ResponseWriter, r *http.Request) {
	if s.aiSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "ai service not initialized")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"config": s.aiSvc.PublicConfig()})
}

func (s *Server) handleAdminUpdateAIConfig(w http.ResponseWriter, r *http.Request) {
	if s.aiSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "ai service not initialized")
		return
	}
	var body struct {
		Enabled          *bool   `json:"enabled"`
		BaseURL          *string `json:"base_url"`
		APIKey           *string `json:"api_key"`
		ClearAPIKey      bool    `json:"clear_api_key"`
		ChatModel        *string `json:"chat_model"`
		EmbeddingModel   *string `json:"embedding_model"`
		EmbeddingDim     *int    `json:"embedding_dim"`
		AutoCleanOnIndex *bool   `json:"auto_clean_on_index"`
		AutoTagOnIndex   *bool   `json:"auto_tag_on_index"`
		AutoEmbedOnIndex *bool   `json:"auto_embed_on_index"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	cfg := s.aiSvc.Config()
	if body.Enabled != nil {
		cfg.Enabled = *body.Enabled
	}
	if body.BaseURL != nil {
		cfg.BaseURL = *body.BaseURL
	}
	keepKey := true
	if body.ClearAPIKey {
		cfg.APIKey = ""
		keepKey = false
	} else if body.APIKey != nil && strings.TrimSpace(*body.APIKey) != "" {
		cfg.APIKey = strings.TrimSpace(*body.APIKey)
		keepKey = false
	}
	if body.ChatModel != nil {
		cfg.ChatModel = *body.ChatModel
	}
	if body.EmbeddingModel != nil {
		cfg.EmbeddingModel = *body.EmbeddingModel
	}
	if body.EmbeddingDim != nil {
		cfg.EmbeddingDim = *body.EmbeddingDim
	}
	if body.AutoCleanOnIndex != nil {
		cfg.AutoCleanOnIndex = *body.AutoCleanOnIndex
	}
	if body.AutoTagOnIndex != nil {
		cfg.AutoTagOnIndex = *body.AutoTagOnIndex
	}
	if body.AutoEmbedOnIndex != nil {
		cfg.AutoEmbedOnIndex = *body.AutoEmbedOnIndex
	}
	pub, err := s.aiSvc.UpdateConfig(r.Context(), cfg, keepKey)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"config": pub})
}

func (s *Server) handleAdminListAIModels(w http.ResponseWriter, r *http.Request) {
	if s.aiSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "ai service not initialized")
		return
	}
	models, err := s.aiSvc.ListModels(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": models})
}

func (s *Server) handleAdminTestAI(w http.ResponseWriter, r *http.Request) {
	if s.aiSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "ai service not initialized")
		return
	}
	writeJSON(w, http.StatusOK, s.aiSvc.TestConnection(r.Context()))
}

func (s *Server) handleAdminCleanAI(w http.ResponseWriter, r *http.Request) {
	if s.aiSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "ai service not initialized")
		return
	}
	var body struct {
		TrackID string `json:"track_id"`
		All     bool   `json:"all"`
		DryRun  bool   `json:"dry_run"`
		Force   bool   `json:"force"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if body.TrackID != "" {
		diff, err := s.aiSvc.CleanAndTagTrack(r.Context(), body.TrackID, body.DryRun)
		if err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"diff": diff})
		return
	}
	started, err := s.aiSvc.StartBatchCleanAndTag(body.Force)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "started": started})
}

func (s *Server) handleAdminReindexAI(w http.ResponseWriter, r *http.Request) {
	if s.aiSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "ai service not initialized")
		return
	}
	var body struct {
		Force bool `json:"force"`
	}
	_ = decodeJSON(r, &body)
	started, err := s.aiSvc.StartBatchReindex(body.Force)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "started": started})
}

func (s *Server) handleAdminAIStatus(w http.ResponseWriter, r *http.Request) {
	if s.aiSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "ai service not initialized")
		return
	}
	job, stats := s.aiSvc.AdminStatus(r.Context())
	catJob := s.aiSvc.CatalogJobStatus()
	catStats, _ := s.aiSvc.CatalogStats(r.Context())
	catSchedule := s.aiSvc.CatalogScheduleInfo(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"job":              job,
		"stats":            stats,
		"catalog_job":      catJob,
		"catalog_stats":    catStats,
		"catalog_schedule": catSchedule,
	})
}

func (s *Server) handleAdminEnrichCatalogAI(w http.ResponseWriter, r *http.Request) {
	if s.aiSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "ai service not initialized")
		return
	}
	body := struct {
		Force       bool  `json:"force"`
		FetchLyrics *bool `json:"fetch_lyrics"`
	}{}
	_ = decodeJSON(r, &body)
	fetchLyrics := true
	if body.FetchLyrics != nil {
		fetchLyrics = *body.FetchLyrics
	}
	started, err := s.aiSvc.StartBatchEnrichCatalog(body.Force, fetchLyrics)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "started": started})
}

func (s *Server) handleAdminReindexCatalogAI(w http.ResponseWriter, r *http.Request) {
	if s.aiSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "ai service not initialized")
		return
	}
	var body struct {
		Force bool `json:"force"`
	}
	_ = decodeJSON(r, &body)
	started, err := s.aiSvc.StartBatchReindexCatalog(body.Force)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "started": started})
}

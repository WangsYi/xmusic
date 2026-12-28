package rest

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"path"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"xmusic/internal/ai"
	"xmusic/internal/api/subsonic"
	"xmusic/internal/cache"
	"xmusic/internal/cast"
	"xmusic/internal/catalog"
	"xmusic/internal/charts"
	"xmusic/internal/config"
	"xmusic/internal/domain"
	"xmusic/internal/ext"
	"xmusic/internal/importer"
	"xmusic/internal/indexer"
	"xmusic/internal/library"
	"xmusic/internal/lyrics"
	"xmusic/internal/metadata"
	"xmusic/internal/pkg"
	"xmusic/internal/recommender"
	"xmusic/internal/repo"
	"xmusic/internal/source"
	"xmusic/internal/source/extractor"
	"xmusic/internal/source/jsplugin"
	"xmusic/internal/stream"
)

type Server struct {
	cfg        *config.Config
	store      repo.Store
	registry   *source.Registry
	guard        ext.SourceGuard
	extractorMgr *extractor.Manager
	pluginMgr    *jsplugin.Manager
	lyricsSvc  *lyrics.Service
	subsonicH  *subsonic.Handler
	recEng     *recommender.Engine
	importer   *importer.Service
	indexer      *indexer.Service
	cacheMgr     *cache.Manager
	streamH      *stream.Handler
	chartsSvc          *charts.Service
	catalogSvc         *catalog.Service
	castMgr            *cast.Manager
	coverScraper       *metadata.CoverScraper
	aiSvc              *ai.Service
	staticFS           fs.FS
	imgClient    *http.Client
	logBuf       *pkg.LogBuffer
	startedAt    time.Time
	mux                *http.ServeMux
	chartsAsync        atomic.Bool
	androidReleasesDir string
	autoLocalAdmin     bool
	streamSeenMu       sync.Mutex
	streamSeen         map[string]int64
}

func NewServer(
	cfg *config.Config,
	store repo.Store,
	registry *source.Registry,
	guard ext.SourceGuard,
	pluginMgr *jsplugin.Manager,
	lyricsSvc *lyrics.Service,
	subsonicH *subsonic.Handler,
	recEng *recommender.Engine,
	imp *importer.Service,
	idx *indexer.Service,
	cacheMgr *cache.Manager,
	streamH *stream.Handler,
	staticFS fs.FS,
	logBuf *pkg.LogBuffer,
) *Server {
	s := &Server{
		cfg:       cfg,
		store:     store,
		registry:  registry,
		guard:     guard,
		pluginMgr: pluginMgr,
		lyricsSvc: lyricsSvc,
		subsonicH: subsonicH,
		recEng:    recEng,
		importer:  imp,
		indexer:   idx,
		cacheMgr:  cacheMgr,
		streamH:   streamH,
		staticFS:  staticFS,
		imgClient: pkg.NewSafeHTTPClient(12*time.Second, false),
		logBuf:    logBuf,
		startedAt:  time.Now(),
		mux:        http.NewServeMux(),
		streamSeen: make(map[string]int64),
	}
	if streamH != nil {
		streamH.SetOnStreamStart(s.recordStreamActivityAsync)
	}
	s.routes()
	return s
}

func (s *Server) SetChartsService(svc *charts.Service) {
	s.chartsSvc = svc
}

func (s *Server) SetCatalogService(svc *catalog.Service) {
	s.catalogSvc = svc
}

func (s *Server) SetCastManager(mgr *cast.Manager) {
	s.castMgr = mgr
}

func (s *Server) resolveTrackID(ctx context.Context, id string, materialize bool) (string, error) {
	if !repo.IsCatalogID(id) {
		return id, nil
	}
	if cs, err := s.store.GetCatalogSong(ctx, id); err == nil && cs.MatchedTrackID != "" {
		return cs.MatchedTrackID, nil
	}
	if materialize && s.catalogSvc != nil {
		tv, err := s.catalogSvc.EnsureMaterialized(ctx, id)
		if err != nil {
			return "", err
		}
		if tv != nil {
			return tv.ID, nil
		}
	}
	return "", repo.ErrNotFound
}

func (s *Server) SetCoverScraper(sc *metadata.CoverScraper) {
	s.coverScraper = sc
}

func (s *Server) MountExtensionRoutes(mount func(ext.RouteMountDeps)) {
	if mount == nil {
		return
	}
	mount(ext.RouteMountDeps{
		Mux:          s.mux,
		RequireAdmin: s.requireAdmin,
		CurrentUser:  s.currentUserID,
		WriteJSON:    writeJSON,
		WriteError:   writeError,
		WriteUpErr:   writeUpstreamError,
	})
}

func (s *Server) SetAIService(svc *ai.Service) {
	s.aiSvc = svc
}

func (s *Server) SetExtractorManager(mgr *extractor.Manager) {
	s.extractorMgr = mgr
}

// SetAutoLocalAdmin enables zero-login local admin resolution strictly for
// loopback (127.0.0.1 / ::1) requests in embedded DesktopMode.
func (s *Server) SetAutoLocalAdmin(enabled bool) {
	s.autoLocalAdmin = enabled
}

func (s *Server) Handler() http.Handler {
	return s.withMiddleware(s.mux)
}

func (s *Server) routes() {
	// System & config
	s.mux.HandleFunc("GET /api/v1/health", s.handleHealth)
	s.mux.HandleFunc("GET /api/v1/app/version", s.handleAppVersion)
	s.mux.HandleFunc("GET /app/xmusic-latest.apk", s.handleDownloadAndroidAPK)
	s.mux.HandleFunc("GET /api/v1/config", s.handleGetConfig)
	s.mux.HandleFunc("PUT /api/v1/config/cache", s.requireAdmin(s.handleUpdateCacheConfig))
	s.mux.HandleFunc("PUT /api/v1/config/traffic", s.requireAdmin(s.handleUpdateTrafficConfig))
	s.mux.HandleFunc("GET /api/v1/config/subsonic", s.handleGetSubsonicConfig)
	s.mux.HandleFunc("PUT /api/v1/config/subsonic", s.requireAdmin(s.handleUpdateSubsonicConfig))

	// Auth (guest auto-ID, upgrade & login)
	s.registerAuthRoutes()

	// OpenSubsonic compatibility layer
	if s.subsonicH != nil {
		s.mux.Handle("/rest/", s.subsonicH)
	}

	// Unified sources, extensions & JS plugins
	s.registerExtensionRoutes()
	s.mux.HandleFunc("GET /api/v1/sources", s.handleListSources)
	s.mux.HandleFunc("GET /api/v1/sources/search", s.handleUnifiedSearch)
	s.mux.HandleFunc("POST /api/v1/sources/play", s.handleSearchPlay)
	s.mux.HandleFunc("POST /api/v1/sources/track/import", s.handleImportPluginTrack)
	s.mux.HandleFunc("GET /api/v1/plugins", s.handleListPlugins)
	s.mux.HandleFunc("POST /api/v1/plugins", s.requireAdmin(s.handleInstallPlugin))
	s.mux.HandleFunc("PUT /api/v1/plugins/{id}/enable", s.requireAdmin(s.handleTogglePlugin))
	s.mux.HandleFunc("DELETE /api/v1/plugins/{id}", s.requireAdmin(s.handleDeletePlugin))

	// Generic source guard status/reset (also aliased by xmusic-ext routes)
	s.mux.HandleFunc("GET /api/v1/sources/guard", s.handleBiliGuard)
	s.mux.HandleFunc("POST /api/v1/sources/guard/reset", s.requireAdmin(s.handleBiliGuardReset))

	// Indexing & local search
	s.mux.HandleFunc("POST /api/v1/index", s.requireAdmin(s.handleIndex))
	s.mux.HandleFunc("GET /api/v1/search", s.handleLocalSearch)
	s.mux.HandleFunc("GET /api/v1/search/stream", s.handleSearchStream)

	// Collections & assets
	s.mux.HandleFunc("GET /api/v1/collections", s.handleListCollections)
	s.mux.HandleFunc("GET /api/v1/collections/{id}", s.handleGetCollection)
	s.mux.HandleFunc("DELETE /api/v1/collections/{id}", s.requireAdmin(s.handleDeleteCollection))
	s.mux.HandleFunc("PUT /api/v1/assets/{id}/tracks", s.requireAdmin(s.handleUpdateAssetTracks))

	// Recommender (汽水式多模式推荐)
	s.mux.HandleFunc("GET /api/v1/recommend", s.handleRecommend)

	// Multi-platform hot charts
	s.mux.HandleFunc("GET /api/v1/charts", s.handleListCharts)
	s.mux.HandleFunc("GET /api/v1/charts/{chartId}", s.handleGetChart)
	s.mux.HandleFunc("POST /api/v1/charts/refresh", s.requireAdmin(s.handleRefreshCharts))
	s.mux.HandleFunc("POST /api/v1/charts/precache", s.requireAdmin(s.handlePreCacheCharts))
	s.mux.HandleFunc("POST /api/v1/charts/items/{itemId}/play", s.handlePlayChartItem)

	// Playback bootstrap & queue prefetch
	s.mux.HandleFunc("GET /api/v1/playback/bootstrap", s.handlePlaybackBootstrap)
	s.mux.HandleFunc("POST /api/v1/playback/prefetch", s.handlePrefetchPlayback)

	// Taxonomy & Tags
	s.mux.HandleFunc("PUT /api/v1/tracks/{id}/taxonomy", s.handleUpdateTaxonomy)
	s.mux.HandleFunc("POST /api/v1/tracks/{id}/dislike", s.handleDislikeTrack)
	s.mux.HandleFunc("GET /api/v1/tags", s.handleListTags)
	s.mux.HandleFunc("POST /api/v1/tags", s.handleCreateTag)
	s.mux.HandleFunc("DELETE /api/v1/tags/{id}", s.handleDeleteTag)
	s.mux.HandleFunc("POST /api/v1/tracks/{id}/tags", s.handleAddTrackTag)
	s.mux.HandleFunc("DELETE /api/v1/tracks/{id}/tags/{tagId}", s.handleRemoveTrackTag)

	// Cross-platform playlist importer
	s.mux.HandleFunc("GET /api/v1/imports", s.handleListImports)
	s.mux.HandleFunc("POST /api/v1/imports", s.handleStartImport)
	s.mux.HandleFunc("GET /api/v1/imports/{id}", s.handleGetImport)
	s.mux.HandleFunc("POST /api/v1/imports/{id}/items/{itemId}/select", s.handleSelectImportCandidate)
	s.registerImportQRRoutes()

	// Tracks & Lyrics & Archive
	s.mux.HandleFunc("GET /api/v1/tracks", s.handleListTracks)
	s.mux.HandleFunc("GET /api/v1/library/facets", s.handleLibraryFacets)
	s.mux.HandleFunc("GET /api/v1/library/browse", s.handleLibraryBrowse)
	s.mux.HandleFunc("GET /api/v1/tracks/{id}", s.handleGetTrack)
	s.mux.HandleFunc("POST /api/v1/tracks/{id}/star", s.handleStarTrack)
	s.mux.HandleFunc("POST /api/v1/tracks/{id}/pin", s.handlePinTrack)
	s.mux.HandleFunc("POST /api/v1/tracks/{id}/cache", s.handleCacheTrack)
	s.mux.HandleFunc("POST /api/v1/tracks/{id}/archive", s.handleArchiveTrack)
	s.mux.HandleFunc("POST /api/v1/tracks/{id}/scrape-cover", s.requireAdmin(s.handleScrapeTrackCover))
	s.mux.HandleFunc("POST /api/v1/tracks/{id}/swap-artist-title", s.requireAdmin(s.handleSwapTrackArtistTitle))
	s.mux.HandleFunc("GET /api/v1/tracks/{id}/lyrics", s.handleGetLyrics)
	s.mux.HandleFunc("PUT /api/v1/tracks/{id}/lyrics", s.handleSaveLyrics)
	s.mux.HandleFunc("POST /api/v1/tracks/{id}/lyrics/fetch", s.handleFetchLyrics)

	// Playlists
	s.mux.HandleFunc("GET /api/v1/playlists", s.handleListPlaylists)
	s.mux.HandleFunc("POST /api/v1/playlists", s.handleCreatePlaylist)
	s.mux.HandleFunc("GET /api/v1/playlists/{id}", s.handleGetPlaylist)
	s.mux.HandleFunc("POST /api/v1/playlists/{id}/clone", s.handleClonePlaylist)
	s.mux.HandleFunc("PUT /api/v1/playlists/{id}", s.handleUpdatePlaylist)
	s.mux.HandleFunc("DELETE /api/v1/playlists/{id}", s.handleDeletePlaylist)
	s.mux.HandleFunc("POST /api/v1/playlists/{id}/tracks", s.handleAddPlaylistTrack)
	s.mux.HandleFunc("DELETE /api/v1/playlists/{id}/tracks/{trackId}", s.handleRemovePlaylistTrack)

	// Telemetry & cache ops
	s.mux.HandleFunc("POST /api/v1/events/play", s.handlePlayEvent)
	s.mux.HandleFunc("GET /api/v1/cache/stats", s.handleCacheStats)
	s.mux.HandleFunc("POST /api/v1/cache/evict", s.handleCacheEvict)

	// Stream & cover proxy
	s.mux.HandleFunc("GET /api/v1/stream/{trackId}", s.handleStream)
	s.mux.HandleFunc("GET /api/v1/proxy/image", s.handleImageProxy)

	// Admin console
	s.registerAdminRoutes()

	// AI & RAG semantic search
	s.registerAIRoutes()

	// LAN DLNA / UPnP casting (小爱音箱 / 电视 / MediaRenderer)
	s.registerCastRoutes()

	// Static SPA fallback
	s.mux.HandleFunc("/", s.handleSPA)
}

var gzipWriterPool = sync.Pool{
	New: func() any {
		return gzip.NewWriter(io.Discard)
	},
}

type gzipResponseWriter struct {
	w           http.ResponseWriter
	gz          *gzip.Writer
	wroteHeader bool
	decided     bool
	compress    bool
}

func (g *gzipResponseWriter) Header() http.Header {
	return g.w.Header()
}

func (g *gzipResponseWriter) Unwrap() http.ResponseWriter {
	return g.w
}

func (g *gzipResponseWriter) Flush() {
	if g.gz != nil {
		_ = g.gz.Flush()
	}
	if fl, ok := g.w.(http.Flusher); ok {
		fl.Flush()
	}
}

func (g *gzipResponseWriter) decide(status int, firstChunk []byte) {
	if g.decided {
		return
	}
	g.decided = true
	if status == http.StatusNoContent || status == http.StatusNotModified || status == http.StatusPartialContent || (status >= 100 && status < 200) {
		return
	}
	if g.w.Header().Get("Content-Encoding") != "" {
		return
	}
	ct := g.w.Header().Get("Content-Type")
	if ct == "" && len(firstChunk) > 0 {
		ct = http.DetectContentType(firstChunk)
	}
	if !isCompressibleContentType(ct) {
		return
	}
	g.compress = true
	g.w.Header().Del("Content-Length")
	g.w.Header().Set("Content-Encoding", "gzip")
	addVaryHeader(g.w.Header(), "Accept-Encoding")
	gz := gzipWriterPool.Get().(*gzip.Writer)
	gz.Reset(g.w)
	g.gz = gz
}

func (g *gzipResponseWriter) WriteHeader(status int) {
	if g.wroteHeader {
		return
	}
	g.wroteHeader = true
	g.decide(status, nil)
	g.w.WriteHeader(status)
}

func (g *gzipResponseWriter) Write(p []byte) (int, error) {
	if !g.wroteHeader {
		g.wroteHeader = true
		g.decide(http.StatusOK, p)
		g.w.WriteHeader(http.StatusOK)
	}
	if g.compress && g.gz != nil {
		return g.gz.Write(p)
	}
	return g.w.Write(p)
}

func (g *gzipResponseWriter) Close() {
	if g.gz != nil {
		_ = g.gz.Close()
		g.gz.Reset(io.Discard)
		gzipWriterPool.Put(g.gz)
		g.gz = nil
	}
}

func shouldGzipRequest(r *http.Request) bool {
	if r.Method == http.MethodHead || r.Method == http.MethodOptions {
		return false
	}
	if r.Header.Get("Range") != "" || strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		return false
	}
	p := r.URL.Path
	if strings.HasPrefix(p, "/api/v1/stream/") || p == "/api/v1/stream" ||
		strings.HasPrefix(p, "/rest/stream") ||
		strings.HasPrefix(p, "/api/v1/proxy/image") ||
		strings.HasPrefix(p, "/app/") ||
		p == "/api/v1/search/stream" || strings.HasPrefix(p, "/api/v1/search/stream/") {
		return false
	}
	ae := strings.ToLower(r.Header.Get("Accept-Encoding"))
	for _, part := range strings.Split(ae, ",") {
		tok := strings.TrimSpace(part)
		if tok == "gzip" {
			return true
		}
		if strings.HasPrefix(tok, "gzip;") {
			params := strings.TrimSpace(strings.TrimPrefix(tok, "gzip;"))
			if strings.HasPrefix(params, "q=0") {
				qVal := strings.TrimSpace(strings.TrimPrefix(params, "q="))
				if q, err := strconv.ParseFloat(qVal, 64); err == nil && q == 0 {
					return false
				}
			}
			return true
		}
	}
	return false
}

func isCompressibleContentType(ct string) bool {
	mediaType := strings.ToLower(strings.TrimSpace(strings.Split(ct, ";")[0]))
	switch mediaType {
	case "application/json",
		"text/html",
		"text/css",
		"text/javascript",
		"application/javascript",
		"image/svg+xml",
		"text/plain",
		"application/manifest+json":
		return true
	default:
		return false
	}
}

func addVaryHeader(h http.Header, val string) {
	existing := h.Values("Vary")
	for _, v := range existing {
		for _, tok := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(tok), val) {
				return
			}
		}
	}
	h.Add("Vary", val)
}

func (s *Server) withMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Range, Authorization, If-None-Match, X-XMusic-Guest-ID")
		w.Header().Set("Access-Control-Expose-Headers", "Content-Range, Content-Length, Accept-Ranges, X-XMusic-Cache, ETag")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		outW := w
		var grw *gzipResponseWriter
		if shouldGzipRequest(r) {
			grw = &gzipResponseWriter{w: w}
			outW = grw
			defer grw.Close()
		}

		defer func() {
			if rec := recover(); rec != nil {
				slog.Error("panic recovered", "path", r.URL.Path, "err", rec)
				writeError(outW, http.StatusInternalServerError, "internal server error")
			}
		}()

		start := time.Now()
		next.ServeHTTP(outW, r)
		if strings.HasPrefix(r.URL.Path, "/api/") && !strings.HasPrefix(r.URL.Path, "/api/v1/proxy/image") {
			slog.Debug("http request", "method", r.Method, "path", r.URL.Path, "dur_ms", time.Since(start).Milliseconds())
		}
	})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeJSONWithETag(w http.ResponseWriter, r *http.Request, payload any) {
	b, err := json.Marshal(payload)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "encode json failed")
		return
	}
	sum := sha256.Sum256(b)
	etag := fmt.Sprintf("\"%x\"", sum[:12])
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "no-cache")
	if ifNoneMatchMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b)
}

func ifNoneMatchMatches(header, etag string) bool {
	if strings.TrimSpace(header) == "" {
		return false
	}
	norm := strings.TrimPrefix(strings.TrimSpace(etag), "W/")
	for _, part := range strings.Split(header, ",") {
		tok := strings.TrimSpace(part)
		if tok == "*" {
			return true
		}
		if strings.TrimPrefix(tok, "W/") == norm {
			return true
		}
	}
	return false
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	return json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(dst)
}

func (s *Server) biliGuardPayload() map[string]any {
	var st pkg.GuardStatus
	if s.guard != nil {
		st = s.guard.GuardStatus()
	}
	idleEn, idleStart, idleEnd := s.cacheMgr.IdleWindow()
	return map[string]any{
		"circuit_open":              st.CircuitOpen,
		"cooldown_until":            st.CooldownUntil,
		"remaining_sec":             st.RemainingSec,
		"consecutive_hits":          st.ConsecutiveHits,
		"last_risk_code":            st.LastRiskCode,
		"last_risk_msg":             st.LastRiskMsg,
		"requests_last_hour":        st.RequestsLastHour,
		"max_concurrency":           st.MaxConcurrency,
		"cache_paused":              s.cacheMgr.IsPaused(),
		"cache_jobs_last_hour":      s.cacheMgr.CacheJobsLastHour(),
		"cache_max_per_hour":        s.cacheMgr.CacheMaxPerHour(),
		"download_limit_kbps":       s.cacheMgr.DownloadLimitKBPS(),
		"cache_idle_window_enabled": idleEn,
		"cache_idle_start_hour":     idleStart,
		"cache_idle_end_hour":       idleEnd,
	}
}

func writeUpstreamError(w http.ResponseWriter, defaultStatus int, err error) {
	var ce *pkg.CircuitOpenError
	if errors.As(err, &ce) {
		writeError(w, http.StatusTooManyRequests, ce.Error()+"（本地已缓存歌曲不受影响）")
		return
	}
	writeError(w, defaultStatus, err.Error())
}

// --- System & Config ---

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	stats, _ := s.store.GetCacheStats(r.Context(), s.cacheMgr.Policy(), s.cacheMgr.MaxL2MB())
	writeJSON(w, http.StatusOK, map[string]any{
		"status":           "ok",
		"version":          "0.3.0",
		"go_version":       runtime.Version(),
		"ffmpeg_available": s.cacheMgr.FFmpegAvailable(),
		"db_driver":        s.cfg.Storage.DBDriver,
		"db_path":          s.cfg.DBPath(),
		"cache_dir":        s.cfg.Storage.CacheDir,
		"archive_dir":      s.cfg.Storage.ArchiveDir,
		"cache":            stats,
		"bili_guard":       s.biliGuardPayload(),
		"subsonic_enabled": s.subsonicH != nil && s.subsonicH.Config().Enabled,
	})
}

func (s *Server) handleGetSubsonicConfig(w http.ResponseWriter, r *http.Request) {
	if s.subsonicH == nil {
		writeJSON(w, http.StatusOK, config.SubsonicConfig{})
		return
	}
	writeJSON(w, http.StatusOK, s.subsonicH.Config())
}

func (s *Server) handleUpdateSubsonicConfig(w http.ResponseWriter, r *http.Request) {
	var body config.SubsonicConfig
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if s.subsonicH != nil {
		s.subsonicH.UpdateConfig(body)
		writeJSON(w, http.StatusOK, s.subsonicH.Config())
		return
	}
	writeJSON(w, http.StatusOK, body)
}

func (s *Server) handleListSources(w http.ResponseWriter, r *http.Request) {
	provs := s.registry.List()
	out := make([]map[string]any, 0, len(provs))
	for _, p := range provs {
		kind := "js"
		if ext.IsBuiltinSource(p.ID()) {
			kind = "native"
		}
		out = append(out, map[string]any{
			"id":           p.ID(),
			"name":         p.Name(),
			"kind":         kind,
			"capabilities": uint64(p.Capabilities()),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"sources": out})
}

func (s *Server) handleUnifiedSearch(w http.ResponseWriter, r *http.Request) {
	srcID := strings.TrimSpace(r.URL.Query().Get("source"))
	if srcID == "" {
		provs := s.registry.List()
		if len(provs) > 0 {
			srcID = provs[0].ID()
		}
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeError(w, http.StatusBadRequest, "missing query q")
		return
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page <= 0 {
		page = 1
	}
	pageSize, _ := strconv.Atoi(r.URL.Query().Get("page_size"))
	if pageSize <= 0 || pageSize > 50 {
		pageSize = 20
	}
	prov, err := s.registry.Get(srcID)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	res, err := prov.Search(r.Context(), source.SearchRequest{Keyword: q, Page: page, PageSize: pageSize})
	if err != nil {
		writeUpstreamError(w, http.StatusBadGateway, err)
		return
	}
	if res == nil {
		res = &source.SearchResult{Items: []source.SearchItem{}, Page: page}
	} else {
		if res.Items == nil {
			res.Items = []source.SearchItem{}
		}
		if res.Page <= 0 {
			res.Page = page
		}
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleImportPluginTrack(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SourceID   string `json:"source_id"`
		ExternalID string `json:"external_id"`
		Title      string `json:"title"`
		Artist     string `json:"artist"`
		CoverURL   string `json:"cover_url"`
		DurationMS int64  `json:"duration_ms"`
	}
	if err := decodeJSON(r, &body); err != nil || body.SourceID == "" || body.ExternalID == "" || body.Title == "" {
		writeError(w, http.StatusBadRequest, "source_id, external_id and title are required")
		return
	}
	ctx := r.Context()
	col := &domain.Collection{
		SourceID:     body.SourceID,
		ExternalID:   "plugin-import:" + body.SourceID,
		Kind:         "single",
		Title:        "自定义音源 · " + body.SourceID,
		UploaderName: body.SourceID,
	}
	if err := s.store.UpsertCollection(ctx, col); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	asset := &domain.MediaAsset{
		CollectionID: col.ID,
		SourceID:     body.SourceID,
		ExternalID:   body.ExternalID,
		SubID:        "1",
		Title:        body.Title,
		DurationMS:   body.DurationMS,
		CoverURL:     body.CoverURL,
		ParseMethod:  "single",
	}
	if err := s.store.UpsertMediaAsset(ctx, asset); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if existing, err := s.store.ListTracksByAsset(ctx, asset.ID); err == nil && len(existing) > 0 {
		writeJSON(w, http.StatusOK, map[string]any{"track": existing[0]})
		return
	}
	trkID := pkg.NewID()
	trk := domain.Track{
		ID:           trkID,
		AssetID:      asset.ID,
		CollectionID: col.ID,
		TrackNo:      1,
		Title:        body.Title,
		Artist:       body.Artist,
		Album:        col.Title,
		DurationMS:   body.DurationMS,
		StartMS:      0,
		EndMS:        body.DurationMS,
		CoverURL:     body.CoverURL,
	}
	src := domain.TrackSource{
		TrackID:          trkID,
		SourceID:         body.SourceID,
		ExternalID:       body.ExternalID,
		SubID:            "1",
		SourceTitle:      body.Title,
		SourceDurationMS: body.DurationMS,
		Priority:         100,
		QualityScore:     100,
		HealthScore:      1.0,
	}
	if _, err := s.store.ReplaceAssetTracks(ctx, asset.ID, []domain.Track{trk}, []domain.TrackSource{src}, false); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tv, err := s.store.GetTrack(ctx, trkID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"track": tv})
}

func (s *Server) handleListPlugins(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListSourcePlugins(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]map[string]any, 0, len(list))
	for _, p := range list {
		allowExt := s.pluginMgr != nil && s.pluginMgr.ExtractorAllowed(p.ID)
		out = append(out, map[string]any{
			"id":              p.ID,
			"name":            p.Name,
			"kind":            p.Kind,
			"version":         p.Version,
			"author":          p.Author,
			"enabled":         p.Enabled,
			"capabilities":    p.Capabilities,
			"allow_extractor": allowExt,
		})
	}
	pluginsDir := ""
	if s.pluginMgr != nil {
		pluginsDir = s.pluginMgr.PluginsDir()
	}
	writeJSON(w, http.StatusOK, map[string]any{"plugins": out, "plugins_dir": pluginsDir})
}

func (s *Server) handleInstallPlugin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Code string `json:"code"`
		URL  string `json:"url"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	var (
		rec *domain.SourcePlugin
		err error
	)
	if strings.TrimSpace(body.Code) != "" {
		rec, err = s.pluginMgr.InstallFromCode(r.Context(), body.Code)
	} else if strings.TrimSpace(body.URL) != "" {
		rec, err = s.pluginMgr.InstallFromURL(r.Context(), strings.TrimSpace(body.URL))
	} else {
		writeError(w, http.StatusBadRequest, "code or url is required")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"plugin": rec})
}

func (s *Server) handleTogglePlugin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := s.pluginMgr.SetEnabled(r.Context(), r.PathValue("id"), body.Enabled); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "enabled": body.Enabled})
}

func (s *Server) handleDeletePlugin(w http.ResponseWriter, r *http.Request) {
	if err := s.pluginMgr.Uninstall(r.Context(), r.PathValue("id")); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleArchiveTrack(w http.ResponseWriter, r *http.Request) {
	dst, err := s.cacheMgr.ArchiveTrackToL3(r.Context(), r.PathValue("id"))
	if err != nil {
		writeUpstreamError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "tier": "l3", "path": dst})
}

func (s *Server) handleScrapeTrackCover(w http.ResponseWriter, r *http.Request) {
	if s.coverScraper == nil {
		writeError(w, http.StatusServiceUnavailable, "cover scraper not configured")
		return
	}
	id := r.PathValue("id")
	res, ok, err := s.coverScraper.ScrapeAndSave(r.Context(), id)
	if err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			writeError(w, http.StatusNotFound, "track not found")
			return
		}
		writeUpstreamError(w, http.StatusBadGateway, err)
		return
	}
	coverURL := res.CoverURL
	sourceName := res.Source
	if !ok {
		if tv, getErr := s.store.GetTrack(r.Context(), id); getErr == nil {
			coverURL = tv.CoverURL
		}
		sourceName = ""
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        ok,
		"cover_url": coverURL,
		"source":    sourceName,
	})
}

func (s *Server) handleSwapTrackArtistTitle(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.SwapTrackArtistTitle(r.Context(), id); err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			writeError(w, http.StatusNotFound, "track not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	shortCtx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	if s.coverScraper != nil {
		_, _, _ = s.coverScraper.ScrapeAndSave(shortCtx, id)
	}
	tv, err := s.store.GetTrack(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "track not found")
		return
	}
	if s.lyricsSvc != nil {
		_, _ = s.lyricsSvc.GetOrFetch(shortCtx, tv, true)
	}
	if refreshed, err := s.store.GetTrack(r.Context(), id); err == nil {
		tv = refreshed
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"track": tv,
	})
}

// --- Multi-Platform Hot Charts & Prefetch ---

func (s *Server) handleListCharts(w http.ResponseWriter, r *http.Request) {
	if s.chartsSvc == nil {
		writeJSONWithETag(w, r, map[string]any{"charts": []domain.PlatformChart{}})
		return
	}
	list, err := s.chartsSvc.ListCharts(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSONWithETag(w, r, map[string]any{"charts": list})
}

func (s *Server) handleGetChart(w http.ResponseWriter, r *http.Request) {
	if s.chartsSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "charts service not configured")
		return
	}
	detail, err := s.chartsSvc.GetChartDetail(r.Context(), r.PathValue("chartId"))
	if err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			writeError(w, http.StatusNotFound, "chart not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSONWithETag(w, r, detail)
}

func (s *Server) handleRefreshCharts(w http.ResponseWriter, r *http.Request) {
	if s.chartsSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "charts service not configured")
		return
	}
	var body struct {
		ChartID string `json:"chart_id"`
	}
	if err := decodeJSON(r, &body); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	asyncParam := strings.TrimSpace(r.URL.Query().Get("async"))
	isAsync := asyncParam == "1" || strings.EqualFold(asyncParam, "true")
	id := strings.TrimSpace(body.ChartID)

	if isAsync {
		if id != "" {
			go func() {
				bgCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
				defer cancel()
				if err := s.chartsSvc.RefreshChart(bgCtx, id); err != nil {
					slog.Warn("async chart refresh failed", "chart_id", id, "err", err)
				}
			}()
		} else if s.chartsAsync.CompareAndSwap(false, true) {
			go func() {
				defer s.chartsAsync.Store(false)
				bgCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
				defer cancel()
				n := s.chartsSvc.RefreshAll(bgCtx)
				slog.Info("async charts refresh finished", "refreshed", n)
			}()
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "refreshing": true})
		return
	}

	if id != "" {
		if err := s.chartsSvc.RefreshChart(r.Context(), id); err != nil {
			if errors.Is(err, repo.ErrNotFound) {
				writeError(w, http.StatusNotFound, "chart not found")
				return
			}
			writeUpstreamError(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "refreshed": 1})
		return
	}
	refreshed := s.chartsSvc.RefreshAll(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "refreshed": refreshed})
}

func (s *Server) handlePlayChartItem(w http.ResponseWriter, r *http.Request) {
	if s.chartsSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "charts service not configured")
		return
	}
	res, err := s.chartsSvc.ResolveAndPlayItem(r.Context(), r.PathValue("itemId"))
	if err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			writeError(w, http.StatusNotFound, "chart item not found")
			return
		}
		writeUpstreamError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handlePreCacheCharts(w http.ResponseWriter, r *http.Request) {
	if s.chartsSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "charts service not configured")
		return
	}
	var body struct {
		MaxSongs int `json:"max_songs"`
	}
	if err := decodeJSON(r, &body); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	queued := s.chartsSvc.TriggerPreCache(r.Context(), body.MaxSongs)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "queued": queued})
}

func (s *Server) handlePlaybackBootstrap(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := s.readUserID(r)
	var excludeIDs []string
	if rawEx := strings.TrimSpace(r.URL.Query().Get("exclude")); rawEx != "" {
		seen := make(map[string]bool)
		for _, part := range strings.Split(rawEx, ",") {
			id := strings.TrimSpace(part)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			excludeIDs = append(excludeIDs, id)
			if len(excludeIDs) >= 60 {
				break
			}
		}
	}
	tracks := make([]domain.TrackView, 0, 25)
	if s.recEng != nil {
		if res, err := s.recEng.Recommend(ctx, domain.RecommendRequest{
			Mode:       "default",
			Limit:      25,
			UserID:     userID,
			ExcludeIDs: excludeIDs,
		}); err == nil {
			for _, rt := range res.Tracks {
				if userID != repo.DefaultUserID {
					if tv, gerr := s.store.GetTrackForUser(ctx, userID, rt.ID); gerr == nil {
						if tv.IsDisliked {
							continue
						}
						tracks = append(tracks, *tv)
						continue
					}
				}
				tracks = append(tracks, rt.TrackView)
			}
		}
	}
	if len(tracks) == 0 {
		if listed, err := s.store.ListTracks(ctx, repo.ListTracksFilter{UserID: userID, Limit: 25}); err == nil {
			tracks = append(tracks, listed...)
		}
	}

	// Randomly promote one of the locally cached tracks in this batch to tracks[0] for instant & fresh first sound.
	cachedIdxs := make([]int, 0, 12)
	for i := range tracks {
		if tracks[i].Cached || tracks[i].AssetCached {
			cachedIdxs = append(cachedIdxs, i)
			if len(cachedIdxs) >= 12 {
				break
			}
		}
	}
	if len(cachedIdxs) > 0 {
		pickIdx := cachedIdxs[rand.Intn(len(cachedIdxs))]
		if pickIdx > 0 {
			top := tracks[pickIdx]
			copy(tracks[1:pickIdx+1], tracks[0:pickIdx])
			tracks[0] = top
		}
	} else {
		if cachedList, err := s.store.ListTracks(ctx, repo.ListTracksFilter{UserID: userID, CachedOnly: true, Limit: 12}); err == nil && len(cachedList) > 0 {
			promoted := cachedList[rand.Intn(len(cachedList))]
			deduped := make([]domain.TrackView, 0, len(tracks)+1)
			deduped = append(deduped, promoted)
			for _, tr := range tracks {
				if tr.ID != promoted.ID {
					deduped = append(deduped, tr)
				}
			}
			if len(deduped) > 25 {
				deduped = deduped[:25]
			}
			tracks = deduped
		}
	}

	var firstLyrics *domain.LyricRecord
	if len(tracks) > 0 {
		if rec, err := s.store.GetSelectedLyrics(ctx, tracks[0].ID); err == nil {
			firstLyrics = rec
		}
	}

	if s.streamH != nil && len(tracks) > 0 {
		limit := len(tracks)
		if limit > 3 {
			limit = 3
		}
		ids := make([]string, 0, limit)
		for i := 0; i < limit; i++ {
			ids = append(ids, tracks[i].ID)
		}
		s.streamH.PrefetchTracks(ctx, ids)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"tracks":       tracks,
		"first_lyrics": firstLyrics,
	})
}

func (s *Server) handlePrefetchPlayback(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TrackIDs []string `json:"track_ids"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	queued := 0
	if s.streamH != nil && len(body.TrackIDs) > 0 {
		queued = s.streamH.PrefetchTracks(r.Context(), body.TrackIDs)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "queued": queued})
}

func (s *Server) handleGetLyrics(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if repo.IsCatalogID(id) {
		realID, err := s.resolveTrackID(r.Context(), id, false)
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"lyrics": nil})
			return
		}
		id = realID
	}
	rec, err := s.store.GetSelectedLyrics(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"lyrics": nil})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"lyrics": rec})
}

func (s *Server) handleSaveLyrics(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Content     *string `json:"content"`
		Translation *string `json:"translation"`
		OffsetMS    *int    `json:"offset_ms"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	// Offset-only update
	if body.Content == nil && body.OffsetMS != nil {
		rec, err := s.lyricsSvc.UpdateOffset(r.Context(), id, *body.OffsetMS)
		if err != nil {
			writeError(w, http.StatusNotFound, "no lyrics saved for this track yet")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"lyrics": rec})
		return
	}
	content := ""
	if body.Content != nil {
		content = *body.Content
	}
	trans := ""
	if body.Translation != nil {
		trans = *body.Translation
	}
	offset := 0
	if body.OffsetMS != nil {
		offset = *body.OffsetMS
	}
	rec, err := s.lyricsSvc.SaveManual(r.Context(), id, content, trans, offset)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"lyrics": rec})
}

func (s *Server) handleFetchLyrics(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if repo.IsCatalogID(id) {
		realID, err := s.resolveTrackID(r.Context(), id, true)
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"lyrics": nil, "message": "未找到匹配歌词"})
			return
		}
		id = realID
	}
	tv, err := s.store.GetTrack(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "track not found")
		return
	}
	rec, err := s.lyricsSvc.GetOrFetch(r.Context(), tv, true)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"lyrics": nil, "message": "未找到匹配歌词"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"lyrics": rec})
}

func (s *Server) handleBiliGuard(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.biliGuardPayload())
}

func (s *Server) handleBiliGuardReset(w http.ResponseWriter, r *http.Request) {
	if s.guard != nil {
		s.guard.ResetGuard()
	}
	s.cacheMgr.Wake()
	writeJSON(w, http.StatusOK, s.biliGuardPayload())
}

func (s *Server) handleUpdateTrafficConfig(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CachePaused            *bool  `json:"cache_paused"`
		CacheMaxPerHour        *int   `json:"cache_max_per_hour"`
		DownloadLimitKBPS      *int64 `json:"download_limit_kbps"`
		CacheIdleWindowEnabled *bool  `json:"cache_idle_window_enabled"`
		CacheIdleStartHour     *int   `json:"cache_idle_start_hour"`
		CacheIdleEndHour       *int   `json:"cache_idle_end_hour"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	s.cacheMgr.UpdateTrafficSettings(body.CacheMaxPerHour, body.DownloadLimitKBPS, body.CachePaused)
	s.cacheMgr.UpdateIdleWindow(body.CacheIdleWindowEnabled, body.CacheIdleStartHour, body.CacheIdleEndHour)
	writeJSON(w, http.StatusOK, s.biliGuardPayload())
}

// --- Recommender (汽水式多模式推荐) ---

func (s *Server) handleRecommend(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	userID := s.readUserID(r)
	limit, _ := strconv.Atoi(q.Get("limit"))
	var excludeIDs []string
	if rawEx := strings.TrimSpace(q.Get("exclude")); rawEx != "" {
		seen := make(map[string]bool)
		for _, part := range strings.Split(rawEx, ",") {
			id := strings.TrimSpace(part)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			excludeIDs = append(excludeIDs, id)
			if len(excludeIDs) >= 120 {
				break
			}
		}
	}
	refresh := q.Get("refresh") == "1" || strings.EqualFold(q.Get("refresh"), "true")
	res, err := s.recEng.Recommend(r.Context(), domain.RecommendRequest{
		Mode:        q.Get("mode"),
		Vibe:        q.Get("vibe"),
		SeedTrackID: q.Get("seed_track_id"),
		Limit:       limit,
		UserID:      userID,
		ExcludeIDs:  excludeIDs,
		Refresh:     refresh,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if userID != repo.DefaultUserID && res != nil {
		filtered := make([]domain.RecommendedTrack, 0, len(res.Tracks))
		for _, rt := range res.Tracks {
			if !repo.IsCatalogID(rt.ID) {
				if tv, gerr := s.store.GetTrackForUser(r.Context(), userID, rt.ID); gerr == nil {
					if tv.IsDisliked {
						continue
					}
					rt.TrackView = *tv
				}
			}
			filtered = append(filtered, rt)
		}
		res.Tracks = filtered
	}
	writeJSON(w, http.StatusOK, res)
}

// --- Taxonomy, Dislike & Tags ---

func (s *Server) handleUpdateTaxonomy(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Genre    string `json:"genre"`
		Mood     string `json:"mood"`
		Scene    string `json:"scene"`
		Language string `json:"language"`
		Era      string `json:"era"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := s.store.UpdateTrackTaxonomy(r.Context(), id, body.Genre, body.Mood, body.Scene, body.Language, body.Era); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tv, err := s.store.GetTrack(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "track not found")
		return
	}
	writeJSON(w, http.StatusOK, tv)
}

func (s *Server) handleDislikeTrack(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	userID := s.currentUserID(w, r)
	var body struct {
		Disliked bool `json:"disliked"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if repo.IsCatalogID(id) {
		if err := s.store.SetCatalogDisliked(r.Context(), userID, id, body.Disliked); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if realID, err := s.resolveTrackID(r.Context(), id, false); err == nil {
			_ = s.store.SetTrackDisliked(r.Context(), userID, realID, body.Disliked)
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "disliked": body.Disliked})
		return
	}
	if err := s.store.SetTrackDisliked(r.Context(), userID, id, body.Disliked); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "disliked": body.Disliked})
}

func (s *Server) handleListTags(w http.ResponseWriter, r *http.Request) {
	tags, err := s.store.ListTags(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tags": tags})
}

func (s *Server) handleCreateTag(w http.ResponseWriter, r *http.Request) {
	var tg domain.Tag
	if err := decodeJSON(r, &tg); err != nil || strings.TrimSpace(tg.Name) == "" {
		writeError(w, http.StatusBadRequest, "tag name is required")
		return
	}
	if err := s.store.UpsertTag(r.Context(), &tg); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, tg)
}

func (s *Server) handleDeleteTag(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteTag(r.Context(), r.PathValue("id")); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAddTrackTag(w http.ResponseWriter, r *http.Request) {
	trackID := r.PathValue("id")
	var body struct {
		Name     string `json:"name"`
		Category string `json:"category"`
		Color    string `json:"color"`
	}
	if err := decodeJSON(r, &body); err != nil || strings.TrimSpace(body.Name) == "" {
		writeError(w, http.StatusBadRequest, "tag name is required")
		return
	}
	tg := &domain.Tag{Name: strings.TrimSpace(body.Name), Category: body.Category, Color: body.Color}
	if err := s.store.UpsertTag(r.Context(), tg); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.store.AddTrackTag(r.Context(), trackID, tg.ID, "user", 1.0); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tags, _ := s.store.ListTrackTags(r.Context(), trackID)
	writeJSON(w, http.StatusOK, map[string]any{"tags": tags})
}

func (s *Server) handleRemoveTrackTag(w http.ResponseWriter, r *http.Request) {
	if err := s.store.RemoveTrackTag(r.Context(), r.PathValue("id"), r.PathValue("tagId")); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tags, _ := s.store.ListTrackTags(r.Context(), r.PathValue("id"))
	writeJSON(w, http.StatusOK, map[string]any{"tags": tags})
}

// --- Cross-Platform Playlist Imports ---

func (s *Server) handleListImports(w http.ResponseWriter, r *http.Request) {
	jobs, err := s.store.ListImportJobs(r.Context(), s.readUserID(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": jobs})
}

func (s *Server) handleStartImport(w http.ResponseWriter, r *http.Request) {
	var body importer.StartImportRequest
	if err := decodeJSON(r, &body); err != nil || strings.TrimSpace(body.Input) == "" {
		writeError(w, http.StatusBadRequest, "input is required")
		return
	}
	body.UserID = s.currentUserID(w, r)
	job, err := s.importer.StartImport(r.Context(), body)
	if err != nil {
		writeUpstreamError(w, http.StatusBadRequest, err)
		return
	}
	var pl any
	if job.TargetPlaylistID != "" {
		if p, pErr := s.store.GetPlaylist(r.Context(), job.TargetPlaylistID); pErr == nil {
			decoratePlaylist(p, body.UserID)
			pl = p
		}
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"job": job, "playlist": pl})
}

func (s *Server) handleGetImport(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	job, err := s.store.GetImportJob(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "import job not found")
		return
	}
	items, err := s.store.ListImportItems(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, domain.ImportJobDetail{Job: *job, Items: items})
}

func (s *Server) handleSelectImportCandidate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CandidateIndex int    `json:"candidate_index"`
		TrackID        string `json:"track_id"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	item, err := s.importer.SelectCandidate(r.Context(), r.PathValue("id"), r.PathValue("itemId"), body.CandidateIndex, body.TrackID)
	if err != nil {
		writeUpstreamError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"item": item})
}

func (s *Server) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"cache_policy": s.cacheMgr.Policy(),
		"max_l2_mb":    s.cacheMgr.MaxL2MB(),
		"quality":      s.cfg.SourceGuard.Quality,
	})
}

func (s *Server) handleUpdateCacheConfig(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Policy  string `json:"policy"`
		MaxL2MB int64  `json:"max_l2_mb"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if body.Policy != "" && !config.IsValidCachePolicy(body.Policy) {
		writeError(w, http.StatusBadRequest, "invalid cache policy")
		return
	}
	s.cacheMgr.UpdateSettings(body.Policy, body.MaxL2MB)
	writeJSON(w, http.StatusOK, map[string]any{
		"policy":    s.cacheMgr.Policy(),
		"max_l2_mb": s.cacheMgr.MaxL2MB(),
	})
}

// --- Indexing & Search ---

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Input         string `json:"input"`
		ForceTimeline bool   `json:"force_timeline"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if strings.TrimSpace(body.Input) == "" {
		writeError(w, http.StatusBadRequest, "input is required")
		return
	}
	res, err := s.indexer.IndexInput(r.Context(), body.Input, body.ForceTimeline)
	if err != nil {
		writeUpstreamError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleLocalSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	userID := s.readUserID(r)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	tracks, err := s.store.SearchTracksForUser(r.Context(), userID, q, limit, offset)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tracks": tracks, "query": q})
}

func (s *Server) handleSearchStream(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeError(w, http.StatusBadRequest, "missing query q")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	userID := s.readUserID(r)
	startTime := time.Now()

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	flusher, _ := w.(http.Flusher)

	var writeMu sync.Mutex
	sendEvent := func(event string, payload any) {
		b, err := json.Marshal(payload)
		if err != nil {
			return
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
		if flusher != nil {
			flusher.Flush()
		}
	}

	var searchable []source.SourceProvider
	sourceMeta := make([]map[string]string, 0)
	if s.registry != nil {
		for _, p := range s.registry.List() {
			if p.Capabilities()&source.CapSearch == 0 {
				continue
			}
			searchable = append(searchable, p)
		}
		// Consistent order: built-in sources first, then plugins alphabetically.
		order := func(id string) int {
			if ext.IsBuiltinSource(id) {
				return 0
			}
			return 1
		}
		for i := 0; i < len(searchable); i++ {
			for j := i + 1; j < len(searchable); j++ {
				oi, oj := order(searchable[i].ID()), order(searchable[j].ID())
				if oj < oi || (oi == oj && searchable[j].ID() < searchable[i].ID()) {
					searchable[i], searchable[j] = searchable[j], searchable[i]
				}
			}
		}
		for _, p := range searchable {
			sourceMeta = append(sourceMeta, map[string]string{
				"id":   p.ID(),
				"name": p.Name(),
			})
		}
	}

	// 1. Start event announces participating upstream sources immediately.
	sendEvent("start", map[string]any{
		"query":   q,
		"sources": sourceMeta,
	})

	// 2. Local SQLite results flush immediately (<5ms), cached tracks first.
	cachedTracks := make([]domain.TrackView, 0)
	libraryTracks := make([]domain.TrackView, 0)
	matchedPlaylists := make([]domain.Playlist, 0)
	if s.store != nil {
		if tracks, err := s.store.SearchTracksForUser(r.Context(), userID, q, limit*2, 0); err == nil {
			for _, tr := range tracks {
				if tr.Cached || tr.AssetCached {
					if len(cachedTracks) < limit {
						cachedTracks = append(cachedTracks, tr)
					}
				} else {
					if len(libraryTracks) < limit {
						libraryTracks = append(libraryTracks, tr)
					}
				}
			}
		}
		qLow := strings.ToLower(q)
		if pls, err := s.store.ListPlaylists(r.Context(), userID); err == nil {
			for _, pl := range pls {
				if strings.Contains(strings.ToLower(pl.Name), qLow) || strings.Contains(strings.ToLower(pl.Description), qLow) {
					matchedPlaylists = append(matchedPlaylists, pl)
					if len(matchedPlaylists) >= limit {
						break
					}
				}
			}
		}
	}
	sendEvent("local", map[string]any{
		"cached_tracks":  cachedTracks,
		"library_tracks": libraryTracks,
		"playlists":      matchedPlaylists,
	})

	// 3. Fan out concurrently across enabled sources AND RAG semantic search.
	var wg sync.WaitGroup
	if s.aiSvc != nil && s.aiSvc.SemanticReady() && utf8.RuneCountInString(q) >= 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			semLimit := limit
			if semLimit > 10 {
				semLimit = 10
			}
			hits, err := s.aiSvc.SemanticSearch(sctx, userID, q, semLimit)
			if err == nil && len(hits) > 0 {
				sendEvent("semantic", map[string]any{
					"items": hits,
				})
			}
		}()
	}
	for _, prov := range searchable {
		wg.Add(1)
		go func(p source.SourceProvider) {
			defer wg.Done()
			sctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
			defer cancel()
			res, err := p.Search(sctx, source.SearchRequest{
				Keyword:  q,
				Page:     1,
				PageSize: 20,
			})
			if err != nil {
				sendEvent("source_error", map[string]any{
					"source_id":   p.ID(),
					"source_name": p.Name(),
					"error":       err.Error(),
				})
				return
			}
			items := make([]source.SearchItem, 0)
			if res != nil && len(res.Items) > 0 {
				items = append(items, res.Items...)
			}
			hasMore := res != nil && res.HasMore
			sendEvent("source", map[string]any{
				"source_id":   p.ID(),
				"source_name": p.Name(),
				"items":       items,
				"page":        1,
				"has_more":    hasMore,
			})
		}(prov)
	}
	wg.Wait()

	// 4. Done event completes the stream.
	sendEvent("done", map[string]any{
		"elapsed_ms": time.Since(startTime).Milliseconds(),
	})
}

// --- Collections & Assets ---

func (s *Server) handleListCollections(w http.ResponseWriter, r *http.Request) {
	cols, err := s.store.ListCollections(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"collections": cols})
}

func (s *Server) handleGetCollection(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	col, err := s.store.GetCollection(r.Context(), id)
	if err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			writeError(w, http.StatusNotFound, "collection not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	assets, err := s.store.ListAssetsByCollection(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tracks, err := s.store.ListTracksByCollection(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, domain.CollectionDetail{
		Collection: *col,
		Assets:     assets,
		Tracks:     tracks,
	})
}

func (s *Server) handleDeleteCollection(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteCollection(r.Context(), r.PathValue("id")); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleUpdateAssetTracks(w http.ResponseWriter, r *http.Request) {
	assetID := r.PathValue("id")
	asset, err := s.store.GetMediaAsset(r.Context(), assetID)
	if err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			writeError(w, http.StatusNotFound, "asset not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var body struct {
		Tracks []struct {
			ID      string `json:"id"`
			Title   string `json:"title"`
			Artist  string `json:"artist"`
			StartMS int64  `json:"start_ms"`
			EndMS   int64  `json:"end_ms"`
		} `json:"tracks"`
	}
	if err := decodeJSON(r, &body); err != nil || len(body.Tracks) == 0 {
		writeError(w, http.StatusBadRequest, "invalid tracks payload")
		return
	}

	// Preserve existing track IDs, cache paths, ReplayGain, waveform, stars, lyrics, and playlist links!
	existingList, _ := s.store.ListTracksByAsset(r.Context(), asset.ID)
	existingByID := make(map[string]domain.TrackView, len(existingList))
	for _, ex := range existingList {
		existingByID[ex.ID] = ex
	}

	keptIDs := make(map[string]bool, len(body.Tracks))
	isSlice := len(body.Tracks) > 1
	for i, t := range body.Tracks {
		if strings.TrimSpace(t.Title) == "" || t.EndMS <= t.StartMS {
			writeError(w, http.StatusBadRequest, "each track requires title and end_ms > start_ms")
			return
		}
		if ex, ok := existingByID[t.ID]; ok && t.ID != "" {
			keptIDs[ex.ID] = true
			upd := ex.Track
			upd.TrackNo = i + 1
			upd.Title = strings.TrimSpace(t.Title)
			upd.Artist = strings.TrimSpace(t.Artist)
			upd.DurationMS = t.EndMS - t.StartMS
			boundsChanged := upd.StartMS != t.StartMS || upd.EndMS != t.EndMS
			upd.StartMS = t.StartMS
			upd.EndMS = t.EndMS
			upd.IsVirtualSlice = isSlice
			upd.IsManualLocked = true
			if err := s.store.UpsertTrack(r.Context(), &upd); err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			// Only clear cached slice when the user actually changed its time boundaries.
			if boundsChanged {
				_ = s.store.ClearSliceCache(r.Context(), upd.ID)
			}
		} else {
			id := pkg.NewID()
			keptIDs[id] = true
			newTrk := &domain.Track{
				ID:             id,
				AssetID:        asset.ID,
				CollectionID:   asset.CollectionID,
				TrackNo:        i + 1,
				Title:          strings.TrimSpace(t.Title),
				Artist:         strings.TrimSpace(t.Artist),
				Album:          asset.Title,
				DurationMS:     t.EndMS - t.StartMS,
				StartMS:        t.StartMS,
				EndMS:          t.EndMS,
				IsVirtualSlice: isSlice,
				IsManualLocked: true,
				CoverURL:       asset.CoverURL,
			}
			if err := s.store.UpsertTrack(r.Context(), newTrk); err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			_ = s.store.UpsertTrackSource(r.Context(), &domain.TrackSource{
				TrackID:          id,
				SourceID:         asset.SourceID,
				ExternalID:       asset.ExternalID,
				SubID:            asset.SubID,
				SourceTitle:      asset.Title,
				SourceDurationMS: asset.DurationMS,
				Priority:         100,
				QualityScore:     100,
				HealthScore:      1.0,
			})
		}
	}
	for _, ex := range existingList {
		if !keptIDs[ex.ID] {
			_ = s.store.DeleteTrack(r.Context(), ex.ID)
		}
	}
	asset.ParseMethod = "manual"
	_ = s.store.UpsertMediaAsset(r.Context(), asset)

	updated, err := s.store.ListTracksByAsset(r.Context(), asset.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tracks": updated})
}

// --- Tracks ---

func (s *Server) handleListTracks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	userID := s.readUserID(r)
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	if offset < 0 {
		offset = 0
	}
	filter := repo.ListTracksFilter{
		UserID:      userID,
		StarredOnly: q.Get("starred") == "1" || q.Get("starred") == "true",
		CachedOnly:  q.Get("cached") == "1" || q.Get("cached") == "true",
		Limit:       limit,
		Offset:      offset,
	}
	tracks, err := s.store.ListTracks(r.Context(), filter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	total, err := s.store.CountTracks(r.Context(), filter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"tracks":   tracks,
		"total":    total,
		"has_more": offset+len(tracks) < total,
	})
}

func (s *Server) handleGetTrack(w http.ResponseWriter, r *http.Request) {
	userID := s.readUserID(r)
	tv, err := s.store.GetTrackForUser(r.Context(), userID, r.PathValue("id"))
	if err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			writeError(w, http.StatusNotFound, "track not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, tv)
}

func (s *Server) handleStarTrack(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	userID := s.currentUserID(w, r)
	var body struct {
		Starred bool `json:"starred"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	realID, err := s.resolveTrackID(r.Context(), id, body.Starred)
	if err != nil {
		if body.Starred {
			writeUpstreamError(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "starred": false})
		return
	}
	id = realID
	if err := s.store.SetTrackStarred(r.Context(), userID, id, body.Starred); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if body.Starred && s.cacheMgr != nil {
		if tv, err := s.store.GetTrack(r.Context(), id); err == nil && !tv.Cached {
			_ = s.cacheMgr.EnqueueTrackCache(r.Context(), tv.AssetID, tv.ID, 50)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "starred": body.Starred, "track_id": id})
}

func (s *Server) handlePinTrack(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Pinned bool `json:"pinned"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	realID, err := s.resolveTrackID(r.Context(), id, body.Pinned)
	if err != nil {
		writeUpstreamError(w, http.StatusBadGateway, err)
		return
	}
	id = realID
	if err := s.store.SetTrackPinned(r.Context(), id, body.Pinned); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if body.Pinned && s.cacheMgr != nil {
		if tv, err := s.store.GetTrack(r.Context(), id); err == nil && !tv.Cached {
			_ = s.cacheMgr.EnqueueTrackCache(r.Context(), tv.AssetID, tv.ID, 60)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "pinned": body.Pinned, "track_id": id})
}

func (s *Server) handleCacheTrack(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	realID, err := s.resolveTrackID(r.Context(), id, true)
	if err != nil {
		writeUpstreamError(w, http.StatusBadGateway, err)
		return
	}
	tv, err := s.store.GetTrack(r.Context(), realID)
	if err != nil {
		writeError(w, http.StatusNotFound, "track not found")
		return
	}
	if err := s.cacheMgr.EnqueueTrackCache(r.Context(), tv.AssetID, tv.ID, 80); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"queued": true, "track_id": tv.ID})
}

// --- Playlists ---

func isPublicPlaylist(pl *domain.Playlist) bool {
	return pl != nil && strings.HasPrefix(pl.SourceOrigin, "collection:")
}

func decoratePlaylist(pl *domain.Playlist, userID string) {
	if pl == nil {
		return
	}
	pl.IsPublic = isPublicPlaylist(pl)
	pl.IsOwner = pl.UserID == userID
}

func (s *Server) handleListPlaylists(w http.ResponseWriter, r *http.Request) {
	userID := s.currentUserID(w, r)
	_, _ = s.store.EnsureFavoritesPlaylist(r.Context(), userID)
	pls, err := s.store.ListPlaylists(r.Context(), userID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	for i := range pls {
		decoratePlaylist(&pls[i], userID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"playlists": pls})
}

func (s *Server) handleCreatePlaylist(w http.ResponseWriter, r *http.Request) {
	userID := s.currentUserID(w, r)
	var body struct {
		Name           string `json:"name"`
		Description    string `json:"description"`
		Kind           string `json:"kind"`
		SmartRulesJSON string `json:"smart_rules_json"`
		IsPinned       bool   `json:"is_pinned"`
	}
	if err := decodeJSON(r, &body); err != nil || strings.TrimSpace(body.Name) == "" {
		writeError(w, http.StatusBadRequest, "playlist name is required")
		return
	}
	kind := body.Kind
	if kind != "smart" {
		kind = "normal"
	}
	pl := &domain.Playlist{
		UserID:         userID,
		Name:           strings.TrimSpace(body.Name),
		Description:    strings.TrimSpace(body.Description),
		Kind:           kind,
		SmartRulesJSON: body.SmartRulesJSON,
		IsPinned:       body.IsPinned,
	}
	if err := s.store.CreatePlaylist(r.Context(), pl); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	decoratePlaylist(pl, userID)
	writeJSON(w, http.StatusCreated, pl)
}

func (s *Server) handleGetPlaylist(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	userID := s.readUserID(r)
	pl, err := s.store.GetPlaylist(r.Context(), id)
	if err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			writeError(w, http.StatusNotFound, "playlist not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if pl.UserID != userID && !isPublicPlaylist(pl) {
		writeError(w, http.StatusForbidden, "playlist not accessible")
		return
	}
	decoratePlaylist(pl, userID)
	var tracks []domain.TrackView
	if pl.Kind == "smart" {
		all, err := s.store.ListTracks(r.Context(), repo.ListTracksFilter{UserID: userID, Limit: 500})
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		tracks = library.EvaluateSmartPlaylist(all, pl.SmartRulesJSON)
		pl.TrackCount = len(tracks)
	} else {
		tracks, err = s.store.ListPlaylistTracksForUser(r.Context(), userID, id)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"playlist": pl, "tracks": tracks})
}

func (s *Server) handleClonePlaylist(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	userID := s.currentUserID(w, r)
	src, err := s.store.GetPlaylist(r.Context(), id)
	if err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			writeError(w, http.StatusNotFound, "playlist not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if src.UserID != userID && !isPublicPlaylist(src) {
		writeError(w, http.StatusForbidden, "playlist not accessible")
		return
	}

	cloneOrigin := "cloned:" + src.ID
	if existingList, err := s.store.ListPlaylists(r.Context(), userID); err == nil {
		for i := range existingList {
			if existingList[i].UserID == userID && existingList[i].SourceOrigin == cloneOrigin {
				decoratePlaylist(&existingList[i], userID)
				writeJSON(w, http.StatusOK, map[string]any{
					"playlist":      existingList[i],
					"added":         0,
					"already_saved": true,
				})
				return
			}
		}
	}

	var tracks []domain.TrackView
	if src.Kind == "smart" {
		all, err := s.store.ListTracks(r.Context(), repo.ListTracksFilter{UserID: userID, Limit: 500})
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		tracks = library.EvaluateSmartPlaylist(all, src.SmartRulesJSON)
	} else {
		tracks, err = s.store.ListPlaylistTracksForUser(r.Context(), userID, src.ID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}

	cloned := &domain.Playlist{
		UserID:       userID,
		Name:         src.Name,
		Description:  src.Description,
		CoverURL:     src.CoverURL,
		Kind:         "normal",
		SourceOrigin: cloneOrigin,
		CachePolicy:  src.CachePolicy,
	}
	if err := s.store.CreatePlaylist(r.Context(), cloned); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	added := 0
	for _, tr := range tracks {
		if err := s.store.AddPlaylistTrack(r.Context(), cloned.ID, tr.ID); err == nil {
			added++
		}
	}
	cloned.TrackCount = added
	decoratePlaylist(cloned, userID)
	writeJSON(w, http.StatusCreated, map[string]any{
		"playlist":      cloned,
		"added":         added,
		"already_saved": false,
	})
}

func (s *Server) handleUpdatePlaylist(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	userID := s.currentUserID(w, r)
	pl, err := s.store.GetPlaylist(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "playlist not found")
		return
	}
	if pl.UserID != userID {
		writeError(w, http.StatusForbidden, "playlist not accessible")
		return
	}
	var body struct {
		Name        *string `json:"name"`
		Description *string `json:"description"`
		IsPinned    *bool   `json:"is_pinned"`
		CachePolicy *string `json:"cache_policy"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if body.Name != nil && strings.TrimSpace(*body.Name) != "" {
		pl.Name = strings.TrimSpace(*body.Name)
	}
	if body.Description != nil {
		pl.Description = *body.Description
	}
	if body.IsPinned != nil {
		pl.IsPinned = *body.IsPinned
	}
	if body.CachePolicy != nil {
		pl.CachePolicy = *body.CachePolicy
	}
	if err := s.store.UpdatePlaylist(r.Context(), pl); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	decoratePlaylist(pl, userID)
	writeJSON(w, http.StatusOK, pl)
}

func (s *Server) handleDeletePlaylist(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	userID := s.currentUserID(w, r)
	pl, err := s.store.GetPlaylist(r.Context(), id)
	if err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			writeError(w, http.StatusNotFound, "playlist not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if pl.UserID != userID {
		writeError(w, http.StatusForbidden, "playlist not accessible")
		return
	}
	if pl.SourceOrigin == repo.FavoritesPlaylistOrigin {
		writeError(w, http.StatusBadRequest, "默认「喜欢的歌曲」歌单不可删除")
		return
	}
	if err := s.store.DeletePlaylist(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAddPlaylistTrack(w http.ResponseWriter, r *http.Request) {
	plID := r.PathValue("id")
	userID := s.currentUserID(w, r)
	pl, err := s.store.GetPlaylist(r.Context(), plID)
	if err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			writeError(w, http.StatusNotFound, "playlist not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if pl.UserID != userID {
		writeError(w, http.StatusForbidden, "playlist not accessible")
		return
	}
	var body struct {
		TrackID string `json:"track_id"`
	}
	if err := decodeJSON(r, &body); err != nil || body.TrackID == "" {
		writeError(w, http.StatusBadRequest, "track_id is required")
		return
	}
	targetID := body.TrackID
	if repo.IsCatalogID(targetID) {
		if realID, rErr := s.resolveTrackID(r.Context(), targetID, false); rErr == nil && realID != "" {
			targetID = realID
		}
	}
	if err := s.store.AddPlaylistTrack(r.Context(), plID, targetID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleRemovePlaylistTrack(w http.ResponseWriter, r *http.Request) {
	plID := r.PathValue("id")
	userID := s.currentUserID(w, r)
	pl, err := s.store.GetPlaylist(r.Context(), plID)
	if err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			writeError(w, http.StatusNotFound, "playlist not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if pl.UserID != userID {
		writeError(w, http.StatusForbidden, "playlist not accessible")
		return
	}
	if err := s.store.RemovePlaylistTrack(r.Context(), plID, r.PathValue("trackId")); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- Telemetry & Cache Ops ---

func (s *Server) handlePlayEvent(w http.ResponseWriter, r *http.Request) {
	u := s.resolveExistingUser(r)
	if u == nil {
		// Never mint a brand-new guest row for cookie-less background telemetry pings
		// (e.g. older Android PlaybackService builds or stateless probes).
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "ignored": true})
		return
	}
	userID := u.ID
	var ev domain.PlayEvent
	if err := decodeJSON(r, &ev); err != nil || ev.TrackID == "" {
		writeError(w, http.StatusBadRequest, "invalid play event")
		return
	}
	if repo.IsCatalogID(ev.TrackID) {
		realID, err := s.resolveTrackID(r.Context(), ev.TrackID, false)
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})
			return
		}
		ev.TrackID = realID
	}
	ev.UserID = userID
	now := time.Now()
	ev.HourOfDay = now.Hour()
	ev.Weekday = int(now.Weekday())
	if ev.EndReason == "started" {
		if !s.claimStreamActivitySlot(userID, ev.TrackID) {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deduped": true})
			return
		}
	}
	if err := s.store.RecordPlayEvent(r.Context(), &ev); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleCacheStats(w http.ResponseWriter, r *http.Request) {
	stats, err := s.store.GetCacheStats(r.Context(), s.cacheMgr.Policy(), s.cacheMgr.MaxL2MB())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

func (s *Server) handleCacheEvict(w http.ResponseWriter, r *http.Request) {
	freed, err := s.cacheMgr.EvictIfNeeded(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"freed_bytes": freed})
}

// --- Streaming & Image Proxy ---

func detectClientTypeFromUA(ua string) string {
	low := strings.ToLower(ua)
	switch {
	case strings.Contains(low, "xmusic-android"):
		return "android"
	case strings.Contains(low, "subsonic") || strings.Contains(low, "symfonium") || strings.Contains(low, "feishin") || strings.Contains(low, "dsub"):
		return "subsonic"
	default:
		return "web"
	}
}

func (s *Server) claimStreamActivitySlot(userID, trackID string) bool {
	if userID == "" || trackID == "" {
		return false
	}
	now := time.Now().Unix()
	key := userID + ":" + trackID
	s.streamSeenMu.Lock()
	defer s.streamSeenMu.Unlock()
	if last, ok := s.streamSeen[key]; ok && now-last < 180 {
		return false
	}
	if len(s.streamSeen) > 512 {
		for k, ts := range s.streamSeen {
			if now-ts >= 180 {
				delete(s.streamSeen, k)
			}
		}
	}
	s.streamSeen[key] = now
	return true
}

func (s *Server) recordStreamActivityAsync(r *http.Request, trackID string) {
	if s.store == nil || trackID == "" || repo.IsCatalogID(trackID) {
		return
	}
	// Only log initial playback requests (avoid duplicate range seek / chunk slices).
	rangeHdr := strings.TrimSpace(r.Header.Get("Range"))
	if rangeHdr != "" && !strings.HasPrefix(rangeHdr, "bytes=0-") {
		return
	}
	u := s.resolveExistingUser(r)
	if u == nil {
		return
	}
	if !s.claimStreamActivitySlot(u.ID, trackID) {
		return
	}

	clientType := detectClientTypeFromUA(r.UserAgent())
	uid := u.ID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := s.store.InsertStreamPlayActivity(ctx, uid, trackID, clientType); err != nil {
			slog.Warn("insert stream play activity failed", "user_id", uid, "track_id", trackID, "err", err)
		}
	}()
}

func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	trackID := r.PathValue("trackId")
	s.streamH.ServeTrackStream(w, r, trackID)
}

const maxProxiedImageBytes int64 = 10 << 20 // 10 MiB

func (s *Server) handleImageProxy(w http.ResponseWriter, r *http.Request) {
	rawURL := strings.TrimSpace(r.URL.Query().Get("url"))
	if rawURL == "" {
		http.Error(w, "missing url", http.StatusBadRequest)
		return
	}
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		http.Error(w, "invalid url", http.StatusBadRequest)
		return
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		http.Error(w, "host not allowed", http.StatusForbidden)
		return
	}
	if ip := net.ParseIP(host); ip != nil && pkg.IsPrivateOrReservedIP(ip) {
		http.Error(w, "host not allowed", http.StatusForbidden)
		return
	}

	// Check local SSD disk cover cache first.
	if s.coverScraper != nil {
		if cached, ct, hit := s.coverScraper.ReadCachedCover(rawURL); hit {
			mediaType := strings.ToLower(strings.TrimSpace(strings.Split(ct, ";")[0]))
			w.Header().Set("Content-Type", ct)
			w.Header().Set("X-Content-Type-Options", "nosniff")
			if mediaType == "image/svg+xml" {
				w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
			}
			w.Header().Set("X-XMusic-Cover-Cache", "hit")
			w.Header().Set("Cache-Control", "public, max-age=2592000, immutable")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(cached)
			return
		}
	}

	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, rawURL, nil)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	ext.ApplyReferer(req)
	req.Header.Set("User-Agent", "Mozilla/5.0")

	resp, err := s.imgClient.Do(req)
	if err != nil {
		if strings.Contains(err.Error(), "ssrf guard") {
			http.Error(w, "host not allowed", http.StatusForbidden)
			return
		}
		http.Error(w, "fetch image failed", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		http.Error(w, "image not found", resp.StatusCode)
		return
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		http.Error(w, "upstream image error", http.StatusBadGateway)
		return
	}

	ct := strings.TrimSpace(resp.Header.Get("Content-Type"))
	mediaType := strings.ToLower(strings.TrimSpace(strings.Split(ct, ";")[0]))
	if !strings.HasPrefix(mediaType, "image/") {
		http.Error(w, "upstream content is not an image", http.StatusUnsupportedMediaType)
		return
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxProxiedImageBytes))
	if err != nil {
		http.Error(w, "read image failed", http.StatusBadGateway)
		return
	}
	if s.coverScraper != nil && len(data) > 0 {
		_ = s.coverScraper.WriteCachedCover(rawURL, data, ct)
	}

	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if mediaType == "image/svg+xml" {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	}
	w.Header().Set("X-XMusic-Cover-Cache", "miss")
	w.Header().Set("Cache-Control", "public, max-age=2592000, immutable")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// --- Static SPA Fallback ---

func (s *Server) handleSPA(w http.ResponseWriter, r *http.Request) {
	if s.staticFS == nil {
		http.Error(w, "frontend bundle not available", http.StatusNotFound)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeError(w, http.StatusNotFound, "api endpoint not found")
		return
	}

	clean := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if clean == "" || clean == "." {
		clean = "index.html"
	}

	if f, err := s.staticFS.Open(clean); err == nil {
		_ = f.Close()
		http.FileServer(http.FS(s.staticFS)).ServeHTTP(w, r)
		return
	}

	// SPA client-side route fallback to index.html.
	indexBytes, err := fs.ReadFile(s.staticFS, "index.html")
	if err != nil {
		http.Error(w, "index.html not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(indexBytes)
}

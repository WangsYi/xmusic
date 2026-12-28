package rest

import (
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"time"

	"xmusic/internal/domain"
	"xmusic/internal/repo"
)

func (s *Server) registerAdminRoutes() {
	s.mux.HandleFunc("GET /api/v1/admin/overview", s.requireAdmin(s.handleAdminOverview))
	s.mux.HandleFunc("GET /api/v1/admin/schedules", s.requireAdmin(s.handleAdminSchedules))
	s.mux.HandleFunc("GET /api/v1/admin/jobs", s.requireAdmin(s.handleAdminListJobs))
	s.mux.HandleFunc("POST /api/v1/admin/jobs/retry-failed", s.requireAdmin(s.handleAdminRetryFailedJobs))
	s.mux.HandleFunc("POST /api/v1/admin/jobs/clear-done", s.requireAdmin(s.handleAdminClearDoneJobs))
	s.mux.HandleFunc("POST /api/v1/admin/scrape-covers", s.requireAdmin(s.handleAdminScrapeCovers))
	s.mux.HandleFunc("GET /api/v1/admin/logs", s.requireAdmin(s.handleAdminLogs))
	s.mux.HandleFunc("GET /api/v1/admin/users", s.requireAdmin(s.handleAdminListUsers))
	s.mux.HandleFunc("GET /api/v1/admin/activity", s.requireAdmin(s.handleAdminUserActivity))
	s.mux.HandleFunc("POST /api/v1/admin/users", s.requireAdmin(s.handleAdminCreateUser))
	s.mux.HandleFunc("PUT /api/v1/admin/users/{id}/enable", s.requireAdmin(s.handleAdminToggleUser))
	s.mux.HandleFunc("DELETE /api/v1/admin/users/{id}", s.requireAdmin(s.handleAdminDeleteUser))
	s.mux.HandleFunc("GET /api/v1/admin/export", s.requireAdmin(s.handleAdminExport))
	s.mux.HandleFunc("GET /api/v1/admin/catalog/status", s.requireAdmin(s.handleAdminCatalogStatus))
	s.mux.HandleFunc("POST /api/v1/admin/catalog/sync", s.requireAdmin(s.handleAdminCatalogSync))
	s.mux.HandleFunc("PUT /api/v1/admin/catalog/config", s.requireAdmin(s.handleAdminCatalogConfig))
}

func (s *Server) handleAdminOverview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	counts, _ := s.store.GetLibraryCounts(ctx)
	stats, _ := s.store.GetCacheStats(ctx, s.cacheMgr.Policy(), s.cacheMgr.MaxL2MB())
	events, _ := s.store.ListRecentPlayEvents(ctx, repo.DefaultUserID, 20)

	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)

	uptimeSec := int64(0)
	if !s.startedAt.IsZero() {
		uptimeSec = int64(time.Since(s.startedAt).Seconds())
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"version":          "0.3.0",
		"go_version":       runtime.Version(),
		"uptime_sec":       uptimeSec,
		"mem_alloc_mb":     float64(ms.Alloc) / (1024 * 1024),
		"goroutines":       runtime.NumGoroutine(),
		"ffmpeg_available": s.cacheMgr.FFmpegAvailable(),
		"db_driver":        s.cfg.Storage.DBDriver,
		"db_path":          s.cfg.DBPath(),
		"cache_dir":        s.cfg.Storage.CacheDir,
		"archive_dir":      s.cfg.Storage.ArchiveDir,
		"counts":           counts,
		"cache":            stats,
		"bili_guard":       s.biliGuardPayload(),
		"recent_events":    events,
	})
}

func (s *Server) handleAdminListJobs(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	jobs, err := s.store.ListCacheJobs(r.Context(), limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": jobs})
}

func (s *Server) handleAdminRetryFailedJobs(w http.ResponseWriter, r *http.Request) {
	n, err := s.store.RetryFailedCacheJobs(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.cacheMgr.Wake()
	writeJSON(w, http.StatusOK, map[string]any{"retried": n})
}

func (s *Server) handleAdminClearDoneJobs(w http.ResponseWriter, r *http.Request) {
	n, err := s.store.ClearCompletedCacheJobs(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": n})
}

func (s *Server) handleAdminScrapeCovers(w http.ResponseWriter, r *http.Request) {
	if s.coverScraper == nil {
		writeError(w, http.StatusServiceUnavailable, "cover scraper not configured")
		return
	}
	retryFallback := r.URL.Query().Get("retry_fallback") == "1" ||
		strings.EqualFold(r.URL.Query().Get("retry_fallback"), "true") ||
		r.URL.Query().Get("force") == "1" ||
		strings.EqualFold(r.URL.Query().Get("force"), "true")

	var (
		tracks []domain.Track
		err    error
	)
	if retryFallback {
		tracks, err = s.store.ListTracksNeedingCoverRetry(r.Context(), 500)
	} else {
		tracks, err = s.store.ListTracksNeedingCover(r.Context(), 200)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	queued := 0
	for _, tr := range tracks {
		if s.coverScraper.EnqueueTrack(tr.ID) {
			queued++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "queued": queued, "retry_fallback": retryFallback})
}

func (s *Server) handleAdminLogs(w http.ResponseWriter, r *http.Request) {
	level := r.URL.Query().Get("level")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if s.logBuf == nil {
		writeJSON(w, http.StatusOK, map[string]any{"logs": []any{}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"logs": s.logBuf.Entries(level, limit)})
}

func (s *Server) handleAdminListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.store.ListAdminUserSummaries(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": users})
}

func (s *Server) handleAdminUserActivity(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	userID := strings.TrimSpace(q.Get("user_id"))
	kind := strings.TrimSpace(q.Get("kind"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > 200 {
		limit = 80
	}
	items, err := s.store.ListRecentUserActivity(r.Context(), userID, kind, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"activities": items})
}

func (s *Server) handleAdminCreateUser(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username         string `json:"username"`
		SubsonicPassword string `json:"subsonic_password"`
		Role             string `json:"role"`
	}
	if err := decodeJSON(r, &body); err != nil || strings.TrimSpace(body.Username) == "" || strings.TrimSpace(body.SubsonicPassword) == "" {
		writeError(w, http.StatusBadRequest, "username and subsonic_password are required")
		return
	}
	role := body.Role
	if role != "admin" {
		role = "user"
	}
	u := &domain.User{
		Username:         strings.TrimSpace(body.Username),
		SubsonicPassword: strings.TrimSpace(body.SubsonicPassword),
		Role:             role,
		Enabled:          true,
	}
	if err := s.store.CreateUser(r.Context(), u); err != nil {
		writeError(w, http.StatusBadRequest, "create user failed: "+err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"user": u})
}

func (s *Server) handleAdminToggleUser(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := s.store.SetUserEnabled(r.Context(), r.PathValue("id"), body.Enabled); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "enabled": body.Enabled})
}

func (s *Server) handleAdminDeleteUser(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteUser(r.Context(), r.PathValue("id")); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminExport(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	cols, _ := s.store.ListCollections(ctx)
	tracks, _ := s.store.ListTracks(ctx, repo.ListTracksFilter{Limit: 500})
	playlists, _ := s.store.ListPlaylists(ctx, repo.DefaultUserID)
	tags, _ := s.store.ListTags(ctx)
	w.Header().Set("Content-Disposition", `attachment; filename="xmusic-backup.json"`)
	writeJSON(w, http.StatusOK, map[string]any{
		"exported_at": time.Now().UTC().Format(time.RFC3339),
		"version":     "0.3.0",
		"collections": cols,
		"tracks":      tracks,
		"playlists":   playlists,
		"tags":        tags,
	})
}

type adminScheduleItem struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Cadence  string `json:"cadence"`
	Status   string `json:"status"` // running | scheduled | completed | paused | disabled
	Progress string `json:"progress"`
	Detail   string `json:"detail"`
	LastRun  int64  `json:"last_run_at"`
	NextRun  int64  `json:"next_run_at"`
	Action   string `json:"action,omitempty"`
	Pct      int    `json:"pct"`
}

func (s *Server) handleAdminSchedules(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	items := make([]adminScheduleItem, 0, 6)

	// 1 & 2: Hot charts refresh & auto pre-cache
	if s.chartsSvc != nil {
		ci := s.chartsSvc.ScheduleInfo(ctx)
		chartStatus := "scheduled"
		if ci.Refreshing {
			chartStatus = "running"
		}
		chartPct := 0
		if ci.TotalCharts > 0 {
			chartPct = (ci.HealthyCharts * 100) / ci.TotalCharts
		}
		items = append(items, adminScheduleItem{
			ID:       "charts_refresh",
			Name:     "热门榜单定时更新",
			Cadence:  "每 " + strconv.Itoa(ci.IntervalHours) + " 小时自动巡检",
			Status:   chartStatus,
			Progress: strconv.Itoa(ci.HealthyCharts) + " / " + strconv.Itoa(ci.TotalCharts) + " 榜正常",
			Detail:   "覆盖网易云 / QQ / 抖音 / Apple / B 站多平台榜单",
			LastRun:  ci.LastRefreshAt,
			NextRun:  ci.NextCheckAt,
			Action:   "refresh_charts",
			Pct:      chartPct,
		})

		pcStatus := "scheduled"
		if s.cacheMgr != nil && s.cacheMgr.IsPaused() {
			pcStatus = "paused"
		} else if ci.PreCacheActive {
			pcStatus = "running"
		}
		items = append(items, adminScheduleItem{
			ID:       "charts_precache",
			Name:     "榜单热歌自动预缓存",
			Cadence:  "榜单刷新后 30 秒触发",
			Status:   pcStatus,
			Progress: ci.PreCacheRule,
			Detail:   "自动预热 L2 音频、封面图与歌词，播放零等待",
			LastRun:  ci.LastRefreshAt,
			NextRun:  ci.NextCheckAt,
			Action:   "precache_charts",
		})
	}

	// 3: Discovery catalog rotation sync
	if s.catalogSvc != nil {
		if cst, err := s.catalogSvc.Status(ctx); err == nil && cst != nil {
			st := "scheduled"
			if !cst.SyncEnabled {
				st = "disabled"
			} else if cst.Running {
				st = "running"
			}
			total := 0
			if cst.Stats != nil {
				total = cst.Stats.TotalSongs
			}
			items = append(items, adminScheduleItem{
				ID:       "catalog_sync",
				Name:     "云端发现曲库自动同步",
				Cadence:  "每 " + strconv.Itoa(cst.IntervalHours) + " 小时轮换 22 个分类",
				Status:   st,
				Progress: "已收录 " + strconv.Itoa(total) + " 首（上轮 +" + strconv.Itoa(cst.LastAdded) + "）",
				Detail:   "只拉元数据不下载音频，播放时按需回源入库",
				LastRun:  cst.LastSyncAt,
				NextRun:  cst.NextSyncAt,
				Action:   "sync_catalog",
			})
		}
	}

	// 4: Cloud catalog lyrics + AI tagging + RAG vector catch-up
	if s.aiSvc != nil {
		catJob := s.aiSvc.CatalogJobStatus()
		catStats, _ := s.aiSvc.CatalogStats(ctx)
		sched := s.aiSvc.CatalogScheduleInfo(ctx)
		status := "scheduled"
		if !sched.AutoEnabled {
			status = "disabled"
		} else if catJob.Running {
			status = "running"
		} else if catStats != nil && catStats.TotalSongs > 0 && sched.RemainingTag == 0 && sched.RemainingVector == 0 {
			status = "completed"
		}
		prog := "待同步发现曲库"
		pct := 0
		if catStats != nil && catStats.TotalSongs > 0 {
			prog = "歌词 " + strconv.Itoa(catStats.LyricsCount) +
				" · 打标 " + strconv.Itoa(catStats.AITaggedSongs) +
				" · 向量 " + strconv.Itoa(catStats.IndexedSongs) +
				" / " + strconv.Itoa(catStats.TotalSongs)
			pct = (catStats.IndexedSongs * 100) / catStats.TotalSongs
			if pct > 100 {
				pct = 100
			}
		}
		detail := "每次自动追平最多 " + strconv.Itoa(sched.BatchSize) + " 首（含歌词 + AI 打标 + 向量补全）"
		if catJob.Running {
			detail = "当前阶段：" + catJob.Phase + " · 本轮目标 " + strconv.Itoa(catJob.Total) + " 首"
		} else if sched.RemainingTag > 0 || sched.RemainingVector > 0 {
			detail = "待打标 " + strconv.Itoa(sched.RemainingTag) + " 首 · 待建向量 " + strconv.Itoa(sched.RemainingVector) + " 首（每 " + strconv.Itoa(sched.IntervalMinutes) + " 分钟自动分批追平）"
		}
		items = append(items, adminScheduleItem{
			ID:       "catalog_ai_catchup",
			Name:     "云端歌词 / AI 打标 / 向量追平",
			Cadence:  "每 " + strconv.Itoa(sched.IntervalMinutes) + " 分钟自动分批追平",
			Status:   status,
			Progress: prog,
			Detail:   detail,
			LastRun:  sched.LastRunAt,
			NextRun:  sched.NextRunAt,
			Action:   "enrich_catalog",
			Pct:      pct,
		})
	}

	// 5: Local L2 audio cache worker
	if s.cacheMgr != nil {
		cs, _ := s.store.GetCacheStats(ctx, s.cacheMgr.Policy(), s.cacheMgr.MaxL2MB())
		en, startH, endH := s.cacheMgr.IdleWindow()
		st := "scheduled"
		if s.cacheMgr.IsPaused() {
			st = "paused"
		} else if cs != nil && cs.RunningJobs > 0 {
			st = "running"
		}
		cadence := "实时队列（防风控间隔）"
		if en {
			cadence = "闲时窗口 " + strconv.Itoa(startH) + ":00–" + strconv.Itoa(endH) + ":00"
		}
		prog := "排队 0 · 运行 0 · 失败 0"
		if cs != nil {
			prog = "排队 " + strconv.Itoa(cs.QueuedJobs) + " · 运行 " + strconv.Itoa(cs.RunningJobs) + " · 失败 " + strconv.Itoa(cs.FailedJobs)
		}
		items = append(items, adminScheduleItem{
			ID:       "l2_cache_worker",
			Name:     "本地 L2 音频缓存队列",
			Cadence:  cadence,
			Status:   st,
			Progress: prog,
			Detail:   "自动保存听过/预热/收藏的音频，并执行响度分析与波形生成",
			Action:   "toggle_cache_pause",
		})
	}

	// 6: Cover art backfill
	if s.coverScraper != nil {
		need, _ := s.store.ListTracksNeedingCover(ctx, 500)
		st := "completed"
		if len(need) > 0 {
			st = "scheduled"
		}
		items = append(items, adminScheduleItem{
			ID:       "cover_backfill",
			Name:     "歌曲封面自动刮削补全",
			Cadence:  "启动时自动扫描 + 手动重扫",
			Status:   st,
			Progress: "待补全 " + strconv.Itoa(len(need)) + " 首",
			Detail:   "优先匹配歌曲官方高清封面，失败才回退视频封面",
			Action:   "scrape_covers",
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{"schedules": items})
}

func (s *Server) handleAdminCatalogStatus(w http.ResponseWriter, r *http.Request) {
	if s.catalogSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "catalog service not configured")
		return
	}
	st, err := s.catalogSvc.Status(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleAdminCatalogSync(w http.ResponseWriter, r *http.Request) {
	if s.catalogSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "catalog service not configured")
		return
	}
	started := s.catalogSvc.TriggerAsyncSync()
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "started": started})
}

func (s *Server) handleAdminCatalogConfig(w http.ResponseWriter, r *http.Request) {
	if s.catalogSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "catalog service not configured")
		return
	}
	var body struct {
		SyncEnabled   *bool `json:"sync_enabled"`
		IntervalHours *int  `json:"interval_hours"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	st, err := s.catalogSvc.UpdateConfig(r.Context(), body.SyncEnabled, body.IntervalHours)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

//go:build !xmusic_ext

package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"xmusic/internal/domain"
	"xmusic/internal/ext"
	"xmusic/internal/indexer"
	"xmusic/internal/library"
	"xmusic/internal/metadata"
	"xmusic/internal/repo"
	"xmusic/internal/source"
)

const (
	settingsKeyCatalogSync    = "catalog_sync_config"
	settingsKeyCatalogCursors = "catalog_plugin_cursors"
)

type SyncConfig struct {
	SyncEnabled   bool   `json:"sync_enabled"`
	IntervalHours int    `json:"interval_hours"`
	NextOffset    int    `json:"next_offset"`
	LastSyncAt    int64  `json:"last_sync_at"`
	LastAdded     int    `json:"last_added"`
	LastUpdated   int    `json:"last_updated"`
	LastError     string `json:"last_error,omitempty"`
}

type StatusPayload struct {
	SyncConfig
	Running    bool                 `json:"running"`
	NextSyncAt int64                `json:"next_sync_at"`
	Stats      *domain.CatalogStats `json:"stats"`
}

type Options struct {
	HTTPClient    *http.Client
	InitialDelay  time.Duration
	CheckInterval time.Duration
}

// Service manages the local discovery catalog and optional user-configured HTTP sync endpoint.
type Service struct {
	store        repo.Store
	registry     *source.Registry
	indexer      *indexer.Service
	coverScraper *metadata.CoverScraper
	httpClient   *http.Client

	mu           sync.Mutex
	running      bool
	postSyncHook func(added int)
}

func NewService(store repo.Store, registry *source.Registry, idx *indexer.Service, coverScraper *metadata.CoverScraper, opt Options) *Service {
	client := opt.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	return &Service{
		store:        store,
		registry:     registry,
		indexer:      idx,
		coverScraper: coverScraper,
		httpClient:   client,
	}
}

func (s *Service) SetPostSyncHook(fn func(added int)) {
	s.mu.Lock()
	s.postSyncHook = fn
	s.mu.Unlock()
}

func (s *Service) hasCatalogPlugins() bool {
	if s.registry == nil {
		return false
	}
	for _, prov := range s.registry.List() {
		if _, ok := prov.(source.CatalogProvider); ok && prov.Capabilities()&source.CapCatalog != 0 {
			return true
		}
	}
	return false
}

func (s *Service) StartScheduler(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				cfg := s.loadConfig(ctx)
				if !cfg.SyncEnabled || (!s.hasCatalogPlugins() && ext.CurrentConfig().Endpoints.CatalogURL == "") {
					continue
				}
				interval := time.Duration(max(1, cfg.IntervalHours)) * time.Hour
				if time.Now().UnixMilli()-cfg.LastSyncAt >= interval.Milliseconds() {
					_, _, _ = s.SyncNow(ctx)
				}
			}
		}
	}()
}

func (s *Service) loadConfig(ctx context.Context) SyncConfig {
	cfg := SyncConfig{SyncEnabled: false, IntervalHours: 24}
	if s.store == nil {
		return cfg
	}
	if raw, err := s.store.GetAppSetting(ctx, settingsKeyCatalogSync); err == nil && strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &cfg)
	}
	if cfg.IntervalHours <= 0 {
		cfg.IntervalHours = 24
	}
	return cfg
}

func (s *Service) saveConfig(ctx context.Context, cfg SyncConfig) {
	if s.store == nil {
		return
	}
	if b, err := json.Marshal(cfg); err == nil {
		_ = s.store.SetAppSetting(ctx, settingsKeyCatalogSync, string(b))
	}
}

func (s *Service) Status(ctx context.Context) (*StatusPayload, error) {
	cfg := s.loadConfig(ctx)
	stats, _ := s.store.GetCatalogStats(ctx)
	s.mu.Lock()
	running := s.running
	s.mu.Unlock()
	var nextAt int64
	if cfg.SyncEnabled && cfg.LastSyncAt > 0 {
		nextAt = cfg.LastSyncAt + int64(cfg.IntervalHours)*3600*1000
	}
	return &StatusPayload{
		SyncConfig: cfg,
		Running:    running,
		NextSyncAt: nextAt,
		Stats:      stats,
	}, nil
}

func (s *Service) UpdateConfig(ctx context.Context, enabled *bool, intervalHours *int) (*StatusPayload, error) {
	cfg := s.loadConfig(ctx)
	if enabled != nil {
		cfg.SyncEnabled = *enabled
	}
	if intervalHours != nil && *intervalHours >= 1 && *intervalHours <= 168 {
		cfg.IntervalHours = *intervalHours
	}
	s.saveConfig(ctx, cfg)
	return s.Status(ctx)
}

func (s *Service) TriggerAsyncSync() bool {
	if !s.hasCatalogPlugins() && strings.TrimSpace(ext.CurrentConfig().Endpoints.CatalogURL) == "" {
		return false
	}
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return false
	}
	s.running = true
	s.mu.Unlock()
	go func() {
		defer func() {
			s.mu.Lock()
			s.running = false
			s.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if _, _, err := s.SyncNow(ctx); err != nil {
			slog.Warn("custom catalog sync failed", "err", err)
		}
	}()
	return true
}

func (s *Service) loadPluginCursors(ctx context.Context) map[string]string {
	out := map[string]string{}
	if s.store == nil {
		return out
	}
	if raw, err := s.store.GetAppSetting(ctx, settingsKeyCatalogCursors); err == nil && strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &out)
	}
	return out
}

func (s *Service) savePluginCursors(ctx context.Context, cursors map[string]string) {
	if s.store == nil {
		return
	}
	if b, err := json.Marshal(cursors); err == nil {
		_ = s.store.SetAppSetting(ctx, settingsKeyCatalogCursors, string(b))
	}
}

func (s *Service) SyncNow(ctx context.Context) (added int, updated int, err error) {
	if s.hasCatalogPlugins() {
		cursors := s.loadPluginCursors(ctx)
		provs := s.registry.List()
		sort.Slice(provs, func(i, j int) bool { return provs[i].ID() < provs[j].ID() })
		var batch []domain.CatalogSong
		var lastErr error
		for _, prov := range provs {
			cp, ok := prov.(source.CatalogProvider)
			if !ok || prov.Capabilities()&source.CapCatalog == 0 {
				continue
			}
			cur := cursors[prov.ID()]
			for page := 0; page < 3; page++ {
				res, perr := cp.GetCatalog(ctx, cur, 100)
				if perr != nil {
					lastErr = perr
					slog.Warn("plugin catalog sync failed", "plugin", prov.ID(), "err", perr)
					break
				}
				if res == nil || len(res.Items) == 0 {
					cur = ""
					break
				}
				for _, it := range res.Items {
					if strings.TrimSpace(it.Title) == "" {
						continue
					}
					cs := domain.CatalogSong{
						SourcePlatform: strings.TrimSpace(it.SourcePlatform),
						ExternalID:     strings.TrimSpace(it.ExternalID),
						Title:          strings.TrimSpace(it.Title),
						Artist:         strings.TrimSpace(it.Artist),
						Album:          strings.TrimSpace(it.Album),
						DurationMS:     it.DurationMS,
						CoverURL:       strings.TrimSpace(it.CoverURL),
						Genre:          strings.TrimSpace(it.Genre),
						Mood:           strings.TrimSpace(it.Mood),
						Scene:          strings.TrimSpace(it.Scene),
						Language:       strings.TrimSpace(it.Language),
						Era:            strings.TrimSpace(it.Era),
						Tags:           it.Tags,
						Popularity:     it.Popularity,
					}
					if cs.SourcePlatform == "" {
						cs.SourcePlatform = prov.ID()
					}
					if cs.Genre == "" && cs.Mood == "" && cs.Language == "" {
						g, m, sc, lang := library.InferBasicTaxonomy(cs.Title, cs.Artist, cs.Album)
						cs.Genre, cs.Mood, cs.Scene, cs.Language = g, m, sc, lang
					}
					batch = append(batch, cs)
				}
				if !res.HasMore {
					cur = ""
					break
				}
				cur = res.NextCursor
			}
			cursors[prov.ID()] = cur
		}
		s.savePluginCursors(ctx, cursors)
		if len(batch) > 0 {
			added, updated, err = s.store.UpsertCatalogSongs(ctx, batch)
		} else {
			err = lastErr
		}
		cfg := s.loadConfig(ctx)
		cfg.LastSyncAt = time.Now().UnixMilli()
		cfg.LastAdded = added
		cfg.LastUpdated = updated
		if err != nil {
			cfg.LastError = err.Error()
		} else {
			cfg.LastError = ""
		}
		s.saveConfig(ctx, cfg)
		if err == nil && added > 0 {
			s.mu.Lock()
			hook := s.postSyncHook
			s.mu.Unlock()
			if hook != nil {
				hook(added)
			}
		}
		return added, updated, err
	}

	endpoint := strings.TrimSpace(ext.CurrentConfig().Endpoints.CatalogURL)
	if endpoint == "" {
		return 0, 0, errors.New("未配置发现区插件或外部曲库同步地址")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return 0, 0, err
	}
	ext.ApplyReferer(req)
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return 0, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, 0, fmt.Errorf("catalog endpoint returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return 0, 0, err
	}
	var payload struct {
		Songs []domain.CatalogSong `json:"songs"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return 0, 0, fmt.Errorf("invalid catalog payload: %w", err)
	}
	batch := make([]domain.CatalogSong, 0, len(payload.Songs))
	for _, cs := range payload.Songs {
		if strings.TrimSpace(cs.Title) == "" {
			continue
		}
		if cs.SourcePlatform == "" {
			cs.SourcePlatform = "custom"
		}
		if cs.Genre == "" && cs.Mood == "" && cs.Language == "" {
			g, m, sc, lang := library.InferBasicTaxonomy(cs.Title, cs.Artist, cs.Album)
			cs.Genre, cs.Mood, cs.Scene, cs.Language = g, m, sc, lang
		}
		batch = append(batch, cs)
	}
	if len(batch) > 0 {
		added, updated, err = s.store.UpsertCatalogSongs(ctx, batch)
	}
	cfg := s.loadConfig(ctx)
	cfg.LastSyncAt = time.Now().UnixMilli()
	cfg.LastAdded = added
	cfg.LastUpdated = updated
	if err != nil {
		cfg.LastError = err.Error()
	} else {
		cfg.LastError = ""
	}
	s.saveConfig(ctx, cfg)
	if err == nil && added > 0 {
		s.mu.Lock()
		hook := s.postSyncHook
		s.mu.Unlock()
		if hook != nil {
			hook(added)
		}
	}
	return added, updated, err
}

func (s *Service) EnsureMaterialized(ctx context.Context, catalogID string) (*domain.TrackView, error) {
	cs, err := s.store.GetCatalogSong(ctx, catalogID)
	if err != nil {
		return nil, err
	}
	if cs.MatchedTrackID != "" {
		if tv, gerr := s.store.GetTrack(ctx, cs.MatchedTrackID); gerr == nil {
			return tv, nil
		}
	}
	if s.registry != nil && s.indexer != nil {
		query := strings.TrimSpace(cs.Title + " " + cs.Artist)
		for _, prov := range s.registry.List() {
			if prov.Capabilities()&source.CapSearch == 0 {
				continue
			}
			sr, serr := prov.Search(ctx, source.SearchRequest{Keyword: query, Page: 1, PageSize: 5})
			if serr != nil || sr == nil || len(sr.Items) == 0 {
				continue
			}
			res, ierr := s.indexer.IndexInput(ctx, prov.ID()+":"+sr.Items[0].ExternalID, false)
			if ierr == nil && res != nil && len(res.Tracks) > 0 {
				_ = s.store.LinkCatalogSongTrack(ctx, cs.ID, res.Tracks[0].ID)
				return &res.Tracks[0], nil
			}
		}
	}
	return nil, errors.New("未找到可播放的本地或已配置音源（请在设置中添加音源插件）")
}

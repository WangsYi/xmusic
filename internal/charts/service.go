//go:build !xmusic_ext

package charts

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
	"xmusic/internal/metadata"
	"xmusic/internal/repo"
	"xmusic/internal/source"
)

type CacheEnqueuer interface {
	IsPaused() bool
	EnqueueTrackCache(ctx context.Context, assetID, trackID string, priority int) error
}

type LyricsFetcher interface {
	GetOrFetch(ctx context.Context, track *domain.TrackView, force bool) (*domain.LyricRecord, error)
}

type Options struct {
	HTTPClient *http.Client
}

type ResolvePlayResult struct {
	Track       *domain.TrackView  `json:"track"`
	Source      string             `json:"source"`
	ReusedLocal bool               `json:"reused_local"`
	ChartID     string             `json:"chart_id,omitempty"`
	RankNo      int                `json:"rank_no,omitempty"`
	QueueTracks []domain.TrackView `json:"queue_tracks,omitempty"`
}

type ChartScheduleInfo struct {
	TotalCharts    int    `json:"total_charts"`
	HealthyCharts  int    `json:"healthy_charts"`
	FailedCharts   int    `json:"failed_charts"`
	IntervalHours  int    `json:"interval_hours"`
	Refreshing     bool   `json:"refreshing"`
	PreCacheActive bool   `json:"pre_cache_active"`
	LastRefreshAt  int64  `json:"last_refresh_at"`
	NextCheckAt    int64  `json:"next_check_at"`
	PreCacheRule   string `json:"pre_cache_rule"`
}

// Service manages locally stored charts and optional user-configured HTTP chart sync endpoints.
type Service struct {
	store        repo.Store
	registry     *source.Registry
	indexer      *indexer.Service
	coverScraper *metadata.CoverScraper
	cacheMgr     CacheEnqueuer
	lyricsSvc    LyricsFetcher
	httpClient   *http.Client
	mu           sync.Mutex
	refreshing   bool
	lastRefresh  int64
	nextCheckAt  int64
}

func NewService(store repo.Store, registry *source.Registry, idx *indexer.Service, coverScraper *metadata.CoverScraper, _ ext.SourceGuard, opt Options) *Service {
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

func (s *Service) SetCacheManager(cm CacheEnqueuer)  { s.cacheMgr = cm }
func (s *Service) SetLyricsService(ls LyricsFetcher) { s.lyricsSvc = ls }
func (s *Service) hasChartPlugins() bool {
	if s.registry == nil {
		return false
	}
	for _, prov := range s.registry.List() {
		if _, ok := prov.(source.ChartsProvider); ok && prov.Capabilities()&source.CapCharts != 0 {
			return true
		}
	}
	return false
}

func (s *Service) StartScheduler(ctx context.Context) {
	go func() {
		delay := 20 * time.Second
		s.mu.Lock()
		s.nextCheckAt = time.Now().Add(delay).UnixMilli()
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		if s.hasChartPlugins() || strings.TrimSpace(ext.CurrentConfig().Endpoints.ChartsURL) != "" {
			if list, err := s.store.ListPlatformCharts(ctx); err == nil && len(list) == 0 {
				s.RefreshAll(ctx)
			}
		}
		ticker := time.NewTicker(6 * time.Hour)
		defer ticker.Stop()
		for {
			s.mu.Lock()
			s.nextCheckAt = time.Now().Add(6 * time.Hour).UnixMilli()
			s.mu.Unlock()
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if s.hasChartPlugins() || strings.TrimSpace(ext.CurrentConfig().Endpoints.ChartsURL) != "" {
					s.RefreshAll(ctx)
				}
			}
		}
	}()
}

func (s *Service) ScheduleInfo(ctx context.Context) ChartScheduleInfo {
	list, _ := s.store.ListPlatformCharts(ctx)
	healthy, failed := 0, 0
	for _, c := range list {
		if c.LastError != "" {
			failed++
		} else {
			healthy++
		}
	}
	hasPlugin := s.hasChartPlugins()
	s.mu.Lock()
	refreshing := s.refreshing
	lastRef := s.lastRefresh
	nextChk := s.nextCheckAt
	s.mu.Unlock()
	rule := "manual"
	interval := 0
	if hasPlugin || strings.TrimSpace(ext.CurrentConfig().Endpoints.ChartsURL) != "" {
		rule = "plugin"
		interval = 6
	}
	return ChartScheduleInfo{
		TotalCharts:   len(list),
		HealthyCharts: healthy,
		FailedCharts:  failed,
		IntervalHours: interval,
		Refreshing:    refreshing,
		LastRefreshAt: lastRef,
		NextCheckAt:   nextChk,
		PreCacheRule:  rule,
	}
}

func (s *Service) ListCharts(ctx context.Context) ([]domain.PlatformChart, error) {
	return s.store.ListPlatformCharts(ctx)
}

func (s *Service) GetChartDetail(ctx context.Context, chartID string) (*domain.PlatformChartDetail, error) {
	ch, err := s.store.GetPlatformChart(ctx, chartID)
	if err != nil {
		return nil, err
	}
	items, err := s.store.ListPlatformChartItems(ctx, chartID)
	if err != nil {
		return nil, err
	}
	return &domain.PlatformChartDetail{Chart: *ch, Items: items}, nil
}

func (s *Service) RefreshChart(ctx context.Context, chartID string) error {
	if s.hasChartPlugins() {
		n, err := s.syncFromPlugins(ctx, chartID)
		if n > 0 || err == nil {
			return err
		}
	}
	if strings.TrimSpace(ext.CurrentConfig().Endpoints.ChartsURL) == "" {
		return errors.New("未配置榜单插件或外部榜单接口（请在插件页安装榜单插件或填写 Charts URL）")
	}
	_, err := s.syncFromCustomEndpoint(ctx, chartID)
	return err
}

func (s *Service) RefreshAll(ctx context.Context) int {
	total := 0
	if s.hasChartPlugins() {
		n, err := s.syncFromPlugins(ctx, "")
		if err != nil {
			slog.Warn("plugin chart sync warning", "err", err)
		}
		total += n
	}
	if total == 0 && strings.TrimSpace(ext.CurrentConfig().Endpoints.ChartsURL) != "" {
		n, err := s.syncFromCustomEndpoint(ctx, "")
		if err != nil {
			slog.Warn("custom chart sync failed", "err", err)
		} else {
			total += n
		}
	}
	return total
}

func (s *Service) syncFromPlugins(ctx context.Context, onlyID string) (int, error) {
	if s.registry == nil {
		return 0, nil
	}
	s.mu.Lock()
	s.refreshing = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.refreshing = false
		s.mu.Unlock()
	}()

	provs := s.registry.List()
	sort.Slice(provs, func(i, j int) bool { return provs[i].ID() < provs[j].ID() })
	now := time.Now().UnixMilli()
	refreshed := 0
	var lastErr error
	for _, prov := range provs {
		cp, ok := prov.(source.ChartsProvider)
		if !ok || prov.Capabilities()&source.CapCharts == 0 {
			continue
		}
		defs, err := cp.GetCharts(ctx)
		if err != nil {
			lastErr = err
			slog.Warn("plugin GetCharts failed", "plugin", prov.ID(), "err", err)
			continue
		}
		for _, def := range defs {
			if def.ID == "" || (onlyID != "" && def.ID != onlyID) {
				continue
			}
			plat := strings.TrimSpace(def.Platform)
			if plat == "" {
				plat = prov.ID()
			}
			tracks, terr := cp.GetChartTracks(ctx, def.ID)
			ch := domain.PlatformChart{
				ID:          def.ID,
				Platform:    plat,
				Name:        def.Name,
				Description: def.Description,
				CoverURL:    def.CoverURL,
				UpdatedAt:   now,
			}
			if terr != nil {
				ch.LastError = terr.Error()
				_ = s.store.UpsertPlatformChart(ctx, &ch)
				lastErr = terr
				continue
			}
			items := make([]domain.PlatformChartItem, 0, len(tracks))
			for i, tr := range tracks {
				rank := tr.RankNo
				if rank <= 0 {
					rank = i + 1
				}
				items = append(items, domain.PlatformChartItem{
					ChartID:    ch.ID,
					RankNo:     rank,
					Title:      tr.Title,
					Artist:     tr.Artist,
					Album:      tr.Album,
					DurationMS: tr.DurationMS,
					CoverURL:   tr.CoverURL,
				})
			}
			ch.TrackCount = len(items)
			if err := s.store.UpsertPlatformChart(ctx, &ch); err != nil {
				lastErr = err
				continue
			}
			if err := s.store.ReplacePlatformChartItems(ctx, ch.ID, items); err == nil {
				refreshed++
			}
		}
	}
	if refreshed > 0 {
		s.mu.Lock()
		s.lastRefresh = now
		s.mu.Unlock()
	}
	return refreshed, lastErr
}

func (s *Service) syncFromCustomEndpoint(ctx context.Context, onlyID string) (int, error) {
	endpoint := strings.TrimSpace(ext.CurrentConfig().Endpoints.ChartsURL)
	if onlyID != "" {
		sep := "?"
		if strings.Contains(endpoint, "?") {
			sep = "&"
		}
		endpoint += sep + "chart_id=" + onlyID
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return 0, err
	}
	ext.ApplyReferer(req)
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("charts endpoint returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return 0, err
	}
	var payload struct {
		Charts []struct {
			Chart domain.PlatformChart     `json:"chart"`
			Items []domain.PlatformChartItem `json:"items"`
		} `json:"charts"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return 0, fmt.Errorf("invalid charts payload: %w", err)
	}
	refreshed := 0
	now := time.Now().UnixMilli()
	for _, entry := range payload.Charts {
		ch := entry.Chart
		if ch.ID == "" {
			continue
		}
		if ch.Platform == "" {
			ch.Platform = "custom"
		}
		ch.UpdatedAt = now
		ch.TrackCount = len(entry.Items)
		if err := s.store.UpsertPlatformChart(ctx, &ch); err != nil {
			continue
		}
		if err := s.store.ReplacePlatformChartItems(ctx, ch.ID, entry.Items); err == nil {
			refreshed++
		}
	}
	s.lastRefresh = now
	return refreshed, nil
}

func (s *Service) ResolveAndPlayItem(ctx context.Context, itemID string) (*ResolvePlayResult, error) {
	item, err := s.store.GetPlatformChartItem(ctx, itemID)
	if err != nil {
		return nil, err
	}
	if item.MatchedTrackID != "" {
		if tv, gerr := s.store.GetTrack(ctx, item.MatchedTrackID); gerr == nil {
			return &ResolvePlayResult{Track: tv, Source: "local", ReusedLocal: true, ChartID: item.ChartID, RankNo: item.RankNo}, nil
		}
	}
	if s.registry != nil && s.indexer != nil {
		query := strings.TrimSpace(item.Title + " " + item.Artist)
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
				_ = s.store.LinkChartItemTrack(ctx, item.ID, res.Tracks[0].ID)
				return &ResolvePlayResult{Track: &res.Tracks[0], Source: prov.ID(), ChartID: item.ChartID, RankNo: item.RankNo}, nil
			}
		}
	}
	return nil, errors.New("未找到可播放音源（请在设置中添加音源插件）")
}

func (s *Service) TriggerPreCache(ctx context.Context, maxSongs int) int {
	return 0
}

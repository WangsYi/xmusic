package extractor

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"xmusic/internal/pkg"
	"xmusic/internal/source"
)

// SourceConfig defines a user-configurable generic yt-dlp extractor source.
// CookiesTxt is write-only on save requests and is stored encrypted in source_accounts.
type SourceConfig struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Enabled        bool     `json:"enabled"`
	SearchPrefix   string   `json:"search_prefix"`
	AllowedDomains []string `json:"allowed_domains"`
	ProxyURL       string   `json:"proxy_url"`
	Referer        string   `json:"referer"`
	RateLimitRPS   float64  `json:"rate_limit_rps"`
	MaxConcurrency int      `json:"max_concurrency"`
	HasCookies     bool     `json:"has_cookies"`
	CookiesTxt     string   `json:"cookies_txt,omitempty"`
}

// Provider exposes a configured yt-dlp extractor source through source.SourceProvider.
type Provider struct {
	runner  *Runner
	limiter *pkg.RateLimiter

	mu      sync.RWMutex
	cfg     SourceConfig
	cookies string
}

func NewProvider(runner *Runner, cfg SourceConfig, cookies string) *Provider {
	rps := cfg.RateLimitRPS
	if rps <= 0 {
		rps = 0.5
	}
	return &Provider{
		runner:  runner,
		limiter: pkg.NewRateLimiter(rps, 2),
		cfg:     cfg,
		cookies: cookies,
	}
}

func (p *Provider) ID() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.cfg.ID
}

func (p *Provider) Name() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.cfg.Name
}

func (p *Provider) Capabilities() source.Capability {
	p.mu.RLock()
	defer p.mu.RUnlock()
	caps := source.CapResolveItem | source.CapResolveCollection | source.CapStream | source.CapTimelineEvidence
	if strings.TrimSpace(p.cfg.SearchPrefix) != "" {
		caps |= source.CapSearch
	}
	return caps
}

func (p *Provider) MatchesURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	p.mu.RLock()
	domains := p.cfg.AllowedDomains
	p.mu.RUnlock()
	for _, d := range domains {
		dom := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(d), "."))
		if dom != "" && (host == dom || strings.HasSuffix(host, "."+dom)) {
			return true
		}
	}
	return false
}

func (p *Provider) callOpts(quality string) CallOptions {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return CallOptions{
		ProxyURL:   p.cfg.ProxyURL,
		Referer:    p.cfg.Referer,
		CookiesTxt: p.cookies,
		Quality:    quality,
	}
}

func (p *Provider) waitRate(ctx context.Context) error {
	if p.limiter == nil {
		return nil
	}
	return p.limiter.Wait(ctx)
}

func (p *Provider) Search(ctx context.Context, req source.SearchRequest) (*source.SearchResult, error) {
	p.mu.RLock()
	prefix := p.cfg.SearchPrefix
	srcID := p.cfg.ID
	p.mu.RUnlock()
	if strings.TrimSpace(prefix) == "" {
		return nil, fmt.Errorf("数据源 %s 未配置搜索前缀", srcID)
	}
	if err := p.waitRate(ctx); err != nil {
		return nil, err
	}
	pageSize := req.PageSize
	if pageSize <= 0 || pageSize > 30 {
		pageSize = 20
	}
	page := req.Page
	if page <= 0 {
		page = 1
	}
	total := page * pageSize
	if total > 50 {
		total = 50
	}
	probe, err := p.runner.Search(ctx, prefix, req.Keyword, total, p.callOpts("high"))
	if err != nil {
		return nil, err
	}
	start := (page - 1) * pageSize
	if start >= len(probe.Entries) {
		return &source.SearchResult{Items: []source.SearchItem{}, Page: page, HasMore: false}, nil
	}
	end := start + pageSize
	if end > len(probe.Entries) {
		end = len(probe.Entries)
	}
	items := make([]source.SearchItem, 0, end-start)
	for _, ent := range probe.Entries[start:end] {
		extID := ent.WebURL
		if extID == "" {
			extID = ent.ID
		}
		if extID == "" {
			continue
		}
		items = append(items, source.SearchItem{
			SourceID:   srcID,
			ExternalID: extID,
			Title:      ent.Title,
			Author:     ent.Artist,
			CoverURL:   ent.CoverURL,
			DurationMS: ent.DurationMS,
		})
	}
	return &source.SearchResult{
		Items:   items,
		Page:    page,
		HasMore: end < len(probe.Entries),
	}, nil
}

func (p *Provider) ResolveItem(ctx context.Context, ref source.SourceRef) (*source.MediaItem, error) {
	if err := p.waitRate(ctx); err != nil {
		return nil, err
	}
	target := strings.TrimSpace(ref.ExternalID)
	if !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") {
		return nil, fmt.Errorf("外部 ID 必须是 http/https URL: %s", target)
	}
	if err := p.checkAllowedDomain(target); err != nil {
		return nil, err
	}
	probe, err := p.runner.Probe(ctx, target, false, p.callOpts("high"))
	if err != nil {
		return nil, err
	}
	if len(probe.Entries) == 0 {
		return nil, fmt.Errorf("未提取到媒体信息")
	}
	ent := probe.Entries[0]
	extID := ent.WebURL
	if extID == "" {
		extID = target
	}
	return &source.MediaItem{
		SourceID:     p.ID(),
		ExternalID:   extID,
		Title:        ent.Title,
		UploaderName: ent.Artist,
		CoverURL:     ent.CoverURL,
		DurationMS:   ent.DurationMS,
		Pages: []source.MediaPage{
			{SubID: "1", PageNo: 1, Title: ent.Title, DurationMS: ent.DurationMS},
		},
	}, nil
}

func (p *Provider) ResolveCollection(ctx context.Context, ref source.SourceRef) (*source.CollectionBundle, error) {
	if err := p.waitRate(ctx); err != nil {
		return nil, err
	}
	target := strings.TrimSpace(ref.ExternalID)
	if !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") {
		return nil, fmt.Errorf("外部 ID 必须是 http/https URL: %s", target)
	}
	if err := p.checkAllowedDomain(target); err != nil {
		return nil, err
	}
	probe, err := p.runner.Probe(ctx, target, true, p.callOpts("high"))
	if err != nil {
		return nil, err
	}
	if !probe.IsPlaylist || len(probe.Entries) <= 1 {
		item, err := p.ResolveItem(ctx, ref)
		if err != nil {
			return nil, err
		}
		return &source.CollectionBundle{
			SourceID:     p.ID(),
			ExternalID:   item.ExternalID,
			Kind:         "single",
			Title:        item.Title,
			CoverURL:     item.CoverURL,
			UploaderName: item.UploaderName,
			Items:        []source.MediaItem{*item},
		}, nil
	}
	items := make([]source.MediaItem, 0, len(probe.Entries))
	for _, ent := range probe.Entries {
		extID := ent.WebURL
		if extID == "" {
			extID = ent.ID
		}
		if extID == "" {
			continue
		}
		items = append(items, source.MediaItem{
			SourceID:     p.ID(),
			ExternalID:   extID,
			Title:        ent.Title,
			UploaderName: ent.Artist,
			CoverURL:     ent.CoverURL,
			DurationMS:   ent.DurationMS,
			Pages: []source.MediaPage{
				{SubID: "1", PageNo: 1, Title: ent.Title, DurationMS: ent.DurationMS},
			},
		})
	}
	return &source.CollectionBundle{
		SourceID:     p.ID(),
		ExternalID:   target,
		Kind:         "playlist",
		Title:        probe.Title,
		CoverURL:     probe.CoverURL,
		UploaderName: probe.Artist,
		Items:        items,
	}, nil
}

func (p *Provider) GetTimelineEvidence(ctx context.Context, ref source.SourceRef) (*source.TimelineEvidence, error) {
	target := strings.TrimSpace(ref.ExternalID)
	if !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") {
		return &source.TimelineEvidence{}, nil
	}
	if err := p.checkAllowedDomain(target); err != nil {
		return nil, err
	}
	if err := p.waitRate(ctx); err != nil {
		return nil, err
	}
	probe, err := p.runner.Probe(ctx, target, false, p.callOpts("high"))
	if err != nil || len(probe.Entries) == 0 {
		return &source.TimelineEvidence{}, err
	}
	return &source.TimelineEvidence{ViewPoints: probe.Entries[0].Chapters}, nil
}

func (p *Provider) GetStreamInfo(ctx context.Context, ref source.SourceRef, opt source.StreamOption) (*source.StreamInfo, error) {
	if err := p.waitRate(ctx); err != nil {
		return nil, err
	}
	target := strings.TrimSpace(ref.ExternalID)
	if !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") {
		return nil, fmt.Errorf("外部 ID 必须是 http/https URL: %s", target)
	}
	if err := p.checkAllowedDomain(target); err != nil {
		return nil, err
	}
	probe, err := p.runner.Probe(ctx, target, false, p.callOpts(opt.Quality))
	if err != nil {
		return nil, err
	}
	if len(probe.Entries) == 0 || probe.Entries[0].StreamURL == "" {
		return nil, fmt.Errorf("未提取到可用音频流")
	}
	ent := probe.Entries[0]
	hdrs := map[string]string{}
	for k, v := range ent.Headers {
		hdrs[k] = v
	}
	p.mu.RLock()
	refHdr := strings.TrimSpace(p.cfg.Referer)
	p.mu.RUnlock()
	if refHdr != "" && hdrs["Referer"] == "" {
		hdrs["Referer"] = refHdr
	}
	return &source.StreamInfo{
		URL:         ent.StreamURL,
		Format:      ent.Format,
		Codec:       ent.Codec,
		BitrateKbps: ent.BitrateKbp,
		Headers:     hdrs,
		ExpiresAt:   time.Now().Add(30 * time.Minute).Unix(),
	}, nil
}

func (p *Provider) checkAllowedDomain(rawURL string) error {
	p.mu.RLock()
	hasDomains := len(p.cfg.AllowedDomains) > 0
	p.mu.RUnlock()
	if !hasDomains {
		return nil
	}
	if !p.MatchesURL(rawURL) {
		return fmt.Errorf("URL 不在该音源允许的域名列表中")
	}
	return nil
}

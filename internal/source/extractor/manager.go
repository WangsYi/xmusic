package extractor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"

	"xmusic/internal/domain"
	"xmusic/internal/pkg"
	"xmusic/internal/repo"
	"xmusic/internal/source"
)

const (
	SettingsKeyExtractorSources = "extractor_sources_config"
	cookieAccountPrefix         = "extractor:"
)

// FullStatus combines runtime availability and sanitized configured sources.
type FullStatus struct {
	Runner  Status         `json:"runner"`
	Sources []SourceConfig `json:"sources"`
}

// Manager persists user-configured generic yt-dlp extractor sources, stores their
// cookies encrypted via AES-256-GCM in source_accounts, hot-registers them in
// source.Registry, and serves as the controlled host bridge for permitted JS plugins.
type Manager struct {
	runner    *Runner
	store     repo.Store
	registry  *source.Registry
	secretKey []byte

	mu        sync.RWMutex
	configs   []SourceConfig
	providers map[string]*Provider
}

func NewManager(binaryPath string, maxConcurrent int, store repo.Store, registry *source.Registry, secretKey []byte) *Manager {
	return &Manager{
		runner:    NewRunner(binaryPath, maxConcurrent),
		store:     store,
		registry:  registry,
		secretKey: secretKey,
		providers: make(map[string]*Provider),
	}
}

func (m *Manager) Runner() *Runner { return m.runner }

func (m *Manager) LoadAll(ctx context.Context) error {
	raw, err := m.store.GetAppSetting(ctx, SettingsKeyExtractorSources)
	if err != nil || strings.TrimSpace(raw) == "" {
		return nil
	}
	var list []SourceConfig
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return fmt.Errorf("parse extractor_sources_config: %w", err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.configs = make([]SourceConfig, 0, len(list))
	for _, cfg := range list {
		cfg.CookiesTxt = ""
		ck := m.loadCookiesLocked(ctx, cfg.ID)
		cfg.HasCookies = ck != ""
		m.configs = append(m.configs, cfg)
		if cfg.Enabled {
			p := NewProvider(m.runner, cfg, ck)
			m.providers[cfg.ID] = p
			if m.registry != nil {
				m.registry.Register(p)
			}
			slog.Info("generic extractor source loaded", "id", cfg.ID, "name", cfg.Name)
		}
	}
	return nil
}

func (m *Manager) Status() FullStatus {
	m.mu.RLock()
	out := make([]SourceConfig, len(m.configs))
	for i, c := range m.configs {
		cp := c
		cp.CookiesTxt = ""
		if len(c.AllowedDomains) > 0 {
			cp.AllowedDomains = append([]string(nil), c.AllowedDomains...)
		}
		out[i] = cp
	}
	m.mu.RUnlock()
	return FullStatus{
		Runner:  m.runner.Status(),
		Sources: out,
	}
}

// Upsert validates, persists, and hot-registers (or unregisters) a generic extractor source.
func (m *Manager) Upsert(ctx context.Context, in SourceConfig, updateCookies bool) (FullStatus, error) {
	id := NormalizeSourceID(in.ID)
	if id == "" {
		return m.Status(), errors.New("音源 ID 不能为空（仅限字母、数字、-、_）")
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = id
	}
	prefix, err := ValidateSearchPrefix(in.SearchPrefix)
	if err != nil {
		return m.Status(), err
	}
	if err := ValidateProxyURL(in.ProxyURL); err != nil {
		return m.Status(), err
	}
	ref := strings.TrimSpace(in.Referer)
	if ref != "" && !strings.HasPrefix(ref, "http://") && !strings.HasPrefix(ref, "https://") {
		return m.Status(), errors.New("Referer 必须以 http:// 或 https:// 开头")
	}
	domains := make([]string, 0, len(in.AllowedDomains))
	for _, d := range in.AllowedDomains {
		clean := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(d), "."))
		if clean != "" {
			domains = append(domains, clean)
		}
	}
	rps := in.RateLimitRPS
	if rps <= 0 || rps > 10 {
		rps = 0.5
	}
	maxC := in.MaxConcurrency
	if maxC <= 0 || maxC > 6 {
		maxC = 2
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	var cookies string
	if updateCookies {
		cookies = strings.TrimSpace(in.CookiesTxt)
		if cookies == "" {
			_ = m.store.DeleteSourceAccount(ctx, cookieAccountPrefix+id)
		} else if len(m.secretKey) > 0 {
			enc, err := pkg.EncryptAESGCM(m.secretKey, []byte(cookies))
			if err != nil {
				return m.Status(), err
			}
			if err := m.store.SaveSourceAccount(ctx, &domain.SourceAccount{
				UserID:         repo.DefaultUserID,
				SourceID:       cookieAccountPrefix + id,
				Label:          "Extractor Cookie: " + name,
				CredentialsEnc: enc,
				IsDefault:      true,
				Status:         "active",
			}); err != nil {
				return m.Status(), err
			}
		}
	} else {
		cookies = m.loadCookiesLocked(ctx, id)
	}

	clean := SourceConfig{
		ID:             id,
		Name:           name,
		Enabled:        in.Enabled,
		SearchPrefix:   prefix,
		AllowedDomains: domains,
		ProxyURL:       strings.TrimSpace(in.ProxyURL),
		Referer:        ref,
		RateLimitRPS:   rps,
		MaxConcurrency: maxC,
		HasCookies:     cookies != "",
	}

	found := false
	for i := range m.configs {
		if m.configs[i].ID == id {
			m.configs[i] = clean
			found = true
			break
		}
	}
	if !found {
		m.configs = append(m.configs, clean)
	}
	if err := m.persistLocked(ctx); err != nil {
		return m.Status(), err
	}

	if clean.Enabled {
		p := NewProvider(m.runner, clean, cookies)
		m.providers[id] = p
		if m.registry != nil {
			m.registry.Register(p)
		}
	} else {
		delete(m.providers, id)
		if m.registry != nil {
			m.registry.Unregister(id)
		}
	}
	return m.statusLocked(), nil
}

func (m *Manager) Delete(ctx context.Context, id string) (FullStatus, error) {
	id = NormalizeSourceID(id)
	m.mu.Lock()
	defer m.mu.Unlock()
	next := make([]SourceConfig, 0, len(m.configs))
	for _, c := range m.configs {
		if c.ID != id {
			next = append(next, c)
		}
	}
	m.configs = next
	delete(m.providers, id)
	if m.registry != nil {
		m.registry.Unregister(id)
	}
	_ = m.store.DeleteSourceAccount(ctx, cookieAccountPrefix+id)
	if err := m.persistLocked(ctx); err != nil {
		return m.statusLocked(), err
	}
	return m.statusLocked(), nil
}

// ParseInput matches a raw URL against user-configured extractor AllowedDomains.
func (m *Manager) ParseInput(raw string) (source.SourceRef, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, p := range m.providers {
		if p.MatchesURL(raw) {
			return source.SourceRef{
				SourceID:   p.ID(),
				ExternalID: strings.TrimSpace(raw),
			}, true
		}
	}
	return source.SourceRef{}, false
}

// BridgeSearch implements jsplugin.ExtractorBridge using strict allowlisted prefixes.
func (m *Manager) BridgeSearch(ctx context.Context, prefix, query string, count int) (*source.SearchResult, error) {
	if count <= 0 || count > 30 {
		count = 15
	}
	probe, err := m.runner.Search(ctx, prefix, query, count, CallOptions{
		ProxyURL: strings.TrimSpace(os.Getenv("XMUSIC_YTDLP_PROXY")),
	})
	if err != nil {
		return nil, err
	}
	items := make([]source.SearchItem, 0, len(probe.Entries))
	for _, ent := range probe.Entries {
		extID := ent.WebURL
		if extID == "" {
			extID = ent.ID
		}
		if extID == "" {
			continue
		}
		items = append(items, source.SearchItem{
			ExternalID: extID,
			Title:      ent.Title,
			Author:     ent.Artist,
			CoverURL:   ent.CoverURL,
			DurationMS: ent.DurationMS,
		})
	}
	return &source.SearchResult{Items: items, Page: 1, HasMore: false}, nil
}

func (m *Manager) matchCallOpts(rawURL, quality, referer string) CallOptions {
	opts := CallOptions{
		Quality:  quality,
		Referer:  referer,
		ProxyURL: strings.TrimSpace(os.Getenv("XMUSIC_YTDLP_PROXY")),
	}
	m.mu.RLock()
	for _, p := range m.providers {
		if p.MatchesURL(rawURL) {
			po := p.callOpts(quality)
			if po.CookiesTxt != "" {
				opts.CookiesTxt = po.CookiesTxt
			}
			if po.ProxyURL != "" {
				opts.ProxyURL = po.ProxyURL
			}
			if opts.Referer == "" && po.Referer != "" {
				opts.Referer = po.Referer
			}
			break
		}
	}
	m.mu.RUnlock()
	return opts
}

// BridgeResolve implements jsplugin.ExtractorBridge returning safe audio stream info.
func (m *Manager) BridgeResolve(ctx context.Context, rawURL, quality, referer string) (*source.StreamInfo, error) {
	probe, err := m.runner.Probe(ctx, rawURL, false, m.matchCallOpts(rawURL, quality, referer))
	if err != nil {
		return nil, err
	}
	if len(probe.Entries) == 0 || probe.Entries[0].StreamURL == "" {
		return nil, errors.New("未提取到可用音频流")
	}
	ent := probe.Entries[0]
	return &source.StreamInfo{
		URL:         ent.StreamURL,
		Format:      ent.Format,
		Codec:       ent.Codec,
		BitrateKbps: ent.BitrateKbp,
		Headers:     ent.Headers,
	}, nil
}

// BridgeProbe implements jsplugin.ExtractorBridge returning normalized item/playlist/chapter metadata.
func (m *Manager) BridgeProbe(ctx context.Context, rawURL string, flatPlaylist bool, quality, referer string) (map[string]any, error) {
	probe, err := m.runner.Probe(ctx, rawURL, flatPlaylist, m.matchCallOpts(rawURL, quality, referer))
	if err != nil {
		return nil, err
	}
	entries := make([]any, 0, len(probe.Entries))
	for _, ent := range probe.Entries {
		chList := make([]any, 0, len(ent.Chapters))
		for _, ch := range ent.Chapters {
			chList = append(chList, map[string]any{
				"title":    ch.Title,
				"start_ms": ch.StartMS,
				"end_ms":   ch.EndMS,
			})
		}
		hdrOut := make(map[string]any, len(ent.Headers))
		for k, v := range ent.Headers {
			hdrOut[k] = v
		}
		entries = append(entries, map[string]any{
			"id":          ent.ID,
			"title":       ent.Title,
			"artist":      ent.Artist,
			"description": ent.Description,
			"duration_ms": ent.DurationMS,
			"cover_url":   ent.CoverURL,
			"web_url":     ent.WebURL,
			"stream_url":  ent.StreamURL,
			"format":      ent.Format,
			"codec":       ent.Codec,
			"bitrate":     ent.BitrateKbp,
			"headers":     hdrOut,
			"chapters":    chList,
		})
	}
	return map[string]any{
		"is_playlist": probe.IsPlaylist,
		"id":          probe.ID,
		"title":       probe.Title,
		"artist":      probe.Artist,
		"cover_url":   probe.CoverURL,
		"web_url":     probe.WebURL,
		"entries":     entries,
	}, nil
}

func (m *Manager) loadCookiesLocked(ctx context.Context, id string) string {
	if m.store == nil || len(m.secretKey) == 0 {
		return ""
	}
	acc, err := m.store.GetDefaultSourceAccount(ctx, cookieAccountPrefix+id)
	if err != nil || acc == nil || acc.CredentialsEnc == "" {
		return ""
	}
	plain, err := pkg.DecryptAESGCM(m.secretKey, acc.CredentialsEnc)
	if err != nil {
		return ""
	}
	return string(plain)
}

func (m *Manager) persistLocked(ctx context.Context) error {
	b, err := json.Marshal(m.configs)
	if err != nil {
		return err
	}
	return m.store.SetAppSetting(ctx, SettingsKeyExtractorSources, string(b))
}

func (m *Manager) statusLocked() FullStatus {
	out := make([]SourceConfig, len(m.configs))
	for i, c := range m.configs {
		cp := c
		cp.CookiesTxt = ""
		if len(c.AllowedDomains) > 0 {
			cp.AllowedDomains = append([]string(nil), c.AllowedDomains...)
		}
		out[i] = cp
	}
	return FullStatus{
		Runner:  m.runner.Status(),
		Sources: out,
	}
}

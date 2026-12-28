package ext

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"xmusic/internal/domain"
	"xmusic/internal/pkg"
	"xmusic/internal/repo"
	"xmusic/internal/source"
)

const SettingsKeyExtensions = "extensions_config"

// RefererRule maps a host suffix (e.g. "cdn.example.com") to an HTTP Referer header
// injected when fetching images or audio streams from that host.
type RefererRule struct {
	HostSuffix string `json:"host_suffix"`
	Referer    string `json:"referer"`
}

// EndpointConfig holds optional user-configured HTTP endpoints used when no
// built-in extension module is compiled into the binary.
// Templates support {title}, {artist}, {id}, and {url} query placeholders.
type EndpointConfig struct {
	LyricsURL  string `json:"lyrics_url"`
	CoverURL   string `json:"cover_url"`
	CatalogURL string `json:"catalog_url"`
	ChartsURL  string `json:"charts_url"`
	ImportURL  string `json:"import_url"`
}

// Config is the persisted, UI-editable extension configuration stored in app_settings.
type Config struct {
	RefererRules []RefererRule  `json:"referer_rules"`
	Endpoints    EndpointConfig `json:"endpoints"`
}

// Status reports compiled extension capabilities alongside user-configured settings.
type Status struct {
	BuiltinSources     []string `json:"builtin_sources"`
	HasBuiltinImporter bool     `json:"has_builtin_importer"`
	HasBuiltinCatalog  bool     `json:"has_builtin_catalog"`
	HasBuiltinCharts   bool     `json:"has_builtin_charts"`
	HasBuiltinLyrics   bool     `json:"has_builtin_lyrics"`
	HasBuiltinCover    bool     `json:"has_builtin_cover"`
	HasAuthRoutes      bool     `json:"has_auth_routes"`
	HasMediaGuard      bool     `json:"has_media_guard"`
	Config             Config   `json:"config"`
}

// SourceGuard abstracts optional upstream rate-limit / circuit-breaker state
// so core cache/REST code does not depend on any concrete platform package.
type SourceGuard interface {
	IsRateLimited() bool
	GuardStatus() pkg.GuardStatus
	ResetGuard()
	GetCookieHeader() string
}

// Hooks may be registered by a compiled-in extension bundle (-tags xmusic_ext).
// Every field is optional; nil hooks fall back to user-configured endpoints or no-op.
type Hooks struct {
	BuiltinSources     []string
	HasBuiltinImporter bool
	HasBuiltinCatalog  bool
	HasBuiltinCharts   bool
	HasBuiltinLyrics   bool
	HasBuiltinCover    bool
	HasAuthRoutes      bool

	RefererForURL      func(rawURL string) string
	IsAllowedProxyHost func(host string) bool
	IsBuiltinSource    func(sourceID string) bool
	ParseInput         func(ctx context.Context, raw string) (source.SourceRef, bool, error)
	NormalizePlayInput func(sourceID, externalID string) (string, bool)
	FetchLyricsSnippet func(ctx context.Context, externalID string) string
	FetchLyrics        func(ctx context.Context, title, artist, externalID string, durMS int64) (*domain.LyricRecord, bool)
	FetchCover         func(ctx context.Context, title, artist string) (coverURL, src string, score int, ok bool)
}

var (
	mu           sync.RWMutex
	activeCfg    Config
	activeHook   Hooks
	dynamicRules []RefererRule
	httpClient   = &http.Client{Timeout: 8 * time.Second}
)

// SetDynamicRefererRules registers Referer rules exported by currently enabled runtime plugins.
func SetDynamicRefererRules(rules []RefererRule) {
	clean := make([]RefererRule, 0, len(rules))
	for _, r := range rules {
		hs := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(r.HostSuffix), "."))
		ref := strings.TrimSpace(r.Referer)
		if hs == "" || ref == "" {
			continue
		}
		if !strings.HasPrefix(ref, "http://") && !strings.HasPrefix(ref, "https://") {
			continue
		}
		clean = append(clean, RefererRule{HostSuffix: hs, Referer: ref})
	}
	mu.Lock()
	dynamicRules = clean
	mu.Unlock()
}

// SetHooks installs optional extension hooks (typically called by xmusic-ext bootstrap).
func SetHooks(h Hooks) {
	mu.Lock()
	activeHook = h
	mu.Unlock()
}

// CurrentHooks returns a copy of the registered hooks.
func CurrentHooks() Hooks {
	mu.RLock()
	defer mu.RUnlock()
	return activeHook
}

// SetConfig updates the in-memory extension configuration.
func SetConfig(cfg Config) {
	mu.Lock()
	activeCfg = sanitizeConfig(cfg)
	mu.Unlock()
}

// CurrentConfig returns a copy of the active extension configuration.
func CurrentConfig() Config {
	mu.RLock()
	defer mu.RUnlock()
	out := activeCfg
	if len(activeCfg.RefererRules) > 0 {
		out.RefererRules = append([]RefererRule(nil), activeCfg.RefererRules...)
	}
	return out
}

func sanitizeConfig(cfg Config) Config {
	rules := make([]RefererRule, 0, len(cfg.RefererRules))
	for _, r := range cfg.RefererRules {
		hs := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(r.HostSuffix), "."))
		ref := strings.TrimSpace(r.Referer)
		if hs == "" || ref == "" {
			continue
		}
		if !strings.HasPrefix(ref, "http://") && !strings.HasPrefix(ref, "https://") {
			continue
		}
		rules = append(rules, RefererRule{HostSuffix: hs, Referer: ref})
	}
	return Config{
		RefererRules: rules,
		Endpoints: EndpointConfig{
			LyricsURL:  strings.TrimSpace(cfg.Endpoints.LyricsURL),
			CoverURL:   strings.TrimSpace(cfg.Endpoints.CoverURL),
			CatalogURL: strings.TrimSpace(cfg.Endpoints.CatalogURL),
			ChartsURL:  strings.TrimSpace(cfg.Endpoints.ChartsURL),
			ImportURL:  strings.TrimSpace(cfg.Endpoints.ImportURL),
		},
	}
}

// LoadConfig loads persisted extension config from app_settings.
func LoadConfig(ctx context.Context, store repo.Store) Config {
	if store == nil {
		return CurrentConfig()
	}
	raw, err := store.GetAppSetting(ctx, SettingsKeyExtensions)
	if err != nil || strings.TrimSpace(raw) == "" {
		return CurrentConfig()
	}
	var cfg Config
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return CurrentConfig()
	}
	SetConfig(cfg)
	return CurrentConfig()
}

// SaveConfig validates, persists, and activates extension configuration.
func SaveConfig(ctx context.Context, store repo.Store, cfg Config) (Config, error) {
	clean := sanitizeConfig(cfg)
	raw, err := json.Marshal(clean)
	if err != nil {
		return clean, err
	}
	if store != nil {
		if err := store.SetAppSetting(ctx, SettingsKeyExtensions, string(raw)); err != nil {
			return clean, err
		}
	}
	SetConfig(clean)
	return clean, nil
}

// CurrentStatus returns capability metadata merged with current config.
func CurrentStatus(hasGuard bool) Status {
	mu.RLock()
	h := activeHook
	cfg := activeCfg
	mu.RUnlock()
	if len(cfg.RefererRules) > 0 {
		cfg.RefererRules = append([]RefererRule(nil), cfg.RefererRules...)
	}
	src := append([]string(nil), h.BuiltinSources...)
	if src == nil {
		src = []string{}
	}
	return Status{
		BuiltinSources:     src,
		HasBuiltinImporter: h.HasBuiltinImporter,
		HasBuiltinCatalog:  h.HasBuiltinCatalog,
		HasBuiltinCharts:   h.HasBuiltinCharts,
		HasBuiltinLyrics:   h.HasBuiltinLyrics,
		HasBuiltinCover:    h.HasBuiltinCover,
		HasAuthRoutes:      h.HasAuthRoutes,
		HasMediaGuard:      hasGuard,
		Config:             cfg,
	}
}

// RefererForURL returns the Referer header matching rawURL via built-in hook or user rules.
func RefererForURL(rawURL string) string {
	mu.RLock()
	h := activeHook
	rules := activeCfg.RefererRules
	dyn := dynamicRules
	mu.RUnlock()
	if h.RefererForURL != nil {
		if ref := h.RefererForURL(rawURL); ref != "" {
			return ref
		}
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	for _, r := range rules {
		if host == r.HostSuffix || strings.HasSuffix(host, "."+r.HostSuffix) {
			return r.Referer
		}
	}
	for _, r := range dyn {
		if host == r.HostSuffix || strings.HasSuffix(host, "."+r.HostSuffix) {
			return r.Referer
		}
	}
	return ""
}

// ApplyReferer sets the Referer header on req if any rule matches req.URL.
func ApplyReferer(req *http.Request) {
	if req == nil || req.URL == nil {
		return
	}
	if ref := RefererForURL(req.URL.String()); ref != "" {
		req.Header.Set("Referer", ref)
	}
}

// IsAllowedProxyHost checks whether host matches a built-in rule or user Referer rule.
func IsAllowedProxyHost(host string) bool {
	low := strings.ToLower(strings.TrimSpace(host))
	if low == "" {
		return false
	}
	mu.RLock()
	h := activeHook
	rules := activeCfg.RefererRules
	dyn := dynamicRules
	mu.RUnlock()
	if h.IsAllowedProxyHost != nil && h.IsAllowedProxyHost(low) {
		return true
	}
	for _, r := range rules {
		if low == r.HostSuffix || strings.HasSuffix(low, "."+r.HostSuffix) {
			return true
		}
	}
	for _, r := range dyn {
		if low == r.HostSuffix || strings.HasSuffix(low, "."+r.HostSuffix) {
			return true
		}
	}
	return false
}

// IsBuiltinSource reports whether sourceID belongs to a compiled-in extension source.
func IsBuiltinSource(sourceID string) bool {
	mu.RLock()
	fn := activeHook.IsBuiltinSource
	mu.RUnlock()
	return fn != nil && fn(sourceID)
}

// ParseInput delegates URL/ID recognition to registered built-in extensions.
func ParseInput(ctx context.Context, raw string) (source.SourceRef, bool, error) {
	mu.RLock()
	fn := activeHook.ParseInput
	mu.RUnlock()
	if fn == nil {
		return source.SourceRef{}, false, nil
	}
	return fn(ctx, raw)
}

// NormalizePlayInput converts a built-in source external ID into an indexer input string.
func NormalizePlayInput(sourceID, externalID string) (string, bool) {
	mu.RLock()
	fn := activeHook.NormalizePlayInput
	mu.RUnlock()
	if fn == nil {
		return "", false
	}
	return fn(sourceID, externalID)
}

// FetchLyricsSnippet fetches a plain-text lyrics excerpt for AI tagging via built-in hook
// or user-configured Endpoints.LyricsURL.
func FetchLyricsSnippet(ctx context.Context, externalID string) string {
	mu.RLock()
	fn := activeHook.FetchLyricsSnippet
	ep := activeCfg.Endpoints.LyricsURL
	mu.RUnlock()
	if fn != nil {
		if s := fn(ctx, externalID); s != "" {
			return s
		}
	}
	if ep != "" && strings.TrimSpace(externalID) != "" {
		if lrc, ok := fetchLyricsFromEndpoint(ctx, ep, "", "", externalID); ok {
			return lrc.Content
		}
	}
	return ""
}

// FetchLyrics queries the built-in hook or user-configured Endpoints.LyricsURL.
func FetchLyrics(ctx context.Context, title, artist, externalID string, durMS int64) (*domain.LyricRecord, bool) {
	mu.RLock()
	fn := activeHook.FetchLyrics
	ep := activeCfg.Endpoints.LyricsURL
	mu.RUnlock()
	if fn != nil {
		if rec, ok := fn(ctx, title, artist, externalID, durMS); ok && rec != nil {
			return rec, true
		}
	}
	if ep != "" {
		return fetchLyricsFromEndpoint(ctx, ep, title, artist, externalID)
	}
	return nil, false
}

// FetchCover queries the built-in hook or user-configured Endpoints.CoverURL.
func FetchCover(ctx context.Context, title, artist string) (coverURL, src string, score int, ok bool) {
	mu.RLock()
	fn := activeHook.FetchCover
	ep := activeCfg.Endpoints.CoverURL
	mu.RUnlock()
	if fn != nil {
		if u, s, sc, hit := fn(ctx, title, artist); hit && u != "" {
			return u, s, sc, true
		}
	}
	if ep != "" {
		return fetchCoverFromEndpoint(ctx, ep, title, artist)
	}
	return "", "", 0, false
}

func expandTemplate(tpl, title, artist, id, rawURL string) string {
	r := strings.NewReplacer(
		"{title}", url.QueryEscape(title),
		"{artist}", url.QueryEscape(artist),
		"{id}", url.QueryEscape(id),
		"{url}", url.QueryEscape(rawURL),
	)
	return r.Replace(tpl)
}

func fetchLyricsFromEndpoint(ctx context.Context, tpl, title, artist, id string) (*domain.LyricRecord, bool) {
	target := expandTemplate(tpl, title, artist, id, "")
	if !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") {
		return nil, false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, false
	}
	ApplyReferer(req)
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	if err != nil {
		return nil, false
	}
	var out struct {
		Lyrics      string `json:"lyrics"`
		Content     string `json:"content"`
		LRC         string `json:"lrc"`
		Translation string `json:"translation"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, false
	}
	txt := strings.TrimSpace(firstNonEmpty(out.Content, out.Lyrics, out.LRC))
	if txt == "" {
		return nil, false
	}
	return &domain.LyricRecord{
		Provider:    "custom_endpoint",
		Format:      "lrc",
		Content:     txt,
		Translation: strings.TrimSpace(out.Translation),
	}, true
}

func fetchCoverFromEndpoint(ctx context.Context, tpl, title, artist string) (string, string, int, bool) {
	target := expandTemplate(tpl, title, artist, "", "")
	if !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") {
		return "", "", 0, false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return "", "", 0, false
	}
	ApplyReferer(req)
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", "", 0, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", 0, false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil {
		return "", "", 0, false
	}
	var out struct {
		CoverURL string `json:"cover_url"`
		URL      string `json:"url"`
		Score    int    `json:"score"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", "", 0, false
	}
	u := strings.TrimSpace(firstNonEmpty(out.CoverURL, out.URL))
	if u == "" || (!strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://")) {
		return "", "", 0, false
	}
	sc := out.Score
	if sc <= 0 {
		sc = 80
	}
	return u, "custom_endpoint", sc, true
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

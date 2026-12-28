package source

import (
	"context"
	"fmt"
	"sync"
)

type Capability uint64

const (
	CapSearch Capability = 1 << iota
	CapResolveItem
	CapResolveCollection
	CapTimelineEvidence
	CapStream
	CapLyrics
	CapAccountAuth
	CapCover
	CapCharts
	CapCatalog
	CapImportPlaylist
	CapMatchInput
)

type SourceRef struct {
	SourceID   string `json:"source_id"`
	ExternalID string `json:"external_id"` // e.g., bvid, season_id, media_id
	SubID      string `json:"sub_id"`      // e.g., cid
	Extra      string `json:"extra,omitempty"`
}

type SearchRequest struct {
	Keyword  string `json:"keyword"`
	Page     int    `json:"page"`
	PageSize int    `json:"page_size"`
}

type SearchItem struct {
	SourceID     string `json:"source_id"`
	ExternalID   string `json:"external_id"`
	Title        string `json:"title"`
	Author       string `json:"author"`
	AuthorID     string `json:"author_id"`
	CoverURL     string `json:"cover_url"`
	DurationMS   int64  `json:"duration_ms"`
	Description  string `json:"description"`
	PlayCount    int64  `json:"play_count"`
	IsCollection bool   `json:"is_collection"`
}

type SearchResult struct {
	Items   []SearchItem `json:"items"`
	Page    int          `json:"page"`
	HasMore bool         `json:"has_more"`
}

type MediaPage struct {
	SubID      string `json:"sub_id"`
	PageNo     int    `json:"page_no"`
	Title      string `json:"title"`
	DurationMS int64  `json:"duration_ms"`
}

type MediaItem struct {
	SourceID     string      `json:"source_id"`
	ExternalID   string      `json:"external_id"`
	NumericID    int64       `json:"numeric_id"` // e.g., aid
	Title        string      `json:"title"`
	Description  string      `json:"description"`
	CoverURL     string      `json:"cover_url"`
	UploaderName string      `json:"uploader_name"`
	UploaderID   string      `json:"uploader_id"`
	DurationMS   int64       `json:"duration_ms"`
	Pages        []MediaPage `json:"pages"`
	SeasonID     int64       `json:"season_id,omitempty"`
}

type CollectionBundle struct {
	SourceID     string      `json:"source_id"`
	ExternalID   string      `json:"external_id"`
	Kind         string      `json:"kind"` // multi_p | season | series | fav | single
	Title        string      `json:"title"`
	CoverURL     string      `json:"cover_url"`
	Description  string      `json:"description"`
	UploaderName string      `json:"uploader_name"`
	UploaderID   string      `json:"uploader_id"`
	Items        []MediaItem `json:"items"`
}

type StreamOption struct {
	Quality string // lossless | high | standard | low
}

type StreamInfo struct {
	URL         string            `json:"url"`
	BackupURLs  []string          `json:"backup_urls,omitempty"`
	Format      string            `json:"format"`
	Codec       string            `json:"codec"`
	BitrateKbps int               `json:"bitrate_kbps"`
	Headers     map[string]string `json:"headers"`
	ExpiresAt   int64             `json:"expires_at"`
	IsDashAudio bool              `json:"is_dash_audio"`
}

type ViewPoint struct {
	Title   string `json:"title"`
	StartMS int64  `json:"start_ms"`
	EndMS   int64  `json:"end_ms"`
}

type CommentItem struct {
	Content  string `json:"content"`
	IsPinned bool   `json:"is_pinned"`
	Likes    int64  `json:"likes"`
}

type TimelineEvidence struct {
	Description string        `json:"description"`
	ViewPoints  []ViewPoint   `json:"view_points"`
	Comments    []CommentItem `json:"comments"`
}

type SourceProvider interface {
	ID() string
	Name() string
	Capabilities() Capability

	Search(ctx context.Context, req SearchRequest) (*SearchResult, error)
	ResolveItem(ctx context.Context, ref SourceRef) (*MediaItem, error)
	ResolveCollection(ctx context.Context, ref SourceRef) (*CollectionBundle, error)
	GetTimelineEvidence(ctx context.Context, ref SourceRef) (*TimelineEvidence, error)
	GetStreamInfo(ctx context.Context, ref SourceRef, opt StreamOption) (*StreamInfo, error)
}

// TieredEvidenceProvider is an optional interface implemented by providers that support
// lazy, low-impact timeline evidence retrieval (avoiding comments API unless strictly needed).
type TieredEvidenceProvider interface {
	GetOfficialChapters(ctx context.Context, ref SourceRef) ([]ViewPoint, error)
	GetTopComments(ctx context.Context, numericID int64) ([]CommentItem, error)
}

type Registry struct {
	mu        sync.RWMutex
	providers map[string]SourceProvider
}

func NewRegistry() *Registry {
	return &Registry{
		providers: make(map[string]SourceProvider),
	}
}

// LyricProvider is optionally implemented by source plugins that can supply lyrics.
type LyricProvider interface {
	GetLyrics(ctx context.Context, title, artist, externalID string) (string, error)
}

// LyricDetail carries rich lyric lookup output including optional translation text.
type LyricDetail struct {
	Provider    string `json:"provider,omitempty"`
	Format      string `json:"format,omitempty"`
	Content     string `json:"content"`
	Translation string `json:"translation,omitempty"`
}

// LyricDetailProvider is optionally implemented by plugins that support cross-source lyric lookup
// with optional translation text and duration-aware matching.
type LyricDetailProvider interface {
	GetLyricDetail(ctx context.Context, title, artist, externalID string, durationMS int64) (*LyricDetail, error)
}

// CoverCandidate is a normalized cover artwork result from a plugin.
type CoverCandidate struct {
	CoverURL string  `json:"cover_url"`
	Source   string  `json:"source,omitempty"`
	Score    float64 `json:"score,omitempty"`
}

// CoverProvider is optionally implemented by plugins that resolve cover artwork.
type CoverProvider interface {
	GetCover(ctx context.Context, title, artist string) (*CoverCandidate, error)
}

// ChartDefinition describes one chart/ranking list exported by a plugin.
type ChartDefinition struct {
	ID          string `json:"id"`
	Platform    string `json:"platform,omitempty"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	CoverURL    string `json:"cover_url,omitempty"`
}

// ChartTrackItem is one ranked entry returned by ChartsProvider.GetChartTracks.
type ChartTrackItem struct {
	RankNo     int    `json:"rank_no"`
	Title      string `json:"title"`
	Artist     string `json:"artist"`
	Album      string `json:"album,omitempty"`
	DurationMS int64  `json:"duration_ms,omitempty"`
	CoverURL   string `json:"cover_url,omitempty"`
	ExternalID string `json:"external_id,omitempty"`
}

// ChartsProvider is optionally implemented by plugins that supply hot charts.
type ChartsProvider interface {
	GetCharts(ctx context.Context) ([]ChartDefinition, error)
	GetChartTracks(ctx context.Context, chartID string) ([]ChartTrackItem, error)
}

// CatalogSongItem is one discovery catalog song returned by CatalogProvider.GetCatalog.
type CatalogSongItem struct {
	SourcePlatform string   `json:"source_platform,omitempty"`
	ExternalID     string   `json:"external_id,omitempty"`
	Title          string   `json:"title"`
	Artist         string   `json:"artist"`
	Album          string   `json:"album,omitempty"`
	DurationMS     int64    `json:"duration_ms,omitempty"`
	CoverURL       string   `json:"cover_url,omitempty"`
	Genre          string   `json:"genre,omitempty"`
	Mood           string   `json:"mood,omitempty"`
	Scene          string   `json:"scene,omitempty"`
	Language       string   `json:"language,omitempty"`
	Era            string   `json:"era,omitempty"`
	Tags           []string `json:"tags,omitempty"`
	Popularity     float64  `json:"popularity,omitempty"`
}

// CatalogPage is one page of discovery catalog records.
type CatalogPage struct {
	Items      []CatalogSongItem `json:"items"`
	NextCursor string            `json:"next_cursor,omitempty"`
	HasMore    bool              `json:"has_more"`
}

// CatalogProvider is optionally implemented by plugins that populate the discovery catalog.
type CatalogProvider interface {
	GetCatalog(ctx context.Context, cursor string, pageSize int) (*CatalogPage, error)
}

// ImportedPlaylistTrack is one track extracted by a PlaylistImporterProvider.
type ImportedPlaylistTrack struct {
	ExternalID string `json:"external_id,omitempty"`
	Title      string `json:"title"`
	Artist     string `json:"artist"`
	Album      string `json:"album,omitempty"`
	DurationMS int64  `json:"duration_ms,omitempty"`
	CoverURL   string `json:"cover_url,omitempty"`
}

// ImportedPlaylist is the result of parsing a playlist URL via a plugin.
type ImportedPlaylist struct {
	Platform     string                  `json:"platform,omitempty"`
	ExternalID   string                  `json:"external_id,omitempty"`
	SourceOrigin string                  `json:"source_origin,omitempty"`
	Name         string                  `json:"name"`
	CoverURL     string                  `json:"cover_url,omitempty"`
	Tracks       []ImportedPlaylistTrack `json:"tracks"`
}

// PlaylistImporterProvider is optionally implemented by plugins that parse playlist URLs.
type PlaylistImporterProvider interface {
	ImportPlaylist(ctx context.Context, rawURL string) (*ImportedPlaylist, error)
}

// InputMatcherProvider is optionally implemented by plugins that recognize source URLs or IDs.
type InputMatcherProvider interface {
	MatchInput(ctx context.Context, raw string) (SourceRef, bool, error)
}

// RefererRule declares an HTTP Referer header rule required by a plugin's media/image hosts.
type RefererRule struct {
	HostSuffix string `json:"host_suffix"`
	Referer    string `json:"referer"`
}

// RefererRulesProvider is optionally implemented by plugins that declare host Referer rules.
type RefererRulesProvider interface {
	RefererRules() []RefererRule
}

func (r *Registry) Register(p SourceProvider) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.providers[p.ID()] = p
}

func (r *Registry) Unregister(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.providers, id)
}

func (r *Registry) List() []SourceProvider {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]SourceProvider, 0, len(r.providers))
	for _, p := range r.providers {
		out = append(out, p)
	}
	return out
}

func (r *Registry) Get(id string) (SourceProvider, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.providers[id]
	if !ok {
		return nil, fmt.Errorf("source provider %q not registered", id)
	}
	return p, nil
}

//go:build !xmusic_ext

package lyrics

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"xmusic/internal/domain"
	"xmusic/internal/ext"
	"xmusic/internal/repo"
	"xmusic/internal/source"
)

const (
	defaultLRCLIBBaseURL    = "https://lrclib.net"
	defaultLyricHTTPTimeout = 10 * time.Second
)

var lrcTimestampRe = regexp.MustCompile(`\[\d{2}:\d{2}(?:[.:]\d{1,3})?\]`)

type Options struct {
	LRCLIBBaseURL string
	HTTPClient    *http.Client
}

// Service manages local cached lyrics, manual LRC edits, JS/source plugin lyrics,
// user-configured custom lyrics endpoints, and public LRCLIB lookup.
type Service struct {
	store      repo.Store
	registry   *source.Registry
	httpClient *http.Client
	lrclibBase string
}

func NewService(store repo.Store, registry *source.Registry) *Service {
	return NewServiceWithOptions(store, registry, Options{})
}

func NewServiceWithOptions(store repo.Store, registry *source.Registry, opt Options) *Service {
	client := opt.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: defaultLyricHTTPTimeout}
	}
	base := strings.TrimRight(strings.TrimSpace(opt.LRCLIBBaseURL), "/")
	if base == "" {
		base = defaultLRCLIBBaseURL
	}
	return &Service{
		store:      store,
		registry:   registry,
		httpClient: client,
		lrclibBase: base,
	}
}

func (s *Service) GetOrFetch(ctx context.Context, track *domain.TrackView, force bool) (*domain.LyricRecord, error) {
	if track == nil || track.ID == "" {
		return nil, fmt.Errorf("track is required")
	}
	if !force {
		if existing, err := s.store.GetSelectedLyrics(ctx, track.ID); err == nil && existing != nil && strings.TrimSpace(existing.Content) != "" {
			return existing, nil
		}
	}

	// 1. Registered source plugins (primary source first, then all enabled lyric plugins sorted by ID).
	if rec, ok := s.fetchFromPlugins(ctx, track.PrimarySourceID, track.Title, track.Artist, track.ExternalID, track.DurationMS); ok {
		rec.TrackID = track.ID
		rec.Format = detectFormat(rec.Content)
		_ = s.store.SaveLyrics(ctx, rec)
		return rec, nil
	}

	// 2. User-configured external endpoint (or compiled extension hook).
	if rec, ok := ext.FetchLyrics(ctx, track.Title, track.Artist, track.ExternalID, track.DurationMS); ok && rec != nil {
		rec.TrackID = track.ID
		rec.Format = detectFormat(rec.Content)
		_ = s.store.SaveLyrics(ctx, rec)
		return rec, nil
	}

	// 3. Public LRCLIB lookup.
	if rec, ok := s.fetchLRCLIB(ctx, track.Title, track.Artist, track.DurationMS); ok && rec != nil {
		rec.TrackID = track.ID
		_ = s.store.SaveLyrics(ctx, rec)
		return rec, nil
	}

	if existing, err := s.store.GetSelectedLyrics(ctx, track.ID); err == nil && existing != nil {
		return existing, nil
	}
	return &domain.LyricRecord{TrackID: track.ID, Provider: "none", Format: "txt"}, nil
}

func (s *Service) SaveManual(ctx context.Context, trackID, content, translation string, offsetMS int) (*domain.LyricRecord, error) {
	rec := &domain.LyricRecord{
		TrackID:     trackID,
		Provider:    "manual",
		Format:      detectFormat(content),
		Content:     strings.TrimSpace(content),
		Translation: strings.TrimSpace(translation),
		OffsetMS:    offsetMS,
		UpdatedAt:   time.Now().UnixMilli(),
	}
	if err := s.store.SaveLyrics(ctx, rec); err != nil {
		return nil, err
	}
	return rec, nil
}

func (s *Service) UpdateOffset(ctx context.Context, trackID string, offsetMS int) (*domain.LyricRecord, error) {
	if err := s.store.UpdateLyricsOffset(ctx, trackID, offsetMS); err != nil {
		return nil, err
	}
	return s.store.GetSelectedLyrics(ctx, trackID)
}

func (s *Service) fetchLRCLIB(ctx context.Context, title, artist string, durMS int64) (*domain.LyricRecord, bool) {
	t := strings.TrimSpace(title)
	if t == "" {
		return nil, false
	}
	params := url.Values{}
	params.Set("track_name", t)
	if a := strings.TrimSpace(artist); a != "" {
		params.Set("artist_name", a)
	}
	if durMS > 0 {
		params.Set("duration", fmt.Sprintf("%d", durMS/1000))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.lrclibBase+"/api/get?"+params.Encode(), nil)
	if err != nil {
		return nil, false
	}
	req.Header.Set("User-Agent", "XMusic/0.4.0")
	resp, err := s.httpClient.Do(req)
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
	var item struct {
		SyncedLyrics string `json:"syncedLyrics"`
		PlainLyrics  string `json:"plainLyrics"`
	}
	if err := json.Unmarshal(body, &item); err != nil {
		return nil, false
	}
	if strings.TrimSpace(item.SyncedLyrics) != "" {
		return &domain.LyricRecord{Provider: "lrclib", Format: "lrc", Content: strings.TrimSpace(item.SyncedLyrics)}, true
	}
	if strings.TrimSpace(item.PlainLyrics) != "" {
		return &domain.LyricRecord{Provider: "lrclib", Format: "txt", Content: strings.TrimSpace(item.PlainLyrics)}, true
	}
	return nil, false
}

// FetchSnippet resolves a plain lyric excerpt via registered lyric plugins or ext hook.
func (s *Service) FetchSnippet(ctx context.Context, title, artist, externalID string, durMS int64) string {
	if rec, ok := s.fetchFromPlugins(ctx, "", title, artist, externalID, durMS); ok && strings.TrimSpace(rec.Content) != "" {
		return rec.Content
	}
	if rec, ok := ext.FetchLyrics(ctx, title, artist, externalID, durMS); ok && rec != nil {
		return rec.Content
	}
	return ext.FetchLyricsSnippet(ctx, externalID)
}

func (s *Service) fetchFromPlugins(ctx context.Context, primaryID, title, artist, externalID string, durMS int64) (*domain.LyricRecord, bool) {
	if s.registry == nil {
		return nil, false
	}
	tryProv := func(prov source.SourceProvider) (*domain.LyricRecord, bool) {
		if ldp, ok := prov.(source.LyricDetailProvider); ok && prov.Capabilities()&source.CapLyrics != 0 {
			if det, err := ldp.GetLyricDetail(ctx, title, artist, externalID, durMS); err == nil && det != nil && strings.TrimSpace(det.Content) != "" {
				pName := strings.TrimSpace(det.Provider)
				if pName == "" {
					pName = prov.ID()
				}
				return &domain.LyricRecord{
					Provider:    pName,
					Format:      detectFormat(det.Content),
					Content:     strings.TrimSpace(det.Content),
					Translation: strings.TrimSpace(det.Translation),
				}, true
			}
		}
		if lp, ok := prov.(source.LyricProvider); ok && prov.Capabilities()&source.CapLyrics != 0 {
			if lrc, err := lp.GetLyrics(ctx, title, artist, externalID); err == nil && strings.TrimSpace(lrc) != "" {
				return &domain.LyricRecord{
					Provider: prov.ID(),
					Format:   detectFormat(lrc),
					Content:  strings.TrimSpace(lrc),
				}, true
			}
		}
		return nil, false
	}
	if primaryID != "" {
		if prov, err := s.registry.Get(primaryID); err == nil {
			if rec, ok := tryProv(prov); ok {
				return rec, true
			}
		}
	}
	provs := s.registry.List()
	sort.Slice(provs, func(i, j int) bool { return provs[i].ID() < provs[j].ID() })
	for _, prov := range provs {
		if prov.ID() == primaryID {
			continue
		}
		if rec, ok := tryProv(prov); ok {
			return rec, true
		}
	}
	return nil, false
}

func detectFormat(content string) string {
	if lrcTimestampRe.MatchString(content) {
		return "lrc"
	}
	return "txt"
}

package indexer

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"xmusic/internal/domain"
	"xmusic/internal/ext"
	"xmusic/internal/library"
	"xmusic/internal/metadata"
	"xmusic/internal/pkg"
	"xmusic/internal/repo"
	"xmusic/internal/source"
)

const compilationThresholdMS = 8 * 60 * 1000 // 8 minutes

type Service struct {
	store            repo.Store
	registry         *source.Registry
	coverScraper     *metadata.CoverScraper
	aiEnrich         func([]string)
	aiTimelineParser func(ctx context.Context, title, desc string, comments []string, totalDurMS int64) ([]domain.TimelineSegment, error)
	urlParser        func(raw string) (source.SourceRef, bool)
	client           *http.Client
}

func NewService(store repo.Store, registry *source.Registry) *Service {
	return &Service{
		store:    store,
		registry: registry,
		client:   &http.Client{Timeout: 10 * time.Second},
	}
}

func (s *Service) SetCoverScraper(sc *metadata.CoverScraper) {
	s.coverScraper = sc
}

func (s *Service) SetAIEnrichHook(fn func([]string)) {
	s.aiEnrich = fn
}

func (s *Service) SetAITimelineParser(fn func(ctx context.Context, title, desc string, comments []string, totalDurMS int64) ([]domain.TimelineSegment, error)) {
	s.aiTimelineParser = fn
}

func (s *Service) SetURLParser(fn func(raw string) (source.SourceRef, bool)) {
	s.urlParser = fn
}

// filterRedundantMultiPCompilation drops any outlier "full compilation concat" page appended
// inside a multi-P music collection (e.g., P1..P100 are 2-6min singles and P101 is a 6h49m concat).
func filterRedundantMultiPCompilation(pages []source.MediaPage) []source.MediaPage {
	if len(pages) < 5 {
		return pages
	}
	var totalDur int64
	for _, pg := range pages {
		if pg.DurationMS > 0 {
			totalDur += pg.DurationMS
		}
	}
	filtered := make([]source.MediaPage, 0, len(pages))
	for _, pg := range pages {
		if pg.DurationMS >= 20*60*1000 {
			othersSum := totalDur - pg.DurationMS
			othersCount := int64(len(pages) - 1)
			if othersCount > 0 && othersSum > 0 {
				avgOther := othersSum / othersCount
				if avgOther <= 10*60*1000 && float64(pg.DurationMS) >= 0.75*float64(othersSum) {
					continue
				}
			}
		}
		filtered = append(filtered, pg)
	}
	if len(filtered) == 0 {
		return pages
	}
	return filtered
}

type IndexResult struct {
	Collection  domain.Collection  `json:"collection"`
	Tracks      []domain.TrackView `json:"tracks"`
	ParseMethod string             `json:"parse_method"`
	SkippedLock int                `json:"skipped_locked"`
}

func (s *Service) ParseBilibiliInput(ctx context.Context, raw string) (source.SourceRef, error) {
	return s.ParseInput(ctx, raw)
}

func (s *Service) ParseInput(ctx context.Context, raw string) (source.SourceRef, error) {
	input := strings.TrimSpace(raw)
	if input == "" {
		return source.SourceRef{}, fmt.Errorf("empty input")
	}

	// Delegate platform URL/ID recognition to compiled-in extension module (if present).
	if ref, ok, err := ext.ParseInput(ctx, input); err != nil {
		return source.SourceRef{}, err
	} else if ok {
		return ref, nil
	}

	// Match URLs against user-configured generic yt-dlp extractor sources.
	if s.urlParser != nil {
		if ref, ok := s.urlParser(input); ok {
			return ref, nil
		}
	}

	// Generic "source_id:external_id" syntax for JS plugins and user-configured sources.
	if parts := strings.SplitN(input, ":", 2); len(parts) == 2 {
		srcID := strings.TrimSpace(parts[0])
		extID := strings.TrimSpace(parts[1])
		if srcID != "" && extID != "" && !strings.EqualFold(srcID, "http") && !strings.EqualFold(srcID, "https") {
			if _, err := s.registry.Get(srcID); err == nil {
				return source.SourceRef{SourceID: srcID, ExternalID: extID}, nil
			}
		}
	}

	return source.SourceRef{}, fmt.Errorf("无法识别的音源链接或 ID（请在设置中配置音源插件或扩展）: %s", raw)
}

func (s *Service) IndexInput(ctx context.Context, rawInput string, forceTimeline bool) (*IndexResult, error) {
	ref, err := s.ParseInput(ctx, rawInput)
	if err != nil {
		return nil, err
	}

	prov, err := s.registry.Get(ref.SourceID)
	if err != nil {
		return nil, err
	}

	bundle, err := prov.ResolveCollection(ctx, ref)
	if err != nil {
		return nil, err
	}

	col := &domain.Collection{
		SourceID:     bundle.SourceID,
		ExternalID:   bundle.ExternalID,
		Kind:         bundle.Kind,
		Title:        bundle.Title,
		CoverURL:     bundle.CoverURL,
		Description:  bundle.Description,
		UploaderName: bundle.UploaderName,
		UploaderID:   bundle.UploaderID,
		SyncEnabled:  bundle.Kind == "fav" || bundle.Kind == "season" || bundle.Kind == "playlist",
	}
	if err := s.store.UpsertCollection(ctx, col); err != nil {
		return nil, err
	}

	trackNo := 0
	parseMethodSummary := "single"
	skippedLocked := 0

	for _, item := range bundle.Items {
		if len(item.Pages) == 0 {
			continue
		}

		// Multi-page video: each page is a separate MediaAsset & Track (skip redundant full-concat P).
		if len(item.Pages) > 1 {
			parseMethodSummary = "multi_p"
			pages := filterRedundantMultiPCompilation(item.Pages)
			for _, pg := range pages {
				trackNo++
				asset := &domain.MediaAsset{
					CollectionID:    col.ID,
					SourceID:        item.SourceID,
					ExternalID:      item.ExternalID,
					SubID:           pg.SubID,
					Title:           pg.Title,
					DurationMS:      pg.DurationMS,
					CoverURL:        item.CoverURL,
					Description:     item.Description,
					ParseMethod:     "single",
					ParseConfidence: 1.0,
				}
				if err := s.store.UpsertMediaAsset(ctx, asset); err != nil {
					return nil, err
				}
				title, artist := cleanAndSplitTitleArtist(pg.Title)
				if title == "" {
					title = item.Title
				}
				if artist == "" {
					artist = item.UploaderName
				}
				trkID := pkg.NewID()
				g, m, sc, lang := library.InferBasicTaxonomy(title, artist, bundle.Title)
				trk := domain.Track{
					ID:           trkID,
					AssetID:      asset.ID,
					CollectionID: col.ID,
					TrackNo:      trackNo,
					Title:        title,
					Artist:       artist,
					Album:        bundle.Title,
					DurationMS:   pg.DurationMS,
					StartMS:      0,
					EndMS:        pg.DurationMS,
					Genre:        g,
					Mood:         m,
					Scene:        sc,
					Language:     lang,
					CoverURL:     item.CoverURL,
				}
				src := domain.TrackSource{
					TrackID:          trkID,
					SourceID:         item.SourceID,
					ExternalID:       item.ExternalID,
					SubID:            pg.SubID,
					SourceTitle:      pg.Title,
					SourceDurationMS: pg.DurationMS,
					Priority:         100,
					QualityScore:     100,
					HealthScore:      1.0,
				}
				replaced, err := s.store.ReplaceAssetTracks(ctx, asset.ID, []domain.Track{trk}, []domain.TrackSource{src}, false)
				if err != nil {
					return nil, err
				}
				if !replaced {
					skippedLocked++
				}
			}
			continue
		}

		// Single-page item: run timeline extraction if long enough or explicitly requested.
		pg := item.Pages[0]
		dur := pg.DurationMS
		if dur == 0 {
			dur = item.DurationMS
		}

		parseMethod := "single"
		confidence := 1.0
		var segments []domain.TimelineSegment
		rawEvidence := ""

		shouldParseTimeline := forceTimeline || dur >= compilationThresholdMS
		if shouldParseTimeline && (prov.Capabilities()&source.CapTimelineEvidence != 0) {
			ev, method, conf, segs := fetchTieredTimeline(ctx, prov, item, pg.SubID, dur)
			if ev != nil {
				if b, err := json.Marshal(ev); err == nil {
					rawEvidence = string(b)
				}
			}
			if len(segs) >= 2 {
				parseMethod = method
				confidence = conf
				segments = segs
				parseMethodSummary = method
			} else if s.aiTimelineParser != nil && ev != nil {
				comments := make([]string, 0, len(ev.Comments))
				for _, cm := range ev.Comments {
					if strings.TrimSpace(cm.Content) != "" {
						comments = append(comments, cm.Content)
					}
				}
				if strings.TrimSpace(ev.Description) != "" || len(comments) > 0 {
					if aiSegs, aiErr := s.aiTimelineParser(ctx, item.Title, ev.Description, comments, dur); aiErr == nil && len(aiSegs) >= 2 {
						parseMethod = "ai_timeline"
						confidence = 0.85
						segments = aiSegs
						parseMethodSummary = "ai_timeline"
					}
				}
			}
		}

		asset := &domain.MediaAsset{
			CollectionID:    col.ID,
			SourceID:        item.SourceID,
			ExternalID:      item.ExternalID,
			SubID:           pg.SubID,
			Title:           item.Title,
			DurationMS:      dur,
			CoverURL:        item.CoverURL,
			Description:     item.Description,
			ParseMethod:     parseMethod,
			ParseConfidence: confidence,
			RawEvidenceJSON: rawEvidence,
		}
		if err := s.store.UpsertMediaAsset(ctx, asset); err != nil {
			return nil, err
		}

		if len(segments) >= 2 {
			// Promote collection kind to compilation when single-P video slices cleanly.
			if col.Kind == "single" {
				col.Kind = "compilation"
				_ = s.store.UpsertCollection(ctx, col)
			}
			tracks := make([]domain.Track, 0, len(segments))
			sources := make([]domain.TrackSource, 0, len(segments))
			for _, seg := range segments {
				trackNo++
				artist := seg.Artist
				if artist == "" {
					artist = item.UploaderName
				}
				trkID := pkg.NewID()
				g, m, sc, lang := library.InferBasicTaxonomy(seg.Title, artist, item.Title)
				tracks = append(tracks, domain.Track{
					ID:             trkID,
					AssetID:        asset.ID,
					CollectionID:   col.ID,
					TrackNo:        trackNo,
					Title:          seg.Title,
					Artist:         artist,
					Album:          item.Title,
					DurationMS:     seg.EndMS - seg.StartMS,
					StartMS:        seg.StartMS,
					EndMS:          seg.EndMS,
					IsVirtualSlice: true,
					Genre:          g,
					Mood:           m,
					Scene:          sc,
					Language:       lang,
					CoverURL:       item.CoverURL,
				})
				sources = append(sources, domain.TrackSource{
					TrackID:          trkID,
					SourceID:         item.SourceID,
					ExternalID:       item.ExternalID,
					SubID:            pg.SubID,
					SourceTitle:      item.Title,
					SourceDurationMS: dur,
					Priority:         100,
					QualityScore:     100,
					HealthScore:      1.0,
				})
			}
			replaced, err := s.store.ReplaceAssetTracks(ctx, asset.ID, tracks, sources, false)
			if err != nil {
				return nil, err
			}
			if !replaced {
				skippedLocked++
			}
		} else {
			trackNo++
			title, artist := cleanAndSplitTitleArtist(item.Title)
			if artist == "" {
				artist = item.UploaderName
			}
			trkID := pkg.NewID()
			g, m, sc, lang := library.InferBasicTaxonomy(title, artist, bundle.Title)
			trk := domain.Track{
				ID:           trkID,
				AssetID:      asset.ID,
				CollectionID: col.ID,
				TrackNo:      trackNo,
				Title:        title,
				Artist:       artist,
				Album:        bundle.Title,
				DurationMS:   dur,
				StartMS:      0,
				EndMS:        dur,
				Genre:        g,
				Mood:         m,
				Scene:        sc,
				Language:     lang,
				CoverURL:     item.CoverURL,
			}
			src := domain.TrackSource{
				TrackID:          trkID,
				SourceID:         item.SourceID,
				ExternalID:       item.ExternalID,
				SubID:            pg.SubID,
				SourceTitle:      item.Title,
				SourceDurationMS: dur,
				Priority:         100,
				QualityScore:     100,
				HealthScore:      1.0,
			}
			replaced, err := s.store.ReplaceAssetTracks(ctx, asset.ID, []domain.Track{trk}, []domain.TrackSource{src}, false)
			if err != nil {
				return nil, err
			}
			if !replaced {
				skippedLocked++
			}
		}
	}

	updatedCol, _ := s.store.GetCollection(ctx, col.ID)
	tracks, err := s.store.ListTracksByCollection(ctx, col.ID)
	if err != nil {
		return nil, err
	}
	if updatedCol == nil {
		updatedCol = col
	}
	updatedCol.TrackCount = len(tracks)
	_ = s.store.UpsertCollection(ctx, updatedCol)

	if len(tracks) >= 2 {
		s.ensureCompilationPlaylist(ctx, updatedCol, tracks)
	}

	if s.coverScraper != nil {
		for _, tr := range tracks {
			if tr.CoverScrapedAt == 0 {
				s.coverScraper.EnqueueTrack(tr.ID)
			}
		}
	}
	if s.aiEnrich != nil && len(tracks) > 0 {
		ids := make([]string, 0, len(tracks))
		for _, tr := range tracks {
			if tr.AICleanedAt == 0 || tr.AITaggedAt == 0 {
				ids = append(ids, tr.ID)
			}
		}
		if len(ids) > 0 {
			s.aiEnrich(ids)
		}
	}

	return &IndexResult{
		Collection:  *updatedCol,
		Tracks:      tracks,
		ParseMethod: parseMethodSummary,
		SkippedLock: skippedLocked,
	}, nil
}

// ensureCompilationPlaylist automatically groups multi-track / split compilations into a
// persistent playlist named after the original compilation title (idempotent via SourceOrigin).
func (s *Service) ensureCompilationPlaylist(ctx context.Context, col *domain.Collection, tracks []domain.TrackView) {
	if col == nil || len(tracks) < 2 {
		return
	}
	name := strings.TrimSpace(col.Title)
	if name == "" {
		return
	}
	origin := "collection:" + col.ID
	playlists, err := s.store.ListPlaylists(ctx, repo.DefaultUserID)
	if err != nil {
		return
	}
	var target *domain.Playlist
	for i := range playlists {
		if playlists[i].SourceOrigin == origin {
			target = &playlists[i]
			break
		}
	}
	if target == nil {
		for i := range playlists {
			if playlists[i].Name == name {
				target = &playlists[i]
				break
			}
		}
	}
	if target == nil {
		desc := "自动拆分合辑"
		if col.ExternalID != "" {
			desc += " · " + col.ExternalID
		}
		target = &domain.Playlist{
			UserID:       repo.DefaultUserID,
			Name:         name,
			Description:  desc,
			CoverURL:     col.CoverURL,
			Kind:         "normal",
			SourceOrigin: origin,
			CachePolicy:  "inherit",
		}
		if err := s.store.CreatePlaylist(ctx, target); err != nil {
			return
		}
	}
	for _, tr := range tracks {
		_ = s.store.AddPlaylistTrack(ctx, target.ID, tr.ID)
	}
}

// fetchTieredTimeline avoids unnecessary API calls by resolving timeline stages strictly lazily:
// Stage 1: Official chapters (view_points) -> stop immediately if matched.
// Stage 2: Already-fetched description (0 extra API calls) -> stop immediately if matched.
// Stage 3: Comments API (strictest rate limit) -> only called if Stages 1 and 2 yield nothing.
func fetchTieredTimeline(ctx context.Context, prov source.SourceProvider, item source.MediaItem, subID string, dur int64) (*source.TimelineEvidence, string, float64, []domain.TimelineSegment) {
	ref := source.SourceRef{
		SourceID:   item.SourceID,
		ExternalID: item.ExternalID,
		SubID:      subID,
	}

	tiered, ok := prov.(source.TieredEvidenceProvider)
	if !ok {
		ev, err := prov.GetTimelineEvidence(ctx, ref)
		if err != nil || ev == nil {
			return ev, "single", 1.0, nil
		}
		m, c, s := ParseTimeline(ev, dur)
		return ev, m, c, s
	}

	ev := &source.TimelineEvidence{
		Description: item.Description,
		ViewPoints:  make([]source.ViewPoint, 0),
		Comments:    make([]source.CommentItem, 0),
	}

	// Stage 1: Official chapters
	if subID != "" {
		if vps, err := tiered.GetOfficialChapters(ctx, ref); err == nil && len(vps) > 0 {
			ev.ViewPoints = vps
			if m, c, segs := ParseTimeline(ev, dur); len(segs) >= 2 {
				return ev, m, c, segs
			}
		}
	}

	// Stage 2: Reuse description already returned from ResolveCollection (0 extra API calls)
	if item.Description != "" {
		if m, c, segs := ParseTimeline(ev, dur); len(segs) >= 2 {
			return ev, m, c, segs
		}
	}

	// Stage 3: Top/pinned comments (strictly only when Stages 1 & 2 failed)
	if item.NumericID > 0 {
		if cs, err := tiered.GetTopComments(ctx, item.NumericID); err == nil && len(cs) > 0 {
			ev.Comments = cs
			if m, c, segs := ParseTimeline(ev, dur); len(segs) >= 2 {
				return ev, m, c, segs
			}
		}
	}

	return ev, "single", 1.0, nil
}


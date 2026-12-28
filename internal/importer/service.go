//go:build !xmusic_ext

package importer

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"xmusic/internal/cache"
	"xmusic/internal/domain"
	"xmusic/internal/indexer"
	"xmusic/internal/library"
	"xmusic/internal/repo"
	"xmusic/internal/source"
)

type StartImportRequest struct {
	UserID           string `json:"-"`
	Platform         string `json:"platform"`
	PlaylistName     string `json:"playlist_name"`
	Input            string `json:"input"`
	SourceID         string `json:"source_id"`
	AutoCache        bool   `json:"auto_cache"`
	MatchImmediately bool   `json:"match_immediately"`
}

type BatchImportPlaylistResult struct {
	Playlist   *domain.Playlist `json:"playlist,omitempty"`
	SourceID   string           `json:"source_id"`
	Name       string           `json:"name"`
	TrackCount int              `json:"track_count"`
	AddedCount int              `json:"added_count"`
	Error      string           `json:"error,omitempty"`
}

type BatchImportResponse struct {
	Playlists   []BatchImportPlaylistResult `json:"playlists"`
	TotalTracks int                         `json:"total_tracks"`
	SuccessNum  int                         `json:"success_count"`
	FailNum     int                         `json:"fail_count"`
}

// Service handles platform-agnostic playlist imports (plain text, CSV, M3U, JSON,
// and user-configured custom HTTP import endpoints).
type Service struct {
	store    repo.Store
	registry *source.Registry
	indexer  *indexer.Service
	cacheMgr *cache.Manager
}

func NewService(store repo.Store, registry *source.Registry, idx *indexer.Service, cacheMgr *cache.Manager) *Service {
	return &Service{
		store:    store,
		registry: registry,
		indexer:  idx,
		cacheMgr: cacheMgr,
	}
}

func (s *Service) NetEaseQR() any { return nil }

func (s *Service) BatchImportNetEasePlaylists(ctx context.Context, userID, sessionID string, playlistIDs []string) (*BatchImportResponse, error) {
	return nil, errors.New("当前公开版本未内置第三方扫码导入扩展")
}

func (s *Service) FastImportTracks(
	ctx context.Context,
	userID, platform, playlistName, coverURL, sourceOrigin string,
	parsed []ParsedTrack,
) (*domain.Playlist, int, error) {
	if userID == "" {
		userID = repo.DefaultUserID
	}
	if len(parsed) == 0 {
		return nil, 0, fmt.Errorf("未解析到任何有效歌曲")
	}
	songs := make([]domain.CatalogSong, 0, len(parsed))
	for _, pt := range parsed {
		title := strings.TrimSpace(pt.Title)
		if title == "" {
			continue
		}
		g, m, sc, lang := library.InferBasicTaxonomy(title, pt.Artist, pt.Album)
		songs = append(songs, domain.CatalogSong{
			SourcePlatform: platform,
			ExternalID:     pt.ExternalID,
			Title:          title,
			Artist:         strings.TrimSpace(pt.Artist),
			Album:          strings.TrimSpace(pt.Album),
			DurationMS:     pt.DurationMS,
			CoverURL:       strings.TrimSpace(pt.CoverURL),
			Genre:          g,
			Mood:           m,
			Scene:          sc,
			Language:       lang,
			Tags:           []string{"导入歌单"},
			Popularity:     65.0,
		})
	}
	catIDs, err := s.store.UpsertCatalogSongsReturningIDs(ctx, songs)
	if err != nil {
		return nil, 0, err
	}
	pl := &domain.Playlist{
		UserID:       userID,
		Name:         strings.TrimSpace(playlistName),
		CoverURL:     strings.TrimSpace(coverURL),
		Kind:         "imported",
		SourceOrigin: strings.TrimSpace(sourceOrigin),
		CreatedAt:    time.Now().UnixMilli(),
		UpdatedAt:    time.Now().UnixMilli(),
	}
	if pl.Name == "" {
		pl.Name = "导入歌单"
	}
	if err := s.store.CreatePlaylist(ctx, pl); err != nil {
		return nil, 0, err
	}
	added := 0
	if len(catIDs) > 0 {
		added, _ = s.store.AddPlaylistTracksBulk(ctx, pl.ID, catIDs)
	}
	return pl, added, nil
}

func (s *Service) StartImport(ctx context.Context, req StartImportRequest) (*domain.ImportJob, error) {
	var (
		plat         = DetectPlatform(req.Platform, req.Input)
		parsed       *ParsedPlaylist
		sourceOrigin string
		err          error
	)
	rawIn := strings.TrimSpace(req.Input)
	if s.registry != nil && (strings.Contains(rawIn, "http://") || strings.Contains(rawIn, "https://")) {
		provs := s.registry.List()
		sort.Slice(provs, func(i, j int) bool { return provs[i].ID() < provs[j].ID() })
		for _, prov := range provs {
			imp, ok := prov.(source.PlaylistImporterProvider)
			if !ok || prov.Capabilities()&source.CapImportPlaylist == 0 {
				continue
			}
			res, ierr := imp.ImportPlaylist(ctx, rawIn)
			if ierr != nil || res == nil || len(res.Tracks) == 0 {
				continue
			}
			if res.Platform != "" {
				plat = res.Platform
			}
			sourceOrigin = res.SourceOrigin
			tracks := make([]ParsedTrack, 0, len(res.Tracks))
			for i, t := range res.Tracks {
				tracks = append(tracks, ParsedTrack{
					Index:      i + 1,
					ExternalID: t.ExternalID,
					Title:      t.Title,
					Artist:     t.Artist,
					Album:      t.Album,
					DurationMS: t.DurationMS,
					CoverURL:   t.CoverURL,
				})
			}
			parsed = &ParsedPlaylist{
				Name:     res.Name,
				CoverURL: res.CoverURL,
				Tracks:   tracks,
			}
			break
		}
	}
	if parsed == nil {
		parsed, err = ParsePlaylistRich(ctx, plat, req.Input)
		if err != nil {
			return nil, err
		}
	}
	name := strings.TrimSpace(req.PlaylistName)
	if name == "" {
		name = parsed.Name
	}
	userID := req.UserID
	if userID == "" {
		userID = repo.DefaultUserID
	}
	job := &domain.ImportJob{
		UserID:          userID,
		Platform:        plat,
		SourceURLOrName: name,
		SourceID:        req.SourceID,
		AutoCache:       req.AutoCache,
		Status:          "done",
		TotalCount:      len(parsed.Tracks),
		CreatedAt:       time.Now().UnixMilli(),
		FinishedAt:      time.Now().UnixMilli(),
	}
	if err := s.store.CreateImportJob(ctx, job); err != nil {
		return nil, err
	}
	pl, added, err := s.FastImportTracks(ctx, userID, plat, name, parsed.CoverURL, sourceOrigin, parsed.Tracks)
	if err != nil {
		job.Status = "failed"
		job.ErrorMsg = err.Error()
		_ = s.store.UpdateImportJob(ctx, job)
		return nil, err
	}
	job.TargetPlaylistID = pl.ID
	job.MatchedCount = added
	_ = s.store.UpdateImportJob(ctx, job)
	return job, nil
}

func (s *Service) SelectCandidate(ctx context.Context, jobID, itemID string, candidateIdx int, trackID string) (*domain.ImportItem, error) {
	return nil, errors.New("当前公开版本不支持上游候选重选")
}

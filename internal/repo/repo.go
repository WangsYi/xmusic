package repo

import (
	"context"
	"errors"
	"strings"

	"xmusic/internal/domain"
)

var ErrNotFound = errors.New("not found")

// DefaultUserID is used in single-user Phase 1 MVP mode.
const DefaultUserID = "default"

const (
	FavoritesPlaylistOrigin = "system:favorites"
	FavoritesPlaylistName   = "喜欢的歌曲"
	FavoritesPlaylistDesc   = "红心收藏的歌曲会自动同步到这里"
	CatalogIDPrefix         = "cat_"
)

func IsCatalogID(id string) bool {
	return strings.HasPrefix(id, CatalogIDPrefix)
}

type ListTracksFilter struct {
	UserID      string
	StarredOnly bool
	CachedOnly  bool
	Limit       int
	Offset      int
}

type LibraryBrowseFilter struct {
	UserID       string
	Scope        string
	Filter       string
	Artist       string
	ArtistPrefix string
	Language     string
	Genre        string
	Mood         string
	Scene        string
	Era          string
	Tag          string
	CollectionID string
	Query        string
	Sort         string
	Limit        int
	Offset       int
}

type Store interface {
	Close() error

	// Source accounts
	SaveSourceAccount(ctx context.Context, acc *domain.SourceAccount) error
	GetDefaultSourceAccount(ctx context.Context, sourceID string) (*domain.SourceAccount, error)
	DeleteSourceAccount(ctx context.Context, sourceID string) error

	// Collections
	UpsertCollection(ctx context.Context, col *domain.Collection) error
	GetCollection(ctx context.Context, id string) (*domain.Collection, error)
	GetCollectionByExternal(ctx context.Context, sourceID, externalID string) (*domain.Collection, error)
	ListCollections(ctx context.Context) ([]domain.Collection, error)
	DeleteCollection(ctx context.Context, id string) error

	// Media assets
	UpsertMediaAsset(ctx context.Context, asset *domain.MediaAsset) error
	GetMediaAsset(ctx context.Context, id string) (*domain.MediaAsset, error)
	GetMediaAssetByExternal(ctx context.Context, sourceID, externalID, subID string) (*domain.MediaAsset, error)
	ListAssetsByCollection(ctx context.Context, collectionID string) ([]domain.MediaAsset, error)
	UpdateAssetCache(ctx context.Context, assetID, tier, path string, sizeBytes int64) error
	TouchAssetAccess(ctx context.Context, assetID string, accessedAt int64) error

	// Tracks
	UpsertTrack(ctx context.Context, track *domain.Track) error
	// ReplaceAssetTracks replaces tracks for an asset. If any existing track is manually locked
	// and force is false, it skips replacement and returns replaced=false without error.
	ReplaceAssetTracks(ctx context.Context, assetID string, tracks []domain.Track, sources []domain.TrackSource, force bool) (replaced bool, err error)
	GetTrack(ctx context.Context, id string) (*domain.TrackView, error)
	GetTrackForUser(ctx context.Context, userID, id string) (*domain.TrackView, error)
	GetTrackByExternal(ctx context.Context, userID, sourceID, externalID string) (*domain.TrackView, error)
	ListTracks(ctx context.Context, filter ListTracksFilter) ([]domain.TrackView, error)
	CountTracks(ctx context.Context, filter ListTracksFilter) (int, error)
	GetLibraryFacets(ctx context.Context, userID, scope string) (*domain.LibraryFacets, error)
	BrowseLibrary(ctx context.Context, filter LibraryBrowseFilter) ([]domain.TrackView, int, error)
	ListTracksByCollection(ctx context.Context, collectionID string) ([]domain.TrackView, error)
	ListTracksByAsset(ctx context.Context, assetID string) ([]domain.TrackView, error)
	SearchTracks(ctx context.Context, query string, limit, offset int) ([]domain.TrackView, error)
	SearchTracksForUser(ctx context.Context, userID, query string, limit, offset int) ([]domain.TrackView, error)
	UpdateTrackSliceCache(ctx context.Context, trackID, tier, path string, sizeBytes int64) error
	UpdateTrackAudioMeta(ctx context.Context, trackID string, lufs, truePeak, replayGain float64) error
	SetTrackPinned(ctx context.Context, trackID string, pinned bool) error
	UpdateTrackWaveform(ctx context.Context, trackID, waveformJSON string) error
	UpdateTrackArchive(ctx context.Context, trackID, archivePath string, sizeBytes int64) error
	ListTracksNeedingCover(ctx context.Context, limit int) ([]domain.Track, error)
	ListTracksNeedingCoverRetry(ctx context.Context, limit int) ([]domain.Track, error)
	UpdateTrackCover(ctx context.Context, trackID, coverURL string, scrapedAt int64) error
	UpdateTrackMetadata(ctx context.Context, trackID, title, artist, album, coverURL string) error
	UpdateTrackAIEnrich(ctx context.Context, trackID, aiSummary, aiVersionTag string, cleanedAt, taggedAt int64) error
	SwapTrackArtistTitle(ctx context.Context, trackID string) error
	UpsertTrackEmbedding(ctx context.Context, emb *domain.TrackEmbedding) error
	ListTrackEmbeddings(ctx context.Context, model string, dim int) ([]domain.TrackEmbedding, error)
	ForEachTrackEmbedding(ctx context.Context, model string, dim int, fn func(trackID, docHash string, vectorBlob []byte) error) error
	GetAIStats(ctx context.Context, model string, dim int) (*domain.AIEmbeddingStats, error)
	DeleteTrackEmbeddingsNotMatching(ctx context.Context, model string, dim int) (int64, error)
	TouchTrackAccess(ctx context.Context, trackID string, accessedAt int64) error
	DeleteTrack(ctx context.Context, trackID string) error

	// Source plugins
	UpsertSourcePlugin(ctx context.Context, p *domain.SourcePlugin) error
	GetSourcePlugin(ctx context.Context, id string) (*domain.SourcePlugin, error)
	ListSourcePlugins(ctx context.Context) ([]domain.SourcePlugin, error)
	SetSourcePluginEnabled(ctx context.Context, id string, enabled bool) error
	DeleteSourcePlugin(ctx context.Context, id string) error

	// Lyrics
	SaveLyrics(ctx context.Context, l *domain.LyricRecord) error
	GetSelectedLyrics(ctx context.Context, trackID string) (*domain.LyricRecord, error)
	UpdateLyricsOffset(ctx context.Context, trackID string, offsetMS int) error

	// Track sources
	UpsertTrackSource(ctx context.Context, src *domain.TrackSource) error
	ListTrackSources(ctx context.Context, trackID string) ([]domain.TrackSource, error)
	UpdateTrackSourceHealth(ctx context.Context, sourceRowID string, healthScore float64, failCount int, lastErr string) error

	// Playlists
	EnsureFavoritesPlaylist(ctx context.Context, userID string) (*domain.Playlist, error)
	CreatePlaylist(ctx context.Context, pl *domain.Playlist) error
	GetPlaylist(ctx context.Context, id string) (*domain.Playlist, error)
	FindUserPlaylistByOrigin(ctx context.Context, userID, sourceOrigin string) (*domain.Playlist, error)
	ListPlaylists(ctx context.Context, userID string) ([]domain.Playlist, error)
	UpdatePlaylist(ctx context.Context, pl *domain.Playlist) error
	DeletePlaylist(ctx context.Context, id string) error
	AddPlaylistTrack(ctx context.Context, playlistID, trackID string) error
	AddPlaylistTracksBulk(ctx context.Context, playlistID string, trackIDs []string) (int, error)
	RemovePlaylistTrack(ctx context.Context, playlistID, trackID string) error
	ListPlaylistTracks(ctx context.Context, playlistID string) ([]domain.TrackView, error)
	ListPlaylistTracksForUser(ctx context.Context, userID, playlistID string) ([]domain.TrackView, error)

	// User track states & events
	SetTrackStarred(ctx context.Context, userID, trackID string, starred bool) error
	SetTrackDisliked(ctx context.Context, userID, trackID string, disliked bool) error
	SetTrackRating(ctx context.Context, userID, trackID string, rating int) error
	GetTrackState(ctx context.Context, userID, trackID string) (*domain.UserTrackState, error)
	ListStarredTracks(ctx context.Context, userID string) ([]domain.TrackView, error)
	RecordPlayEvent(ctx context.Context, ev *domain.PlayEvent) error
	ListRecentPlayEvents(ctx context.Context, userID string, limit int) ([]domain.PlayEvent, error)

	// Taxonomy & tags
	UpdateTrackTaxonomy(ctx context.Context, trackID, genre, mood, scene, language, era string) error
	UpsertTag(ctx context.Context, tag *domain.Tag) error
	ListTags(ctx context.Context) ([]domain.Tag, error)
	DeleteTag(ctx context.Context, id string) error
	AddTrackTag(ctx context.Context, trackID, tagID, source string, weight float64) error
	RemoveTrackTag(ctx context.Context, trackID, tagID string) error
	ListTrackTags(ctx context.Context, trackID string) ([]domain.Tag, error)

	// Playlist imports
	CreateImportJob(ctx context.Context, job *domain.ImportJob) error
	GetImportJob(ctx context.Context, id string) (*domain.ImportJob, error)
	ListImportJobs(ctx context.Context, userID string) ([]domain.ImportJob, error)
	UpdateImportJob(ctx context.Context, job *domain.ImportJob) error
	InsertImportItems(ctx context.Context, items []domain.ImportItem) error
	ListImportItems(ctx context.Context, jobID string) ([]domain.ImportItem, error)
	GetImportItem(ctx context.Context, id string) (*domain.ImportItem, error)
	UpdateImportItem(ctx context.Context, item *domain.ImportItem) error

	// Admin & multi-user
	EnsureDefaultAdminUser(ctx context.Context, username, subsonicPassword string) error
	CreateUser(ctx context.Context, u *domain.User) error
	ListUsers(ctx context.Context) ([]domain.User, error)
	GetUserByID(ctx context.Context, id string) (*domain.User, error)
	GetUserByUsername(ctx context.Context, username string) (*domain.User, error)
	UpgradeGuestUser(ctx context.Context, userID, username, passwordHash, subsonicPassword string) error
	MergeGuestUser(ctx context.Context, guestID, targetUserID string) error
	SetUserEnabled(ctx context.Context, id string, enabled bool) error
	DeleteUser(ctx context.Context, id string) error
	ListAdminUserSummaries(ctx context.Context) ([]domain.AdminUserSummary, error)
	ListRecentUserActivity(ctx context.Context, userID, kind string, limit int) ([]domain.UserActivityItem, error)
	InsertStreamPlayActivity(ctx context.Context, userID, trackID, clientType string) error
	ListCacheJobs(ctx context.Context, limit int) ([]domain.CacheJob, error)
	RetryFailedCacheJobs(ctx context.Context) (int64, error)
	ClearCompletedCacheJobs(ctx context.Context) (int64, error)
	GetLibraryCounts(ctx context.Context) (*domain.LibraryCounts, error)

	// Cache stats, eviction & jobs
	GetCacheStats(ctx context.Context, policy string, maxL2MB int64) (*domain.CacheStats, error)
	ListEvictableSlices(ctx context.Context, limit int) ([]domain.Track, error)
	ListEvictableAssets(ctx context.Context, limit int) ([]domain.MediaAsset, error)
	ClearSliceCache(ctx context.Context, trackID string) error
	ClearAssetCache(ctx context.Context, assetID string) error
	EnqueueCacheJob(ctx context.Context, job *domain.CacheJob) error
	ClaimNextCacheJob(ctx context.Context, now int64) (*domain.CacheJob, error)
	UpdateCacheJob(ctx context.Context, id, status string, progressPct, attempts int, nextRetryAt int64, lastErr string) error

	// Platform charts
	UpsertPlatformChart(ctx context.Context, chart *domain.PlatformChart) error
	GetPlatformChart(ctx context.Context, chartID string) (*domain.PlatformChart, error)
	ListPlatformCharts(ctx context.Context) ([]domain.PlatformChart, error)
	ReplacePlatformChartItems(ctx context.Context, chartID string, items []domain.PlatformChartItem) error
	ListPlatformChartItems(ctx context.Context, chartID string) ([]domain.PlatformChartItem, error)
	GetPlatformChartItem(ctx context.Context, itemID string) (*domain.PlatformChartItem, error)
	LinkChartItemTrack(ctx context.Context, itemID, trackID string) error
	SetPlatformChartError(ctx context.Context, chartID, lastErr string) error

	// Discovery catalog
	UpsertCatalogSongs(ctx context.Context, songs []domain.CatalogSong) (added int, updated int, err error)
	UpsertCatalogSongsReturningIDs(ctx context.Context, songs []domain.CatalogSong) ([]string, error)
	GetCatalogSong(ctx context.Context, id string) (*domain.CatalogSong, error)
	ListCatalogCandidates(ctx context.Context, userID string, limit int) ([]domain.CatalogSong, error)
	LinkCatalogSongTrack(ctx context.Context, catalogID, trackID string) error
	MarkCatalogSongFailed(ctx context.Context, catalogID string) error
	SetCatalogDisliked(ctx context.Context, userID, catalogID string, disliked bool) error
	ReconcileCatalogLinks(ctx context.Context) (int, error)
	GetCatalogStats(ctx context.Context) (*domain.CatalogStats, error)
	ListCatalogSongsForEnrich(ctx context.Context, untaggedOnly bool, limit int) ([]domain.CatalogSong, error)
	ListCatalogSongsNeedingVector(ctx context.Context, model string, dim int, limit int) ([]domain.CatalogSong, error)
	UpdateCatalogSongLyrics(ctx context.Context, catalogID, lyricsSnippet string) error
	UpdateCatalogSongAI(ctx context.Context, catalogID, genre, mood, scene, language, era string, tags []string, summary string, taggedAt int64) error
	UpsertCatalogEmbedding(ctx context.Context, emb *domain.CatalogEmbedding) error
	ListCatalogEmbeddings(ctx context.Context, model string, dim int) ([]domain.CatalogEmbedding, error)
	ForEachCatalogEmbedding(ctx context.Context, model string, dim int, fn func(catalogID, docHash string, vectorBlob []byte) error) error
	DeleteCatalogEmbeddingsNotMatching(ctx context.Context, model string, dim int) (int64, error)

	// App settings
	GetAppSetting(ctx context.Context, key string) (string, error)
	SetAppSetting(ctx context.Context, key, value string) error
}

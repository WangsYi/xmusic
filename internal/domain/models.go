package domain

type SourceAccount struct {
	ID             string `json:"id"`
	UserID         string `json:"user_id"`
	SourceID       string `json:"source_id"`
	Label          string `json:"label"`
	CredentialsEnc string `json:"-"`
	IsDefault      bool   `json:"is_default"`
	Status         string `json:"status"`
	ExpiresAt      int64  `json:"expires_at"`
	UpdatedAt      int64  `json:"updated_at"`
}

type Collection struct {
	ID           string `json:"id"`
	SourceID     string `json:"source_id"`
	ExternalID   string `json:"external_id"`
	Kind         string `json:"kind"` // single | multi_p | season | series | fav | compilation
	Title        string `json:"title"`
	CoverURL     string `json:"cover_url"`
	Description  string `json:"description"`
	UploaderName string `json:"uploader_name"`
	UploaderID   string `json:"uploader_id"`
	TrackCount   int    `json:"track_count"`
	SyncEnabled  bool   `json:"sync_enabled"`
	LastSyncedAt int64  `json:"last_synced_at"`
	CreatedAt    int64  `json:"created_at"`
}

type MediaAsset struct {
	ID              string  `json:"id"`
	CollectionID    string  `json:"collection_id"`
	SourceID        string  `json:"source_id"`
	ExternalID      string  `json:"external_id"`
	SubID           string  `json:"sub_id"`
	Title           string  `json:"title"`
	DurationMS      int64   `json:"duration_ms"`
	CoverURL        string  `json:"cover_url"`
	Description     string  `json:"description"`
	ParseMethod     string  `json:"parse_method"` // single | view_points | desc | comment | manual
	ParseConfidence float64 `json:"parse_confidence"`
	RawEvidenceJSON string  `json:"raw_evidence_json,omitempty"`
	CacheTier       string  `json:"cache_tier"` // none | l2 | l3
	CachePath       string  `json:"-"`
	CacheSizeBytes  int64   `json:"cache_size_bytes"`
	LastAccessedAt  int64   `json:"last_accessed_at"`
	CreatedAt       int64   `json:"created_at"`
}

type Track struct {
	ID             string   `json:"id"`
	AssetID        string   `json:"asset_id"`
	CollectionID   string   `json:"collection_id"`
	TrackNo        int      `json:"track_no"`
	Title          string   `json:"title"`
	Artist         string   `json:"artist"`
	Album          string   `json:"album"`
	DurationMS     int64    `json:"duration_ms"`
	StartMS        int64    `json:"start_ms"`
	EndMS          int64    `json:"end_ms"`
	IsVirtualSlice bool     `json:"is_virtual_slice"`
	IsManualLocked bool     `json:"is_manual_locked"`
	Genre          string   `json:"genre"`
	Mood           string   `json:"mood"`
	Scene          string   `json:"scene"`
	Language       string   `json:"language"`
	Era            string   `json:"era"`
	LoudnessLUFS   *float64 `json:"loudness_lufs,omitempty"`
	TruePeakDB     *float64 `json:"true_peak_db,omitempty"`
	ReplayGainDB   *float64 `json:"replaygain_db,omitempty"`
	SliceCacheTier string   `json:"slice_cache_tier"` // none | l2 | l3
	SliceCachePath string   `json:"-"`
	SliceSizeBytes int64    `json:"slice_size_bytes"`
	IsPinned       bool     `json:"is_pinned"`
	CoverURL       string   `json:"cover_url"`
	CoverScrapedAt int64    `json:"cover_scraped_at,omitempty"`
	AISummary      string   `json:"ai_summary,omitempty"`
	AIVersionTag   string   `json:"ai_version_tag,omitempty"`
	AICleanedAt    int64    `json:"ai_cleaned_at,omitempty"`
	AITaggedAt     int64    `json:"ai_tagged_at,omitempty"`
	WaveformJSON   string   `json:"waveform_json,omitempty"`
	LastAccessedAt int64    `json:"last_accessed_at"`
	CreatedAt      int64    `json:"created_at"`
	UpdatedAt      int64    `json:"updated_at"`
}

// TrackView is Track enriched with collection, source, cache, and user state for API responses.
type TrackView struct {
	Track
	CollectionTitle string  `json:"collection_title"`
	CollectionKind  string  `json:"collection_kind"`
	PrimarySourceID string  `json:"primary_source_id"`
	ExternalID      string  `json:"external_id"`
	SubID           string  `json:"sub_id"`
	Cached          bool    `json:"cached"`
	AssetCached     bool    `json:"asset_cached"`
	IsStarred       bool    `json:"is_starred"`
	IsDisliked      bool    `json:"is_disliked"`
	Rating          int     `json:"rating"`
	PlayCount       int     `json:"play_count"`
	SkipCount       int     `json:"skip_count"`
	AffinityScore   float64 `json:"affinity_score"`
	LastPlayedAt    int64   `json:"last_played_at"`
	Tags            []Tag   `json:"tags,omitempty"`
}

type TrackSource struct {
	ID               string  `json:"id"`
	TrackID          string  `json:"track_id"`
	SourceID         string  `json:"source_id"`
	ExternalID       string  `json:"external_id"`
	SubID            string  `json:"sub_id"`
	SourceTitle      string  `json:"source_title"`
	SourceDurationMS int64   `json:"source_duration_ms"`
	ExtraJSON        string  `json:"extra_json,omitempty"`
	Priority         int     `json:"priority"`
	QualityScore     int     `json:"quality_score"`
	HealthScore      float64 `json:"health_score"`
	FailCount        int     `json:"fail_count"`
	LastError        string  `json:"last_error,omitempty"`
	LastCheckedAt    int64   `json:"last_checked_at"`
}

type Playlist struct {
	ID             string `json:"id"`
	UserID         string `json:"user_id"`
	Name           string `json:"name"`
	Description    string `json:"description"`
	CoverURL       string `json:"cover_url"`
	Kind           string `json:"kind"` // normal | smart | imported
	SmartRulesJSON string `json:"smart_rules_json,omitempty"`
	SourceOrigin   string `json:"source_origin,omitempty"`
	CachePolicy    string `json:"cache_policy"`
	IsPinned       bool   `json:"is_pinned"`
	IsPublic       bool   `json:"is_public"`
	IsOwner        bool   `json:"is_owner"`
	TrackCount     int    `json:"track_count"`
	CreatedAt      int64   `json:"created_at"`
	UpdatedAt      int64   `json:"updated_at"`
}

type TrackEmbedding struct {
	TrackID    string `json:"track_id"`
	Model      string `json:"model"`
	Dim        int    `json:"dim"`
	DocHash    string `json:"doc_hash"`
	DocText    string `json:"doc_text"`
	VectorBlob []byte `json:"-"`
	UpdatedAt  int64  `json:"updated_at"`
}

type AIEmbeddingStats struct {
	Model         string `json:"model"`
	Dim           int    `json:"dim"`
	TotalTracks   int    `json:"total_tracks"`
	IndexedTracks int    `json:"indexed_tracks"`
	CleanedTracks int    `json:"cleaned_tracks"`
	TaggedTracks  int    `json:"tagged_tracks"`
}

type UserTrackState struct {
	UserID        string  `json:"user_id"`
	TrackID       string  `json:"track_id"`
	IsStarred     bool    `json:"is_starred"`
	IsDisliked    bool    `json:"is_disliked"`
	Rating        int     `json:"rating"`
	PlayCount     int     `json:"play_count"`
	SkipCount     int     `json:"skip_count"`
	TotalPlayedMS int64   `json:"total_played_ms"`
	AffinityScore float64 `json:"affinity_score"`
	LastPlayedAt  int64   `json:"last_played_at"`
	UpdatedAt     int64   `json:"updated_at"`
}

type PlayEvent struct {
	ID              string  `json:"id"`
	UserID          string  `json:"user_id"`
	TrackID         string  `json:"track_id"`
	StartedAt       int64   `json:"started_at"`
	PlayedMS        int64   `json:"played_ms"`
	CompletionRatio float64 `json:"completion_ratio"`
	EndReason       string  `json:"end_reason"` // completed | repeat | early_skip | mid_skip | pause_exit
	ModeContext     string  `json:"mode_context"`
	HourOfDay       int     `json:"hour_of_day"`
	Weekday         int     `json:"weekday"`
	ClientType      string  `json:"client_type"`
}

type CacheJob struct {
	ID          string `json:"id"`
	AssetID     string `json:"asset_id"`
	TrackID     string `json:"track_id"`
	TargetTier  string `json:"target_tier"`
	Priority    int    `json:"priority"`
	QualityPref string `json:"quality_pref"`
	Status      string `json:"status"` // queued | running | paused | done | failed
	ProgressPct int    `json:"progress_pct"`
	Attempts    int    `json:"attempts"`
	NextRetryAt int64  `json:"next_retry_at"`
	LastError   string `json:"last_error"`
	CreatedAt   int64  `json:"created_at"`
	UpdatedAt   int64  `json:"updated_at"`
}

type TimelineSegment struct {
	TrackNo int    `json:"track_no"`
	Title   string `json:"title"`
	Artist  string `json:"artist"`
	StartMS int64  `json:"start_ms"`
	EndMS   int64  `json:"end_ms"`
}

type CollectionDetail struct {
	Collection Collection   `json:"collection"`
	Assets     []MediaAsset `json:"assets"`
	Tracks     []TrackView  `json:"tracks"`
}

type CacheStats struct {
	Policy      string `json:"policy"`
	MaxL2MB     int64  `json:"max_l2_mb"`
	AssetCount  int    `json:"asset_count"`
	AssetBytes  int64  `json:"asset_bytes"`
	SliceCount  int    `json:"slice_count"`
	SliceBytes  int64  `json:"slice_bytes"`
	TotalBytes  int64  `json:"total_bytes"`
	PinnedCount int    `json:"pinned_count"`
	QueuedJobs  int    `json:"queued_jobs"`
	RunningJobs int    `json:"running_jobs"`
	FailedJobs  int    `json:"failed_jobs"`
}

type SourcePlugin struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Kind         string `json:"kind"` // native | js
	Version      string `json:"version"`
	Author       string `json:"author"`
	Enabled      bool   `json:"enabled"`
	FilePath     string `json:"-"`
	SHA256       string `json:"sha256,omitempty"`
	Capabilities uint64 `json:"capabilities"`
	UpdatedAt    int64  `json:"updated_at"`
}

type LyricRecord struct {
	ID          string `json:"id"`
	TrackID     string `json:"track_id"`
	Provider    string `json:"provider"`
	Format      string `json:"format"` // lrc | txt
	Content     string `json:"content"`
	Translation string `json:"translation"`
	Romaji      string `json:"romaji"`
	OffsetMS    int    `json:"offset_ms"`
	IsSelected  bool   `json:"is_selected"`
	UpdatedAt   int64  `json:"updated_at"`
}

type Tag struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Category string `json:"category"` // genre | mood | scene | language | era | custom
	Color    string `json:"color"`
	Source   string `json:"source,omitempty"`
}

type SmartRule struct {
	Field string `json:"field"`
	Op    string `json:"op"` // eq | neq | in | contains | gte | lte
	Value any    `json:"value"`
}

type SmartPlaylistRules struct {
	Match string      `json:"match"` // all | any
	Rules []SmartRule `json:"rules"`
	Sort  string      `json:"sort"` // affinity_desc | play_count_desc | recent_desc | random
	Limit int         `json:"limit"`
}

type ImportJob struct {
	ID               string `json:"id"`
	UserID           string `json:"user_id"`
	Platform         string `json:"platform"` // text | csv | m3u | json | netease | qq | bilibili
	SourceURLOrName  string `json:"source_url_or_name"`
	TargetPlaylistID string `json:"target_playlist_id"`
	SourceID         string `json:"source_id"`
	AutoCache        bool   `json:"auto_cache"`
	Status           string `json:"status"` // pending | matching | done | paused | failed
	TotalCount       int    `json:"total_count"`
	MatchedCount     int    `json:"matched_count"`
	ReviewCount      int    `json:"review_count"`
	UnmatchedCount   int    `json:"unmatched_count"`
	ErrorMsg         string `json:"error_msg,omitempty"`
	CreatedAt        int64  `json:"created_at"`
	FinishedAt       int64  `json:"finished_at"`
}

type ImportCandidate struct {
	SourceID      string  `json:"source_id"`
	ExternalID    string  `json:"external_id"`
	Title         string  `json:"title"`
	Artist        string  `json:"artist"`
	CoverURL      string  `json:"cover_url"`
	DurationMS    int64   `json:"duration_ms"`
	Score         float64 `json:"score"`
	LocalTrackID  string  `json:"local_track_id,omitempty"`
	IsLocal       bool    `json:"is_local,omitempty"`
	ScoreDetail   string  `json:"score_detail,omitempty"`
}

type ImportItem struct {
	ID              string            `json:"id"`
	JobID           string            `json:"job_id"`
	OrderIndex      int               `json:"order_index"`
	RawTitle        string            `json:"raw_title"`
	RawArtist       string            `json:"raw_artist"`
	RawAlbum        string            `json:"raw_album"`
	RawDurationMS   int64             `json:"raw_duration_ms"`
	Status          string            `json:"status"` // pending | auto_matched | review | manual_matched | unmatched | skipped
	BestScore       float64           `json:"best_score"`
	SelectedTrackID string            `json:"selected_track_id"`
	CandidatesJSON  string            `json:"-"`
	Candidates      []ImportCandidate `json:"candidates"`
	UpdatedAt       int64             `json:"updated_at"`
}

type ImportJobDetail struct {
	Job   ImportJob    `json:"job"`
	Items []ImportItem `json:"items"`
}

type RecommendRequest struct {
	Mode        string   `json:"mode"` // default | daily | familiar | discovery | scene | similar | recent_loved
	Vibe        string   `json:"vibe"`
	SeedTrackID string   `json:"seed_track_id"`
	Limit       int      `json:"limit"`
	UserID      string   `json:"user_id"`
	ExcludeIDs  []string `json:"exclude_ids,omitempty"`
	Refresh     bool     `json:"refresh,omitempty"`
}

type RecommendedTrack struct {
	TrackView
	Score  float64 `json:"score"`
	Reason string  `json:"reason"`
}

type RecommendResult struct {
	Mode   string             `json:"mode"`
	Vibe   string             `json:"vibe,omitempty"`
	Tracks []RecommendedTrack `json:"tracks"`
}

type User struct {
	ID               string `json:"id"`
	Username         string `json:"username"`
	PasswordHash     string `json:"-"`
	SubsonicPassword string `json:"subsonic_password"`
	Role             string `json:"role"` // admin | user | guest
	IsGuest          bool   `json:"is_guest"`
	Enabled          bool   `json:"enabled"`
	CreatedAt        int64  `json:"created_at"`
}

type AdminUserSummary struct {
	User
	LastActiveAt    int64  `json:"last_active_at"`
	PlayCount       int    `json:"play_count"`
	StarredCount    int    `json:"starred_count"`
	PlaylistCount   int    `json:"playlist_count"`
	ImportCount     int    `json:"import_count"`
	LastTrackTitle  string `json:"last_track_title,omitempty"`
	LastTrackArtist string `json:"last_track_artist,omitempty"`
	LastClient      string `json:"last_client,omitempty"`
}

type UserActivityItem struct {
	ID         string `json:"id"`
	UserID     string `json:"user_id"`
	Username   string `json:"username"`
	UserRole   string `json:"user_role"`
	Kind       string `json:"kind"` // play | star | playlist | import
	Title      string `json:"title"`
	Subtitle   string `json:"subtitle,omitempty"`
	Detail     string `json:"detail,omitempty"`
	ClientType string `json:"client_type,omitempty"`
	Timestamp  int64  `json:"timestamp"`
}

type LibraryCounts struct {
	Tracks        int `json:"tracks"`
	VirtualSlices int `json:"virtual_slices"`
	Collections   int `json:"collections"`
	Playlists     int `json:"playlists"`
	Tags          int `json:"tags"`
	Users         int `json:"users"`
	Imports       int `json:"imports"`
	PlayEvents24h int `json:"play_events_24h"`
}

type PlatformChart struct {
	ID          string `json:"id"`
	Platform    string `json:"platform"` // netease | qq | apple | bilibili
	Name        string `json:"name"`
	Description string `json:"description"`
	CoverURL    string `json:"cover_url"`
	TrackCount  int    `json:"track_count"`
	UpdatedAt   int64  `json:"updated_at"`
	LastError   string `json:"last_error,omitempty"`
}

type PlatformChartItem struct {
	ID             string `json:"id"`
	ChartID        string `json:"chart_id"`
	RankNo         int    `json:"rank_no"`
	Title          string `json:"title"`
	Artist         string `json:"artist"`
	Album          string `json:"album"`
	DurationMS     int64  `json:"duration_ms"`
	CoverURL       string `json:"cover_url"`
	MatchedTrackID string `json:"matched_track_id,omitempty"`
}

type PlatformChartDetail struct {
	Chart PlatformChart       `json:"chart"`
	Items []PlatformChartItem `json:"items"`
}

type CatalogSong struct {
	ID             string   `json:"id"` // prefixed "cat_"
	DedupKey       string   `json:"dedup_key"`
	SourcePlatform string   `json:"source_platform"`
	ExternalID     string   `json:"external_id,omitempty"`
	Title          string   `json:"title"`
	Artist         string   `json:"artist"`
	Album          string   `json:"album"`
	DurationMS     int64    `json:"duration_ms"`
	CoverURL       string   `json:"cover_url"`
	Genre          string   `json:"genre"`
	Mood           string   `json:"mood"`
	Scene          string   `json:"scene"`
	Language       string   `json:"language"`
	Era            string   `json:"era"`
	Tags           []string `json:"tags,omitempty"`
	LyricsSnippet  string   `json:"lyrics_snippet,omitempty"`
	AISummary      string   `json:"ai_summary,omitempty"`
	AITaggedAt     int64    `json:"ai_tagged_at,omitempty"`
	Popularity     float64  `json:"popularity"`
	MatchedTrackID string   `json:"matched_track_id,omitempty"`
	FailCount      int      `json:"fail_count"`
	LastFailedAt   int64    `json:"last_failed_at"`
	DiscoveredAt   int64    `json:"discovered_at"`
	UpdatedAt      int64    `json:"updated_at"`
}

type CatalogStats struct {
	TotalSongs        int            `json:"total_songs"`
	MaterializedSongs int            `json:"materialized_songs"`
	UnlinkedSongs     int            `json:"unlinked_songs"`
	FailedSongs       int            `json:"failed_songs"`
	LyricsCount       int            `json:"lyrics_count"`
	AITaggedSongs     int            `json:"ai_tagged_songs"`
	IndexedSongs      int            `json:"indexed_songs"`
	ByGenre           map[string]int `json:"by_genre,omitempty"`
	ByLanguage        map[string]int `json:"by_language,omitempty"`
}

type CatalogEmbedding struct {
	CatalogID  string `json:"catalog_id"`
	Model      string `json:"model"`
	Dim        int    `json:"dim"`
	DocHash    string `json:"doc_hash"`
	DocText    string `json:"doc_text"`
	VectorBlob []byte `json:"-"`
	UpdatedAt  int64  `json:"updated_at"`
}

type LibraryFacetItem struct {
	Name     string `json:"name"`
	Count    int    `json:"count"`
	CoverURL string `json:"cover_url,omitempty"`
	Initial  string `json:"initial,omitempty"`
	ID       string `json:"id,omitempty"`
	Source   string `json:"source,omitempty"`
}

type LibraryTotals struct {
	All     int `json:"all"`
	Local   int `json:"local"`
	Catalog int `json:"catalog"`
	Starred int `json:"starred"`
	Cached  int `json:"cached"`
}

type LibraryFacets struct {
	Scope       string             `json:"scope"`
	Totals      LibraryTotals      `json:"totals"`
	Artists     []LibraryFacetItem `json:"artists"`
	Languages   []LibraryFacetItem `json:"languages"`
	Genres      []LibraryFacetItem `json:"genres"`
	Moods       []LibraryFacetItem `json:"moods"`
	Scenes      []LibraryFacetItem `json:"scenes"`
	Eras        []LibraryFacetItem `json:"eras"`
	Tags        []LibraryFacetItem `json:"tags"`
	Collections []LibraryFacetItem `json:"collections"`
}

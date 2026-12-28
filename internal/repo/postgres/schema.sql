-- XMusic Tier 2 PostgreSQL 16+ Schema (with pg_trgm & pgvector for large-scale RAG)
CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE EXTENSION IF NOT EXISTS vector;

CREATE TABLE IF NOT EXISTS users (
	id TEXT PRIMARY KEY,
	username TEXT UNIQUE NOT NULL,
	password_hash TEXT NOT NULL,
	subsonic_token_salt TEXT NOT NULL DEFAULT '',
	role TEXT NOT NULL DEFAULT 'user',
	prefs_json JSONB NOT NULL DEFAULT '{}'::jsonb,
	created_at BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS source_plugins (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	kind TEXT NOT NULL DEFAULT 'js',
	version TEXT NOT NULL DEFAULT '1.0.0',
	author TEXT NOT NULL DEFAULT '',
	enabled BOOLEAN NOT NULL DEFAULT TRUE,
	file_path TEXT NOT NULL DEFAULT '',
	sha256 TEXT NOT NULL DEFAULT '',
	capabilities BIGINT NOT NULL DEFAULT 0,
	updated_at BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS source_accounts (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL DEFAULT 'default',
	source_id TEXT NOT NULL,
	label TEXT NOT NULL DEFAULT '',
	credentials_enc TEXT NOT NULL,
	is_default BOOLEAN NOT NULL DEFAULT TRUE,
	status TEXT NOT NULL DEFAULT 'active',
	expires_at BIGINT NOT NULL DEFAULT 0,
	updated_at BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS collections (
	id TEXT PRIMARY KEY,
	source_id TEXT NOT NULL,
	external_id TEXT NOT NULL,
	kind TEXT NOT NULL DEFAULT 'single',
	title TEXT NOT NULL,
	cover_url TEXT NOT NULL DEFAULT '',
	description TEXT NOT NULL DEFAULT '',
	uploader_name TEXT NOT NULL DEFAULT '',
	uploader_id TEXT NOT NULL DEFAULT '',
	track_count INT NOT NULL DEFAULT 0,
	sync_enabled BOOLEAN NOT NULL DEFAULT FALSE,
	last_synced_at BIGINT NOT NULL DEFAULT 0,
	created_at BIGINT NOT NULL,
	UNIQUE(source_id, external_id)
);

CREATE TABLE IF NOT EXISTS media_assets (
	id TEXT PRIMARY KEY,
	collection_id TEXT NOT NULL REFERENCES collections(id) ON DELETE CASCADE,
	source_id TEXT NOT NULL,
	external_id TEXT NOT NULL,
	sub_id TEXT NOT NULL DEFAULT '',
	title TEXT NOT NULL,
	duration_ms BIGINT NOT NULL DEFAULT 0,
	cover_url TEXT NOT NULL DEFAULT '',
	description TEXT NOT NULL DEFAULT '',
	parse_method TEXT NOT NULL DEFAULT 'single',
	parse_confidence DOUBLE PRECISION NOT NULL DEFAULT 1.0,
	raw_evidence_json JSONB NOT NULL DEFAULT '{}'::jsonb,
	cache_tier TEXT NOT NULL DEFAULT 'none',
	cache_path TEXT NOT NULL DEFAULT '',
	cache_size_bytes BIGINT NOT NULL DEFAULT 0,
	last_accessed_at BIGINT NOT NULL DEFAULT 0,
	created_at BIGINT NOT NULL,
	UNIQUE(source_id, external_id, sub_id)
);

CREATE TABLE IF NOT EXISTS tracks (
	id TEXT PRIMARY KEY,
	asset_id TEXT NOT NULL REFERENCES media_assets(id) ON DELETE CASCADE,
	collection_id TEXT NOT NULL REFERENCES collections(id) ON DELETE CASCADE,
	track_no INT NOT NULL DEFAULT 1,
	title TEXT NOT NULL,
	artist TEXT NOT NULL DEFAULT '',
	album TEXT NOT NULL DEFAULT '',
	duration_ms BIGINT NOT NULL DEFAULT 0,
	start_ms BIGINT NOT NULL DEFAULT 0,
	end_ms BIGINT NOT NULL DEFAULT 0,
	is_virtual_slice BOOLEAN NOT NULL DEFAULT FALSE,
	is_manual_locked BOOLEAN NOT NULL DEFAULT FALSE,
	genre TEXT NOT NULL DEFAULT '',
	mood TEXT NOT NULL DEFAULT '',
	scene TEXT NOT NULL DEFAULT '',
	language TEXT NOT NULL DEFAULT '',
	era TEXT NOT NULL DEFAULT '',
	loudness_lufs DOUBLE PRECISION,
	true_peak_db DOUBLE PRECISION,
	replaygain_db DOUBLE PRECISION,
	slice_cache_tier TEXT NOT NULL DEFAULT 'none',
	slice_cache_path TEXT NOT NULL DEFAULT '',
	slice_size_bytes BIGINT NOT NULL DEFAULT 0,
	is_pinned BOOLEAN NOT NULL DEFAULT FALSE,
	cover_url TEXT NOT NULL DEFAULT '',
	waveform_json JSONB NOT NULL DEFAULT '[]'::jsonb,
	summary_text TEXT NOT NULL DEFAULT '',
	last_accessed_at BIGINT NOT NULL DEFAULT 0,
	created_at BIGINT NOT NULL,
	updated_at BIGINT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_tracks_title_trgm ON tracks USING GIN (title gin_trgm_ops);
CREATE INDEX IF NOT EXISTS idx_tracks_artist_trgm ON tracks USING GIN (artist gin_trgm_ops);
CREATE INDEX IF NOT EXISTS idx_tracks_taxonomy ON tracks(genre, mood, scene, language);

CREATE TABLE IF NOT EXISTS track_sources (
	id TEXT PRIMARY KEY,
	track_id TEXT NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
	source_id TEXT NOT NULL,
	external_id TEXT NOT NULL,
	sub_id TEXT NOT NULL DEFAULT '',
	source_title TEXT NOT NULL DEFAULT '',
	source_duration_ms BIGINT NOT NULL DEFAULT 0,
	extra_json JSONB NOT NULL DEFAULT '{}'::jsonb,
	priority INT NOT NULL DEFAULT 100,
	quality_score INT NOT NULL DEFAULT 100,
	health_score DOUBLE PRECISION NOT NULL DEFAULT 1.0,
	fail_count INT NOT NULL DEFAULT 0,
	last_error TEXT NOT NULL DEFAULT '',
	last_checked_at BIGINT NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS lyrics (
	id TEXT PRIMARY KEY,
	track_id TEXT NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
	provider TEXT NOT NULL,
	format TEXT NOT NULL DEFAULT 'lrc',
	content TEXT NOT NULL,
	translation TEXT NOT NULL DEFAULT '',
	romaji TEXT NOT NULL DEFAULT '',
	offset_ms INT NOT NULL DEFAULT 0,
	is_selected BOOLEAN NOT NULL DEFAULT TRUE,
	updated_at BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS tags (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	category TEXT NOT NULL DEFAULT 'custom',
	color TEXT NOT NULL DEFAULT '',
	UNIQUE(name, category)
);

CREATE TABLE IF NOT EXISTS track_tags (
	track_id TEXT NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
	tag_id TEXT NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
	source TEXT NOT NULL DEFAULT 'user',
	weight DOUBLE PRECISION NOT NULL DEFAULT 1.0,
	created_at BIGINT NOT NULL,
	PRIMARY KEY(track_id, tag_id, source)
);

CREATE TABLE IF NOT EXISTS playlists (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	cover_url TEXT NOT NULL DEFAULT '',
	kind TEXT NOT NULL DEFAULT 'normal',
	smart_rules_json JSONB NOT NULL DEFAULT '{}'::jsonb,
	source_origin TEXT NOT NULL DEFAULT '',
	cache_policy TEXT NOT NULL DEFAULT 'inherit',
	is_pinned BOOLEAN NOT NULL DEFAULT FALSE,
	track_count INT NOT NULL DEFAULT 0,
	created_at BIGINT NOT NULL,
	updated_at BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS playlist_tracks (
	playlist_id TEXT NOT NULL REFERENCES playlists(id) ON DELETE CASCADE,
	track_id TEXT NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
	position INT NOT NULL DEFAULT 0,
	added_at BIGINT NOT NULL,
	PRIMARY KEY(playlist_id, track_id)
);

CREATE TABLE IF NOT EXISTS user_track_states (
	user_id TEXT NOT NULL DEFAULT 'default',
	track_id TEXT NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
	is_starred BOOLEAN NOT NULL DEFAULT FALSE,
	is_disliked BOOLEAN NOT NULL DEFAULT FALSE,
	rating INT NOT NULL DEFAULT 0,
	play_count INT NOT NULL DEFAULT 0,
	skip_count INT NOT NULL DEFAULT 0,
	total_played_ms BIGINT NOT NULL DEFAULT 0,
	affinity_score DOUBLE PRECISION NOT NULL DEFAULT 0.0,
	last_played_at BIGINT NOT NULL DEFAULT 0,
	updated_at BIGINT NOT NULL,
	PRIMARY KEY(user_id, track_id)
);

CREATE TABLE IF NOT EXISTS play_events (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL DEFAULT 'default',
	track_id TEXT NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
	started_at BIGINT NOT NULL,
	played_ms BIGINT NOT NULL DEFAULT 0,
	completion_ratio DOUBLE PRECISION NOT NULL DEFAULT 0.0,
	end_reason TEXT NOT NULL DEFAULT 'completed',
	mode_context TEXT NOT NULL DEFAULT 'library',
	hour_of_day INT NOT NULL DEFAULT 0,
	weekday INT NOT NULL DEFAULT 0,
	client_type TEXT NOT NULL DEFAULT 'web'
);

CREATE TABLE IF NOT EXISTS import_jobs (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL DEFAULT 'default',
	platform TEXT NOT NULL,
	source_url_or_name TEXT NOT NULL,
	target_playlist_id TEXT NOT NULL DEFAULT '',
	source_id TEXT NOT NULL DEFAULT 'bilibili',
	auto_cache BOOLEAN NOT NULL DEFAULT FALSE,
	status TEXT NOT NULL DEFAULT 'pending',
	total_count INT NOT NULL DEFAULT 0,
	matched_count INT NOT NULL DEFAULT 0,
	review_count INT NOT NULL DEFAULT 0,
	unmatched_count INT NOT NULL DEFAULT 0,
	error_msg TEXT NOT NULL DEFAULT '',
	created_at BIGINT NOT NULL,
	finished_at BIGINT NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS import_items (
	id TEXT PRIMARY KEY,
	job_id TEXT NOT NULL REFERENCES import_jobs(id) ON DELETE CASCADE,
	order_index INT NOT NULL DEFAULT 0,
	raw_title TEXT NOT NULL,
	raw_artist TEXT NOT NULL DEFAULT '',
	raw_album TEXT NOT NULL DEFAULT '',
	raw_duration_ms BIGINT NOT NULL DEFAULT 0,
	status TEXT NOT NULL DEFAULT 'pending',
	best_score DOUBLE PRECISION NOT NULL DEFAULT 0,
	selected_track_id TEXT NOT NULL DEFAULT '',
	candidates_json JSONB NOT NULL DEFAULT '[]'::jsonb,
	updated_at BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS cache_jobs (
	id TEXT PRIMARY KEY,
	asset_id TEXT NOT NULL,
	track_id TEXT NOT NULL DEFAULT '',
	target_tier TEXT NOT NULL DEFAULT 'l2',
	priority INT NOT NULL DEFAULT 10,
	quality_pref TEXT NOT NULL DEFAULT 'high',
	status TEXT NOT NULL DEFAULT 'queued',
	progress_pct INT NOT NULL DEFAULT 0,
	attempts INT NOT NULL DEFAULT 0,
	next_retry_at BIGINT NOT NULL DEFAULT 0,
	last_error TEXT NOT NULL DEFAULT '',
	created_at BIGINT NOT NULL,
	updated_at BIGINT NOT NULL
);

-- Phase 4 RAG Vector Table (HNSW cosine index)
CREATE TABLE IF NOT EXISTS track_embeddings (
	track_id TEXT NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
	model_name TEXT NOT NULL,
	dim INT NOT NULL,
	text_hash TEXT NOT NULL,
	vector vector(1024) NOT NULL,
	updated_at BIGINT NOT NULL,
	PRIMARY KEY(track_id, model_name)
);
CREATE INDEX IF NOT EXISTS idx_track_embeddings_hnsw ON track_embeddings USING hnsw (vector vector_cosine_ops);

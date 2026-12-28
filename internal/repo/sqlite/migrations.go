package sqlite

import (
	"fmt"

	"xmusic/internal/pkg"
)

const migrationV1 = `
CREATE TABLE IF NOT EXISTS schema_migrations (
	version INTEGER PRIMARY KEY,
	applied_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS source_accounts (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL DEFAULT 'default',
	source_id TEXT NOT NULL,
	label TEXT NOT NULL DEFAULT '',
	credentials_enc TEXT NOT NULL,
	is_default INTEGER NOT NULL DEFAULT 1,
	status TEXT NOT NULL DEFAULT 'active',
	expires_at INTEGER NOT NULL DEFAULT 0,
	updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_source_accounts_lookup ON source_accounts(source_id, user_id, is_default);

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
	track_count INTEGER NOT NULL DEFAULT 0,
	sync_enabled INTEGER NOT NULL DEFAULT 0,
	last_synced_at INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL,
	UNIQUE(source_id, external_id)
);

CREATE TABLE IF NOT EXISTS media_assets (
	id TEXT PRIMARY KEY,
	collection_id TEXT NOT NULL,
	source_id TEXT NOT NULL,
	external_id TEXT NOT NULL,
	sub_id TEXT NOT NULL DEFAULT '',
	title TEXT NOT NULL,
	duration_ms INTEGER NOT NULL DEFAULT 0,
	cover_url TEXT NOT NULL DEFAULT '',
	description TEXT NOT NULL DEFAULT '',
	parse_method TEXT NOT NULL DEFAULT 'single',
	parse_confidence REAL NOT NULL DEFAULT 1.0,
	raw_evidence_json TEXT NOT NULL DEFAULT '',
	cache_tier TEXT NOT NULL DEFAULT 'none',
	cache_path TEXT NOT NULL DEFAULT '',
	cache_size_bytes INTEGER NOT NULL DEFAULT 0,
	last_accessed_at INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL,
	FOREIGN KEY(collection_id) REFERENCES collections(id) ON DELETE CASCADE,
	UNIQUE(source_id, external_id, sub_id)
);
CREATE INDEX IF NOT EXISTS idx_media_assets_collection ON media_assets(collection_id);

CREATE TABLE IF NOT EXISTS tracks (
	id TEXT PRIMARY KEY,
	asset_id TEXT NOT NULL,
	collection_id TEXT NOT NULL,
	track_no INTEGER NOT NULL DEFAULT 1,
	title TEXT NOT NULL,
	artist TEXT NOT NULL DEFAULT '',
	album TEXT NOT NULL DEFAULT '',
	duration_ms INTEGER NOT NULL DEFAULT 0,
	start_ms INTEGER NOT NULL DEFAULT 0,
	end_ms INTEGER NOT NULL DEFAULT 0,
	is_virtual_slice INTEGER NOT NULL DEFAULT 0,
	is_manual_locked INTEGER NOT NULL DEFAULT 0,
	loudness_lufs REAL,
	true_peak_db REAL,
	replaygain_db REAL,
	slice_cache_tier TEXT NOT NULL DEFAULT 'none',
	slice_cache_path TEXT NOT NULL DEFAULT '',
	slice_size_bytes INTEGER NOT NULL DEFAULT 0,
	is_pinned INTEGER NOT NULL DEFAULT 0,
	cover_url TEXT NOT NULL DEFAULT '',
	last_accessed_at INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL,
	FOREIGN KEY(asset_id) REFERENCES media_assets(id) ON DELETE CASCADE,
	FOREIGN KEY(collection_id) REFERENCES collections(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_tracks_asset ON tracks(asset_id, start_ms);
CREATE INDEX IF NOT EXISTS idx_tracks_collection ON tracks(collection_id, track_no);
CREATE INDEX IF NOT EXISTS idx_tracks_pinned ON tracks(is_pinned);

CREATE TABLE IF NOT EXISTS track_sources (
	id TEXT PRIMARY KEY,
	track_id TEXT NOT NULL,
	source_id TEXT NOT NULL,
	external_id TEXT NOT NULL,
	sub_id TEXT NOT NULL DEFAULT '',
	source_title TEXT NOT NULL DEFAULT '',
	source_duration_ms INTEGER NOT NULL DEFAULT 0,
	extra_json TEXT NOT NULL DEFAULT '',
	priority INTEGER NOT NULL DEFAULT 100,
	quality_score INTEGER NOT NULL DEFAULT 100,
	health_score REAL NOT NULL DEFAULT 1.0,
	fail_count INTEGER NOT NULL DEFAULT 0,
	last_error TEXT NOT NULL DEFAULT '',
	last_checked_at INTEGER NOT NULL DEFAULT 0,
	FOREIGN KEY(track_id) REFERENCES tracks(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_track_sources_lookup ON track_sources(track_id, priority DESC, health_score DESC);

CREATE TABLE IF NOT EXISTS playlists (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	cover_url TEXT NOT NULL DEFAULT '',
	kind TEXT NOT NULL DEFAULT 'normal',
	cache_policy TEXT NOT NULL DEFAULT 'inherit',
	is_pinned INTEGER NOT NULL DEFAULT 0,
	track_count INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_playlists_user ON playlists(user_id);

CREATE TABLE IF NOT EXISTS playlist_tracks (
	playlist_id TEXT NOT NULL,
	track_id TEXT NOT NULL,
	position INTEGER NOT NULL DEFAULT 0,
	added_at INTEGER NOT NULL,
	PRIMARY KEY(playlist_id, track_id),
	FOREIGN KEY(playlist_id) REFERENCES playlists(id) ON DELETE CASCADE,
	FOREIGN KEY(track_id) REFERENCES tracks(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_playlist_tracks_pos ON playlist_tracks(playlist_id, position);

CREATE TABLE IF NOT EXISTS user_track_states (
	user_id TEXT NOT NULL DEFAULT 'default',
	track_id TEXT NOT NULL,
	is_starred INTEGER NOT NULL DEFAULT 0,
	is_disliked INTEGER NOT NULL DEFAULT 0,
	rating INTEGER NOT NULL DEFAULT 0,
	play_count INTEGER NOT NULL DEFAULT 0,
	skip_count INTEGER NOT NULL DEFAULT 0,
	total_played_ms INTEGER NOT NULL DEFAULT 0,
	affinity_score REAL NOT NULL DEFAULT 0.0,
	last_played_at INTEGER NOT NULL DEFAULT 0,
	updated_at INTEGER NOT NULL,
	PRIMARY KEY(user_id, track_id),
	FOREIGN KEY(track_id) REFERENCES tracks(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_user_track_states_starred ON user_track_states(user_id, is_starred);
CREATE INDEX IF NOT EXISTS idx_user_track_states_affinity ON user_track_states(user_id, affinity_score DESC);

CREATE TABLE IF NOT EXISTS play_events (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL DEFAULT 'default',
	track_id TEXT NOT NULL,
	started_at INTEGER NOT NULL,
	played_ms INTEGER NOT NULL DEFAULT 0,
	completion_ratio REAL NOT NULL DEFAULT 0.0,
	end_reason TEXT NOT NULL DEFAULT 'completed',
	mode_context TEXT NOT NULL DEFAULT 'library',
	hour_of_day INTEGER NOT NULL DEFAULT 0,
	weekday INTEGER NOT NULL DEFAULT 0,
	client_type TEXT NOT NULL DEFAULT 'web',
	FOREIGN KEY(track_id) REFERENCES tracks(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_play_events_user ON play_events(user_id, started_at DESC);
CREATE INDEX IF NOT EXISTS idx_play_events_track ON play_events(track_id, started_at DESC);

CREATE TABLE IF NOT EXISTS cache_jobs (
	id TEXT PRIMARY KEY,
	asset_id TEXT NOT NULL,
	track_id TEXT NOT NULL DEFAULT '',
	target_tier TEXT NOT NULL DEFAULT 'l2',
	priority INTEGER NOT NULL DEFAULT 10,
	quality_pref TEXT NOT NULL DEFAULT 'high',
	status TEXT NOT NULL DEFAULT 'queued',
	progress_pct INTEGER NOT NULL DEFAULT 0,
	attempts INTEGER NOT NULL DEFAULT 0,
	next_retry_at INTEGER NOT NULL DEFAULT 0,
	last_error TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_cache_jobs_queue ON cache_jobs(status, priority DESC, next_retry_at);

CREATE VIRTUAL TABLE IF NOT EXISTS tracks_fts USING fts5(
	track_id UNINDEXED,
	title,
	artist,
	album,
	collection_title,
	tokenize='trigram'
);

CREATE TRIGGER IF NOT EXISTS trg_tracks_fts_insert AFTER INSERT ON tracks BEGIN
	INSERT INTO tracks_fts(track_id, title, artist, album, collection_title)
	VALUES (
		NEW.id,
		NEW.title,
		NEW.artist,
		NEW.album,
		COALESCE((SELECT title FROM collections WHERE id = NEW.collection_id), '')
	);
END;

CREATE TRIGGER IF NOT EXISTS trg_tracks_fts_update AFTER UPDATE OF title, artist, album, collection_id ON tracks BEGIN
	DELETE FROM tracks_fts WHERE track_id = OLD.id;
	INSERT INTO tracks_fts(track_id, title, artist, album, collection_title)
	VALUES (
		NEW.id,
		NEW.title,
		NEW.artist,
		NEW.album,
		COALESCE((SELECT title FROM collections WHERE id = NEW.collection_id), '')
	);
END;

CREATE TRIGGER IF NOT EXISTS trg_tracks_fts_delete AFTER DELETE ON tracks BEGIN
	DELETE FROM tracks_fts WHERE track_id = OLD.id;
END;
`

const migrationV2 = `
ALTER TABLE tracks ADD COLUMN waveform_json TEXT NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS source_plugins (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	kind TEXT NOT NULL DEFAULT 'js',
	version TEXT NOT NULL DEFAULT '1.0.0',
	author TEXT NOT NULL DEFAULT '',
	enabled INTEGER NOT NULL DEFAULT 1,
	file_path TEXT NOT NULL DEFAULT '',
	sha256 TEXT NOT NULL DEFAULT '',
	capabilities INTEGER NOT NULL DEFAULT 0,
	updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS lyrics (
	id TEXT PRIMARY KEY,
	track_id TEXT NOT NULL,
	provider TEXT NOT NULL,
	format TEXT NOT NULL DEFAULT 'lrc',
	content TEXT NOT NULL,
	translation TEXT NOT NULL DEFAULT '',
	romaji TEXT NOT NULL DEFAULT '',
	offset_ms INTEGER NOT NULL DEFAULT 0,
	is_selected INTEGER NOT NULL DEFAULT 1,
	updated_at INTEGER NOT NULL,
	FOREIGN KEY(track_id) REFERENCES tracks(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_lyrics_track ON lyrics(track_id, is_selected);
`

const migrationV3 = `
ALTER TABLE tracks ADD COLUMN genre TEXT NOT NULL DEFAULT '';
ALTER TABLE tracks ADD COLUMN mood TEXT NOT NULL DEFAULT '';
ALTER TABLE tracks ADD COLUMN scene TEXT NOT NULL DEFAULT '';
ALTER TABLE tracks ADD COLUMN language TEXT NOT NULL DEFAULT '';
ALTER TABLE tracks ADD COLUMN era TEXT NOT NULL DEFAULT '';

ALTER TABLE playlists ADD COLUMN smart_rules_json TEXT NOT NULL DEFAULT '';
ALTER TABLE playlists ADD COLUMN source_origin TEXT NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS tags (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	category TEXT NOT NULL DEFAULT 'custom',
	color TEXT NOT NULL DEFAULT '',
	UNIQUE(name, category)
);

CREATE TABLE IF NOT EXISTS track_tags (
	track_id TEXT NOT NULL,
	tag_id TEXT NOT NULL,
	source TEXT NOT NULL DEFAULT 'user',
	weight REAL NOT NULL DEFAULT 1.0,
	created_at INTEGER NOT NULL,
	PRIMARY KEY(track_id, tag_id, source),
	FOREIGN KEY(track_id) REFERENCES tracks(id) ON DELETE CASCADE,
	FOREIGN KEY(tag_id) REFERENCES tags(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_track_tags_tag ON track_tags(tag_id);

CREATE TABLE IF NOT EXISTS import_jobs (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL DEFAULT 'default',
	platform TEXT NOT NULL,
	source_url_or_name TEXT NOT NULL,
	target_playlist_id TEXT NOT NULL DEFAULT '',
	source_id TEXT NOT NULL DEFAULT 'bilibili',
	auto_cache INTEGER NOT NULL DEFAULT 0,
	status TEXT NOT NULL DEFAULT 'pending',
	total_count INTEGER NOT NULL DEFAULT 0,
	matched_count INTEGER NOT NULL DEFAULT 0,
	review_count INTEGER NOT NULL DEFAULT 0,
	unmatched_count INTEGER NOT NULL DEFAULT 0,
	error_msg TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	finished_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_import_jobs_user ON import_jobs(user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS import_items (
	id TEXT PRIMARY KEY,
	job_id TEXT NOT NULL,
	order_index INTEGER NOT NULL DEFAULT 0,
	raw_title TEXT NOT NULL,
	raw_artist TEXT NOT NULL DEFAULT '',
	raw_album TEXT NOT NULL DEFAULT '',
	raw_duration_ms INTEGER NOT NULL DEFAULT 0,
	status TEXT NOT NULL DEFAULT 'pending',
	best_score REAL NOT NULL DEFAULT 0,
	selected_track_id TEXT NOT NULL DEFAULT '',
	candidates_json TEXT NOT NULL DEFAULT '[]',
	updated_at INTEGER NOT NULL,
	FOREIGN KEY(job_id) REFERENCES import_jobs(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_import_items_job ON import_items(job_id, order_index);
`

const migrationV4 = `
CREATE TABLE IF NOT EXISTS users (
	id TEXT PRIMARY KEY,
	username TEXT NOT NULL UNIQUE,
	password_hash TEXT NOT NULL DEFAULT '',
	subsonic_password TEXT NOT NULL DEFAULT '',
	role TEXT NOT NULL DEFAULT 'user',
	enabled INTEGER NOT NULL DEFAULT 1,
	created_at INTEGER NOT NULL
);
`

const migrationV5 = `
CREATE TABLE IF NOT EXISTS platform_charts (
	id TEXT PRIMARY KEY,
	platform TEXT NOT NULL,
	name TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	cover_url TEXT NOT NULL DEFAULT '',
	track_count INTEGER NOT NULL DEFAULT 0,
	updated_at INTEGER NOT NULL DEFAULT 0,
	last_error TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS platform_chart_items (
	id TEXT PRIMARY KEY,
	chart_id TEXT NOT NULL,
	rank_no INTEGER NOT NULL,
	title TEXT NOT NULL,
	artist TEXT NOT NULL DEFAULT '',
	album TEXT NOT NULL DEFAULT '',
	duration_ms INTEGER NOT NULL DEFAULT 0,
	cover_url TEXT NOT NULL DEFAULT '',
	matched_track_id TEXT NOT NULL DEFAULT '',
	UNIQUE(chart_id, rank_no),
	FOREIGN KEY(chart_id) REFERENCES platform_charts(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_platform_chart_items_chart ON platform_chart_items(chart_id, rank_no);
`

func (s *Store) migrate() error {
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, applied_at INTEGER NOT NULL);`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}
	var count int
	if err := s.db.QueryRow(`SELECT COUNT(1) FROM schema_migrations WHERE version = 1`).Scan(&count); err != nil {
		return err
	}
	if count == 0 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrationV1); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("apply migration v1: %w", err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations(version, applied_at) VALUES (1, ?)`, pkg.NowMillis()); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}

	var v2 int
	if err := s.db.QueryRow(`SELECT COUNT(1) FROM schema_migrations WHERE version = 2`).Scan(&v2); err != nil {
		return err
	}
	if v2 == 0 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrationV2); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("apply migration v2: %w", err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations(version, applied_at) VALUES (2, ?)`, pkg.NowMillis()); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}

	var v3 int
	if err := s.db.QueryRow(`SELECT COUNT(1) FROM schema_migrations WHERE version = 3`).Scan(&v3); err != nil {
		return err
	}
	if v3 == 0 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrationV3); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("apply migration v3: %w", err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations(version, applied_at) VALUES (3, ?)`, pkg.NowMillis()); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}

	var v4 int
	if err := s.db.QueryRow(`SELECT COUNT(1) FROM schema_migrations WHERE version = 4`).Scan(&v4); err != nil {
		return err
	}
	if v4 == 0 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrationV4); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("apply migration v4: %w", err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations(version, applied_at) VALUES (4, ?)`, pkg.NowMillis()); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}

	var v5 int
	if err := s.db.QueryRow(`SELECT COUNT(1) FROM schema_migrations WHERE version = 5`).Scan(&v5); err != nil {
		return err
	}
	if v5 == 0 {
		hasCoverScrapedAt, err := s.tableHasColumn("tracks", "cover_scraped_at")
		if err != nil {
			return fmt.Errorf("inspect tracks columns: %w", err)
		}
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrationV5); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("apply migration v5: %w", err)
		}
		if !hasCoverScrapedAt {
			if _, err := tx.Exec(`ALTER TABLE tracks ADD COLUMN cover_scraped_at INTEGER NOT NULL DEFAULT 0`); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("add tracks.cover_scraped_at: %w", err)
			}
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations(version, applied_at) VALUES (5, ?)`, pkg.NowMillis()); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}

	var v6 int
	if err := s.db.QueryRow(`SELECT COUNT(1) FROM schema_migrations WHERE version = 6`).Scan(&v6); err != nil {
		return err
	}
	if v6 == 0 {
		hasIsGuest, err := s.tableHasColumn("users", "is_guest")
		if err != nil {
			return fmt.Errorf("inspect users.is_guest: %w", err)
		}
		hasPasswordHash, err := s.tableHasColumn("users", "password_hash")
		if err != nil {
			return fmt.Errorf("inspect users.password_hash: %w", err)
		}
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		if !hasIsGuest {
			if _, err := tx.Exec(`ALTER TABLE users ADD COLUMN is_guest INTEGER NOT NULL DEFAULT 0`); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("add users.is_guest: %w", err)
			}
		}
		if !hasPasswordHash {
			if _, err := tx.Exec(`ALTER TABLE users ADD COLUMN password_hash TEXT NOT NULL DEFAULT ''`); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("add users.password_hash: %w", err)
			}
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations(version, applied_at) VALUES (6, ?)`, pkg.NowMillis()); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}

	var v7 int
	if err := s.db.QueryRow(`SELECT COUNT(1) FROM schema_migrations WHERE version = 7`).Scan(&v7); err != nil {
		return err
	}
	if v7 == 0 {
		hasAISummary, err := s.tableHasColumn("tracks", "ai_summary")
		if err != nil {
			return fmt.Errorf("inspect tracks.ai_summary: %w", err)
		}
		hasAIVersionTag, err := s.tableHasColumn("tracks", "ai_version_tag")
		if err != nil {
			return fmt.Errorf("inspect tracks.ai_version_tag: %w", err)
		}
		hasAICleanedAt, err := s.tableHasColumn("tracks", "ai_cleaned_at")
		if err != nil {
			return fmt.Errorf("inspect tracks.ai_cleaned_at: %w", err)
		}
		hasAITaggedAt, err := s.tableHasColumn("tracks", "ai_tagged_at")
		if err != nil {
			return fmt.Errorf("inspect tracks.ai_tagged_at: %w", err)
		}
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		if !hasAISummary {
			if _, err := tx.Exec(`ALTER TABLE tracks ADD COLUMN ai_summary TEXT NOT NULL DEFAULT ''`); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("add tracks.ai_summary: %w", err)
			}
		}
		if !hasAIVersionTag {
			if _, err := tx.Exec(`ALTER TABLE tracks ADD COLUMN ai_version_tag TEXT NOT NULL DEFAULT ''`); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("add tracks.ai_version_tag: %w", err)
			}
		}
		if !hasAICleanedAt {
			if _, err := tx.Exec(`ALTER TABLE tracks ADD COLUMN ai_cleaned_at INTEGER NOT NULL DEFAULT 0`); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("add tracks.ai_cleaned_at: %w", err)
			}
		}
		if !hasAITaggedAt {
			if _, err := tx.Exec(`ALTER TABLE tracks ADD COLUMN ai_tagged_at INTEGER NOT NULL DEFAULT 0`); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("add tracks.ai_tagged_at: %w", err)
			}
		}
		if _, err := tx.Exec(`
			CREATE TABLE IF NOT EXISTS track_embeddings (
				track_id TEXT PRIMARY KEY,
				model TEXT NOT NULL,
				dim INTEGER NOT NULL,
				doc_hash TEXT NOT NULL,
				doc_text TEXT NOT NULL,
				vector_blob BLOB NOT NULL,
				updated_at INTEGER NOT NULL,
				FOREIGN KEY(track_id) REFERENCES tracks(id) ON DELETE CASCADE
			);
			CREATE INDEX IF NOT EXISTS idx_track_embeddings_model ON track_embeddings(model, dim);
		`); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("create track_embeddings: %w", err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations(version, applied_at) VALUES (7, ?)`, pkg.NowMillis()); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}

	var v8 int
	if err := s.db.QueryRow(`SELECT COUNT(1) FROM schema_migrations WHERE version = 8`).Scan(&v8); err != nil {
		return err
	}
	if v8 == 0 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`
			CREATE TABLE IF NOT EXISTS catalog_songs (
				id TEXT PRIMARY KEY,
				dedup_key TEXT NOT NULL UNIQUE,
				source_platform TEXT NOT NULL DEFAULT '',
				external_id TEXT NOT NULL DEFAULT '',
				title TEXT NOT NULL,
				artist TEXT NOT NULL DEFAULT '',
				album TEXT NOT NULL DEFAULT '',
				duration_ms INTEGER NOT NULL DEFAULT 0,
				cover_url TEXT NOT NULL DEFAULT '',
				genre TEXT NOT NULL DEFAULT '',
				mood TEXT NOT NULL DEFAULT '',
				scene TEXT NOT NULL DEFAULT '',
				language TEXT NOT NULL DEFAULT '',
				era TEXT NOT NULL DEFAULT '',
				tags_json TEXT NOT NULL DEFAULT '[]',
				popularity REAL NOT NULL DEFAULT 50.0,
				matched_track_id TEXT NOT NULL DEFAULT '',
				fail_count INTEGER NOT NULL DEFAULT 0,
				last_failed_at INTEGER NOT NULL DEFAULT 0,
				discovered_at INTEGER NOT NULL,
				updated_at INTEGER NOT NULL
			);
			CREATE INDEX IF NOT EXISTS idx_catalog_songs_matched ON catalog_songs(matched_track_id);
			CREATE INDEX IF NOT EXISTS idx_catalog_songs_pop ON catalog_songs(popularity DESC, updated_at DESC);
			CREATE INDEX IF NOT EXISTS idx_catalog_songs_tax ON catalog_songs(genre, mood, scene, language);

			CREATE TABLE IF NOT EXISTS user_catalog_dislikes (
				user_id TEXT NOT NULL,
				catalog_id TEXT NOT NULL,
				created_at INTEGER NOT NULL,
				PRIMARY KEY(user_id, catalog_id)
			);

			CREATE TABLE IF NOT EXISTS app_settings (
				key TEXT PRIMARY KEY,
				value TEXT NOT NULL,
				updated_at INTEGER NOT NULL
			);
		`); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("create catalog tables: %w", err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations(version, applied_at) VALUES (8, ?)`, pkg.NowMillis()); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}

	var v9 int
	if err := s.db.QueryRow(`SELECT COUNT(1) FROM schema_migrations WHERE version = 9`).Scan(&v9); err != nil {
		return err
	}
	if v9 == 0 {
		hasLyricsSnippet, err := s.tableHasColumn("catalog_songs", "lyrics_snippet")
		if err != nil {
			return fmt.Errorf("inspect catalog_songs.lyrics_snippet: %w", err)
		}
		hasCatAISummary, err := s.tableHasColumn("catalog_songs", "ai_summary")
		if err != nil {
			return fmt.Errorf("inspect catalog_songs.ai_summary: %w", err)
		}
		hasCatAITaggedAt, err := s.tableHasColumn("catalog_songs", "ai_tagged_at")
		if err != nil {
			return fmt.Errorf("inspect catalog_songs.ai_tagged_at: %w", err)
		}
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		if !hasLyricsSnippet {
			if _, err := tx.Exec(`ALTER TABLE catalog_songs ADD COLUMN lyrics_snippet TEXT NOT NULL DEFAULT ''`); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("add catalog_songs.lyrics_snippet: %w", err)
			}
		}
		if !hasCatAISummary {
			if _, err := tx.Exec(`ALTER TABLE catalog_songs ADD COLUMN ai_summary TEXT NOT NULL DEFAULT ''`); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("add catalog_songs.ai_summary: %w", err)
			}
		}
		if !hasCatAITaggedAt {
			if _, err := tx.Exec(`ALTER TABLE catalog_songs ADD COLUMN ai_tagged_at INTEGER NOT NULL DEFAULT 0`); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("add catalog_songs.ai_tagged_at: %w", err)
			}
		}
		if _, err := tx.Exec(`
			CREATE TABLE IF NOT EXISTS catalog_embeddings (
				catalog_id TEXT PRIMARY KEY,
				model TEXT NOT NULL,
				dim INTEGER NOT NULL,
				doc_hash TEXT NOT NULL,
				doc_text TEXT NOT NULL,
				vector_blob BLOB NOT NULL,
				updated_at INTEGER NOT NULL,
				FOREIGN KEY(catalog_id) REFERENCES catalog_songs(id) ON DELETE CASCADE
			);
			CREATE INDEX IF NOT EXISTS idx_catalog_embeddings_model ON catalog_embeddings(model, dim);
		`); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("create catalog_embeddings: %w", err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations(version, applied_at) VALUES (9, ?)`, pkg.NowMillis()); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	var v10 int
	if err := s.db.QueryRow(`SELECT COUNT(1) FROM schema_migrations WHERE version = 10`).Scan(&v10); err != nil {
		return err
	}
	if v10 == 0 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`
			CREATE TABLE IF NOT EXISTS playlist_catalog_tracks (
				playlist_id TEXT NOT NULL,
				catalog_id TEXT NOT NULL,
				position INTEGER NOT NULL DEFAULT 0,
				added_at INTEGER NOT NULL,
				PRIMARY KEY(playlist_id, catalog_id),
				FOREIGN KEY(playlist_id) REFERENCES playlists(id) ON DELETE CASCADE,
				FOREIGN KEY(catalog_id) REFERENCES catalog_songs(id) ON DELETE CASCADE
			);
			CREATE INDEX IF NOT EXISTS idx_playlist_catalog_tracks_pos ON playlist_catalog_tracks(playlist_id, position);
		`); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("create playlist_catalog_tracks: %w", err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations(version, applied_at) VALUES (10, ?)`, pkg.NowMillis()); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) tableHasColumn(table, column string) (bool, error) {
	rows, err := s.db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid, notnull, pk int
		var name, colType string
		var dflt any
		if err := rows.Scan(&cid, &name, &colType, &notnull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

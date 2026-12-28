package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"xmusic/internal/domain"
	"xmusic/internal/pkg"
	"xmusic/internal/repo"
)

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// --- Source Accounts ---

func (s *Store) SaveSourceAccount(ctx context.Context, acc *domain.SourceAccount) error {
	if acc.ID == "" {
		acc.ID = pkg.NewID()
	}
	if acc.UserID == "" {
		acc.UserID = repo.DefaultUserID
	}
	if acc.Status == "" {
		acc.Status = "active"
	}
	acc.UpdatedAt = pkg.NowMillis()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if acc.IsDefault {
		if _, err := tx.ExecContext(ctx, `UPDATE source_accounts SET is_default = 0 WHERE source_id = ? AND user_id = ?`, acc.SourceID, acc.UserID); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO source_accounts(id, user_id, source_id, label, credentials_enc, is_default, status, expires_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			label = excluded.label,
			credentials_enc = excluded.credentials_enc,
			is_default = excluded.is_default,
			status = excluded.status,
			expires_at = excluded.expires_at,
			updated_at = excluded.updated_at
	`, acc.ID, acc.UserID, acc.SourceID, acc.Label, acc.CredentialsEnc, boolToInt(acc.IsDefault), acc.Status, acc.ExpiresAt, acc.UpdatedAt)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) GetDefaultSourceAccount(ctx context.Context, sourceID string) (*domain.SourceAccount, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, user_id, source_id, label, credentials_enc, is_default, status, expires_at, updated_at
		FROM source_accounts
		WHERE source_id = ? AND is_default = 1
		ORDER BY updated_at DESC LIMIT 1
	`, sourceID)
	var a domain.SourceAccount
	var isDef int
	if err := row.Scan(&a.ID, &a.UserID, &a.SourceID, &a.Label, &a.CredentialsEnc, &isDef, &a.Status, &a.ExpiresAt, &a.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, repo.ErrNotFound
		}
		return nil, err
	}
	a.IsDefault = isDef == 1
	return &a, nil
}

func (s *Store) DeleteSourceAccount(ctx context.Context, sourceID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM source_accounts WHERE source_id = ?`, sourceID)
	return err
}

// --- Collections ---

func (s *Store) UpsertCollection(ctx context.Context, col *domain.Collection) error {
	now := pkg.NowMillis()
	if col.ID == "" {
		existing, err := s.GetCollectionByExternal(ctx, col.SourceID, col.ExternalID)
		if err == nil {
			col.ID = existing.ID
			col.CreatedAt = existing.CreatedAt
		} else {
			col.ID = pkg.NewID()
			col.CreatedAt = now
		}
	}
	if col.CreatedAt == 0 {
		col.CreatedAt = now
	}
	col.LastSyncedAt = now

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO collections(id, source_id, external_id, kind, title, cover_url, description, uploader_name, uploader_id, track_count, sync_enabled, last_synced_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(source_id, external_id) DO UPDATE SET
			kind = excluded.kind,
			title = excluded.title,
			cover_url = excluded.cover_url,
			description = excluded.description,
			uploader_name = excluded.uploader_name,
			uploader_id = excluded.uploader_id,
			track_count = excluded.track_count,
			sync_enabled = excluded.sync_enabled,
			last_synced_at = excluded.last_synced_at
	`, col.ID, col.SourceID, col.ExternalID, col.Kind, col.Title, col.CoverURL, col.Description,
		col.UploaderName, col.UploaderID, col.TrackCount, boolToInt(col.SyncEnabled), col.LastSyncedAt, col.CreatedAt)
	return err
}

func scanCollection(scanner interface{ Scan(dest ...any) error }) (*domain.Collection, error) {
	var c domain.Collection
	var syncEn int
	if err := scanner.Scan(&c.ID, &c.SourceID, &c.ExternalID, &c.Kind, &c.Title, &c.CoverURL, &c.Description,
		&c.UploaderName, &c.UploaderID, &c.TrackCount, &syncEn, &c.LastSyncedAt, &c.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, repo.ErrNotFound
		}
		return nil, err
	}
	c.SyncEnabled = syncEn == 1
	return &c, nil
}

func (s *Store) GetCollection(ctx context.Context, id string) (*domain.Collection, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, source_id, external_id, kind, title, cover_url, description, uploader_name, uploader_id, track_count, sync_enabled, last_synced_at, created_at
		FROM collections WHERE id = ?
	`, id)
	return scanCollection(row)
}

func (s *Store) GetCollectionByExternal(ctx context.Context, sourceID, externalID string) (*domain.Collection, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, source_id, external_id, kind, title, cover_url, description, uploader_name, uploader_id, track_count, sync_enabled, last_synced_at, created_at
		FROM collections WHERE source_id = ? AND external_id = ?
	`, sourceID, externalID)
	return scanCollection(row)
}

func (s *Store) ListCollections(ctx context.Context) ([]domain.Collection, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT c.id, c.source_id, c.external_id, c.kind, c.title, c.cover_url, c.description,
			c.uploader_name, c.uploader_id,
			(SELECT COUNT(1) FROM tracks t WHERE t.collection_id = c.id) AS track_count,
			c.sync_enabled, c.last_synced_at, c.created_at
		FROM collections c
		ORDER BY c.last_synced_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]domain.Collection, 0)
	for rows.Next() {
		c, err := scanCollection(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

func (s *Store) DeleteCollection(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM collections WHERE id = ?`, id)
	return err
}

// --- Media Assets ---

func (s *Store) UpsertMediaAsset(ctx context.Context, asset *domain.MediaAsset) error {
	now := pkg.NowMillis()
	if asset.ID == "" {
		existing, err := s.GetMediaAssetByExternal(ctx, asset.SourceID, asset.ExternalID, asset.SubID)
		if err == nil {
			asset.ID = existing.ID
			asset.CreatedAt = existing.CreatedAt
			if asset.CacheTier == "" {
				asset.CacheTier = existing.CacheTier
				asset.CachePath = existing.CachePath
				asset.CacheSizeBytes = existing.CacheSizeBytes
			}
		} else {
			asset.ID = pkg.NewID()
			asset.CreatedAt = now
		}
	}
	if asset.CacheTier == "" {
		asset.CacheTier = "none"
	}
	if asset.ParseMethod == "" {
		asset.ParseMethod = "single"
	}
	if asset.CreatedAt == 0 {
		asset.CreatedAt = now
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO media_assets(id, collection_id, source_id, external_id, sub_id, title, duration_ms, cover_url, description,
			parse_method, parse_confidence, raw_evidence_json, cache_tier, cache_path, cache_size_bytes, last_accessed_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(source_id, external_id, sub_id) DO UPDATE SET
			collection_id = excluded.collection_id,
			title = excluded.title,
			duration_ms = excluded.duration_ms,
			cover_url = excluded.cover_url,
			description = excluded.description,
			parse_method = excluded.parse_method,
			parse_confidence = excluded.parse_confidence,
			raw_evidence_json = excluded.raw_evidence_json
	`, asset.ID, asset.CollectionID, asset.SourceID, asset.ExternalID, asset.SubID, asset.Title, asset.DurationMS,
		asset.CoverURL, asset.Description, asset.ParseMethod, asset.ParseConfidence, asset.RawEvidenceJSON,
		asset.CacheTier, asset.CachePath, asset.CacheSizeBytes, asset.LastAccessedAt, asset.CreatedAt)
	return err
}

func scanMediaAsset(scanner interface{ Scan(dest ...any) error }) (*domain.MediaAsset, error) {
	var a domain.MediaAsset
	if err := scanner.Scan(&a.ID, &a.CollectionID, &a.SourceID, &a.ExternalID, &a.SubID, &a.Title, &a.DurationMS,
		&a.CoverURL, &a.Description, &a.ParseMethod, &a.ParseConfidence, &a.RawEvidenceJSON,
		&a.CacheTier, &a.CachePath, &a.CacheSizeBytes, &a.LastAccessedAt, &a.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, repo.ErrNotFound
		}
		return nil, err
	}
	return &a, nil
}

func (s *Store) GetMediaAsset(ctx context.Context, id string) (*domain.MediaAsset, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, collection_id, source_id, external_id, sub_id, title, duration_ms, cover_url, description,
			parse_method, parse_confidence, raw_evidence_json, cache_tier, cache_path, cache_size_bytes, last_accessed_at, created_at
		FROM media_assets WHERE id = ?
	`, id)
	return scanMediaAsset(row)
}

func (s *Store) GetMediaAssetByExternal(ctx context.Context, sourceID, externalID, subID string) (*domain.MediaAsset, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, collection_id, source_id, external_id, sub_id, title, duration_ms, cover_url, description,
			parse_method, parse_confidence, raw_evidence_json, cache_tier, cache_path, cache_size_bytes, last_accessed_at, created_at
		FROM media_assets WHERE source_id = ? AND external_id = ? AND sub_id = ?
	`, sourceID, externalID, subID)
	return scanMediaAsset(row)
}

func (s *Store) ListAssetsByCollection(ctx context.Context, collectionID string) ([]domain.MediaAsset, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, collection_id, source_id, external_id, sub_id, title, duration_ms, cover_url, description,
			parse_method, parse_confidence, raw_evidence_json, cache_tier, cache_path, cache_size_bytes, last_accessed_at, created_at
		FROM media_assets WHERE collection_id = ? ORDER BY created_at ASC, id ASC
	`, collectionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]domain.MediaAsset, 0)
	for rows.Next() {
		a, err := scanMediaAsset(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

func (s *Store) UpdateAssetCache(ctx context.Context, assetID, tier, path string, sizeBytes int64) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE media_assets SET cache_tier = ?, cache_path = ?, cache_size_bytes = ?, last_accessed_at = ?
		WHERE id = ?
	`, tier, path, sizeBytes, pkg.NowMillis(), assetID)
	return err
}

func (s *Store) TouchAssetAccess(ctx context.Context, assetID string, accessedAt int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE media_assets SET last_accessed_at = ? WHERE id = ?`, accessedAt, assetID)
	return err
}

// --- Tracks ---

func (s *Store) UpsertTrack(ctx context.Context, t *domain.Track) error {
	now := pkg.NowMillis()
	if t.ID == "" {
		t.ID = pkg.NewID()
	}
	if t.SliceCacheTier == "" {
		t.SliceCacheTier = "none"
	}
	if t.CreatedAt == 0 {
		t.CreatedAt = now
	}
	t.UpdatedAt = now
	if t.DurationMS == 0 && t.EndMS > t.StartMS {
		t.DurationMS = t.EndMS - t.StartMS
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO tracks(id, asset_id, collection_id, track_no, title, artist, album, duration_ms, start_ms, end_ms,
			is_virtual_slice, is_manual_locked, genre, mood, scene, language, era,
			loudness_lufs, true_peak_db, replaygain_db,
			slice_cache_tier, slice_cache_path, slice_size_bytes, is_pinned, cover_url, waveform_json, last_accessed_at, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			track_no = excluded.track_no,
			title = excluded.title,
			artist = excluded.artist,
			album = excluded.album,
			duration_ms = excluded.duration_ms,
			start_ms = excluded.start_ms,
			end_ms = excluded.end_ms,
			is_virtual_slice = excluded.is_virtual_slice,
			is_manual_locked = excluded.is_manual_locked,
			genre = CASE WHEN excluded.genre != '' THEN excluded.genre ELSE tracks.genre END,
			mood = CASE WHEN excluded.mood != '' THEN excluded.mood ELSE tracks.mood END,
			scene = CASE WHEN excluded.scene != '' THEN excluded.scene ELSE tracks.scene END,
			language = CASE WHEN excluded.language != '' THEN excluded.language ELSE tracks.language END,
			era = CASE WHEN excluded.era != '' THEN excluded.era ELSE tracks.era END,
			cover_url = excluded.cover_url,
			updated_at = excluded.updated_at
	`, t.ID, t.AssetID, t.CollectionID, t.TrackNo, t.Title, t.Artist, t.Album, t.DurationMS, t.StartMS, t.EndMS,
		boolToInt(t.IsVirtualSlice), boolToInt(t.IsManualLocked), t.Genre, t.Mood, t.Scene, t.Language, t.Era,
		t.LoudnessLUFS, t.TruePeakDB, t.ReplayGainDB,
		t.SliceCacheTier, t.SliceCachePath, t.SliceSizeBytes, boolToInt(t.IsPinned), t.CoverURL, t.WaveformJSON, t.LastAccessedAt, t.CreatedAt, t.UpdatedAt)
	return err
}

func (s *Store) ReplaceAssetTracks(ctx context.Context, assetID string, tracks []domain.Track, sources []domain.TrackSource, force bool) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()

	if !force {
		var locked int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM tracks WHERE asset_id = ? AND is_manual_locked = 1`, assetID).Scan(&locked); err != nil {
			return false, err
		}
		if locked > 0 {
			return false, nil
		}
	}

	// Preserve existing slice cache paths only when force=false isn't hit; on replacement clear stale rows cleanly.
	if _, err := tx.ExecContext(ctx, `DELETE FROM tracks WHERE asset_id = ?`, assetID); err != nil {
		return false, err
	}

	now := pkg.NowMillis()
	var collectionID string
	for i := range tracks {
		t := &tracks[i]
		if t.ID == "" {
			t.ID = pkg.NewID()
		}
		t.AssetID = assetID
		if t.SliceCacheTier == "" {
			t.SliceCacheTier = "none"
		}
		if t.DurationMS == 0 && t.EndMS > t.StartMS {
			t.DurationMS = t.EndMS - t.StartMS
		}
		t.CreatedAt = now
		t.UpdatedAt = now
		collectionID = t.CollectionID

		_, err := tx.ExecContext(ctx, `
			INSERT INTO tracks(id, asset_id, collection_id, track_no, title, artist, album, duration_ms, start_ms, end_ms,
				is_virtual_slice, is_manual_locked, genre, mood, scene, language, era,
				loudness_lufs, true_peak_db, replaygain_db,
				slice_cache_tier, slice_cache_path, slice_size_bytes, is_pinned, cover_url, waveform_json, last_accessed_at, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, t.ID, t.AssetID, t.CollectionID, t.TrackNo, t.Title, t.Artist, t.Album, t.DurationMS, t.StartMS, t.EndMS,
			boolToInt(t.IsVirtualSlice), boolToInt(t.IsManualLocked), t.Genre, t.Mood, t.Scene, t.Language, t.Era,
			t.LoudnessLUFS, t.TruePeakDB, t.ReplayGainDB,
			t.SliceCacheTier, t.SliceCachePath, t.SliceSizeBytes, boolToInt(t.IsPinned), t.CoverURL, t.WaveformJSON, t.LastAccessedAt, t.CreatedAt, t.UpdatedAt)
		if err != nil {
			return false, err
		}
	}

	for i := range sources {
		src := &sources[i]
		if src.ID == "" {
			src.ID = pkg.NewID()
		}
		if src.Priority == 0 {
			src.Priority = 100
		}
		if src.QualityScore == 0 {
			src.QualityScore = 100
		}
		if src.HealthScore == 0 {
			src.HealthScore = 1.0
		}
		src.LastCheckedAt = now
		_, err := tx.ExecContext(ctx, `
			INSERT INTO track_sources(id, track_id, source_id, external_id, sub_id, source_title, source_duration_ms,
				extra_json, priority, quality_score, health_score, fail_count, last_error, last_checked_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, src.ID, src.TrackID, src.SourceID, src.ExternalID, src.SubID, src.SourceTitle, src.SourceDurationMS,
			src.ExtraJSON, src.Priority, src.QualityScore, src.HealthScore, src.FailCount, src.LastError, src.LastCheckedAt)
		if err != nil {
			return false, err
		}
	}

	if collectionID != "" {
		if _, err := tx.ExecContext(ctx, `
			UPDATE collections SET track_count = (SELECT COUNT(1) FROM tracks WHERE collection_id = ?), last_synced_at = ?
			WHERE id = ?
		`, collectionID, now, collectionID); err != nil {
			return false, err
		}
	}

	if force {
		if _, err := tx.ExecContext(ctx, `UPDATE media_assets SET parse_method = 'manual' WHERE id = ?`, assetID); err != nil {
			return false, err
		}
	}

	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

const trackViewSelectForUser = `
	SELECT t.id, t.asset_id, t.collection_id, t.track_no, t.title, t.artist, t.album,
		t.duration_ms, t.start_ms, t.end_ms, t.is_virtual_slice, t.is_manual_locked,
		t.genre, t.mood, t.scene, t.language, t.era,
		t.loudness_lufs, t.true_peak_db, t.replaygain_db,
		t.slice_cache_tier, t.slice_cache_path, t.slice_size_bytes, t.is_pinned,
		t.cover_url, t.cover_scraped_at, t.ai_summary, t.ai_version_tag, t.ai_cleaned_at, t.ai_tagged_at, t.waveform_json, t.last_accessed_at, t.created_at, t.updated_at,
		COALESCE(c.title, ''), COALESCE(c.kind, ''),
		COALESCE(a.source_id, ''), COALESCE(a.external_id, ''), COALESCE(a.sub_id, ''),
		COALESCE(a.cache_tier, 'none'),
		COALESCE(u.is_starred, 0), COALESCE(u.is_disliked, 0), COALESCE(u.rating, 0),
		COALESCE(u.play_count, 0), COALESCE(u.skip_count, 0), COALESCE(u.affinity_score, 0), COALESCE(u.last_played_at, 0)
	FROM tracks t
	LEFT JOIN collections c ON c.id = t.collection_id
	LEFT JOIN media_assets a ON a.id = t.asset_id
	LEFT JOIN user_track_states u ON u.track_id = t.id AND u.user_id = ?
`

const trackViewSelect = `
	SELECT t.id, t.asset_id, t.collection_id, t.track_no, t.title, t.artist, t.album,
		t.duration_ms, t.start_ms, t.end_ms, t.is_virtual_slice, t.is_manual_locked,
		t.genre, t.mood, t.scene, t.language, t.era,
		t.loudness_lufs, t.true_peak_db, t.replaygain_db,
		t.slice_cache_tier, t.slice_cache_path, t.slice_size_bytes, t.is_pinned,
		t.cover_url, t.cover_scraped_at, t.ai_summary, t.ai_version_tag, t.ai_cleaned_at, t.ai_tagged_at, t.waveform_json, t.last_accessed_at, t.created_at, t.updated_at,
		COALESCE(c.title, ''), COALESCE(c.kind, ''),
		COALESCE(a.source_id, ''), COALESCE(a.external_id, ''), COALESCE(a.sub_id, ''),
		COALESCE(a.cache_tier, 'none'),
		COALESCE(u.is_starred, 0), COALESCE(u.is_disliked, 0), COALESCE(u.rating, 0),
		COALESCE(u.play_count, 0), COALESCE(u.skip_count, 0), COALESCE(u.affinity_score, 0), COALESCE(u.last_played_at, 0)
	FROM tracks t
	LEFT JOIN collections c ON c.id = t.collection_id
	LEFT JOIN media_assets a ON a.id = t.asset_id
	LEFT JOIN user_track_states u ON u.track_id = t.id AND u.user_id = 'default'
`

func scanTrackView(scanner interface{ Scan(dest ...any) error }) (*domain.TrackView, error) {
	var tv domain.TrackView
	var isVirtual, isLocked, isPinned, isStarred, isDisliked int
	var lufs, peak, rg sql.NullFloat64
	var assetCacheTier string

	err := scanner.Scan(
		&tv.ID, &tv.AssetID, &tv.CollectionID, &tv.TrackNo, &tv.Title, &tv.Artist, &tv.Album,
		&tv.DurationMS, &tv.StartMS, &tv.EndMS, &isVirtual, &isLocked,
		&tv.Genre, &tv.Mood, &tv.Scene, &tv.Language, &tv.Era,
		&lufs, &peak, &rg,
		&tv.SliceCacheTier, &tv.SliceCachePath, &tv.SliceSizeBytes, &isPinned,
		&tv.CoverURL, &tv.CoverScrapedAt, &tv.AISummary, &tv.AIVersionTag, &tv.AICleanedAt, &tv.AITaggedAt, &tv.WaveformJSON, &tv.LastAccessedAt, &tv.CreatedAt, &tv.UpdatedAt,
		&tv.CollectionTitle, &tv.CollectionKind,
		&tv.PrimarySourceID, &tv.ExternalID, &tv.SubID,
		&assetCacheTier,
		&isStarred, &isDisliked, &tv.Rating,
		&tv.PlayCount, &tv.SkipCount, &tv.AffinityScore, &tv.LastPlayedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, repo.ErrNotFound
		}
		return nil, err
	}
	tv.IsVirtualSlice = isVirtual == 1
	tv.IsManualLocked = isLocked == 1
	tv.IsPinned = isPinned == 1
	tv.IsStarred = isStarred == 1
	tv.IsDisliked = isDisliked == 1
	if lufs.Valid {
		v := lufs.Float64
		tv.LoudnessLUFS = &v
	}
	if peak.Valid {
		v := peak.Float64
		tv.TruePeakDB = &v
	}
	if rg.Valid {
		v := rg.Float64
		tv.ReplayGainDB = &v
	}
	tv.AssetCached = assetCacheTier != "" && assetCacheTier != "none"
	tv.Cached = (tv.SliceCacheTier != "" && tv.SliceCacheTier != "none") || (!tv.IsVirtualSlice && tv.AssetCached)
	return &tv, nil
}

func (s *Store) hydrateTrackTags(ctx context.Context, tracks []domain.TrackView) {
	if len(tracks) == 0 {
		return
	}
	placeholders := make([]string, len(tracks))
	args := make([]any, len(tracks))
	idxByID := make(map[string]int, len(tracks))
	for i := range tracks {
		placeholders[i] = "?"
		args[i] = tracks[i].ID
		idxByID[tracks[i].ID] = i
	}
	q := `SELECT tt.track_id, tg.id, tg.name, tg.category, tg.color, tt.source
		FROM track_tags tt
		INNER JOIN tags tg ON tg.id = tt.tag_id
		WHERE tt.track_id IN (` + strings.Join(placeholders, ",") + `)
		ORDER BY tg.category ASC, tg.name ASC`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var tid string
		var tg domain.Tag
		if err := rows.Scan(&tid, &tg.ID, &tg.Name, &tg.Category, &tg.Color, &tg.Source); err == nil {
			if idx, ok := idxByID[tid]; ok {
				tracks[idx].Tags = append(tracks[idx].Tags, tg)
			}
		}
	}
}

func (s *Store) GetTrack(ctx context.Context, id string) (*domain.TrackView, error) {
	return s.GetTrackForUser(ctx, repo.DefaultUserID, id)
}

func (s *Store) GetTrackForUser(ctx context.Context, userID, id string) (*domain.TrackView, error) {
	if userID == "" {
		userID = repo.DefaultUserID
	}
	row := s.db.QueryRowContext(ctx, trackViewSelectForUser+` WHERE t.id = ?`, userID, id)
	tv, err := scanTrackView(row)
	if err != nil {
		return nil, err
	}
	if tags, err := s.ListTrackTags(ctx, tv.ID); err == nil && len(tags) > 0 {
		tv.Tags = tags
	}
	return tv, nil
}

func (s *Store) GetTrackByExternal(ctx context.Context, userID, sourceID, externalID string) (*domain.TrackView, error) {
	if userID == "" {
		userID = repo.DefaultUserID
	}
	row := s.db.QueryRowContext(ctx, trackViewSelectForUser+`
		WHERE a.source_id = ? AND a.external_id = ?
		ORDER BY t.track_no ASC LIMIT 1
	`, userID, sourceID, externalID)
	tv, err := scanTrackView(row)
	if err != nil {
		return nil, err
	}
	if tags, err := s.ListTrackTags(ctx, tv.ID); err == nil && len(tags) > 0 {
		tv.Tags = tags
	}
	return tv, nil
}

func (s *Store) ListTracks(ctx context.Context, filter repo.ListTracksFilter) ([]domain.TrackView, error) {
	limit := filter.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	userID := filter.UserID
	if userID == "" {
		userID = repo.DefaultUserID
	}

	where := make([]string, 0)
	if filter.StarredOnly {
		where = append(where, `COALESCE(u.is_starred, 0) = 1`)
	}
	if filter.CachedOnly {
		where = append(where, `(t.slice_cache_tier != 'none' OR (t.is_virtual_slice = 0 AND COALESCE(a.cache_tier, 'none') != 'none'))`)
	}

	q := trackViewSelectForUser
	if len(where) > 0 {
		q += ` WHERE ` + strings.Join(where, " AND ")
	}
	q += ` ORDER BY t.created_at DESC, t.track_no ASC LIMIT ? OFFSET ?`

	rows, err := s.db.QueryContext(ctx, q, userID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	res, err := collectTrackViews(rows)
	if err == nil {
		s.hydrateTrackTags(ctx, res)
	}
	return res, err
}

func (s *Store) CountTracks(ctx context.Context, filter repo.ListTracksFilter) (int, error) {
	userID := filter.UserID
	if userID == "" {
		userID = repo.DefaultUserID
	}

	where := make([]string, 0)
	if filter.StarredOnly {
		where = append(where, `COALESCE(u.is_starred, 0) = 1`)
	}
	if filter.CachedOnly {
		where = append(where, `(t.slice_cache_tier != 'none' OR (t.is_virtual_slice = 0 AND COALESCE(a.cache_tier, 'none') != 'none'))`)
	}

	q := `
		SELECT COUNT(1)
		FROM tracks t
		LEFT JOIN media_assets a ON a.id = t.asset_id
		LEFT JOIN user_track_states u ON u.track_id = t.id AND u.user_id = ?
	`
	if len(where) > 0 {
		q += ` WHERE ` + strings.Join(where, " AND ")
	}

	var total int
	if err := s.db.QueryRowContext(ctx, q, userID).Scan(&total); err != nil {
		return 0, err
	}
	return total, nil
}

func (s *Store) ListTracksByCollection(ctx context.Context, collectionID string) ([]domain.TrackView, error) {
	rows, err := s.db.QueryContext(ctx, trackViewSelect+` WHERE t.collection_id = ? ORDER BY t.track_no ASC, t.start_ms ASC`, collectionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	res, err := collectTrackViews(rows)
	if err == nil {
		s.hydrateTrackTags(ctx, res)
	}
	return res, err
}

func (s *Store) ListTracksByAsset(ctx context.Context, assetID string) ([]domain.TrackView, error) {
	rows, err := s.db.QueryContext(ctx, trackViewSelect+` WHERE t.asset_id = ? ORDER BY t.track_no ASC, t.start_ms ASC`, assetID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	res, err := collectTrackViews(rows)
	if err == nil {
		s.hydrateTrackTags(ctx, res)
	}
	return res, err
}

func (s *Store) SearchTracks(ctx context.Context, query string, limit, offset int) ([]domain.TrackView, error) {
	return s.SearchTracksForUser(ctx, repo.DefaultUserID, query, limit, offset)
}

func (s *Store) SearchTracksForUser(ctx context.Context, userID, query string, limit, offset int) ([]domain.TrackView, error) {
	if userID == "" {
		userID = repo.DefaultUserID
	}
	q := strings.TrimSpace(query)
	if q == "" {
		return s.ListTracks(ctx, repo.ListTracksFilter{UserID: userID, Limit: limit, Offset: offset})
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}

	// SQLite FTS5 trigram tokenizer requires >= 3 characters to match.
	if len([]rune(q)) >= 3 {
		ftsQuery := `"` + strings.ReplaceAll(q, `"`, `""`) + `"`
		rows, err := s.db.QueryContext(ctx, trackViewSelectForUser+`
			INNER JOIN tracks_fts fts ON fts.track_id = t.id
			WHERE tracks_fts MATCH ?
			ORDER BY bm25(tracks_fts)
			LIMIT ? OFFSET ?
		`, userID, ftsQuery, limit, offset)
		if err == nil {
			res, scanErr := collectTrackViews(rows)
			_ = rows.Close()
			if scanErr == nil && len(res) > 0 {
				s.hydrateTrackTags(ctx, res)
				return res, nil
			}
		}
	}

	like := "%" + q + "%"
	rows, err := s.db.QueryContext(ctx, trackViewSelectForUser+`
		WHERE t.title LIKE ? OR t.artist LIKE ? OR t.album LIKE ? OR COALESCE(c.title, '') LIKE ?
		ORDER BY t.created_at DESC, t.track_no ASC
		LIMIT ? OFFSET ?
	`, userID, like, like, like, like, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	res, err := collectTrackViews(rows)
	if err == nil {
		s.hydrateTrackTags(ctx, res)
	}
	return res, err
}

func collectTrackViews(rows *sql.Rows) ([]domain.TrackView, error) {
	out := make([]domain.TrackView, 0)
	for rows.Next() {
		tv, err := scanTrackView(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *tv)
	}
	return out, rows.Err()
}

func (s *Store) UpdateTrackSliceCache(ctx context.Context, trackID, tier, path string, sizeBytes int64) error {
	now := pkg.NowMillis()
	_, err := s.db.ExecContext(ctx, `
		UPDATE tracks SET slice_cache_tier = ?, slice_cache_path = ?, slice_size_bytes = ?, last_accessed_at = ?, updated_at = ?
		WHERE id = ?
	`, tier, path, sizeBytes, now, now, trackID)
	return err
}

func (s *Store) UpdateTrackAudioMeta(ctx context.Context, trackID string, lufs, truePeak, replayGain float64) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE tracks SET loudness_lufs = ?, true_peak_db = ?, replaygain_db = ?, updated_at = ?
		WHERE id = ?
	`, lufs, truePeak, replayGain, pkg.NowMillis(), trackID)
	return err
}

func (s *Store) SetTrackPinned(ctx context.Context, trackID string, pinned bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE tracks SET is_pinned = ?, updated_at = ? WHERE id = ?`, boolToInt(pinned), pkg.NowMillis(), trackID)
	return err
}

func (s *Store) UpdateTrackWaveform(ctx context.Context, trackID, waveformJSON string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE tracks SET waveform_json = ?, updated_at = ? WHERE id = ?`, waveformJSON, pkg.NowMillis(), trackID)
	return err
}

func (s *Store) UpdateTrackArchive(ctx context.Context, trackID, archivePath string, sizeBytes int64) error {
	now := pkg.NowMillis()
	_, err := s.db.ExecContext(ctx, `
		UPDATE tracks SET slice_cache_tier = 'l3', slice_cache_path = ?, slice_size_bytes = ?, is_pinned = 1, last_accessed_at = ?, updated_at = ?
		WHERE id = ?
	`, archivePath, sizeBytes, now, now, trackID)
	return err
}

func (s *Store) ListTracksNeedingCover(ctx context.Context, limit int) ([]domain.Track, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, asset_id, collection_id, track_no, title, artist, album, duration_ms, start_ms, end_ms,
			cover_url, cover_scraped_at, created_at, updated_at
		FROM tracks
		WHERE cover_scraped_at = 0
		ORDER BY created_at DESC, id ASC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]domain.Track, 0)
	for rows.Next() {
		var t domain.Track
		if err := rows.Scan(&t.ID, &t.AssetID, &t.CollectionID, &t.TrackNo, &t.Title, &t.Artist, &t.Album,
			&t.DurationMS, &t.StartMS, &t.EndMS, &t.CoverURL, &t.CoverScrapedAt, &t.CreatedAt, &t.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ListTracksNeedingCoverRetry resets cover_scraped_at=0 for all tracks with empty
// covers and returns up to limit tracks needing scraping/retry.
func (s *Store) ListTracksNeedingCoverRetry(ctx context.Context, limit int) ([]domain.Track, error) {
	if limit <= 0 || limit > 500 {
		limit = 500
	}
	if _, err := s.db.ExecContext(ctx, `
		UPDATE tracks SET cover_scraped_at = 0
		WHERE cover_url = ''
	`); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, asset_id, collection_id, track_no, title, artist, album, duration_ms, start_ms, end_ms,
			cover_url, cover_scraped_at, created_at, updated_at
		FROM tracks
		WHERE cover_scraped_at = 0 OR cover_url = ''
		ORDER BY created_at DESC, id ASC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]domain.Track, 0)
	for rows.Next() {
		var t domain.Track
		if err := rows.Scan(&t.ID, &t.AssetID, &t.CollectionID, &t.TrackNo, &t.Title, &t.Artist, &t.Album,
			&t.DurationMS, &t.StartMS, &t.EndMS, &t.CoverURL, &t.CoverScrapedAt, &t.CreatedAt, &t.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) UpdateTrackCover(ctx context.Context, trackID, coverURL string, scrapedAt int64) error {
	now := pkg.NowMillis()
	if scrapedAt <= 0 {
		scrapedAt = now
	}
	coverURL = strings.TrimSpace(coverURL)
	if coverURL != "" {
		_, err := s.db.ExecContext(ctx, `
			UPDATE tracks SET cover_url = ?, cover_scraped_at = ?, updated_at = ?
			WHERE id = ?
		`, coverURL, scrapedAt, now, trackID)
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE tracks SET cover_scraped_at = ?, updated_at = ?
		WHERE id = ?
	`, scrapedAt, now, trackID)
	return err
}

func (s *Store) UpdateTrackMetadata(ctx context.Context, trackID, title, artist, album, coverURL string) error {
	now := pkg.NowMillis()
	title = strings.TrimSpace(title)
	artist = strings.TrimSpace(artist)
	album = strings.TrimSpace(album)
	coverURL = strings.TrimSpace(coverURL)
	_, err := s.db.ExecContext(ctx, `
		UPDATE tracks SET
			title = CASE WHEN ? != '' THEN ? ELSE title END,
			artist = CASE WHEN ? != '' THEN ? ELSE artist END,
			album = CASE WHEN ? != '' THEN ? ELSE album END,
			cover_url = CASE WHEN ? != '' THEN ? ELSE cover_url END,
			cover_scraped_at = CASE WHEN ? != '' THEN ? ELSE cover_scraped_at END,
			updated_at = ?
		WHERE id = ?
	`, title, title, artist, artist, album, album, coverURL, coverURL, coverURL, now, now, trackID)
	return err
}

func (s *Store) SwapTrackArtistTitle(ctx context.Context, trackID string) error {
	now := pkg.NowMillis()
	res, err := s.db.ExecContext(ctx, `
		UPDATE tracks
		SET title = artist, artist = title, cover_scraped_at = 0, updated_at = ?
		WHERE id = ?
	`, now, trackID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return repo.ErrNotFound
	}
	return nil
}

// --- Source Plugins ---

func (s *Store) UpsertSourcePlugin(ctx context.Context, p *domain.SourcePlugin) error {
	if p.Kind == "" {
		p.Kind = "js"
	}
	if p.Version == "" {
		p.Version = "1.0.0"
	}
	p.UpdatedAt = pkg.NowMillis()
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO source_plugins(id, name, kind, version, author, enabled, file_path, sha256, capabilities, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			name = excluded.name,
			version = excluded.version,
			author = excluded.author,
			enabled = excluded.enabled,
			file_path = excluded.file_path,
			sha256 = excluded.sha256,
			capabilities = excluded.capabilities,
			updated_at = excluded.updated_at
	`, p.ID, p.Name, p.Kind, p.Version, p.Author, boolToInt(p.Enabled), p.FilePath, p.SHA256, p.Capabilities, p.UpdatedAt)
	return err
}

func scanPlugin(scanner interface{ Scan(dest ...any) error }) (*domain.SourcePlugin, error) {
	var p domain.SourcePlugin
	var enabled int
	if err := scanner.Scan(&p.ID, &p.Name, &p.Kind, &p.Version, &p.Author, &enabled, &p.FilePath, &p.SHA256, &p.Capabilities, &p.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, repo.ErrNotFound
		}
		return nil, err
	}
	p.Enabled = enabled == 1
	return &p, nil
}

func (s *Store) GetSourcePlugin(ctx context.Context, id string) (*domain.SourcePlugin, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, name, kind, version, author, enabled, file_path, sha256, capabilities, updated_at
		FROM source_plugins WHERE id = ?
	`, id)
	return scanPlugin(row)
}

func (s *Store) ListSourcePlugins(ctx context.Context) ([]domain.SourcePlugin, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, kind, version, author, enabled, file_path, sha256, capabilities, updated_at
		FROM source_plugins ORDER BY updated_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.SourcePlugin, 0)
	for rows.Next() {
		p, err := scanPlugin(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

func (s *Store) SetSourcePluginEnabled(ctx context.Context, id string, enabled bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE source_plugins SET enabled = ?, updated_at = ? WHERE id = ?`, boolToInt(enabled), pkg.NowMillis(), id)
	return err
}

func (s *Store) DeleteSourcePlugin(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM source_plugins WHERE id = ?`, id)
	return err
}

// --- Lyrics ---

func (s *Store) SaveLyrics(ctx context.Context, l *domain.LyricRecord) error {
	now := pkg.NowMillis()
	if l.ID == "" {
		l.ID = pkg.NewID()
	}
	if l.Format == "" {
		l.Format = "lrc"
	}
	l.IsSelected = true
	l.UpdatedAt = now

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `UPDATE lyrics SET is_selected = 0 WHERE track_id = ?`, l.TrackID); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO lyrics(id, track_id, provider, format, content, translation, romaji, offset_ms, is_selected, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, 1, ?)
	`, l.ID, l.TrackID, l.Provider, l.Format, l.Content, l.Translation, l.Romaji, l.OffsetMS, l.UpdatedAt)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) GetSelectedLyrics(ctx context.Context, trackID string) (*domain.LyricRecord, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, track_id, provider, format, content, translation, romaji, offset_ms, is_selected, updated_at
		FROM lyrics WHERE track_id = ? AND is_selected = 1
		ORDER BY updated_at DESC LIMIT 1
	`, trackID)
	var l domain.LyricRecord
	var sel int
	if err := row.Scan(&l.ID, &l.TrackID, &l.Provider, &l.Format, &l.Content, &l.Translation, &l.Romaji, &l.OffsetMS, &sel, &l.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, repo.ErrNotFound
		}
		return nil, err
	}
	l.IsSelected = sel == 1
	return &l, nil
}

func (s *Store) UpdateLyricsOffset(ctx context.Context, trackID string, offsetMS int) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE lyrics SET offset_ms = ?, updated_at = ? WHERE track_id = ? AND is_selected = 1
	`, offsetMS, pkg.NowMillis(), trackID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return repo.ErrNotFound
	}
	return nil
}

func (s *Store) TouchTrackAccess(ctx context.Context, trackID string, accessedAt int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE tracks SET last_accessed_at = ? WHERE id = ?`, accessedAt, trackID)
	return err
}

func (s *Store) DeleteTrack(ctx context.Context, trackID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM tracks WHERE id = ?`, trackID)
	return err
}

// --- Track Sources ---

func (s *Store) UpsertTrackSource(ctx context.Context, src *domain.TrackSource) error {
	if src.ID == "" {
		src.ID = pkg.NewID()
	}
	if src.Priority == 0 {
		src.Priority = 100
	}
	if src.HealthScore == 0 {
		src.HealthScore = 1.0
	}
	src.LastCheckedAt = pkg.NowMillis()
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO track_sources(id, track_id, source_id, external_id, sub_id, source_title, source_duration_ms,
			extra_json, priority, quality_score, health_score, fail_count, last_error, last_checked_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			priority = excluded.priority,
			quality_score = excluded.quality_score,
			health_score = excluded.health_score,
			fail_count = excluded.fail_count,
			last_error = excluded.last_error,
			last_checked_at = excluded.last_checked_at
	`, src.ID, src.TrackID, src.SourceID, src.ExternalID, src.SubID, src.SourceTitle, src.SourceDurationMS,
		src.ExtraJSON, src.Priority, src.QualityScore, src.HealthScore, src.FailCount, src.LastError, src.LastCheckedAt)
	return err
}

func (s *Store) ListTrackSources(ctx context.Context, trackID string) ([]domain.TrackSource, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, track_id, source_id, external_id, sub_id, source_title, source_duration_ms,
			extra_json, priority, quality_score, health_score, fail_count, last_error, last_checked_at
		FROM track_sources WHERE track_id = ?
		ORDER BY priority DESC, health_score DESC
	`, trackID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]domain.TrackSource, 0)
	for rows.Next() {
		var src domain.TrackSource
		if err := rows.Scan(&src.ID, &src.TrackID, &src.SourceID, &src.ExternalID, &src.SubID, &src.SourceTitle,
			&src.SourceDurationMS, &src.ExtraJSON, &src.Priority, &src.QualityScore, &src.HealthScore,
			&src.FailCount, &src.LastError, &src.LastCheckedAt); err != nil {
			return nil, err
		}
		out = append(out, src)
	}
	return out, rows.Err()
}

func (s *Store) UpdateTrackSourceHealth(ctx context.Context, sourceRowID string, healthScore float64, failCount int, lastErr string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE track_sources SET health_score = ?, fail_count = ?, last_error = ?, last_checked_at = ?
		WHERE id = ?
	`, healthScore, failCount, lastErr, pkg.NowMillis(), sourceRowID)
	return err
}

// --- Playlists ---

func (s *Store) CreatePlaylist(ctx context.Context, pl *domain.Playlist) error {
	now := pkg.NowMillis()
	if pl.ID == "" {
		pl.ID = pkg.NewID()
	}
	if pl.UserID == "" {
		pl.UserID = repo.DefaultUserID
	}
	if pl.Kind == "" {
		pl.Kind = "normal"
	}
	if pl.CachePolicy == "" {
		pl.CachePolicy = "inherit"
	}
	pl.CreatedAt = now
	pl.UpdatedAt = now
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO playlists(id, user_id, name, description, cover_url, kind, smart_rules_json, source_origin, cache_policy, is_pinned, track_count, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?)
	`, pl.ID, pl.UserID, pl.Name, pl.Description, pl.CoverURL, pl.Kind, pl.SmartRulesJSON, pl.SourceOrigin, pl.CachePolicy, boolToInt(pl.IsPinned), pl.CreatedAt, pl.UpdatedAt)
	return err
}

func scanPlaylist(scanner interface{ Scan(dest ...any) error }) (*domain.Playlist, error) {
	var pl domain.Playlist
	var pinned int
	if err := scanner.Scan(&pl.ID, &pl.UserID, &pl.Name, &pl.Description, &pl.CoverURL, &pl.Kind,
		&pl.SmartRulesJSON, &pl.SourceOrigin, &pl.CachePolicy, &pinned, &pl.TrackCount, &pl.CreatedAt, &pl.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, repo.ErrNotFound
		}
		return nil, err
	}
	pl.IsPinned = pinned == 1
	return &pl, nil
}

const playlistTrackCountExpr = `((SELECT COUNT(1) FROM playlist_tracks pt WHERE pt.playlist_id = p.id) + (SELECT COUNT(1) FROM playlist_catalog_tracks pct WHERE pct.playlist_id = p.id))`

func (s *Store) GetPlaylist(ctx context.Context, id string) (*domain.Playlist, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT p.id, p.user_id, p.name, p.description, p.cover_url, p.kind, p.smart_rules_json, p.source_origin, p.cache_policy, p.is_pinned,
			`+playlistTrackCountExpr+`,
			p.created_at, p.updated_at
		FROM playlists p WHERE p.id = ?
	`, id)
	return scanPlaylist(row)
}

func (s *Store) FindUserPlaylistByOrigin(ctx context.Context, userID, sourceOrigin string) (*domain.Playlist, error) {
	if userID == "" {
		userID = repo.DefaultUserID
	}
	if strings.TrimSpace(sourceOrigin) == "" {
		return nil, repo.ErrNotFound
	}
	row := s.db.QueryRowContext(ctx, `
		SELECT p.id, p.user_id, p.name, p.description, p.cover_url, p.kind, p.smart_rules_json, p.source_origin, p.cache_policy, p.is_pinned,
			`+playlistTrackCountExpr+`,
			p.created_at, p.updated_at
		FROM playlists p
		WHERE p.user_id = ? AND p.source_origin = ?
		LIMIT 1
	`, userID, sourceOrigin)
	return scanPlaylist(row)
}

func (s *Store) EnsureFavoritesPlaylist(ctx context.Context, userID string) (*domain.Playlist, error) {
	if userID == "" {
		userID = repo.DefaultUserID
	}
	row := s.db.QueryRowContext(ctx, `
		SELECT p.id, p.user_id, p.name, p.description, p.cover_url, p.kind, p.smart_rules_json, p.source_origin, p.cache_policy, p.is_pinned,
			`+playlistTrackCountExpr+`,
			p.created_at, p.updated_at
		FROM playlists p
		WHERE p.user_id = ? AND p.source_origin = ?
		LIMIT 1
	`, userID, repo.FavoritesPlaylistOrigin)
	pl, err := scanPlaylist(row)
	if err == nil {
		return pl, nil
	}
	if !errors.Is(err, repo.ErrNotFound) {
		return nil, err
	}

	pl = &domain.Playlist{
		UserID:       userID,
		Name:         repo.FavoritesPlaylistName,
		Description:  repo.FavoritesPlaylistDesc,
		Kind:         "normal",
		SourceOrigin: repo.FavoritesPlaylistOrigin,
		CachePolicy:  "inherit",
		IsPinned:     true,
	}
	if err := s.CreatePlaylist(ctx, pl); err != nil {
		return nil, err
	}

	// Backfill any pre-existing starred tracks for this user.
	_, _ = s.db.ExecContext(ctx, `
		INSERT OR IGNORE INTO playlist_tracks(playlist_id, track_id, position, added_at)
		SELECT ?, uts.track_id, ROW_NUMBER() OVER (ORDER BY uts.updated_at ASC), uts.updated_at
		FROM user_track_states uts
		INNER JOIN tracks t ON t.id = uts.track_id
		WHERE uts.user_id = ? AND uts.is_starred = 1
	`, pl.ID, userID)
	_, _ = s.db.ExecContext(ctx, `
		UPDATE playlists SET track_count = (SELECT COUNT(1) FROM playlist_tracks WHERE playlist_id = ?), updated_at = ?
		WHERE id = ?
	`, pl.ID, pkg.NowMillis(), pl.ID)
	return s.GetPlaylist(ctx, pl.ID)
}

func (s *Store) ListPlaylists(ctx context.Context, userID string) ([]domain.Playlist, error) {
	if userID == "" {
		userID = repo.DefaultUserID
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT p.id, p.user_id, p.name, p.description, p.cover_url, p.kind, p.smart_rules_json, p.source_origin, p.cache_policy, p.is_pinned,
			`+playlistTrackCountExpr+`,
			p.created_at, p.updated_at
		FROM playlists p
		WHERE p.user_id = ? OR p.source_origin LIKE 'collection:%'
		ORDER BY CASE
			WHEN p.user_id = ? AND p.source_origin = 'system:favorites' THEN 0
			WHEN p.user_id = ? THEN 1
			ELSE 2
		END, p.updated_at DESC
	`, userID, userID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]domain.Playlist, 0)
	for rows.Next() {
		pl, err := scanPlaylist(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *pl)
	}
	return out, rows.Err()
}

func (s *Store) UpdatePlaylist(ctx context.Context, pl *domain.Playlist) error {
	pl.UpdatedAt = pkg.NowMillis()
	_, err := s.db.ExecContext(ctx, `
		UPDATE playlists SET name = ?, description = ?, cover_url = ?, kind = ?, smart_rules_json = ?, source_origin = ?, cache_policy = ?, is_pinned = ?, updated_at = ?
		WHERE id = ?
	`, pl.Name, pl.Description, pl.CoverURL, pl.Kind, pl.SmartRulesJSON, pl.SourceOrigin, pl.CachePolicy, boolToInt(pl.IsPinned), pl.UpdatedAt, pl.ID)
	return err
}

func (s *Store) DeletePlaylist(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM playlists WHERE id = ?`, id)
	return err
}

func (s *Store) maxPlaylistPosition(ctx context.Context, playlistID string) int {
	var p1, p2 int
	_ = s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(position), 0) FROM playlist_tracks WHERE playlist_id = ?`, playlistID).Scan(&p1)
	_ = s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(position), 0) FROM playlist_catalog_tracks WHERE playlist_id = ?`, playlistID).Scan(&p2)
	if p2 > p1 {
		return p2
	}
	return p1
}

func (s *Store) refreshPlaylistTrackCount(ctx context.Context, playlistID string, now int64) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE playlists SET track_count = (
			(SELECT COUNT(1) FROM playlist_tracks WHERE playlist_id = ?) +
			(SELECT COUNT(1) FROM playlist_catalog_tracks WHERE playlist_id = ?)
		), updated_at = ?
		WHERE id = ?
	`, playlistID, playlistID, now, playlistID)
	return err
}

func (s *Store) AddPlaylistTrack(ctx context.Context, playlistID, trackID string) error {
	now := pkg.NowMillis()
	maxPos := s.maxPlaylistPosition(ctx, playlistID)
	if repo.IsCatalogID(trackID) {
		if _, err := s.db.ExecContext(ctx, `
			INSERT OR IGNORE INTO playlist_catalog_tracks(playlist_id, catalog_id, position, added_at)
			VALUES (?, ?, ?, ?)
		`, playlistID, trackID, maxPos+1, now); err != nil {
			return err
		}
		return s.refreshPlaylistTrackCount(ctx, playlistID, now)
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT OR IGNORE INTO playlist_tracks(playlist_id, track_id, position, added_at)
		VALUES (?, ?, ?, ?)
	`, playlistID, trackID, maxPos+1, now)
	if err != nil {
		return err
	}
	if err := s.refreshPlaylistTrackCount(ctx, playlistID, now); err != nil {
		return err
	}
	var ownerID, origin string
	if s.db.QueryRowContext(ctx, `SELECT user_id, source_origin FROM playlists WHERE id = ?`, playlistID).Scan(&ownerID, &origin) == nil && origin == repo.FavoritesPlaylistOrigin {
		_ = s.setUserTrackStarredOnly(ctx, ownerID, trackID, true)
	}
	return nil
}

func (s *Store) AddPlaylistTracksBulk(ctx context.Context, playlistID string, trackIDs []string) (int, error) {
	if len(trackIDs) == 0 {
		return 0, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	var p1, p2 int
	_ = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(position), 0) FROM playlist_tracks WHERE playlist_id = ?`, playlistID).Scan(&p1)
	_ = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(position), 0) FROM playlist_catalog_tracks WHERE playlist_id = ?`, playlistID).Scan(&p2)
	pos := p1
	if p2 > pos {
		pos = p2
	}
	now := pkg.NowMillis()
	added := 0
	for _, tid := range trackIDs {
		tid = strings.TrimSpace(tid)
		if tid == "" {
			continue
		}
		pos++
		var res sql.Result
		if repo.IsCatalogID(tid) {
			res, err = tx.ExecContext(ctx, `
				INSERT OR IGNORE INTO playlist_catalog_tracks(playlist_id, catalog_id, position, added_at)
				VALUES (?, ?, ?, ?)
			`, playlistID, tid, pos, now)
		} else {
			res, err = tx.ExecContext(ctx, `
				INSERT OR IGNORE INTO playlist_tracks(playlist_id, track_id, position, added_at)
				VALUES (?, ?, ?, ?)
			`, playlistID, tid, pos, now)
		}
		if err != nil {
			return added, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			added++
		}
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE playlists SET track_count = (
			(SELECT COUNT(1) FROM playlist_tracks WHERE playlist_id = ?) +
			(SELECT COUNT(1) FROM playlist_catalog_tracks WHERE playlist_id = ?)
		), updated_at = ?
		WHERE id = ?
	`, playlistID, playlistID, now, playlistID); err != nil {
		return added, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return added, nil
}

func (s *Store) RemovePlaylistTrack(ctx context.Context, playlistID, trackID string) error {
	now := pkg.NowMillis()
	if repo.IsCatalogID(trackID) {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM playlist_catalog_tracks WHERE playlist_id = ? AND catalog_id = ?`, playlistID, trackID); err != nil {
			return err
		}
		return s.refreshPlaylistTrackCount(ctx, playlistID, now)
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM playlist_tracks WHERE playlist_id = ? AND track_id = ?`, playlistID, trackID); err != nil {
		return err
	}
	// Also remove any catalog entry in this playlist that was later materialized to trackID.
	_, _ = s.db.ExecContext(ctx, `
		DELETE FROM playlist_catalog_tracks
		WHERE playlist_id = ? AND catalog_id IN (SELECT id FROM catalog_songs WHERE matched_track_id = ?)
	`, playlistID, trackID)
	if err := s.refreshPlaylistTrackCount(ctx, playlistID, now); err != nil {
		return err
	}
	var ownerID, origin string
	if s.db.QueryRowContext(ctx, `SELECT user_id, source_origin FROM playlists WHERE id = ?`, playlistID).Scan(&ownerID, &origin) == nil && origin == repo.FavoritesPlaylistOrigin {
		_ = s.setUserTrackStarredOnly(ctx, ownerID, trackID, false)
	}
	return nil
}

func (s *Store) ListPlaylistTracks(ctx context.Context, playlistID string) ([]domain.TrackView, error) {
	return s.ListPlaylistTracksForUser(ctx, repo.DefaultUserID, playlistID)
}

func (s *Store) ListPlaylistTracksForUser(ctx context.Context, userID, playlistID string) ([]domain.TrackView, error) {
	if userID == "" {
		userID = repo.DefaultUserID
	}
	var origin string
	_ = s.db.QueryRowContext(ctx, `SELECT source_origin FROM playlists WHERE id = ?`, playlistID).Scan(&origin)
	isFav := origin == repo.FavoritesPlaylistOrigin

	type orderedTrack struct {
		tv       domain.TrackView
		position int
		addedAt  int64
	}
	var combined []orderedTrack
	seenIDs := make(map[string]bool)

	// 1. Local tracks in playlist_tracks (with exact position/added_at).
	type posMeta struct {
		position int
		addedAt  int64
	}
	localPos := make(map[string]posMeta)
	if pRows, pErr := s.db.QueryContext(ctx, `SELECT track_id, position, added_at FROM playlist_tracks WHERE playlist_id = ?`, playlistID); pErr == nil {
		for pRows.Next() {
			var tid string
			var pm posMeta
			if pRows.Scan(&tid, &pm.position, &pm.addedAt) == nil {
				localPos[tid] = pm
			}
		}
		pRows.Close()
	}

	qRows, qErr := s.db.QueryContext(ctx, trackViewSelectForUser+`
		INNER JOIN playlist_tracks pt ON pt.track_id = t.id
		INNER JOIN playlists p ON p.id = pt.playlist_id
		WHERE pt.playlist_id = ?
		ORDER BY CASE WHEN p.source_origin = 'system:favorites' THEN -pt.added_at ELSE pt.position END ASC, pt.added_at ASC
	`, userID, playlistID)
	if qErr != nil {
		return nil, qErr
	}
	localTracks, cErr := collectTrackViews(qRows)
	_ = qRows.Close()
	if cErr != nil {
		return nil, cErr
	}
	for i, tv := range localTracks {
		seenIDs[tv.ID] = true
		pm, ok := localPos[tv.ID]
		if !ok {
			pm = posMeta{position: i + 1, addedAt: int64(i)}
		}
		combined = append(combined, orderedTrack{tv: tv, position: pm.position, addedAt: pm.addedAt})
	}

	// 2. Catalog-backed tracks in playlist_catalog_tracks (instant imported tracks).
	// Collect rows and close the cursor BEFORE calling GetTrackForUser so SQLite's
	// single-connection pool (MaxOpenConns=1) can never self-deadlock.
	type pendingCatalogRow struct {
		cs       *domain.CatalogSong
		position int
		addedAt  int64
	}
	var pendingCatalog []pendingCatalogRow
	cRows, cErr := s.db.QueryContext(ctx, `
		SELECT `+catalogSelectColsPrefixed+`, pct.position, pct.added_at
		FROM playlist_catalog_tracks pct
		INNER JOIN catalog_songs cs ON cs.id = pct.catalog_id
		WHERE pct.playlist_id = ?
		ORDER BY pct.position ASC, pct.added_at ASC
	`, playlistID)
	if cErr == nil {
		for cRows.Next() {
			cs, pos, addedAt, sErr := scanCatalogSongWithPos(cRows)
			if sErr != nil {
				continue
			}
			pendingCatalog = append(pendingCatalog, pendingCatalogRow{cs: cs, position: pos, addedAt: addedAt})
		}
		_ = cRows.Close()
	}

	for _, item := range pendingCatalog {
		cs, pos, addedAt := item.cs, item.position, item.addedAt
		if cs.MatchedTrackID != "" {
			if seenIDs[cs.MatchedTrackID] {
				continue
			}
			if tv, gErr := s.GetTrackForUser(ctx, userID, cs.MatchedTrackID); gErr == nil && tv != nil {
				seenIDs[tv.ID] = true
				combined = append(combined, orderedTrack{tv: *tv, position: pos, addedAt: addedAt})
				continue
			}
		}
		if seenIDs[cs.ID] {
			continue
		}
		seenIDs[cs.ID] = true
		combined = append(combined, orderedTrack{
			tv: domain.TrackView{
				Track: domain.Track{
					ID:         cs.ID,
					Title:      cs.Title,
					Artist:     cs.Artist,
					Album:      cs.Album,
					DurationMS: cs.DurationMS,
					CoverURL:   cs.CoverURL,
					Genre:      cs.Genre,
					Mood:       cs.Mood,
					Scene:      cs.Scene,
					Language:   cs.Language,
					Era:        cs.Era,
					AISummary:  cs.AISummary,
				},
				PrimarySourceID: cs.SourcePlatform,
				ExternalID:      cs.ExternalID,
				CollectionTitle: "导入歌单",
			},
			position: pos,
			addedAt:  addedAt,
		})
	}

	sort.SliceStable(combined, func(i, j int) bool {
		if isFav {
			if combined[i].addedAt != combined[j].addedAt {
				return combined[i].addedAt > combined[j].addedAt
			}
		}
		if combined[i].position != combined[j].position {
			return combined[i].position < combined[j].position
		}
		return combined[i].addedAt < combined[j].addedAt
	})

	res := make([]domain.TrackView, 0, len(combined))
	for _, it := range combined {
		res = append(res, it.tv)
	}
	s.hydrateTrackTags(ctx, res)
	return res, nil
}

// --- User Track States & Play Events ---

func (s *Store) setUserTrackStarredOnly(ctx context.Context, userID, trackID string, starred bool) error {
	if userID == "" {
		userID = repo.DefaultUserID
	}
	now := pkg.NowMillis()
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO user_track_states(user_id, track_id, is_starred, updated_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(user_id, track_id) DO UPDATE SET
			is_starred = excluded.is_starred,
			affinity_score = CASE
				WHEN excluded.is_starred = 1 AND user_track_states.affinity_score < 0 THEN 0
				ELSE user_track_states.affinity_score
			END,
			updated_at = excluded.updated_at
	`, userID, trackID, boolToInt(starred), now)
	return err
}

func (s *Store) SetTrackStarred(ctx context.Context, userID, trackID string, starred bool) error {
	if userID == "" {
		userID = repo.DefaultUserID
	}
	if err := s.setUserTrackStarredOnly(ctx, userID, trackID, starred); err != nil {
		return err
	}
	if fav, err := s.EnsureFavoritesPlaylist(ctx, userID); err == nil && fav != nil {
		now := pkg.NowMillis()
		if starred {
			_, _ = s.db.ExecContext(ctx, `
				INSERT INTO playlist_tracks(playlist_id, track_id, position, added_at)
				VALUES (?, ?, COALESCE((SELECT MAX(position) FROM playlist_tracks WHERE playlist_id = ?), 0) + 1, ?)
				ON CONFLICT(playlist_id, track_id) DO UPDATE SET added_at = excluded.added_at
			`, fav.ID, trackID, fav.ID, now)
		} else {
			_, _ = s.db.ExecContext(ctx, `DELETE FROM playlist_tracks WHERE playlist_id = ? AND track_id = ?`, fav.ID, trackID)
		}
		_, _ = s.db.ExecContext(ctx, `
			UPDATE playlists SET track_count = (SELECT COUNT(1) FROM playlist_tracks WHERE playlist_id = ?), updated_at = ?
			WHERE id = ?
		`, fav.ID, now, fav.ID)
	}
	return nil
}

func (s *Store) SetTrackDisliked(ctx context.Context, userID, trackID string, disliked bool) error {
	if userID == "" {
		userID = repo.DefaultUserID
	}
	now := pkg.NowMillis()
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO user_track_states(user_id, track_id, is_disliked, affinity_score, updated_at)
		VALUES (?, ?, ?, CASE WHEN ? = 1 THEN -5.0 ELSE 0.0 END, ?)
		ON CONFLICT(user_id, track_id) DO UPDATE SET
			is_disliked = excluded.is_disliked,
			is_starred = CASE WHEN excluded.is_disliked = 1 THEN 0 ELSE user_track_states.is_starred END,
			updated_at = excluded.updated_at
	`, userID, trackID, boolToInt(disliked), boolToInt(disliked), now)
	if err == nil && disliked {
		var favID string
		if s.db.QueryRowContext(ctx, `SELECT id FROM playlists WHERE user_id = ? AND source_origin = ? LIMIT 1`, userID, repo.FavoritesPlaylistOrigin).Scan(&favID) == nil && favID != "" {
			_, _ = s.db.ExecContext(ctx, `DELETE FROM playlist_tracks WHERE playlist_id = ? AND track_id = ?`, favID, trackID)
			_, _ = s.db.ExecContext(ctx, `
				UPDATE playlists SET track_count = (SELECT COUNT(1) FROM playlist_tracks WHERE playlist_id = ?), updated_at = ?
				WHERE id = ?
			`, favID, now, favID)
		}
	}
	return err
}

func (s *Store) SetTrackRating(ctx context.Context, userID, trackID string, rating int) error {
	if userID == "" {
		userID = repo.DefaultUserID
	}
	if rating < 0 {
		rating = 0
	}
	if rating > 5 {
		rating = 5
	}
	now := pkg.NowMillis()
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO user_track_states(user_id, track_id, rating, updated_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(user_id, track_id) DO UPDATE SET
			rating = excluded.rating,
			updated_at = excluded.updated_at
	`, userID, trackID, rating, now)
	return err
}

func (s *Store) ListRecentPlayEvents(ctx context.Context, userID string, limit int) ([]domain.PlayEvent, error) {
	if userID == "" {
		userID = repo.DefaultUserID
	}
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, user_id, track_id, started_at, played_ms, completion_ratio, end_reason, mode_context, hour_of_day, weekday, client_type
		FROM play_events WHERE user_id = ?
		ORDER BY started_at DESC LIMIT ?
	`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.PlayEvent, 0)
	for rows.Next() {
		var ev domain.PlayEvent
		if err := rows.Scan(&ev.ID, &ev.UserID, &ev.TrackID, &ev.StartedAt, &ev.PlayedMS, &ev.CompletionRatio,
			&ev.EndReason, &ev.ModeContext, &ev.HourOfDay, &ev.Weekday, &ev.ClientType); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

// --- Taxonomy & Tags ---

func (s *Store) UpdateTrackTaxonomy(ctx context.Context, trackID, genre, mood, scene, language, era string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE tracks SET genre = ?, mood = ?, scene = ?, language = ?, era = ?, updated_at = ?
		WHERE id = ?
	`, strings.TrimSpace(genre), strings.TrimSpace(mood), strings.TrimSpace(scene), strings.TrimSpace(language), strings.TrimSpace(era), pkg.NowMillis(), trackID)
	return err
}

func (s *Store) UpsertTag(ctx context.Context, tag *domain.Tag) error {
	tag.Name = strings.TrimSpace(tag.Name)
	if tag.Category == "" {
		tag.Category = "custom"
	}
	if tag.ID == "" {
		var existingID string
		if err := s.db.QueryRowContext(ctx, `SELECT id FROM tags WHERE name = ? AND category = ?`, tag.Name, tag.Category).Scan(&existingID); err == nil {
			tag.ID = existingID
		} else {
			tag.ID = pkg.NewID()
		}
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO tags(id, name, category, color) VALUES (?, ?, ?, ?)
		ON CONFLICT(name, category) DO UPDATE SET color = CASE WHEN excluded.color != '' THEN excluded.color ELSE tags.color END
	`, tag.ID, tag.Name, tag.Category, tag.Color)
	return err
}

func (s *Store) ListTags(ctx context.Context) ([]domain.Tag, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, category, color FROM tags ORDER BY category ASC, name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.Tag, 0)
	for rows.Next() {
		var tg domain.Tag
		if err := rows.Scan(&tg.ID, &tg.Name, &tg.Category, &tg.Color); err != nil {
			return nil, err
		}
		out = append(out, tg)
	}
	return out, rows.Err()
}

func (s *Store) DeleteTag(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM tags WHERE id = ?`, id)
	return err
}

func (s *Store) AddTrackTag(ctx context.Context, trackID, tagID, source string, weight float64) error {
	if source == "" {
		source = "user"
	}
	if weight <= 0 {
		weight = 1.0
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO track_tags(track_id, tag_id, source, weight, created_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(track_id, tag_id, source) DO UPDATE SET weight = excluded.weight
	`, trackID, tagID, source, weight, pkg.NowMillis())
	return err
}

func (s *Store) RemoveTrackTag(ctx context.Context, trackID, tagID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM track_tags WHERE track_id = ? AND tag_id = ?`, trackID, tagID)
	return err
}

func (s *Store) ListTrackTags(ctx context.Context, trackID string) ([]domain.Tag, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT tg.id, tg.name, tg.category, tg.color, tt.source
		FROM track_tags tt
		INNER JOIN tags tg ON tg.id = tt.tag_id
		WHERE tt.track_id = ?
		ORDER BY tg.category ASC, tg.name ASC
	`, trackID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.Tag, 0)
	for rows.Next() {
		var tg domain.Tag
		if err := rows.Scan(&tg.ID, &tg.Name, &tg.Category, &tg.Color, &tg.Source); err != nil {
			return nil, err
		}
		out = append(out, tg)
	}
	return out, rows.Err()
}

// --- Playlist Import Jobs ---

func (s *Store) CreateImportJob(ctx context.Context, job *domain.ImportJob) error {
	if job.ID == "" {
		job.ID = pkg.NewID()
	}
	if job.UserID == "" {
		job.UserID = repo.DefaultUserID
	}
	if job.SourceID == "" {
		job.SourceID = "bilibili"
	}
	if job.Status == "" {
		job.Status = "pending"
	}
	job.CreatedAt = pkg.NowMillis()
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO import_jobs(id, user_id, platform, source_url_or_name, target_playlist_id, source_id, auto_cache, status,
			total_count, matched_count, review_count, unmatched_count, error_msg, created_at, finished_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, job.ID, job.UserID, job.Platform, job.SourceURLOrName, job.TargetPlaylistID, job.SourceID,
		boolToInt(job.AutoCache), job.Status, job.TotalCount, job.MatchedCount, job.ReviewCount, job.UnmatchedCount,
		job.ErrorMsg, job.CreatedAt, job.FinishedAt)
	return err
}

func scanImportJob(scanner interface{ Scan(dest ...any) error }) (*domain.ImportJob, error) {
	var j domain.ImportJob
	var ac int
	if err := scanner.Scan(&j.ID, &j.UserID, &j.Platform, &j.SourceURLOrName, &j.TargetPlaylistID, &j.SourceID,
		&ac, &j.Status, &j.TotalCount, &j.MatchedCount, &j.ReviewCount, &j.UnmatchedCount,
		&j.ErrorMsg, &j.CreatedAt, &j.FinishedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, repo.ErrNotFound
		}
		return nil, err
	}
	j.AutoCache = ac == 1
	return &j, nil
}

func (s *Store) GetImportJob(ctx context.Context, id string) (*domain.ImportJob, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, user_id, platform, source_url_or_name, target_playlist_id, source_id, auto_cache, status,
			total_count, matched_count, review_count, unmatched_count, error_msg, created_at, finished_at
		FROM import_jobs WHERE id = ?
	`, id)
	return scanImportJob(row)
}

func (s *Store) ListImportJobs(ctx context.Context, userID string) ([]domain.ImportJob, error) {
	if userID == "" {
		userID = repo.DefaultUserID
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, user_id, platform, source_url_or_name, target_playlist_id, source_id, auto_cache, status,
			total_count, matched_count, review_count, unmatched_count, error_msg, created_at, finished_at
		FROM import_jobs WHERE user_id = ? ORDER BY created_at DESC LIMIT 50
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.ImportJob, 0)
	for rows.Next() {
		j, err := scanImportJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *j)
	}
	return out, rows.Err()
}

func (s *Store) UpdateImportJob(ctx context.Context, job *domain.ImportJob) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE import_jobs SET status = ?, target_playlist_id = ?, total_count = ?, matched_count = ?,
			review_count = ?, unmatched_count = ?, error_msg = ?, finished_at = ?
		WHERE id = ?
	`, job.Status, job.TargetPlaylistID, job.TotalCount, job.MatchedCount, job.ReviewCount, job.UnmatchedCount,
		job.ErrorMsg, job.FinishedAt, job.ID)
	return err
}

func (s *Store) InsertImportItems(ctx context.Context, items []domain.ImportItem) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := pkg.NowMillis()
	for i := range items {
		it := &items[i]
		if it.ID == "" {
			it.ID = pkg.NewID()
		}
		if it.Status == "" {
			it.Status = "pending"
		}
		if it.CandidatesJSON == "" {
			b, _ := json.Marshal(it.Candidates)
			if len(b) == 0 || string(b) == "null" {
				it.CandidatesJSON = "[]"
			} else {
				it.CandidatesJSON = string(b)
			}
		}
		it.UpdatedAt = now
		_, err := tx.ExecContext(ctx, `
			INSERT INTO import_items(id, job_id, order_index, raw_title, raw_artist, raw_album, raw_duration_ms,
				status, best_score, selected_track_id, candidates_json, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, it.ID, it.JobID, it.OrderIndex, it.RawTitle, it.RawArtist, it.RawAlbum, it.RawDurationMS,
			it.Status, it.BestScore, it.SelectedTrackID, it.CandidatesJSON, it.UpdatedAt)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func scanImportItem(scanner interface{ Scan(dest ...any) error }) (*domain.ImportItem, error) {
	var it domain.ImportItem
	if err := scanner.Scan(&it.ID, &it.JobID, &it.OrderIndex, &it.RawTitle, &it.RawArtist, &it.RawAlbum,
		&it.RawDurationMS, &it.Status, &it.BestScore, &it.SelectedTrackID, &it.CandidatesJSON, &it.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, repo.ErrNotFound
		}
		return nil, err
	}
	if it.CandidatesJSON != "" {
		_ = json.Unmarshal([]byte(it.CandidatesJSON), &it.Candidates)
	}
	if it.Candidates == nil {
		it.Candidates = []domain.ImportCandidate{}
	}
	return &it, nil
}

func (s *Store) ListImportItems(ctx context.Context, jobID string) ([]domain.ImportItem, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, job_id, order_index, raw_title, raw_artist, raw_album, raw_duration_ms,
			status, best_score, selected_track_id, candidates_json, updated_at
		FROM import_items WHERE job_id = ? ORDER BY order_index ASC
	`, jobID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.ImportItem, 0)
	for rows.Next() {
		it, err := scanImportItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *it)
	}
	return out, rows.Err()
}

func (s *Store) GetImportItem(ctx context.Context, id string) (*domain.ImportItem, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, job_id, order_index, raw_title, raw_artist, raw_album, raw_duration_ms,
			status, best_score, selected_track_id, candidates_json, updated_at
		FROM import_items WHERE id = ?
	`, id)
	return scanImportItem(row)
}

func (s *Store) UpdateImportItem(ctx context.Context, item *domain.ImportItem) error {
	b, _ := json.Marshal(item.Candidates)
	if len(b) == 0 || string(b) == "null" {
		item.CandidatesJSON = "[]"
	} else {
		item.CandidatesJSON = string(b)
	}
	item.UpdatedAt = pkg.NowMillis()
	_, err := s.db.ExecContext(ctx, `
		UPDATE import_items SET status = ?, best_score = ?, selected_track_id = ?, candidates_json = ?, updated_at = ?
		WHERE id = ?
	`, item.Status, item.BestScore, item.SelectedTrackID, item.CandidatesJSON, item.UpdatedAt, item.ID)
	return err
}

// --- Admin & Multi-User ---

// EnsureDefaultAdminUser guarantees the built-in admin row uses id='default' so all
// pre-existing 'default' playlists, stars, and play events remain owned by admin.
func (s *Store) EnsureDefaultAdminUser(ctx context.Context, username, subsonicPassword string) error {
	username = strings.TrimSpace(username)
	if username == "" {
		username = "admin"
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var exists string
	err = tx.QueryRowContext(ctx, `SELECT id FROM users WHERE id = ?`, repo.DefaultUserID).Scan(&exists)
	if err == nil {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET role = 'admin', is_guest = 0, enabled = 1 WHERE id = ?`, repo.DefaultUserID); err != nil {
			return err
		}
		return tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	// Migrate existing admin user row (with non-'default' id) to id='default'.
	var oldID, pwHash, subPw string
	var createdAt int64
	err = tx.QueryRowContext(ctx, `SELECT id, password_hash, subsonic_password, created_at FROM users WHERE username = ?`, username).
		Scan(&oldID, &pwHash, &subPw, &createdAt)
	if err == nil && oldID != repo.DefaultUserID {
		if _, err := tx.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, oldID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO users(id, username, password_hash, subsonic_password, role, is_guest, enabled, created_at)
			VALUES (?, ?, ?, ?, 'admin', 0, 1, ?)
		`, repo.DefaultUserID, username, pwHash, subPw, createdAt); err != nil {
			return err
		}
		// Merge any rows owned by oldID into 'default' safely.
		if _, err := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO user_track_states(user_id, track_id, is_starred, is_disliked, rating, play_count, skip_count, total_played_ms, affinity_score, last_played_at, updated_at)
			SELECT ?, track_id, is_starred, is_disliked, rating, play_count, skip_count, total_played_ms, affinity_score, last_played_at, updated_at
			FROM user_track_states WHERE user_id = ?
		`, repo.DefaultUserID, oldID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM user_track_states WHERE user_id = ?`, oldID); err != nil {
			return err
		}
		for _, tbl := range []string{"play_events", "playlists", "import_jobs", "source_accounts"} {
			if _, err := tx.ExecContext(ctx, `UPDATE `+tbl+` SET user_id = ? WHERE user_id = ?`, repo.DefaultUserID, oldID); err != nil {
				return err
			}
		}
		return tx.Commit()
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO users(id, username, password_hash, subsonic_password, role, is_guest, enabled, created_at)
		VALUES (?, ?, '', ?, 'admin', 0, 1, ?)
	`, repo.DefaultUserID, username, subsonicPassword, pkg.NowMillis()); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) CreateUser(ctx context.Context, u *domain.User) error {
	if u.ID == "" {
		u.ID = pkg.NewID()
	}
	u.Username = strings.TrimSpace(u.Username)
	if u.Role == "" {
		u.Role = "user"
	}
	u.CreatedAt = pkg.NowMillis()
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO users(id, username, password_hash, subsonic_password, role, is_guest, enabled, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, u.ID, u.Username, u.PasswordHash, u.SubsonicPassword, u.Role, boolToInt(u.IsGuest), boolToInt(u.Enabled), u.CreatedAt)
	return err
}

func scanUser(scanner interface{ Scan(dest ...any) error }) (*domain.User, error) {
	var u domain.User
	var isGuest, enabled int
	if err := scanner.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.SubsonicPassword, &u.Role, &isGuest, &enabled, &u.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, repo.ErrNotFound
		}
		return nil, err
	}
	u.IsGuest = isGuest == 1
	u.Enabled = enabled == 1
	return &u, nil
}

func (s *Store) ListUsers(ctx context.Context) ([]domain.User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, username, password_hash, subsonic_password, role, is_guest, enabled, created_at FROM users ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.User, 0)
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *u)
	}
	return out, rows.Err()
}

func (s *Store) GetUserByID(ctx context.Context, id string) (*domain.User, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id, username, password_hash, subsonic_password, role, is_guest, enabled, created_at FROM users WHERE id = ?`, id)
	return scanUser(row)
}

func (s *Store) GetUserByUsername(ctx context.Context, username string) (*domain.User, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id, username, password_hash, subsonic_password, role, is_guest, enabled, created_at FROM users WHERE username = ?`, username)
	return scanUser(row)
}

func (s *Store) UpgradeGuestUser(ctx context.Context, userID, username, passwordHash, subsonicPassword string) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE users SET username = ?, password_hash = ?, subsonic_password = ?, role = 'user', is_guest = 0, enabled = 1
		WHERE id = ? AND is_guest = 1
	`, strings.TrimSpace(username), passwordHash, subsonicPassword, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return repo.ErrNotFound
	}
	return nil
}

func (s *Store) MergeGuestUser(ctx context.Context, guestID, targetUserID string) error {
	if guestID == "" || targetUserID == "" || guestID == targetUserID {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO user_track_states(user_id, track_id, is_starred, is_disliked, rating, play_count, skip_count, total_played_ms, affinity_score, last_played_at, updated_at)
		SELECT ?, track_id, is_starred, is_disliked, rating, play_count, skip_count, total_played_ms, affinity_score, last_played_at, updated_at
		FROM user_track_states WHERE user_id = ?
		ON CONFLICT(user_id, track_id) DO UPDATE SET
			is_starred = MAX(user_track_states.is_starred, excluded.is_starred),
			is_disliked = CASE WHEN MAX(user_track_states.is_starred, excluded.is_starred) = 1 THEN 0 ELSE MAX(user_track_states.is_disliked, excluded.is_disliked) END,
			rating = MAX(user_track_states.rating, excluded.rating),
			play_count = user_track_states.play_count + excluded.play_count,
			skip_count = user_track_states.skip_count + excluded.skip_count,
			total_played_ms = user_track_states.total_played_ms + excluded.total_played_ms,
			affinity_score = user_track_states.affinity_score + excluded.affinity_score,
			last_played_at = MAX(user_track_states.last_played_at, excluded.last_played_at),
			updated_at = MAX(user_track_states.updated_at, excluded.updated_at)
	`, targetUserID, guestID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM user_track_states WHERE user_id = ?`, guestID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT OR IGNORE INTO user_catalog_dislikes(user_id, catalog_id, created_at)
		SELECT ?, catalog_id, created_at FROM user_catalog_dislikes WHERE user_id = ?
	`, targetUserID, guestID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM user_catalog_dislikes WHERE user_id = ?`, guestID); err != nil {
		return err
	}
	var guestFavID, targetFavID string
	_ = tx.QueryRowContext(ctx, `SELECT id FROM playlists WHERE user_id = ? AND source_origin = ? LIMIT 1`, guestID, repo.FavoritesPlaylistOrigin).Scan(&guestFavID)
	_ = tx.QueryRowContext(ctx, `SELECT id FROM playlists WHERE user_id = ? AND source_origin = ? LIMIT 1`, targetUserID, repo.FavoritesPlaylistOrigin).Scan(&targetFavID)
	if guestFavID != "" && targetFavID != "" {
		if _, err := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO playlist_tracks(playlist_id, track_id, position, added_at)
			SELECT ?, track_id, position, added_at FROM playlist_tracks WHERE playlist_id = ?
		`, targetFavID, guestFavID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO playlist_catalog_tracks(playlist_id, catalog_id, position, added_at)
			SELECT ?, catalog_id, position, added_at FROM playlist_catalog_tracks WHERE playlist_id = ?
		`, targetFavID, guestFavID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE playlists SET track_count = (
				(SELECT COUNT(1) FROM playlist_tracks WHERE playlist_id = ?) +
				(SELECT COUNT(1) FROM playlist_catalog_tracks WHERE playlist_id = ?)
			), updated_at = ?
			WHERE id = ?
		`, targetFavID, targetFavID, pkg.NowMillis(), targetFavID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM playlists WHERE id = ?`, guestFavID); err != nil {
			return err
		}
	}
	for _, tbl := range []string{"play_events", "playlists", "import_jobs"} {
		if _, err := tx.ExecContext(ctx, `UPDATE `+tbl+` SET user_id = ? WHERE user_id = ?`, targetUserID, guestID); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM users WHERE id = ? AND is_guest = 1`, guestID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) SetUserEnabled(ctx context.Context, id string, enabled bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE users SET enabled = ? WHERE id = ?`, boolToInt(enabled), id)
	return err
}

func (s *Store) DeleteUser(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, id)
	return err
}

func (s *Store) ListCacheJobs(ctx context.Context, limit int) ([]domain.CacheJob, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, asset_id, track_id, target_tier, priority, quality_pref, status, progress_pct, attempts, next_retry_at, last_error, created_at, updated_at
		FROM cache_jobs ORDER BY updated_at DESC LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.CacheJob, 0)
	for rows.Next() {
		var j domain.CacheJob
		if err := rows.Scan(&j.ID, &j.AssetID, &j.TrackID, &j.TargetTier, &j.Priority, &j.QualityPref,
			&j.Status, &j.ProgressPct, &j.Attempts, &j.NextRetryAt, &j.LastError, &j.CreatedAt, &j.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

func (s *Store) RetryFailedCacheJobs(ctx context.Context) (int64, error) {
	now := pkg.NowMillis()
	res, err := s.db.ExecContext(ctx, `
		UPDATE cache_jobs SET status = 'queued', attempts = 0, next_retry_at = ?, last_error = '', updated_at = ?
		WHERE status = 'failed'
	`, now, now)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Store) ClearCompletedCacheJobs(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM cache_jobs WHERE status = 'done'`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Store) GetLibraryCounts(ctx context.Context) (*domain.LibraryCounts, error) {
	c := &domain.LibraryCounts{}
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM tracks`).Scan(&c.Tracks)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM tracks WHERE is_virtual_slice = 1`).Scan(&c.VirtualSlices)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM collections`).Scan(&c.Collections)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM playlists`).Scan(&c.Playlists)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM tags`).Scan(&c.Tags)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM users`).Scan(&c.Users)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM import_jobs`).Scan(&c.Imports)
	since := pkg.NowMillis() - 24*3600*1000
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM play_events WHERE started_at >= ?`, since).Scan(&c.PlayEvents24h)
	return c, nil
}

func (s *Store) GetTrackState(ctx context.Context, userID, trackID string) (*domain.UserTrackState, error) {
	if userID == "" {
		userID = repo.DefaultUserID
	}
	row := s.db.QueryRowContext(ctx, `
		SELECT user_id, track_id, is_starred, is_disliked, rating, play_count, skip_count, total_played_ms, affinity_score, last_played_at, updated_at
		FROM user_track_states WHERE user_id = ? AND track_id = ?
	`, userID, trackID)
	var st domain.UserTrackState
	var starred, disliked int
	if err := row.Scan(&st.UserID, &st.TrackID, &starred, &disliked, &st.Rating, &st.PlayCount,
		&st.SkipCount, &st.TotalPlayedMS, &st.AffinityScore, &st.LastPlayedAt, &st.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return &domain.UserTrackState{UserID: userID, TrackID: trackID}, nil
		}
		return nil, err
	}
	st.IsStarred = starred == 1
	st.IsDisliked = disliked == 1
	return &st, nil
}

func (s *Store) ListStarredTracks(ctx context.Context, userID string) ([]domain.TrackView, error) {
	return s.ListTracks(ctx, repo.ListTracksFilter{UserID: userID, StarredOnly: true, Limit: 500})
}

// ScorePlayEvent maps a playback event to play/skip counts and affinity delta.
// It inspects completion_ratio and played_ms so manual skips after long listening
// (e.g. pressing Next during a song's outro) are rewarded instead of penalized.
func ScorePlayEvent(endReason string, playedMS int64, completionRatio float64) (playInc, skipInc int, deltaAffinity float64) {
	switch endReason {
	case "repeat":
		return 1, 0, 2.0
	case "completed":
		return 1, 0, 1.2
	case "error_skip", "stream", "started":
		return 0, 0, 0.0
	case "early_skip":
		if playedMS >= 30000 {
			return 0, 0, 0.0
		}
		return 0, 1, -0.55
	case "mid_skip":
		if completionRatio >= 0.85 || playedMS >= 180000 {
			return 1, 0, 1.1
		}
		if completionRatio >= 0.55 || playedMS >= 120000 {
			return 1, 0, 0.5
		}
		if completionRatio >= 0.30 || playedMS >= 60000 {
			return 0, 0, 0.1
		}
		return 0, 1, -0.25
	default:
		if completionRatio >= 0.80 || playedMS >= 180000 {
			return 1, 0, 1.0
		}
		if completionRatio >= 0.55 || playedMS >= 120000 {
			return 1, 0, 0.5
		}
		return 0, 0, 0.0
	}
}

// EnsureAffinityV2 recomputes user_track_states play/skip/affinity columns once
// using the completion-aware ScorePlayEvent formula, fixing historical mid_skip penalties.
func (s *Store) EnsureAffinityV2(ctx context.Context) error {
	if v, err := s.GetAppSetting(ctx, "affinity_v2_recomputed"); err == nil && v == "1" {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	type aggKey struct {
		userID  string
		trackID string
	}
	type aggVal struct {
		plays    int
		skips    int
		playedMS int64
		aff      float64
	}
	agg := make(map[aggKey]*aggVal)

	rows, err := tx.QueryContext(ctx, `SELECT user_id, track_id, end_reason, played_ms, completion_ratio FROM play_events`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var uid, tid, reason string
		var pms int64
		var cr float64
		if err := rows.Scan(&uid, &tid, &reason, &pms, &cr); err != nil {
			_ = rows.Close()
			return err
		}
		pInc, sInc, dAff := ScorePlayEvent(reason, pms, cr)
		k := aggKey{userID: uid, trackID: tid}
		cur := agg[k]
		if cur == nil {
			cur = &aggVal{}
			agg[k] = cur
		}
		cur.plays += pInc
		cur.skips += sInc
		if pms > 0 {
			cur.playedMS += pms
		}
		cur.aff += dAff
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()

	now := pkg.NowMillis()
	if _, err := tx.ExecContext(ctx, `UPDATE user_track_states SET play_count = 0, skip_count = 0, affinity_score = 0`); err != nil {
		return err
	}
	for k, v := range agg {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO user_track_states(user_id, track_id, play_count, skip_count, total_played_ms, affinity_score, last_played_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(user_id, track_id) DO UPDATE SET
				play_count = excluded.play_count,
				skip_count = excluded.skip_count,
				affinity_score = CASE
					WHEN user_track_states.is_starred = 1 AND excluded.affinity_score < 0 THEN 0
					ELSE excluded.affinity_score
				END,
				updated_at = excluded.updated_at
		`, k.userID, k.trackID, v.plays, v.skips, v.playedMS, v.aff, now, now)
		if err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO app_settings(key, value, updated_at) VALUES ('affinity_v2_recomputed', '1', ?)
		ON CONFLICT(key) DO UPDATE SET value = '1', updated_at = excluded.updated_at
	`, now)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) RecordPlayEvent(ctx context.Context, ev *domain.PlayEvent) error {
	now := pkg.NowMillis()
	if ev.ID == "" {
		ev.ID = pkg.NewID()
	}
	if ev.UserID == "" {
		ev.UserID = repo.DefaultUserID
	}
	if ev.StartedAt == 0 {
		ev.StartedAt = now
	}
	if ev.ClientType == "" {
		ev.ClientType = "web"
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	_, err = tx.ExecContext(ctx, `
		INSERT INTO play_events(id, user_id, track_id, started_at, played_ms, completion_ratio, end_reason, mode_context, hour_of_day, weekday, client_type)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, ev.ID, ev.UserID, ev.TrackID, ev.StartedAt, ev.PlayedMS, ev.CompletionRatio, ev.EndReason,
		ev.ModeContext, ev.HourOfDay, ev.Weekday, ev.ClientType)
	if err != nil {
		return err
	}

	playInc, skipInc, deltaAffinity := ScorePlayEvent(ev.EndReason, ev.PlayedMS, ev.CompletionRatio)

	_, err = tx.ExecContext(ctx, `
		INSERT INTO user_track_states(user_id, track_id, play_count, skip_count, total_played_ms, affinity_score, last_played_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(user_id, track_id) DO UPDATE SET
			play_count = play_count + excluded.play_count,
			skip_count = skip_count + excluded.skip_count,
			total_played_ms = total_played_ms + excluded.total_played_ms,
			affinity_score = CASE
				WHEN user_track_states.is_starred = 1 AND (affinity_score + excluded.affinity_score) < 0 THEN 0
				ELSE affinity_score + excluded.affinity_score
			END,
			last_played_at = excluded.last_played_at,
			updated_at = excluded.updated_at
	`, ev.UserID, ev.TrackID, playInc, skipInc, ev.PlayedMS, deltaAffinity, now, now)
	if err != nil {
		return err
	}

	return tx.Commit()
}

// --- Cache Stats, Eviction & Jobs ---

func (s *Store) GetCacheStats(ctx context.Context, policy string, maxL2MB int64) (*domain.CacheStats, error) {
	st := &domain.CacheStats{
		Policy:  policy,
		MaxL2MB: maxL2MB,
	}
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(1), COALESCE(SUM(cache_size_bytes), 0) FROM media_assets WHERE cache_tier != 'none'`).Scan(&st.AssetCount, &st.AssetBytes)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(1), COALESCE(SUM(slice_size_bytes), 0) FROM tracks WHERE slice_cache_tier != 'none'`).Scan(&st.SliceCount, &st.SliceBytes)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM tracks WHERE is_pinned = 1`).Scan(&st.PinnedCount)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM cache_jobs WHERE status = 'queued'`).Scan(&st.QueuedJobs)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM cache_jobs WHERE status = 'running'`).Scan(&st.RunningJobs)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM cache_jobs WHERE status = 'failed'`).Scan(&st.FailedJobs)
	st.TotalBytes = st.AssetBytes + st.SliceBytes
	return st, nil
}

func (s *Store) ListEvictableSlices(ctx context.Context, limit int) ([]domain.Track, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT t.id, t.asset_id, t.collection_id, t.slice_cache_path, t.slice_size_bytes, t.last_accessed_at
		FROM tracks t
		LEFT JOIN user_track_states u ON u.track_id = t.id AND u.user_id = 'default'
		WHERE t.slice_cache_tier = 'l2'
			AND t.is_pinned = 0
			AND COALESCE(u.is_starred, 0) = 0
			AND NOT EXISTS (
				SELECT 1 FROM playlist_tracks pt
				INNER JOIN playlists p ON p.id = pt.playlist_id
				WHERE pt.track_id = t.id AND p.is_pinned = 1
			)
		ORDER BY t.last_accessed_at ASC, t.updated_at ASC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]domain.Track, 0)
	for rows.Next() {
		var t domain.Track
		if err := rows.Scan(&t.ID, &t.AssetID, &t.CollectionID, &t.SliceCachePath, &t.SliceSizeBytes, &t.LastAccessedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) ListEvictableAssets(ctx context.Context, limit int) ([]domain.MediaAsset, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT a.id, a.collection_id, a.cache_path, a.cache_size_bytes, a.last_accessed_at
		FROM media_assets a
		WHERE a.cache_tier = 'l2'
			AND NOT EXISTS (
				SELECT 1 FROM tracks t
				LEFT JOIN user_track_states u ON u.track_id = t.id AND u.user_id = 'default'
				WHERE t.asset_id = a.id AND (t.is_pinned = 1 OR COALESCE(u.is_starred, 0) = 1)
			)
			AND NOT EXISTS (
				SELECT 1 FROM tracks t
				INNER JOIN playlist_tracks pt ON pt.track_id = t.id
				INNER JOIN playlists p ON p.id = pt.playlist_id
				WHERE t.asset_id = a.id AND p.is_pinned = 1
			)
		ORDER BY a.last_accessed_at ASC, a.created_at ASC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]domain.MediaAsset, 0)
	for rows.Next() {
		var a domain.MediaAsset
		if err := rows.Scan(&a.ID, &a.CollectionID, &a.CachePath, &a.CacheSizeBytes, &a.LastAccessedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) ClearSliceCache(ctx context.Context, trackID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE tracks SET slice_cache_tier = 'none', slice_cache_path = '', slice_size_bytes = 0 WHERE id = ?`, trackID)
	return err
}

func (s *Store) ClearAssetCache(ctx context.Context, assetID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE media_assets SET cache_tier = 'none', cache_path = '', cache_size_bytes = 0 WHERE id = ?`, assetID)
	return err
}

func (s *Store) EnqueueCacheJob(ctx context.Context, job *domain.CacheJob) error {
	now := pkg.NowMillis()
	if job.ID == "" {
		job.ID = pkg.NewID()
	}
	if job.TargetTier == "" {
		job.TargetTier = "l2"
	}
	if job.QualityPref == "" {
		job.QualityPref = "high"
	}
	if job.Status == "" {
		job.Status = "queued"
	}
	// Deduplicate pending/running job for the same (asset_id, track_id).
	var existing int
	_ = s.db.QueryRowContext(ctx, `
		SELECT COUNT(1) FROM cache_jobs
		WHERE asset_id = ? AND track_id = ? AND status IN ('queued', 'running')
	`, job.AssetID, job.TrackID).Scan(&existing)
	if existing > 0 {
		return nil
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO cache_jobs(id, asset_id, track_id, target_tier, priority, quality_pref, status, progress_pct, attempts, next_retry_at, last_error, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, 0, 0, ?, '', ?, ?)
	`, job.ID, job.AssetID, job.TrackID, job.TargetTier, job.Priority, job.QualityPref, job.Status, now, now, now)
	return err
}

func (s *Store) ClaimNextCacheJob(ctx context.Context, now int64) (*domain.CacheJob, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	row := tx.QueryRowContext(ctx, `
		SELECT id, asset_id, track_id, target_tier, priority, quality_pref, status, progress_pct, attempts, next_retry_at, last_error, created_at, updated_at
		FROM cache_jobs
		WHERE status = 'queued' AND next_retry_at <= ?
		ORDER BY priority DESC, created_at ASC
		LIMIT 1
	`, now)

	var j domain.CacheJob
	if err := row.Scan(&j.ID, &j.AssetID, &j.TrackID, &j.TargetTier, &j.Priority, &j.QualityPref,
		&j.Status, &j.ProgressPct, &j.Attempts, &j.NextRetryAt, &j.LastError, &j.CreatedAt, &j.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, repo.ErrNotFound
		}
		return nil, err
	}
	j.Status = "running"
	j.Attempts++
	j.UpdatedAt = now
	if _, err := tx.ExecContext(ctx, `UPDATE cache_jobs SET status = 'running', attempts = ?, updated_at = ? WHERE id = ?`, j.Attempts, now, j.ID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &j, nil
}

func (s *Store) UpdateCacheJob(ctx context.Context, id, status string, progressPct, attempts int, nextRetryAt int64, lastErr string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE cache_jobs SET status = ?, progress_pct = ?, attempts = ?, next_retry_at = ?, last_error = ?, updated_at = ?
		WHERE id = ?
	`, status, progressPct, attempts, nextRetryAt, fmt.Sprintf("%.500s", lastErr), pkg.NowMillis(), id)
	return err
}

// --- Platform Charts ---

func normChartMatchKey(title, artist string) string {
	norm := func(v string) string {
		v = strings.ToLower(strings.TrimSpace(v))
		var b strings.Builder
		for _, r := range v {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r > 127 {
				if r == ' ' || r == '\t' || r == '\n' || r == '（' || r == '）' || r == '【' || r == '】' || r == '·' || r == '、' {
					continue
				}
				b.WriteRune(r)
			}
		}
		return b.String()
	}
	return norm(title) + "\x00" + norm(artist)
}

func (s *Store) UpsertPlatformChart(ctx context.Context, chart *domain.PlatformChart) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO platform_charts(id, platform, name, description, cover_url, track_count, updated_at, last_error)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			platform = excluded.platform,
			name = excluded.name,
			description = excluded.description,
			cover_url = CASE WHEN excluded.cover_url != '' THEN excluded.cover_url ELSE platform_charts.cover_url END
	`, chart.ID, chart.Platform, chart.Name, chart.Description, chart.CoverURL, chart.TrackCount, chart.UpdatedAt, chart.LastError)
	return err
}

func scanPlatformChart(scanner interface{ Scan(dest ...any) error }) (*domain.PlatformChart, error) {
	var c domain.PlatformChart
	if err := scanner.Scan(&c.ID, &c.Platform, &c.Name, &c.Description, &c.CoverURL, &c.TrackCount, &c.UpdatedAt, &c.LastError); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, repo.ErrNotFound
		}
		return nil, err
	}
	return &c, nil
}

func (s *Store) GetPlatformChart(ctx context.Context, chartID string) (*domain.PlatformChart, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, platform, name, description, cover_url, track_count, updated_at, last_error
		FROM platform_charts WHERE id = ?
	`, chartID)
	return scanPlatformChart(row)
}

func (s *Store) ListPlatformCharts(ctx context.Context) ([]domain.PlatformChart, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, platform, name, description, cover_url, track_count, updated_at, last_error
		FROM platform_charts
		ORDER BY CASE platform
			WHEN 'netease' THEN 1
			WHEN 'qq' THEN 2
			WHEN 'douyin' THEN 3
			WHEN 'apple' THEN 4
			WHEN 'bilibili' THEN 5
			ELSE 6
		END, id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]domain.PlatformChart, 0)
	for rows.Next() {
		c, err := scanPlatformChart(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

func (s *Store) ReplacePlatformChartItems(ctx context.Context, chartID string, items []domain.PlatformChartItem) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	type prevItem struct {
		id             string
		matchedTrackID string
	}
	prevByKey := make(map[string]prevItem)
	rows, err := tx.QueryContext(ctx, `
		SELECT id, title, artist, matched_track_id FROM platform_chart_items WHERE chart_id = ?
	`, chartID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id, title, artist, matched string
		if err := rows.Scan(&id, &title, &artist, &matched); err != nil {
			_ = rows.Close()
			return err
		}
		key := normChartMatchKey(title, artist)
		if _, exists := prevByKey[key]; !exists || matched != "" {
			prevByKey[key] = prevItem{id: id, matchedTrackID: matched}
		}
	}
	if err := rows.Close(); err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM platform_chart_items WHERE chart_id = ?`, chartID); err != nil {
		return err
	}

	usedIDs := make(map[string]bool, len(items))
	firstCover := ""
	for i := range items {
		it := &items[i]
		it.ChartID = chartID
		if it.RankNo <= 0 {
			it.RankNo = i + 1
		}
		key := normChartMatchKey(it.Title, it.Artist)
		if prev, ok := prevByKey[key]; ok {
			if it.MatchedTrackID == "" && prev.matchedTrackID != "" {
				it.MatchedTrackID = prev.matchedTrackID
			}
			if it.ID == "" && prev.id != "" && !usedIDs[prev.id] {
				it.ID = prev.id
			}
		}
		if it.ID == "" || usedIDs[it.ID] {
			it.ID = pkg.NewID()
		}
		usedIDs[it.ID] = true
		if firstCover == "" && strings.TrimSpace(it.CoverURL) != "" {
			firstCover = strings.TrimSpace(it.CoverURL)
		}

		if _, err := tx.ExecContext(ctx, `
			INSERT INTO platform_chart_items(id, chart_id, rank_no, title, artist, album, duration_ms, cover_url, matched_track_id)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, it.ID, it.ChartID, it.RankNo, it.Title, it.Artist, it.Album, it.DurationMS, it.CoverURL, it.MatchedTrackID); err != nil {
			return err
		}
	}

	now := pkg.NowMillis()
	if _, err := tx.ExecContext(ctx, `
		UPDATE platform_charts SET
			track_count = ?,
			cover_url = CASE WHEN cover_url = '' AND ? != '' THEN ? ELSE cover_url END,
			updated_at = ?,
			last_error = ''
		WHERE id = ?
	`, len(items), firstCover, firstCover, now, chartID); err != nil {
		return err
	}

	return tx.Commit()
}

func scanPlatformChartItem(scanner interface{ Scan(dest ...any) error }) (*domain.PlatformChartItem, error) {
	var it domain.PlatformChartItem
	if err := scanner.Scan(&it.ID, &it.ChartID, &it.RankNo, &it.Title, &it.Artist, &it.Album, &it.DurationMS, &it.CoverURL, &it.MatchedTrackID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, repo.ErrNotFound
		}
		return nil, err
	}
	return &it, nil
}

func (s *Store) ListPlatformChartItems(ctx context.Context, chartID string) ([]domain.PlatformChartItem, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, chart_id, rank_no, title, artist, album, duration_ms, cover_url, matched_track_id
		FROM platform_chart_items
		WHERE chart_id = ?
		ORDER BY rank_no ASC
	`, chartID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]domain.PlatformChartItem, 0)
	for rows.Next() {
		it, err := scanPlatformChartItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *it)
	}
	return out, rows.Err()
}

func (s *Store) GetPlatformChartItem(ctx context.Context, itemID string) (*domain.PlatformChartItem, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, chart_id, rank_no, title, artist, album, duration_ms, cover_url, matched_track_id
		FROM platform_chart_items WHERE id = ?
	`, itemID)
	return scanPlatformChartItem(row)
}

func (s *Store) LinkChartItemTrack(ctx context.Context, itemID, trackID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE platform_chart_items SET matched_track_id = ? WHERE id = ?`, trackID, itemID)
	return err
}

func (s *Store) SetPlatformChartError(ctx context.Context, chartID, lastErr string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE platform_charts SET last_error = ? WHERE id = ?
	`, fmt.Sprintf("%.500s", lastErr), chartID)
	return err
}

package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"xmusic/internal/domain"
	"xmusic/internal/pkg"
	"xmusic/internal/repo"
)

var (
	catalogBracketRe = regexp.MustCompile(`[【\[(（][^】\])）]*[】\])）]`)
	catalogPunctRe   = regexp.MustCompile(`[\s\-_—·.,!?;:'"“”‘’/\\|()\[\]{}【】（）《》~` + "`" + `]+`)
)

// NormalizeCatalogDedupKey produces a stable canonical key for title + primary artist dedup.
func NormalizeCatalogDedupKey(title, artist string) string {
	t := strings.ToLower(strings.TrimSpace(catalogBracketRe.ReplaceAllString(title, "")))
	if t == "" {
		t = strings.ToLower(strings.TrimSpace(title))
	}
	t = catalogPunctRe.ReplaceAllString(t, "")

	primaryArtist := artist
	for _, sep := range []string{" / ", "/", ";", "；", ",", "，", "、", "&", " feat.", " ft."} {
		if idx := strings.Index(strings.ToLower(primaryArtist), sep); idx > 0 {
			primaryArtist = primaryArtist[:idx]
		}
	}
	a := strings.ToLower(strings.TrimSpace(primaryArtist))
	a = catalogPunctRe.ReplaceAllString(a, "")
	if t == "" {
		return ""
	}
	return t + "|" + a
}

func mergeCatalogTags(existingJSON string, incoming []string) string {
	seen := make(map[string]bool)
	out := make([]string, 0, len(incoming))
	var existing []string
	if existingJSON != "" {
		_ = json.Unmarshal([]byte(existingJSON), &existing)
	}
	for _, tg := range existing {
		tg = strings.TrimSpace(tg)
		if tg == "" || seen[strings.ToLower(tg)] {
			continue
		}
		seen[strings.ToLower(tg)] = true
		out = append(out, tg)
	}
	for _, tg := range incoming {
		tg = strings.TrimSpace(tg)
		if tg == "" || seen[strings.ToLower(tg)] {
			continue
		}
		seen[strings.ToLower(tg)] = true
		out = append(out, tg)
		if len(out) >= 12 {
			break
		}
	}
	b, _ := json.Marshal(out)
	return string(b)
}

func scanCatalogSong(scanner interface{ Scan(dest ...any) error }) (*domain.CatalogSong, error) {
	var cs domain.CatalogSong
	var tagsJSON string
	if err := scanner.Scan(
		&cs.ID, &cs.DedupKey, &cs.SourcePlatform, &cs.ExternalID,
		&cs.Title, &cs.Artist, &cs.Album, &cs.DurationMS, &cs.CoverURL,
		&cs.Genre, &cs.Mood, &cs.Scene, &cs.Language, &cs.Era, &tagsJSON,
		&cs.LyricsSnippet, &cs.AISummary, &cs.AITaggedAt,
		&cs.Popularity, &cs.MatchedTrackID, &cs.FailCount, &cs.LastFailedAt,
		&cs.DiscoveredAt, &cs.UpdatedAt,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, repo.ErrNotFound
		}
		return nil, err
	}
	if tagsJSON != "" {
		_ = json.Unmarshal([]byte(tagsJSON), &cs.Tags)
	}
	return &cs, nil
}

const catalogSelectCols = `
	id, dedup_key, source_platform, external_id,
	title, artist, album, duration_ms, cover_url,
	genre, mood, scene, language, era, tags_json,
	lyrics_snippet, ai_summary, ai_tagged_at,
	popularity, matched_track_id, fail_count, last_failed_at,
	discovered_at, updated_at
`

const catalogSelectColsPrefixed = `
	cs.id, cs.dedup_key, cs.source_platform, cs.external_id,
	cs.title, cs.artist, cs.album, cs.duration_ms, cs.cover_url,
	cs.genre, cs.mood, cs.scene, cs.language, cs.era, cs.tags_json,
	cs.lyrics_snippet, cs.ai_summary, cs.ai_tagged_at,
	cs.popularity, cs.matched_track_id, cs.fail_count, cs.last_failed_at,
	cs.discovered_at, cs.updated_at
`

func scanCatalogSongWithPos(scanner interface{ Scan(dest ...any) error }) (*domain.CatalogSong, int, int64, error) {
	var cs domain.CatalogSong
	var tagsJSON string
	var pos int
	var addedAt int64
	if err := scanner.Scan(
		&cs.ID, &cs.DedupKey, &cs.SourcePlatform, &cs.ExternalID,
		&cs.Title, &cs.Artist, &cs.Album, &cs.DurationMS, &cs.CoverURL,
		&cs.Genre, &cs.Mood, &cs.Scene, &cs.Language, &cs.Era, &tagsJSON,
		&cs.LyricsSnippet, &cs.AISummary, &cs.AITaggedAt,
		&cs.Popularity, &cs.MatchedTrackID, &cs.FailCount, &cs.LastFailedAt,
		&cs.DiscoveredAt, &cs.UpdatedAt,
		&pos, &addedAt,
	); err != nil {
		return nil, 0, 0, err
	}
	if tagsJSON != "" {
		_ = json.Unmarshal([]byte(tagsJSON), &cs.Tags)
	}
	return &cs, pos, addedAt, nil
}

// UpsertCatalogSongsReturningIDs inserts/updates songs in catalog_songs and returns
// the resolved playable ID for each song (existing local matched_track_id if already
// linked/matched in tracks, otherwise the cat_... catalog ID) preserving input order.
func (s *Store) UpsertCatalogSongsReturningIDs(ctx context.Context, songs []domain.CatalogSong) ([]string, error) {
	if len(songs) == 0 {
		return nil, nil
	}
	// Preload local tracks dedup map so imported tracks immediately reuse local library tracks.
	localByKey := make(map[string]string)
	if lRows, err := s.db.QueryContext(ctx, `SELECT id, title, artist FROM tracks`); err == nil {
		for lRows.Next() {
			var tid, t, a string
			if lRows.Scan(&tid, &t, &a) == nil {
				if k := NormalizeCatalogDedupKey(t, a); k != "" {
					if _, exists := localByKey[k]; !exists {
						localByKey[k] = tid
					}
				}
			}
		}
		lRows.Close()
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	now := pkg.NowMillis()
	ids := make([]string, 0, len(songs))
	for _, sg := range songs {
		title := strings.TrimSpace(sg.Title)
		if title == "" {
			continue
		}
		artist := strings.TrimSpace(sg.Artist)
		dedupKey := strings.TrimSpace(sg.DedupKey)
		if dedupKey == "" {
			dedupKey = NormalizeCatalogDedupKey(title, artist)
		}
		if dedupKey == "" {
			continue
		}
		localMatchID := localByKey[dedupKey]

		var existingID, existingTags, existingMatched string
		var existingPop float64
		qErr := tx.QueryRowContext(ctx, `SELECT id, tags_json, popularity, matched_track_id FROM catalog_songs WHERE dedup_key = ? LIMIT 1`, dedupKey).
			Scan(&existingID, &existingTags, &existingPop, &existingMatched)
		if errors.Is(qErr, sql.ErrNoRows) {
			id := sg.ID
			if id == "" {
				id = repo.CatalogIDPrefix + pkg.NewID()
			}
			tagsJSON := mergeCatalogTags("", sg.Tags)
			pop := sg.Popularity
			if pop <= 0 {
				pop = 60.0
			}
			if _, iErr := tx.ExecContext(ctx, `
				INSERT INTO catalog_songs(
					id, dedup_key, source_platform, external_id,
					title, artist, album, duration_ms, cover_url,
					genre, mood, scene, language, era, tags_json,
					popularity, matched_track_id, fail_count, last_failed_at,
					discovered_at, updated_at
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, 0, ?, ?)
			`, id, dedupKey, sg.SourcePlatform, sg.ExternalID,
				title, artist, strings.TrimSpace(sg.Album), sg.DurationMS, strings.TrimSpace(sg.CoverURL),
				strings.TrimSpace(sg.Genre), strings.TrimSpace(sg.Mood), strings.TrimSpace(sg.Scene), strings.TrimSpace(sg.Language), strings.TrimSpace(sg.Era), tagsJSON,
				pop, localMatchID, now, now); iErr != nil {
				return nil, iErr
			}
			if localMatchID != "" {
				ids = append(ids, localMatchID)
			} else {
				ids = append(ids, id)
			}
		} else if qErr != nil {
			return nil, qErr
		} else {
			matched := existingMatched
			if matched == "" && localMatchID != "" {
				matched = localMatchID
				_, _ = tx.ExecContext(ctx, `UPDATE catalog_songs SET matched_track_id = ?, updated_at = ? WHERE id = ?`, matched, now, existingID)
			}
			if strings.TrimSpace(sg.CoverURL) != "" {
				_, _ = tx.ExecContext(ctx, `UPDATE catalog_songs SET cover_url = CASE WHEN cover_url = '' THEN ? ELSE cover_url END, updated_at = ? WHERE id = ?`, strings.TrimSpace(sg.CoverURL), now, existingID)
			}
			if matched != "" {
				ids = append(ids, matched)
			} else {
				ids = append(ids, existingID)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return ids, nil
}

func (s *Store) UpsertCatalogSongs(ctx context.Context, songs []domain.CatalogSong) (added int, updated int, err error) {
	if len(songs) == 0 {
		return 0, 0, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = tx.Rollback() }()

	now := pkg.NowMillis()
	for _, sg := range songs {
		title := strings.TrimSpace(sg.Title)
		if title == "" {
			continue
		}
		artist := strings.TrimSpace(sg.Artist)
		dedupKey := strings.TrimSpace(sg.DedupKey)
		if dedupKey == "" {
			dedupKey = NormalizeCatalogDedupKey(title, artist)
		}
		if dedupKey == "" {
			continue
		}

		var existingID, existingTags string
		var existingPop float64
		qErr := tx.QueryRowContext(ctx, `SELECT id, tags_json, popularity FROM catalog_songs WHERE dedup_key = ? LIMIT 1`, dedupKey).Scan(&existingID, &existingTags, &existingPop)
		if errors.Is(qErr, sql.ErrNoRows) {
			id := sg.ID
			if id == "" {
				id = repo.CatalogIDPrefix + pkg.NewID()
			}
			tagsJSON := mergeCatalogTags("", sg.Tags)
			pop := sg.Popularity
			if pop <= 0 {
				pop = 50.0
			}
			if _, iErr := tx.ExecContext(ctx, `
				INSERT INTO catalog_songs(
					id, dedup_key, source_platform, external_id,
					title, artist, album, duration_ms, cover_url,
					genre, mood, scene, language, era, tags_json,
					popularity, matched_track_id, fail_count, last_failed_at,
					discovered_at, updated_at
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '', 0, 0, ?, ?)
			`, id, dedupKey, sg.SourcePlatform, sg.ExternalID,
				title, artist, strings.TrimSpace(sg.Album), sg.DurationMS, strings.TrimSpace(sg.CoverURL),
				strings.TrimSpace(sg.Genre), strings.TrimSpace(sg.Mood), strings.TrimSpace(sg.Scene), strings.TrimSpace(sg.Language), strings.TrimSpace(sg.Era), tagsJSON,
				pop, now, now); iErr != nil {
				return added, updated, iErr
			}
			added++
		} else if qErr != nil {
			return added, updated, qErr
		} else {
			tagsJSON := mergeCatalogTags(existingTags, sg.Tags)
			pop := existingPop
			if sg.Popularity > pop {
				pop = sg.Popularity
			}
			if _, uErr := tx.ExecContext(ctx, `
				UPDATE catalog_songs SET
					external_id = CASE WHEN external_id = '' AND ? != '' THEN ? ELSE external_id END,
					album = CASE WHEN album = '' AND ? != '' THEN ? ELSE album END,
					duration_ms = CASE WHEN duration_ms = 0 AND ? > 0 THEN ? ELSE duration_ms END,
					cover_url = CASE WHEN cover_url = '' AND ? != '' THEN ? ELSE cover_url END,
					genre = CASE WHEN genre = '' AND ? != '' THEN ? ELSE genre END,
					mood = CASE WHEN mood = '' AND ? != '' THEN ? ELSE mood END,
					scene = CASE WHEN scene = '' AND ? != '' THEN ? ELSE scene END,
					language = CASE WHEN language = '' AND ? != '' THEN ? ELSE language END,
					era = CASE WHEN era = '' AND ? != '' THEN ? ELSE era END,
					tags_json = ?,
					popularity = ?,
					updated_at = ?
				WHERE id = ?
			`, sg.ExternalID, sg.ExternalID,
				strings.TrimSpace(sg.Album), strings.TrimSpace(sg.Album),
				sg.DurationMS, sg.DurationMS,
				strings.TrimSpace(sg.CoverURL), strings.TrimSpace(sg.CoverURL),
				strings.TrimSpace(sg.Genre), strings.TrimSpace(sg.Genre),
				strings.TrimSpace(sg.Mood), strings.TrimSpace(sg.Mood),
				strings.TrimSpace(sg.Scene), strings.TrimSpace(sg.Scene),
				strings.TrimSpace(sg.Language), strings.TrimSpace(sg.Language),
				strings.TrimSpace(sg.Era), strings.TrimSpace(sg.Era),
				tagsJSON, pop, now, existingID); uErr != nil {
				return added, updated, uErr
			}
			updated++
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	return added, updated, nil
}

func (s *Store) GetCatalogSong(ctx context.Context, id string) (*domain.CatalogSong, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+catalogSelectCols+` FROM catalog_songs WHERE id = ? LIMIT 1`, id)
	return scanCatalogSong(row)
}

func (s *Store) ListCatalogCandidates(ctx context.Context, userID string, limit int) ([]domain.CatalogSong, error) {
	if userID == "" {
		userID = repo.DefaultUserID
	}
	if limit <= 0 || limit > 3000 {
		limit = 1200
	}
	cutoff := time.Now().Add(-7 * 24 * time.Hour).UnixMilli()
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+catalogSelectCols+`
		FROM catalog_songs cs
		WHERE cs.matched_track_id = ''
		  AND (cs.fail_count < 2 OR cs.last_failed_at < ?)
		  AND NOT EXISTS (
			SELECT 1 FROM user_catalog_dislikes d
			WHERE d.user_id = ? AND d.catalog_id = cs.id
		  )
		ORDER BY cs.popularity DESC, cs.updated_at DESC, cs.id ASC
		LIMIT ?
	`, cutoff, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]domain.CatalogSong, 0)
	for rows.Next() {
		cs, err := scanCatalogSong(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *cs)
	}
	return out, rows.Err()
}

// ListCatalogSongsByIDs fetches unmatched, non-disliked catalog songs for an explicit ID list
// (e.g. top-K hits returned by the in-memory 768-dim vector taste index).
func (s *Store) ListCatalogSongsByIDs(ctx context.Context, userID string, ids []string) ([]domain.CatalogSong, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	if userID == "" {
		userID = repo.DefaultUserID
	}
	cutoff := time.Now().Add(-7 * 24 * time.Hour).UnixMilli()
	out := make([]domain.CatalogSong, 0, len(ids))
	const chunkSize = 400
	for start := 0; start < len(ids); start += chunkSize {
		end := start + chunkSize
		if end > len(ids) {
			end = len(ids)
		}
		chunk := ids[start:end]
		placeholders := strings.Repeat("?,", len(chunk))
		placeholders = placeholders[:len(placeholders)-1]
		args := make([]any, 0, len(chunk)+2)
		for _, id := range chunk {
			args = append(args, id)
		}
		args = append(args, cutoff, userID)
		rows, err := s.db.QueryContext(ctx, `
			SELECT `+catalogSelectColsPrefixed+`
			FROM catalog_songs cs
			WHERE cs.id IN (`+placeholders+`)
			  AND cs.matched_track_id = ''
			  AND (cs.fail_count < 2 OR cs.last_failed_at < ?)
			  AND NOT EXISTS (
				SELECT 1 FROM user_catalog_dislikes d
				WHERE d.user_id = ? AND d.catalog_id = cs.id
			  )
		`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			cs, err := scanCatalogSong(rows)
			if err != nil {
				_ = rows.Close()
				return nil, err
			}
			out = append(out, *cs)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	return out, nil
}

// ListCatalogCandidatesDiverse draws a taste-stratified + exploratory pool across the entire
// catalog so recommendations are never trapped in the top-1200 songs tied at popularity=100.
// When deterministicSeed >= 0 (e.g. daily mode), ordering is deterministic for that seed.
func (s *Store) ListCatalogCandidatesDiverse(ctx context.Context, userID string, langs []string, genres []string, matchedLimit, exploreLimit int, deterministicSeed int64) ([]domain.CatalogSong, error) {
	if userID == "" {
		userID = repo.DefaultUserID
	}
	cutoff := time.Now().Add(-7 * 24 * time.Hour).UnixMilli()
	seen := make(map[string]bool, matchedLimit+exploreLimit)
	out := make([]domain.CatalogSong, 0, matchedLimit+exploreLimit)

	orderClause := "ORDER BY RANDOM()"
	if deterministicSeed >= 0 {
		shift := deterministicSeed % 997
		if shift < 0 {
			shift = -shift
		}
		orderClause = `ORDER BY ((unicode(substr(cs.id, length(cs.id)-2, 1)) * 131 + unicode(substr(cs.id, length(cs.id)-1, 1)) * 31 + unicode(substr(cs.id, length(cs.id), 1)) * 17 + ` + intToStr(int(shift)) + `) % 997), cs.popularity DESC, cs.id ASC`
	}

	fetchBucket := func(extraWhere string, extraArgs []any, lim int) error {
		if lim <= 0 {
			return nil
		}
		args := make([]any, 0, len(extraArgs)+3)
		args = append(args, cutoff, userID)
		args = append(args, extraArgs...)
		args = append(args, lim)
		q := `
			SELECT ` + catalogSelectColsPrefixed + `
			FROM catalog_songs cs
			WHERE cs.matched_track_id = ''
			  AND (cs.fail_count < 2 OR cs.last_failed_at < ?)
			  AND NOT EXISTS (
				SELECT 1 FROM user_catalog_dislikes d
				WHERE d.user_id = ? AND d.catalog_id = cs.id
			  )
			  ` + extraWhere + `
			` + orderClause + `
			LIMIT ?
		`
		rows, err := s.db.QueryContext(ctx, q, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			cs, err := scanCatalogSong(rows)
			if err != nil {
				return err
			}
			if !seen[cs.ID] {
				seen[cs.ID] = true
				out = append(out, *cs)
			}
		}
		return rows.Err()
	}

	if matchedLimit > 0 && (len(langs) > 0 || len(genres) > 0) {
		var conds []string
		var extraArgs []any
		if len(langs) > 0 {
			ph := strings.Repeat("?,", len(langs))
			conds = append(conds, "cs.language IN ("+ph[:len(ph)-1]+")")
			for _, l := range langs {
				extraArgs = append(extraArgs, l)
			}
		}
		if len(genres) > 0 {
			ph := strings.Repeat("?,", len(genres))
			conds = append(conds, "cs.genre IN ("+ph[:len(ph)-1]+")")
			for _, g := range genres {
				extraArgs = append(extraArgs, g)
			}
		}
		where := "AND cs.popularity >= 65 AND (" + strings.Join(conds, " AND ") + ")"
		if err := fetchBucket(where, extraArgs, matchedLimit); err != nil {
			return nil, err
		}
		// If AND was too narrow, top up with language-only high-popularity pool.
		if len(out) < matchedLimit/2 && len(langs) > 0 {
			ph := strings.Repeat("?,", len(langs))
			langArgs := make([]any, 0, len(langs))
			for _, l := range langs {
				langArgs = append(langArgs, l)
			}
			if err := fetchBucket("AND cs.popularity >= 65 AND cs.language IN ("+ph[:len(ph)-1]+")", langArgs, matchedLimit-len(out)); err != nil {
				return nil, err
			}
		}
	}

	if exploreLimit > 0 {
		if err := fetchBucket("AND cs.ai_tagged_at > 0 AND cs.popularity >= 55", nil, exploreLimit); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func intToStr(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func (s *Store) LinkCatalogSongTrack(ctx context.Context, catalogID, trackID string) error {
	now := pkg.NowMillis()
	_, err := s.db.ExecContext(ctx, `
		UPDATE catalog_songs
		SET matched_track_id = ?, fail_count = 0, last_failed_at = 0, updated_at = ?
		WHERE id = ?
	`, trackID, now, catalogID)
	return err
}

func (s *Store) MarkCatalogSongFailed(ctx context.Context, catalogID string) error {
	now := pkg.NowMillis()
	_, err := s.db.ExecContext(ctx, `
		UPDATE catalog_songs
		SET fail_count = fail_count + 1, last_failed_at = ?, updated_at = ?
		WHERE id = ?
	`, now, now, catalogID)
	return err
}

func (s *Store) SetCatalogDisliked(ctx context.Context, userID, catalogID string, disliked bool) error {
	if userID == "" {
		userID = repo.DefaultUserID
	}
	if disliked {
		_, err := s.db.ExecContext(ctx, `
			INSERT INTO user_catalog_dislikes(user_id, catalog_id, created_at)
			VALUES (?, ?, ?)
			ON CONFLICT(user_id, catalog_id) DO NOTHING
		`, userID, catalogID, pkg.NowMillis())
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM user_catalog_dislikes WHERE user_id = ? AND catalog_id = ?`, userID, catalogID)
	return err
}

func (s *Store) ReconcileCatalogLinks(ctx context.Context) (int, error) {
	tRows, err := s.db.QueryContext(ctx, `SELECT id, title, artist FROM tracks`)
	if err != nil {
		return 0, err
	}
	byKey := make(map[string]string)
	for tRows.Next() {
		var id, title, artist string
		if err := tRows.Scan(&id, &title, &artist); err != nil {
			_ = tRows.Close()
			return 0, err
		}
		k := NormalizeCatalogDedupKey(title, artist)
		if k != "" {
			if _, exists := byKey[k]; !exists {
				byKey[k] = id
			}
		}
	}
	_ = tRows.Close()
	if len(byKey) == 0 {
		return 0, nil
	}

	cRows, err := s.db.QueryContext(ctx, `SELECT id, dedup_key FROM catalog_songs WHERE matched_track_id = ''`)
	if err != nil {
		return 0, err
	}
	type pair struct{ catID, trackID string }
	var matches []pair
	for cRows.Next() {
		var cid, dkey string
		if err := cRows.Scan(&cid, &dkey); err != nil {
			_ = cRows.Close()
			return 0, err
		}
		if tid, ok := byKey[dkey]; ok {
			matches = append(matches, pair{catID: cid, trackID: tid})
		}
	}
	_ = cRows.Close()
	if len(matches) == 0 {
		return 0, nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	now := pkg.NowMillis()
	linked := 0
	for _, m := range matches {
		if _, err := tx.ExecContext(ctx, `
			UPDATE catalog_songs SET matched_track_id = ?, updated_at = ?
			WHERE id = ? AND matched_track_id = ''
		`, m.trackID, now, m.catID); err == nil {
			linked++
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return linked, nil
}

func (s *Store) GetCatalogStats(ctx context.Context) (*domain.CatalogStats, error) {
	st := &domain.CatalogStats{
		ByGenre:    make(map[string]int),
		ByLanguage: make(map[string]int),
	}
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM catalog_songs`).Scan(&st.TotalSongs)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM catalog_songs WHERE matched_track_id != ''`).Scan(&st.MaterializedSongs)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM catalog_songs WHERE matched_track_id = ''`).Scan(&st.UnlinkedSongs)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM catalog_songs WHERE matched_track_id = '' AND fail_count >= 2`).Scan(&st.FailedSongs)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM catalog_songs WHERE lyrics_snippet != ''`).Scan(&st.LyricsCount)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM catalog_songs WHERE ai_tagged_at > 0`).Scan(&st.AITaggedSongs)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM catalog_embeddings`).Scan(&st.IndexedSongs)

	gRows, err := s.db.QueryContext(ctx, `SELECT genre, COUNT(1) FROM catalog_songs WHERE genre != '' GROUP BY genre ORDER BY COUNT(1) DESC LIMIT 12`)
	if err == nil {
		for gRows.Next() {
			var k string
			var v int
			if gRows.Scan(&k, &v) == nil {
				st.ByGenre[k] = v
			}
		}
		_ = gRows.Close()
	}
	lRows, err := s.db.QueryContext(ctx, `SELECT language, COUNT(1) FROM catalog_songs WHERE language != '' GROUP BY language ORDER BY COUNT(1) DESC LIMIT 8`)
	if err == nil {
		for lRows.Next() {
			var k string
			var v int
			if lRows.Scan(&k, &v) == nil {
				st.ByLanguage[k] = v
			}
		}
		_ = lRows.Close()
	}
	return st, nil
}

func (s *Store) GetAppSetting(ctx context.Context, key string) (string, error) {
	var val string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key = ? LIMIT 1`, key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", repo.ErrNotFound
	}
	return val, err
}

func (s *Store) SetAppSetting(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO app_settings(key, value, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at
	`, key, value, pkg.NowMillis())
	return err
}

func (s *Store) ListCatalogSongsForEnrich(ctx context.Context, untaggedOnly bool, limit int) ([]domain.CatalogSong, error) {
	if limit <= 0 || limit > 50000 {
		limit = 50000
	}
	where := ""
	if untaggedOnly {
		where = "WHERE ai_tagged_at = 0"
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+catalogSelectCols+`
		FROM catalog_songs
		`+where+`
		ORDER BY popularity DESC, updated_at DESC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.CatalogSong, 0)
	for rows.Next() {
		cs, err := scanCatalogSong(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *cs)
	}
	return out, rows.Err()
}

func (s *Store) ListCatalogSongsNeedingVector(ctx context.Context, model string, dim int, limit int) ([]domain.CatalogSong, error) {
	if limit <= 0 || limit > 50000 {
		limit = 5000
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+catalogSelectCols+`
		FROM catalog_songs cs
		WHERE NOT EXISTS (
			SELECT 1 FROM catalog_embeddings ce
			WHERE ce.catalog_id = cs.id AND ce.model = ? AND ce.dim = ?
		)
		ORDER BY cs.popularity DESC, cs.updated_at DESC
		LIMIT ?
	`, model, dim, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.CatalogSong, 0)
	for rows.Next() {
		cs, err := scanCatalogSong(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *cs)
	}
	return out, rows.Err()
}

func (s *Store) UpdateCatalogSongLyrics(ctx context.Context, catalogID, lyricsSnippet string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE catalog_songs SET lyrics_snippet = ?, updated_at = ? WHERE id = ?
	`, strings.TrimSpace(lyricsSnippet), pkg.NowMillis(), catalogID)
	return err
}

func (s *Store) UpdateCatalogSongAI(ctx context.Context, catalogID, genre, mood, scene, language, era string, tags []string, summary string, taggedAt int64) error {
	var existingTags string
	_ = s.db.QueryRowContext(ctx, `SELECT tags_json FROM catalog_songs WHERE id = ?`, catalogID).Scan(&existingTags)
	mergedTags := mergeCatalogTags(existingTags, tags)
	if taggedAt == 0 {
		taggedAt = pkg.NowMillis()
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE catalog_songs SET
			genre = CASE WHEN ? != '' THEN ? ELSE genre END,
			mood = CASE WHEN ? != '' THEN ? ELSE mood END,
			scene = CASE WHEN ? != '' THEN ? ELSE scene END,
			language = CASE WHEN ? != '' THEN ? ELSE language END,
			era = CASE WHEN ? != '' THEN ? ELSE era END,
			tags_json = ?,
			ai_summary = CASE WHEN ? != '' THEN ? ELSE ai_summary END,
			ai_tagged_at = ?,
			updated_at = ?
		WHERE id = ?
	`, strings.TrimSpace(genre), strings.TrimSpace(genre),
		strings.TrimSpace(mood), strings.TrimSpace(mood),
		strings.TrimSpace(scene), strings.TrimSpace(scene),
		strings.TrimSpace(language), strings.TrimSpace(language),
		strings.TrimSpace(era), strings.TrimSpace(era),
		mergedTags,
		strings.TrimSpace(summary), strings.TrimSpace(summary),
		taggedAt, pkg.NowMillis(), catalogID)
	return err
}

func (s *Store) UpsertCatalogEmbedding(ctx context.Context, emb *domain.CatalogEmbedding) error {
	if emb.UpdatedAt == 0 {
		emb.UpdatedAt = pkg.NowMillis()
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO catalog_embeddings(catalog_id, model, dim, doc_hash, doc_text, vector_blob, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(catalog_id) DO UPDATE SET
			model = excluded.model,
			dim = excluded.dim,
			doc_hash = excluded.doc_hash,
			doc_text = excluded.doc_text,
			vector_blob = excluded.vector_blob,
			updated_at = excluded.updated_at
	`, emb.CatalogID, emb.Model, emb.Dim, emb.DocHash, emb.DocText, emb.VectorBlob, emb.UpdatedAt)
	return err
}

func (s *Store) ListCatalogEmbeddings(ctx context.Context, model string, dim int) ([]domain.CatalogEmbedding, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT catalog_id, model, dim, doc_hash, doc_text, vector_blob, updated_at
		FROM catalog_embeddings
		WHERE model = ? AND dim = ?
	`, model, dim)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.CatalogEmbedding, 0)
	for rows.Next() {
		var e domain.CatalogEmbedding
		if err := rows.Scan(&e.CatalogID, &e.Model, &e.Dim, &e.DocHash, &e.DocText, &e.VectorBlob, &e.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) ForEachCatalogEmbedding(ctx context.Context, model string, dim int, fn func(catalogID, docHash string, vectorBlob []byte) error) error {
	rows, err := s.db.QueryContext(ctx, `
		SELECT catalog_id, doc_hash, vector_blob
		FROM catalog_embeddings
		WHERE model = ? AND dim = ?
	`, model, dim)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var catalogID, docHash string
		var vectorBlob []byte
		if err := rows.Scan(&catalogID, &docHash, &vectorBlob); err != nil {
			return err
		}
		if err := fn(catalogID, docHash, vectorBlob); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (s *Store) DeleteCatalogEmbeddingsNotMatching(ctx context.Context, model string, dim int) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM catalog_embeddings WHERE model != ? OR dim != ?`, model, dim)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

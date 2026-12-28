package sqlite

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"xmusic/internal/domain"
	"xmusic/internal/pkg"
	"xmusic/internal/repo"
)

func formatPlayDetail(endReason string, playedMS int64, ratio float64) string {
	switch endReason {
	case "completed":
		if playedMS > 0 {
			return fmt.Sprintf("听完 · %ds", playedMS/1000)
		}
		return "完整播放"
	case "repeat":
		return "单曲循环"
	case "early_skip":
		return fmt.Sprintf("切歌 · %ds (%d%%)", playedMS/1000, int(ratio*100+0.5))
	case "mid_skip":
		return fmt.Sprintf("播放 %ds (%d%%)", playedMS/1000, int(ratio*100+0.5))
	case "error_skip":
		return "播放失败跳过"
	case "started", "stream":
		return "开始播放"
	default:
		if playedMS > 0 {
			return fmt.Sprintf("播放 %ds (%d%%)", playedMS/1000, int(ratio*100+0.5))
		}
		return "播放"
	}
}

func (s *Store) InsertStreamPlayActivity(ctx context.Context, userID, trackID, clientType string) error {
	if userID == "" || trackID == "" {
		return nil
	}
	now := time.Now()
	nowMS := now.UnixMilli()
	if clientType == "" {
		clientType = "web"
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO play_events(id, user_id, track_id, started_at, played_ms, completion_ratio, end_reason, mode_context, hour_of_day, weekday, client_type)
		VALUES (?, ?, ?, ?, 0, 0, 'stream', '', ?, ?, ?)
	`, pkg.NewID(), userID, trackID, nowMS, now.Hour(), int(now.Weekday()), clientType)
	return err
}

func (s *Store) ListAdminUserSummaries(ctx context.Context) ([]domain.AdminUserSummary, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT
			u.id, u.username, u.subsonic_password, u.role, u.is_guest, u.enabled, u.created_at,
			COALESCE((SELECT COUNT(1) FROM play_events pe WHERE pe.user_id = u.id), 0) AS play_count,
			COALESCE((SELECT COUNT(1) FROM user_track_states uts WHERE uts.user_id = u.id AND uts.is_starred = 1), 0) AS starred_count,
			COALESCE((SELECT COUNT(1) FROM playlists p WHERE p.user_id = u.id AND p.source_origin NOT LIKE 'collection:%'), 0) AS playlist_count,
			COALESCE((SELECT COUNT(1) FROM import_jobs ij WHERE ij.user_id = u.id), 0) AS import_count,
			MAX(
				COALESCE((SELECT MAX(pe.started_at) FROM play_events pe WHERE pe.user_id = u.id), 0),
				COALESCE((SELECT MAX(uts.updated_at) FROM user_track_states uts WHERE uts.user_id = u.id), 0),
				COALESCE((SELECT MAX(p.updated_at) FROM playlists p WHERE p.user_id = u.id AND p.source_origin NOT LIKE 'collection:%' AND p.track_count > 0), 0),
				COALESCE((SELECT MAX(ij.created_at) FROM import_jobs ij WHERE ij.user_id = u.id), 0)
			) AS last_active_at,
			COALESCE((
				SELECT COALESCE(NULLIF(t.title, ''), NULLIF(cs.title, ''), pe.track_id)
				FROM play_events pe
				LEFT JOIN tracks t ON t.id = pe.track_id
				LEFT JOIN catalog_songs cs ON cs.id = pe.track_id
				WHERE pe.user_id = u.id
				ORDER BY pe.started_at DESC
				LIMIT 1
			), '') AS last_track_title,
			COALESCE((
				SELECT COALESCE(NULLIF(t.artist, ''), NULLIF(cs.artist, ''), '')
				FROM play_events pe
				LEFT JOIN tracks t ON t.id = pe.track_id
				LEFT JOIN catalog_songs cs ON cs.id = pe.track_id
				WHERE pe.user_id = u.id
				ORDER BY pe.started_at DESC
				LIMIT 1
			), '') AS last_track_artist,
			COALESCE((
				SELECT pe.client_type
				FROM play_events pe
				WHERE pe.user_id = u.id
				ORDER BY pe.started_at DESC
				LIMIT 1
			), '') AS last_client
		FROM users u
		ORDER BY
			CASE WHEN u.role = 'admin' THEN 0 WHEN u.is_guest = 0 THEN 1 ELSE 2 END,
			last_active_at DESC,
			u.created_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]domain.AdminUserSummary, 0)
	for rows.Next() {
		var it domain.AdminUserSummary
		var isGuest, enabled int
		if err := rows.Scan(
			&it.ID, &it.Username, &it.SubsonicPassword, &it.Role, &isGuest, &enabled, &it.CreatedAt,
			&it.PlayCount, &it.StarredCount, &it.PlaylistCount, &it.ImportCount, &it.LastActiveAt,
			&it.LastTrackTitle, &it.LastTrackArtist, &it.LastClient,
		); err != nil {
			return nil, err
		}
		it.IsGuest = isGuest == 1
		it.Enabled = enabled == 1
		out = append(out, it)
	}
	return out, rows.Err()
}

func (s *Store) ListRecentUserActivity(ctx context.Context, userID, kind string, limit int) ([]domain.UserActivityItem, error) {
	if limit <= 0 || limit > 200 {
		limit = 80
	}
	userID = strings.TrimSpace(userID)
	kind = strings.ToLower(strings.TrimSpace(kind))
	if kind == "all" {
		kind = ""
	}

	items := make([]domain.UserActivityItem, 0, limit)

	// 1. Play events
	if kind == "" || kind == "play" {
		q := `
			SELECT
				pe.id, pe.user_id, COALESCE(u.username, pe.user_id), COALESCE(u.role, 'user'),
				COALESCE(NULLIF(t.title, ''), NULLIF(cs.title, ''), pe.track_id),
				COALESCE(NULLIF(t.artist, ''), NULLIF(cs.artist, ''), ''),
				pe.end_reason, pe.played_ms, pe.completion_ratio, pe.client_type, pe.started_at
			FROM play_events pe
			LEFT JOIN users u ON u.id = pe.user_id
			LEFT JOIN tracks t ON t.id = pe.track_id
			LEFT JOIN catalog_songs cs ON cs.id = pe.track_id
		`
		args := []any{}
		if userID != "" {
			q += ` WHERE pe.user_id = ?`
			args = append(args, userID)
		}
		q += ` ORDER BY pe.started_at DESC LIMIT ?`
		args = append(args, limit)
		if rows, err := s.db.QueryContext(ctx, q, args...); err == nil {
			for rows.Next() {
				var id, uid, uname, urole, title, artist, reason, client string
				var playedMS, ts int64
				var ratio float64
				if err := rows.Scan(&id, &uid, &uname, &urole, &title, &artist, &reason, &playedMS, &ratio, &client, &ts); err == nil {
					items = append(items, domain.UserActivityItem{
						ID:         "play:" + id,
						UserID:     uid,
						Username:   uname,
						UserRole:   urole,
						Kind:       "play",
						Title:      title,
						Subtitle:   artist,
						Detail:     formatPlayDetail(reason, playedMS, ratio),
						ClientType: client,
						Timestamp:  ts,
					})
				}
			}
			_ = rows.Close()
		}
	}

	// 2. Starred tracks
	if kind == "" || kind == "star" {
		q := `
			SELECT
				uts.user_id, COALESCE(u.username, uts.user_id), COALESCE(u.role, 'user'),
				uts.track_id, COALESCE(NULLIF(t.title, ''), uts.track_id), COALESCE(t.artist, ''),
				uts.updated_at
			FROM user_track_states uts
			LEFT JOIN users u ON u.id = uts.user_id
			LEFT JOIN tracks t ON t.id = uts.track_id
			WHERE uts.is_starred = 1
		`
		args := []any{}
		if userID != "" {
			q += ` AND uts.user_id = ?`
			args = append(args, userID)
		}
		q += ` ORDER BY uts.updated_at DESC LIMIT ?`
		args = append(args, limit)
		if rows, err := s.db.QueryContext(ctx, q, args...); err == nil {
			for rows.Next() {
				var uid, uname, urole, tid, title, artist string
				var ts int64
				if err := rows.Scan(&uid, &uname, &urole, &tid, &title, &artist, &ts); err == nil {
					items = append(items, domain.UserActivityItem{
						ID:        "star:" + uid + ":" + tid,
						UserID:    uid,
						Username:  uname,
						UserRole:  urole,
						Kind:      "star",
						Title:     title,
						Subtitle:  artist,
						Detail:    "红心收藏",
						Timestamp: ts,
					})
				}
			}
			_ = rows.Close()
		}
	}

	// 3. Personal playlists created / updated
	if kind == "" || kind == "playlist" {
		q := `
			SELECT
				p.id, p.user_id, COALESCE(u.username, p.user_id), COALESCE(u.role, 'user'),
				p.name, p.kind, p.track_count, p.updated_at
			FROM playlists p
			LEFT JOIN users u ON u.id = p.user_id
			WHERE p.source_origin NOT LIKE 'collection:%'
			  AND NOT (p.source_origin = ? AND p.track_count = 0)
		`
		args := []any{repo.FavoritesPlaylistOrigin}
		if userID != "" {
			q += ` AND p.user_id = ?`
			args = append(args, userID)
		}
		q += ` ORDER BY p.updated_at DESC LIMIT ?`
		args = append(args, limit)
		if rows, err := s.db.QueryContext(ctx, q, args...); err == nil {
			for rows.Next() {
				var pid, uid, uname, urole, pname, pkind string
				var count int
				var ts int64
				if err := rows.Scan(&pid, &uid, &uname, &urole, &pname, &pkind, &count, &ts); err == nil {
					detail := fmt.Sprintf("歌单 · %d 首", count)
					if pkind == "smart" {
						detail = "动态智能歌单"
					} else if pkind == "imported" {
						detail = fmt.Sprintf("导入歌单 · %d 首", count)
					}
					items = append(items, domain.UserActivityItem{
						ID:        "pl:" + pid,
						UserID:    uid,
						Username:  uname,
						UserRole:  urole,
						Kind:      "playlist",
						Title:     pname,
						Detail:    detail,
						Timestamp: ts,
					})
				}
			}
			_ = rows.Close()
		}
	}

	// 4. Playlist import jobs
	if kind == "" || kind == "import" {
		q := `
			SELECT
				ij.id, ij.user_id, COALESCE(u.username, ij.user_id), COALESCE(u.role, 'user'),
				ij.platform, ij.source_url_or_name, ij.total_count, ij.status, ij.created_at
			FROM import_jobs ij
			LEFT JOIN users u ON u.id = ij.user_id
		`
		args := []any{}
		if userID != "" {
			q += ` WHERE ij.user_id = ?`
			args = append(args, userID)
		}
		q += ` ORDER BY ij.created_at DESC LIMIT ?`
		args = append(args, limit)
		if rows, err := s.db.QueryContext(ctx, q, args...); err == nil {
			for rows.Next() {
				var jid, uid, uname, urole, plat, name, status string
				var total int
				var ts int64
				if err := rows.Scan(&jid, &uid, &uname, &urole, &plat, &name, &total, &status, &ts); err == nil {
					items = append(items, domain.UserActivityItem{
						ID:        "imp:" + jid,
						UserID:    uid,
						Username:  uname,
						UserRole:  urole,
						Kind:      "import",
						Title:     name,
						Subtitle:  strings.ToUpper(plat),
						Detail:    fmt.Sprintf("导入 %d 首 (%s)", total, status),
						Timestamp: ts,
					})
				}
			}
			_ = rows.Close()
		}
	}

	sort.SliceStable(items, func(i, j int) bool {
		return items[i].Timestamp > items[j].Timestamp
	})
	if len(items) > limit {
		items = items[:limit]
	}
	return items, nil
}

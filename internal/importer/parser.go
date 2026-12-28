//go:build !xmusic_ext

package importer

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"xmusic/internal/ext"
)

type ParsedTrack struct {
	Index      int    `json:"index"`
	ExternalID string `json:"external_id,omitempty"`
	Title      string `json:"title"`
	Artist     string `json:"artist"`
	Album      string `json:"album"`
	DurationMS int64  `json:"duration_ms"`
	CoverURL   string `json:"cover_url,omitempty"`
}

type ParsedPlaylist struct {
	Name     string        `json:"name"`
	CoverURL string        `json:"cover_url,omitempty"`
	Tracks   []ParsedTrack `json:"tracks"`
}

func DetectPlatform(explicit, input string) string {
	e := strings.ToLower(strings.TrimSpace(explicit))
	if e != "" {
		return e
	}
	s := strings.TrimSpace(input)
	switch {
	case strings.HasPrefix(s, "#EXTM3U") || strings.Contains(s, "#EXTINF:"):
		return "m3u"
	case strings.HasPrefix(s, "{") || strings.HasPrefix(s, "["):
		return "json"
	case strings.Contains(s, "http://") || strings.Contains(s, "https://"):
		return "custom"
	case strings.Contains(s, ","):
		lines := strings.Split(s, "\n")
		if len(lines) > 1 && strings.Contains(strings.ToLower(lines[0]), "title") {
			return "csv"
		}
	}
	return "text"
}

func ParsePlaylistRich(ctx context.Context, platform, input string) (*ParsedPlaylist, error) {
	raw := strings.TrimSpace(input)
	if raw == "" {
		return nil, errors.New("输入内容为空")
	}
	switch strings.ToLower(strings.TrimSpace(platform)) {
	case "json":
		return parseJSON(raw)
	case "csv":
		return parseCSV(raw)
	case "m3u":
		return parseM3U(raw)
	case "custom":
		if ep := strings.TrimSpace(ext.CurrentConfig().Endpoints.ImportURL); ep != "" {
			return fetchCustomPlaylist(ctx, ep, raw)
		}
		return nil, errors.New("未配置外部歌单解析接口（请在设置 → 源与扩展配置中填写 Import URL，或直接粘贴歌单文本/M3U/CSV/JSON）")
	default:
		return parsePlainText(raw)
	}
}

func fetchCustomPlaylist(ctx context.Context, tpl, rawURL string) (*ParsedPlaylist, error) {
	target := strings.ReplaceAll(tpl, "{url}", url.QueryEscape(rawURL))
	if !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") {
		return nil, errors.New("无效的 Import URL 配置")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	ext.ApplyReferer(req)
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("外部歌单解析接口返回错误状态")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	var out ParsedPlaylist
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
	}
	if len(out.Tracks) == 0 {
		return nil, errors.New("外部歌单解析接口未返回任何曲目")
	}
	for i := range out.Tracks {
		out.Tracks[i].Index = i + 1
	}
	if out.Name == "" {
		out.Name = "导入歌单"
	}
	return &out, nil
}

func parseJSON(raw string) (*ParsedPlaylist, error) {
	var pl ParsedPlaylist
	if err := json.Unmarshal([]byte(raw), &pl); err == nil && len(pl.Tracks) > 0 {
		for i := range pl.Tracks {
			pl.Tracks[i].Index = i + 1
		}
		if pl.Name == "" {
			pl.Name = "导入歌单"
		}
		return &pl, nil
	}
	var list []ParsedTrack
	if err := json.Unmarshal([]byte(raw), &list); err != nil || len(list) == 0 {
		return nil, errors.New("无法解析 JSON 歌单")
	}
	for i := range list {
		list[i].Index = i + 1
	}
	return &ParsedPlaylist{Name: "导入歌单", Tracks: list}, nil
}

func parseCSV(raw string) (*ParsedPlaylist, error) {
	r := csv.NewReader(strings.NewReader(raw))
	rows, err := r.ReadAll()
	if err != nil || len(rows) < 2 {
		return nil, errors.New("CSV 内容无效或为空")
	}
	tracks := make([]ParsedTrack, 0, len(rows)-1)
	for i, row := range rows[1:] {
		if len(row) == 0 || strings.TrimSpace(row[0]) == "" {
			continue
		}
		artist := ""
		album := ""
		if len(row) > 1 {
			artist = strings.TrimSpace(row[1])
		}
		if len(row) > 2 {
			album = strings.TrimSpace(row[2])
		}
		tracks = append(tracks, ParsedTrack{Index: i + 1, Title: strings.TrimSpace(row[0]), Artist: artist, Album: album})
	}
	if len(tracks) == 0 {
		return nil, errors.New("CSV 中未找到有效曲目")
	}
	return &ParsedPlaylist{Name: "CSV 导入歌单", Tracks: tracks}, nil
}

func parseM3U(raw string) (*ParsedPlaylist, error) {
	lines := strings.Split(raw, "\n")
	tracks := make([]ParsedTrack, 0)
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "#EXTINF:") {
			continue
		}
		idx := strings.Index(line, ",")
		if idx < 0 {
			continue
		}
		meta := strings.TrimSpace(line[idx+1:])
		artist, title := splitArtistTitle(meta)
		if title != "" {
			tracks = append(tracks, ParsedTrack{Index: len(tracks) + 1, Title: title, Artist: artist})
		}
	}
	if len(tracks) == 0 {
		return nil, errors.New("M3U 中未找到 #EXTINF 曲目")
	}
	return &ParsedPlaylist{Name: "M3U 导入歌单", Tracks: tracks}, nil
}

func parsePlainText(raw string) (*ParsedPlaylist, error) {
	lines := strings.Split(raw, "\n")
	tracks := make([]ParsedTrack, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		artist, title := splitArtistTitle(line)
		if title != "" {
			tracks = append(tracks, ParsedTrack{Index: len(tracks) + 1, Title: title, Artist: artist})
		}
	}
	if len(tracks) == 0 {
		return nil, errors.New("未识别到有效歌曲行")
	}
	return &ParsedPlaylist{Name: "文本导入歌单", Tracks: tracks}, nil
}

func splitArtistTitle(line string) (artist, title string) {
	for _, sep := range []string{" - ", " — ", " / "} {
		if parts := strings.SplitN(line, sep, 2); len(parts) == 2 {
			return strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
		}
	}
	return "", strings.TrimSpace(line)
}

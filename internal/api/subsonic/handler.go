package subsonic

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"xmusic/internal/config"
	"xmusic/internal/domain"
	"xmusic/internal/ext"
	"xmusic/internal/library"
	"xmusic/internal/lyrics"
	"xmusic/internal/recommender"
	"xmusic/internal/repo"
	"xmusic/internal/stream"
)

const (
	apiVersion    = "1.16.1"
	serverName    = "xmusic"
	serverVersion = "0.2.0"
)

type Handler struct {
	mu        sync.RWMutex
	cfg       config.SubsonicConfig
	store     repo.Store
	streamH   *stream.Handler
	lyricsSvc *lyrics.Service
	recEng    *recommender.Engine
	imgClient *http.Client
}

func NewHandler(cfg config.SubsonicConfig, store repo.Store, streamH *stream.Handler, lyricsSvc *lyrics.Service) *Handler {
	return &Handler{
		cfg:       cfg,
		store:     store,
		streamH:   streamH,
		lyricsSvc: lyricsSvc,
		recEng:    recommender.NewEngine(store),
		imgClient: &http.Client{Timeout: 10 * time.Second},
	}
}

func (h *Handler) Config() config.SubsonicConfig {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.cfg
}

func (h *Handler) UpdateConfig(cfg config.SubsonicConfig) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if cfg.Username != "" {
		h.cfg.Username = cfg.Username
	}
	if cfg.Password != "" {
		h.cfg.Password = cfg.Password
	}
	h.cfg.Enabled = cfg.Enabled
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	endpoint := strings.TrimPrefix(r.URL.Path, "/rest/")
	endpoint = strings.TrimSuffix(endpoint, ".view")
	endpoint = strings.Trim(endpoint, "/")
	format := strings.ToLower(r.FormValue("f"))

	cfg := h.Config()
	if !cfg.Enabled {
		writeSubsonicError(w, format, 0, "OpenSubsonic API is disabled")
		return
	}

	if u := r.FormValue("u"); u != "" {
		if user, err := h.store.GetUserByUsername(r.Context(), u); err == nil && user.Enabled && user.SubsonicPassword != "" {
			if checkAuth(r, user.Username, user.SubsonicPassword) {
				goto authOK
			}
		}
	}
	if !checkAuth(r, cfg.Username, cfg.Password) {
		writeSubsonicError(w, format, 40, "Wrong username or password")
		return
	}
authOK:

	switch endpoint {
	case "ping":
		writeSubsonicOK(w, format, r.FormValue("callback"), nil)
	case "getLicense":
		writeSubsonicOK(w, format, r.FormValue("callback"), map[string]any{
			"license": map[string]any{"valid": true, "email": "nas@xmusic.local"},
		})
	case "getOpenSubsonicExtensions":
		writeSubsonicOK(w, format, r.FormValue("callback"), map[string]any{
			"openSubsonicExtensions": []map[string]any{
				{"name": "formPost", "versions": []int{1}},
				{"name": "songLyrics", "versions": []int{1}},
				{"name": "transcodeOffset", "versions": []int{1}},
			},
		})
	case "getMusicFolders":
		writeSubsonicOK(w, format, r.FormValue("callback"), map[string]any{
			"musicFolders": map[string]any{
				"musicFolder": []map[string]any{{"id": 1, "name": "XMusic"}},
			},
		})
	case "getGenres":
		writeSubsonicOK(w, format, r.FormValue("callback"), map[string]any{
			"genres": map[string]any{"genre": []map[string]any{}},
		})
	case "getArtists", "getIndexes":
		h.handleGetArtists(w, r, endpoint, format)
	case "getArtist":
		h.handleGetArtist(w, r, format)
	case "getAlbumList", "getAlbumList2":
		h.handleGetAlbumList(w, r, endpoint, format)
	case "getAlbum":
		h.handleGetAlbum(w, r, format)
	case "getSong":
		h.handleGetSong(w, r, format)
	case "getPlaylists":
		h.handleGetPlaylists(w, r, format)
	case "getPlaylist":
		h.handleGetPlaylist(w, r, format)
	case "createPlaylist":
		h.handleCreatePlaylist(w, r, format)
	case "updatePlaylist":
		h.handleUpdatePlaylist(w, r, format)
	case "deletePlaylist":
		h.handleDeletePlaylist(w, r, format)
	case "search2", "search3":
		h.handleSearch(w, r, endpoint, format)
	case "stream", "download":
		h.handleStream(w, r)
	case "getCoverArt":
		h.handleCoverArt(w, r)
	case "getLyrics", "getLyricsBySongId":
		h.handleLyrics(w, r, endpoint, format)
	case "star":
		h.handleStar(w, r, format, true)
	case "unstar":
		h.handleStar(w, r, format, false)
	case "getStarred", "getStarred2":
		h.handleGetStarred(w, r, endpoint, format)
	case "scrobble":
		h.handleScrobble(w, r, format)
	case "getRandomSongs", "getSimilarSongs2":
		h.handleRandomSongs(w, r, endpoint, format)
	default:
		writeSubsonicError(w, format, 0, fmt.Sprintf("unsupported endpoint: %s", endpoint))
	}
}

func checkAuth(r *http.Request, wantUser, wantPass string) bool {
	u := r.FormValue("u")
	if u != wantUser {
		return false
	}
	if tok := strings.ToLower(r.FormValue("t")); tok != "" {
		salt := r.FormValue("s")
		sum := md5.Sum([]byte(wantPass + salt))
		return tok == hex.EncodeToString(sum[:])
	}
	p := r.FormValue("p")
	if strings.HasPrefix(p, "enc:") {
		if b, err := hex.DecodeString(strings.TrimPrefix(p, "enc:")); err == nil {
			p = string(b)
		}
	}
	return p == wantPass
}

func songDTO(t domain.TrackView) map[string]any {
	durSec := t.DurationMS / 1000
	if durSec < 0 {
		durSec = 0
	}
	artist := t.Artist
	if artist == "" {
		artist = "Unknown"
	}
	album := t.CollectionTitle
	if album == "" {
		album = t.Album
	}
	m := map[string]any{
		"id":          t.ID,
		"parent":      t.CollectionID,
		"isDir":       false,
		"title":       t.Title,
		"album":       album,
		"artist":      artist,
		"track":       t.TrackNo,
		"duration":    durSec,
		"coverArt":    t.ID,
		"suffix":      "m4a",
		"contentType": "audio/mp4",
		"type":        "music",
		"albumId":     t.CollectionID,
		"artistId":    "art:" + artist,
		"playCount":   t.PlayCount,
	}
	if t.IsStarred {
		m["starred"] = time.Now().UTC().Format(time.RFC3339)
	}
	if t.ReplayGainDB != nil {
		m["replayGain"] = map[string]any{
			"trackGain": *t.ReplayGainDB,
			"trackPeak": 1.0,
		}
	}
	return m
}

func albumDTO(c domain.Collection) map[string]any {
	return map[string]any{
		"id":        c.ID,
		"name":      c.Title,
		"title":     c.Title,
		"artist":    c.UploaderName,
		"artistId":  "art:" + c.UploaderName,
		"coverArt":  "col:" + c.ID,
		"songCount": c.TrackCount,
		"duration":  0,
		"created":   time.UnixMilli(c.CreatedAt).UTC().Format(time.RFC3339),
	}
}

func (h *Handler) handleGetArtists(w http.ResponseWriter, r *http.Request, endpoint, format string) {
	tracks, err := h.store.ListTracks(r.Context(), repo.ListTracksFilter{Limit: 500})
	if err != nil {
		writeSubsonicError(w, format, 0, err.Error())
		return
	}
	counts := map[string]int{}
	for _, t := range tracks {
		a := t.Artist
		if a == "" {
			a = "Unknown"
		}
		counts[a]++
	}
	artists := make([]map[string]any, 0, len(counts))
	for name, cnt := range counts {
		artists = append(artists, map[string]any{
			"id":         "art:" + name,
			"name":       name,
			"albumCount": cnt,
		})
	}
	key := "artists"
	if endpoint == "getIndexes" {
		key = "indexes"
	}
	writeSubsonicOK(w, format, r.FormValue("callback"), map[string]any{
		key: map[string]any{
			"ignoredArticles": "The",
			"index": []map[string]any{
				{"name": "#", "artist": artists},
			},
		},
	})
}

func (h *Handler) handleGetArtist(w http.ResponseWriter, r *http.Request, format string) {
	id := r.FormValue("id")
	name := strings.TrimPrefix(id, "art:")
	cols, _ := h.store.ListCollections(r.Context())
	albums := make([]map[string]any, 0)
	for _, c := range cols {
		if c.UploaderName == name || name == "" {
			albums = append(albums, albumDTO(c))
		}
	}
	writeSubsonicOK(w, format, r.FormValue("callback"), map[string]any{
		"artist": map[string]any{
			"id":         id,
			"name":       name,
			"albumCount": len(albums),
			"album":      albums,
		},
	})
}

func (h *Handler) handleGetAlbumList(w http.ResponseWriter, r *http.Request, endpoint, format string) {
	cols, err := h.store.ListCollections(r.Context())
	if err != nil {
		writeSubsonicError(w, format, 0, err.Error())
		return
	}
	offset, _ := strconv.Atoi(r.FormValue("offset"))
	size, _ := strconv.Atoi(r.FormValue("size"))
	if size <= 0 {
		size = 50
	}
	if offset > len(cols) {
		offset = len(cols)
	}
	end := offset + size
	if end > len(cols) {
		end = len(cols)
	}
	albums := make([]map[string]any, 0, end-offset)
	for _, c := range cols[offset:end] {
		albums = append(albums, albumDTO(c))
	}
	key := "albumList2"
	if endpoint == "getAlbumList" {
		key = "albumList"
	}
	writeSubsonicOK(w, format, r.FormValue("callback"), map[string]any{
		key: map[string]any{"album": albums},
	})
}

func (h *Handler) handleGetAlbum(w http.ResponseWriter, r *http.Request, format string) {
	id := r.FormValue("id")
	col, err := h.store.GetCollection(r.Context(), id)
	if err != nil {
		writeSubsonicError(w, format, 70, "Album not found")
		return
	}
	tracks, err := h.store.ListTracksByCollection(r.Context(), id)
	if err != nil {
		writeSubsonicError(w, format, 0, err.Error())
		return
	}
	songs := make([]map[string]any, 0, len(tracks))
	var totalDur int64
	for _, t := range tracks {
		songs = append(songs, songDTO(t))
		totalDur += t.DurationMS / 1000
	}
	dto := albumDTO(*col)
	dto["songCount"] = len(songs)
	dto["duration"] = totalDur
	dto["song"] = songs
	writeSubsonicOK(w, format, r.FormValue("callback"), map[string]any{"album": dto})
}

func (h *Handler) handleGetSong(w http.ResponseWriter, r *http.Request, format string) {
	tr, err := h.store.GetTrack(r.Context(), r.FormValue("id"))
	if err != nil {
		writeSubsonicError(w, format, 70, "Song not found")
		return
	}
	writeSubsonicOK(w, format, r.FormValue("callback"), map[string]any{"song": songDTO(*tr)})
}

func (h *Handler) handleGetPlaylists(w http.ResponseWriter, r *http.Request, format string) {
	_, _ = h.store.EnsureFavoritesPlaylist(r.Context(), repo.DefaultUserID)
	pls, err := h.store.ListPlaylists(r.Context(), repo.DefaultUserID)
	if err != nil {
		writeSubsonicError(w, format, 0, err.Error())
		return
	}
	out := make([]map[string]any, 0, len(pls)+3)
	// Expose 汽水式 virtual mode playlists directly to OpenSubsonic clients.
	nowStr := time.Now().UTC().Format(time.RFC3339)
	for _, vm := range []struct{ id, name, comment string }{
		{"mode:default", "🎵 私人漫游 (汽水模式)", "XMusic 实时私人漫游推荐"},
		{"mode:familiar", "❤️ 熟悉模式 (红心常听)", "XMusic 高亲和熟悉曲目"},
		{"mode:discovery", "✨ 探索发现 (新曲挖宝)", "XMusic 未常听好歌推荐"},
	} {
		out = append(out, map[string]any{
			"id":        vm.id,
			"name":      vm.name,
			"comment":   vm.comment,
			"owner":     h.Config().Username,
			"public":    true,
			"songCount": 25,
			"created":   nowStr,
			"changed":   nowStr,
		})
	}
	for _, p := range pls {
		out = append(out, map[string]any{
			"id":        p.ID,
			"name":      p.Name,
			"comment":   p.Description,
			"owner":     h.Config().Username,
			"public":    true,
			"songCount": p.TrackCount,
			"created":   time.UnixMilli(p.CreatedAt).UTC().Format(time.RFC3339),
			"changed":   time.UnixMilli(p.UpdatedAt).UTC().Format(time.RFC3339),
		})
	}
	writeSubsonicOK(w, format, r.FormValue("callback"), map[string]any{
		"playlists": map[string]any{"playlist": out},
	})
}

func (h *Handler) handleGetPlaylist(w http.ResponseWriter, r *http.Request, format string) {
	id := r.FormValue("id")
	if strings.HasPrefix(id, "mode:") && h.recEng != nil {
		mode := strings.TrimPrefix(id, "mode:")
		res, err := h.recEng.Recommend(r.Context(), domain.RecommendRequest{Mode: mode, Limit: 25})
		if err != nil {
			writeSubsonicError(w, format, 0, err.Error())
			return
		}
		songs := make([]map[string]any, 0, len(res.Tracks))
		var totalDur int64
		for _, t := range res.Tracks {
			songs = append(songs, songDTO(t.TrackView))
			totalDur += t.DurationMS / 1000
		}
		nowStr := time.Now().UTC().Format(time.RFC3339)
		writeSubsonicOK(w, format, r.FormValue("callback"), map[string]any{
			"playlist": map[string]any{
				"id":        id,
				"name":      "XMusic · " + mode,
				"owner":     h.Config().Username,
				"public":    true,
				"songCount": len(songs),
				"duration":  totalDur,
				"created":   nowStr,
				"changed":   nowStr,
				"entry":     songs,
			},
		})
		return
	}
	pl, err := h.store.GetPlaylist(r.Context(), id)
	if err != nil {
		writeSubsonicError(w, format, 70, "Playlist not found")
		return
	}
	var tracks []domain.TrackView
	if pl.Kind == "smart" {
		all, _ := h.store.ListTracks(r.Context(), repo.ListTracksFilter{Limit: 500})
		tracks = library.EvaluateSmartPlaylist(all, pl.SmartRulesJSON)
	} else {
		tracks, _ = h.store.ListPlaylistTracks(r.Context(), id)
	}
	songs := make([]map[string]any, 0, len(tracks))
	var totalDur int64
	for _, t := range tracks {
		songs = append(songs, songDTO(t))
		totalDur += t.DurationMS / 1000
	}
	writeSubsonicOK(w, format, r.FormValue("callback"), map[string]any{
		"playlist": map[string]any{
			"id":        pl.ID,
			"name":      pl.Name,
			"comment":   pl.Description,
			"owner":     h.Config().Username,
			"public":    true,
			"songCount": len(songs),
			"duration":  totalDur,
			"created":   time.UnixMilli(pl.CreatedAt).UTC().Format(time.RFC3339),
			"changed":   time.UnixMilli(pl.UpdatedAt).UTC().Format(time.RFC3339),
			"entry":     songs,
		},
	})
}

func (h *Handler) handleCreatePlaylist(w http.ResponseWriter, r *http.Request, format string) {
	name := strings.TrimSpace(r.FormValue("name"))
	if name == "" {
		writeSubsonicError(w, format, 10, "Missing name")
		return
	}
	pl := &domain.Playlist{UserID: repo.DefaultUserID, Name: name}
	if err := h.store.CreatePlaylist(r.Context(), pl); err != nil {
		writeSubsonicError(w, format, 0, err.Error())
		return
	}
	for _, sid := range r.Form["songId"] {
		_ = h.store.AddPlaylistTrack(r.Context(), pl.ID, sid)
	}
	writeSubsonicOK(w, format, r.FormValue("callback"), map[string]any{
		"playlist": map[string]any{"id": pl.ID, "name": pl.Name, "songCount": len(r.Form["songId"])},
	})
}

func (h *Handler) handleUpdatePlaylist(w http.ResponseWriter, r *http.Request, format string) {
	id := r.FormValue("playlistId")
	pl, err := h.store.GetPlaylist(r.Context(), id)
	if err != nil {
		writeSubsonicError(w, format, 70, "Playlist not found")
		return
	}
	if n := strings.TrimSpace(r.FormValue("name")); n != "" {
		pl.Name = n
		_ = h.store.UpdatePlaylist(r.Context(), pl)
	}
	for _, sid := range r.Form["songIdToAdd"] {
		_ = h.store.AddPlaylistTrack(r.Context(), id, sid)
	}
	writeSubsonicOK(w, format, r.FormValue("callback"), nil)
}

func (h *Handler) handleDeletePlaylist(w http.ResponseWriter, r *http.Request, format string) {
	_ = h.store.DeletePlaylist(r.Context(), r.FormValue("id"))
	writeSubsonicOK(w, format, r.FormValue("callback"), nil)
}

func (h *Handler) handleSearch(w http.ResponseWriter, r *http.Request, endpoint, format string) {
	q := strings.TrimSpace(r.FormValue("query"))
	limit, _ := strconv.Atoi(r.FormValue("songCount"))
	if limit <= 0 {
		limit = 30
	}
	tracks, err := h.store.SearchTracks(r.Context(), q, limit, 0)
	if err != nil {
		writeSubsonicError(w, format, 0, err.Error())
		return
	}
	songs := make([]map[string]any, 0, len(tracks))
	for _, t := range tracks {
		songs = append(songs, songDTO(t))
	}
	key := "searchResult3"
	if endpoint == "search2" {
		key = "searchResult2"
	}
	writeSubsonicOK(w, format, r.FormValue("callback"), map[string]any{
		key: map[string]any{
			"song":   songs,
			"album":  []map[string]any{},
			"artist": []map[string]any{},
		},
	})
}

func (h *Handler) handleStream(w http.ResponseWriter, r *http.Request) {
	id := r.FormValue("id")
	if id == "" {
		http.Error(w, "missing id", http.StatusBadRequest)
		return
	}
	// Force slice=1 so third-party Subsonic clients get exact standalone tracks for compilation slices.
	q := r.URL.Query()
	q.Set("slice", "1")
	r2 := r.Clone(r.Context())
	r2.URL.RawQuery = q.Encode()
	h.streamH.ServeTrackStream(w, r2, id)
}

func (h *Handler) handleCoverArt(w http.ResponseWriter, r *http.Request) {
	id := r.FormValue("id")
	var rawCover string
	if strings.HasPrefix(id, "col:") {
		if col, err := h.store.GetCollection(r.Context(), strings.TrimPrefix(id, "col:")); err == nil {
			rawCover = col.CoverURL
		}
	} else if tr, err := h.store.GetTrack(r.Context(), id); err == nil {
		rawCover = tr.CoverURL
	}
	if rawCover == "" {
		http.Error(w, "cover not found", http.StatusNotFound)
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, rawCover, nil)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	ext.ApplyReferer(req)
	resp, err := h.imgClient.Do(req)
	if err != nil {
		http.Error(w, "fetch cover failed", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(resp.Body, 5<<20))
}

func (h *Handler) handleLyrics(w http.ResponseWriter, r *http.Request, endpoint, format string) {
	if endpoint == "getLyricsBySongId" {
		id := r.FormValue("id")
		tr, err := h.store.GetTrack(r.Context(), id)
		if err != nil {
			writeSubsonicError(w, format, 70, "Song not found")
			return
		}
		lrc, err := h.lyricsSvc.GetOrFetch(r.Context(), tr, false)
		if err != nil || lrc == nil {
			writeSubsonicOK(w, format, r.FormValue("callback"), map[string]any{
				"lyricsList": map[string]any{"structuredLyrics": []map[string]any{}},
			})
			return
		}
		writeSubsonicOK(w, format, r.FormValue("callback"), map[string]any{
			"lyricsList": map[string]any{
				"structuredLyrics": []map[string]any{
					{
						"displayArtist": tr.Artist,
						"displayTitle":  tr.Title,
						"synced":        lrc.Format == "lrc",
						"offset":        lrc.OffsetMS,
						"line":          parseLRCToStructured(lrc.Content),
					},
				},
			},
		})
		return
	}

	writeSubsonicOK(w, format, r.FormValue("callback"), map[string]any{
		"lyrics": map[string]any{"artist": r.FormValue("artist"), "title": r.FormValue("title"), "value": ""},
	})
}

func parseLRCToStructured(content string) []map[string]any {
	lines := make([]map[string]any, 0)
	for _, raw := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if strings.HasPrefix(raw, "[") {
			if closeIdx := strings.Index(raw, "]"); closeIdx > 1 {
				ts := raw[1:closeIdx]
				txt := strings.TrimSpace(raw[closeIdx+1:])
				if ms, ok := parseSimpleLRCTimestamp(ts); ok {
					lines = append(lines, map[string]any{"start": ms, "value": txt})
					continue
				}
			}
		}
		lines = append(lines, map[string]any{"value": raw})
	}
	return lines
}

func parseSimpleLRCTimestamp(ts string) (int64, bool) {
	parts := strings.Split(ts, ":")
	if len(parts) != 2 {
		return 0, false
	}
	m, err1 := strconv.ParseInt(parts[0], 10, 64)
	secParts := strings.Split(parts[1], ".")
	s, err2 := strconv.ParseInt(secParts[0], 10, 64)
	if err1 != nil || err2 != nil {
		return 0, false
	}
	var ms int64
	if len(secParts) == 2 {
		frac := secParts[1]
		if len(frac) == 1 {
			frac += "00"
		} else if len(frac) == 2 {
			frac += "0"
		} else if len(frac) > 3 {
			frac = frac[:3]
		}
		ms, _ = strconv.ParseInt(frac, 10, 64)
	}
	return (m*60+s)*1000 + ms, true
}

func (h *Handler) handleStar(w http.ResponseWriter, r *http.Request, format string, starred bool) {
	for _, id := range r.Form["id"] {
		_ = h.store.SetTrackStarred(r.Context(), repo.DefaultUserID, id, starred)
	}
	writeSubsonicOK(w, format, r.FormValue("callback"), nil)
}

func (h *Handler) handleGetStarred(w http.ResponseWriter, r *http.Request, endpoint, format string) {
	tracks, _ := h.store.ListStarredTracks(r.Context(), repo.DefaultUserID)
	songs := make([]map[string]any, 0, len(tracks))
	for _, t := range tracks {
		songs = append(songs, songDTO(t))
	}
	key := "starred2"
	if endpoint == "getStarred" {
		key = "starred"
	}
	writeSubsonicOK(w, format, r.FormValue("callback"), map[string]any{
		key: map[string]any{"song": songs},
	})
}

func (h *Handler) handleScrobble(w http.ResponseWriter, r *http.Request, format string) {
	id := r.FormValue("id")
	if id != "" {
		now := time.Now()
		_ = h.store.RecordPlayEvent(r.Context(), &domain.PlayEvent{
			TrackID:         id,
			CompletionRatio: 1.0,
			EndReason:       "completed",
			HourOfDay:       now.Hour(),
			Weekday:         int(now.Weekday()),
			ClientType:      "opensubsonic",
		})
	}
	writeSubsonicOK(w, format, r.FormValue("callback"), nil)
}

func (h *Handler) handleRandomSongs(w http.ResponseWriter, r *http.Request, endpoint, format string) {
	size, _ := strconv.Atoi(r.FormValue("size"))
	if size <= 0 {
		size = 20
	}
	tracks, _ := h.store.ListTracks(r.Context(), repo.ListTracksFilter{Limit: size})
	songs := make([]map[string]any, 0, len(tracks))
	for _, t := range tracks {
		songs = append(songs, songDTO(t))
	}
	if endpoint == "getSimilarSongs2" {
		writeSubsonicOK(w, format, r.FormValue("callback"), map[string]any{
			"similarSongs2": map[string]any{"song": songs},
		})
		return
	}
	writeSubsonicOK(w, format, r.FormValue("callback"), map[string]any{
		"randomSongs": map[string]any{"song": songs},
	})
}

// --- Response Encoders (JSON / JSONP / XML) ---

func writeSubsonicOK(w http.ResponseWriter, format, callback string, extra map[string]any) {
	body := map[string]any{
		"status":        "ok",
		"version":       apiVersion,
		"type":          serverName,
		"serverVersion": serverVersion,
		"openSubsonic":  true,
	}
	for k, v := range extra {
		body[k] = v
	}
	if format == "json" || format == "jsonp" {
		b, _ := json.Marshal(map[string]any{"subsonic-response": body})
		if format == "jsonp" && callback != "" {
			w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(callback + "("))
			_, _ = w.Write(b)
			_, _ = w.Write([]byte(");"))
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(b)
		return
	}
	// Minimal valid XML envelope for clients that don't pass f=json.
	type xmlResp struct {
		XMLName       xml.Name `xml:"subsonic-response"`
		Xmlns         string   `xml:"xmlns,attr"`
		Status        string   `xml:"status,attr"`
		Version       string   `xml:"version,attr"`
		Type          string   `xml:"type,attr"`
		ServerVersion string   `xml:"serverVersion,attr"`
		OpenSubsonic  bool     `xml:"openSubsonic,attr"`
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(xml.Header))
	_ = xml.NewEncoder(w).Encode(xmlResp{
		Xmlns:         "http://subsonic.org/restapi",
		Status:        "ok",
		Version:       apiVersion,
		Type:          serverName,
		ServerVersion: serverVersion,
		OpenSubsonic:  true,
	})
}

func writeSubsonicError(w http.ResponseWriter, format string, code int, msg string) {
	if format == "json" || format == "jsonp" {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"subsonic-response": map[string]any{
				"status":        "failed",
				"version":       apiVersion,
				"type":          serverName,
				"serverVersion": serverVersion,
				"openSubsonic":  true,
				"error":         map[string]any{"code": code, "message": msg},
			},
		})
		return
	}
	type xmlErr struct {
		Code    int    `xml:"code,attr"`
		Message string `xml:"message,attr"`
	}
	type xmlResp struct {
		XMLName xml.Name `xml:"subsonic-response"`
		Xmlns   string   `xml:"xmlns,attr"`
		Status  string   `xml:"status,attr"`
		Version string   `xml:"version,attr"`
		Error   xmlErr   `xml:"error"`
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(xml.Header))
	_ = xml.NewEncoder(w).Encode(xmlResp{
		Xmlns:   "http://subsonic.org/restapi",
		Status:  "failed",
		Version: apiVersion,
		Error:   xmlErr{Code: code, Message: msg},
	})
}

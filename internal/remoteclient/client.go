package remoteclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"xmusic/internal/domain"
	"xmusic/internal/source"
)

const sessionFileName = "remote-session.json"

// Session holds persisted credentials for connecting to a remote XMusic server.
type Session struct {
	ServerURL   string `json:"server_url"`
	Cookie      string `json:"cookie"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name,omitempty"`
	Role        string `json:"role,omitempty"`
	SavedAt     string `json:"saved_at,omitempty"`
}

// UserDTO mirrors /api/v1/auth/me response user object.
type UserDTO struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Role        string `json:"role"`
}

// LoadSession reads <dir>/remote-session.json.
func LoadSession(dir string) (Session, error) {
	var s Session
	data, err := os.ReadFile(filepath.Join(strings.TrimSpace(dir), sessionFileName))
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return s, err
	}
	s.ServerURL = NormalizeServerURL(s.ServerURL)
	return s, nil
}

// SaveSession atomically persists a Session to <dir>/remote-session.json.
func SaveSession(dir string, s Session) error {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	s.ServerURL = NormalizeServerURL(s.ServerURL)
	s.SavedAt = time.Now().Format(time.RFC3339)
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	dst := filepath.Join(dir, sessionFileName)
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err == nil {
		if err := os.Rename(tmp, dst); err == nil {
			return nil
		}
		_ = os.Remove(tmp)
	}
	return os.WriteFile(dst, data, 0o600)
}

// ClearSession removes any saved remote session file.
func ClearSession(dir string) error {
	err := os.Remove(filepath.Join(strings.TrimSpace(dir), sessionFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// NormalizeServerURL trims trailing slashes and ensures an http/https scheme.
func NormalizeServerURL(raw string) string {
	s := strings.TrimRight(strings.TrimSpace(raw), "/")
	if s == "" {
		return ""
	}
	if !strings.HasPrefix(s, "http://") && !strings.HasPrefix(s, "https://") {
		s = "https://" + s
	}
	return s
}

// Client talks to any remote XMusic server over its REST API (/api/v1/...).
type Client struct {
	mu      sync.RWMutex
	session Session
	http    *http.Client
}

// New creates a Client initialized with an optional saved Session.
func New(s Session) *Client {
	s.ServerURL = NormalizeServerURL(s.ServerURL)
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.MaxIdleConns = 16
	tr.MaxIdleConnsPerHost = 8
	tr.IdleConnTimeout = 60 * time.Second
	return &Client{
		session: s,
		http:    &http.Client{Timeout: 25 * time.Second, Transport: tr},
	}
}

func (c *Client) Session() Session {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.session
}

func (c *Client) SetSession(s Session) {
	s.ServerURL = NormalizeServerURL(s.ServerURL)
	c.mu.Lock()
	c.session = s
	c.mu.Unlock()
}

func (c *Client) ServerURL() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.session.ServerURL
}

func (c *Client) CookieHeader() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.session.Cookie
}

// ResolveURL converts a relative "/api/..." URL into an absolute server URL.
func (c *Client) ResolveURL(raw string) string {
	u := strings.TrimSpace(raw)
	if u == "" {
		return ""
	}
	if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
		return u
	}
	if strings.HasPrefix(u, "//") {
		return "https:" + u
	}
	base := c.ServerURL()
	if base == "" {
		return u
	}
	if !strings.HasPrefix(u, "/") {
		u = "/" + u
	}
	return base + u
}

// StreamURL returns the full authenticated streaming endpoint URL for trackID.
func (c *Client) StreamURL(trackID string) string {
	base := c.ServerURL()
	if base == "" || strings.TrimSpace(trackID) == "" {
		return ""
	}
	return base + "/api/v1/stream/" + url.PathEscape(trackID)
}

// StreamHeaders returns HTTP headers (session cookie + UA) for streaming audio.
func (c *Client) StreamHeaders() map[string]string {
	h := map[string]string{
		"User-Agent": "XMusic-Remote/0.4.0",
	}
	if ck := c.CookieHeader(); ck != "" {
		h["Cookie"] = ck
	}
	return h
}

func (c *Client) doJSON(ctx context.Context, method, path string, body any, out any) (*http.Response, error) {
	base := c.ServerURL()
	if base == "" {
		return nil, errors.New("未配置服务器地址")
	}
	var reqBody io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reqBody = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, reqBody)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "XMusic-Remote/0.4.0")
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if ck := c.CookieHeader(); ck != "" {
		req.Header.Set("Cookie", ck)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return resp, err
	}
	if resp.StatusCode >= 400 {
		var errBody struct {
			Error   string `json:"error"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(raw, &errBody)
		msg := strings.TrimSpace(errBody.Error)
		if msg == "" {
			msg = strings.TrimSpace(errBody.Message)
		}
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return resp, errors.New(msg)
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return resp, err
		}
	}
	return resp, nil
}

// Login authenticates against serverURL and captures the xmusic_session cookie.
func (c *Client) Login(ctx context.Context, serverURL, username, password string) (Session, error) {
	base := NormalizeServerURL(serverURL)
	if base == "" {
		return Session{}, errors.New("请输入服务器地址")
	}
	c.SetSession(Session{ServerURL: base})

	var res struct {
		User UserDTO `json:"user"`
	}
	resp, err := c.doJSON(ctx, http.MethodPost, "/api/v1/auth/login", map[string]string{
		"username": strings.TrimSpace(username),
		"password": password,
	}, &res)
	if err != nil {
		return Session{}, err
	}

	cookieHeader := ""
	if resp != nil {
		for _, ck := range resp.Cookies() {
			if ck.Name == "xmusic_session" && ck.Value != "" {
				cookieHeader = ck.Name + "=" + ck.Value
				break
			}
		}
		if cookieHeader == "" {
			if setCk := resp.Header.Get("Set-Cookie"); strings.Contains(setCk, "xmusic_session=") {
				cookieHeader = strings.TrimSpace(strings.Split(setCk, ";")[0])
			}
		}
	}
	if cookieHeader == "" {
		return Session{}, errors.New("服务器未返回会话 Cookie")
	}

	sess := Session{
		ServerURL:   base,
		Cookie:      cookieHeader,
		Username:    res.User.Username,
		DisplayName: res.User.DisplayName,
		Role:        res.User.Role,
	}
	c.SetSession(sess)
	return sess, nil
}

// Me validates the active session against GET /api/v1/auth/me.
func (c *Client) Me(ctx context.Context) (*UserDTO, error) {
	var res struct {
		User *UserDTO `json:"user"`
	}
	if _, err := c.doJSON(ctx, http.MethodGet, "/api/v1/auth/me", nil, &res); err != nil {
		return nil, err
	}
	return res.User, nil
}

func (c *Client) Logout(ctx context.Context) {
	_, _ = c.doJSON(ctx, http.MethodPost, "/api/v1/auth/logout", nil, nil)
	c.SetSession(Session{ServerURL: c.ServerURL()})
}

func (c *Client) Recommend(ctx context.Context, mode string, limit int, refresh bool) ([]domain.RecommendedTrack, error) {
	q := url.Values{}
	if mode != "" {
		q.Set("mode", mode)
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if refresh {
		q.Set("refresh", "1")
	}
	var res struct {
		Tracks []domain.RecommendedTrack `json:"tracks"`
	}
	if _, err := c.doJSON(ctx, http.MethodGet, "/api/v1/recommend?"+q.Encode(), nil, &res); err != nil {
		return nil, err
	}
	return res.Tracks, nil
}

func (c *Client) ListCharts(ctx context.Context) ([]domain.PlatformChart, error) {
	var res struct {
		Charts []domain.PlatformChart `json:"charts"`
	}
	if _, err := c.doJSON(ctx, http.MethodGet, "/api/v1/charts", nil, &res); err != nil {
		return nil, err
	}
	return res.Charts, nil
}

func (c *Client) GetChart(ctx context.Context, chartID string) (*domain.PlatformChartDetail, error) {
	var detail domain.PlatformChartDetail
	if _, err := c.doJSON(ctx, http.MethodGet, "/api/v1/charts/"+url.PathEscape(chartID), nil, &detail); err != nil {
		return nil, err
	}
	return &detail, nil
}

type PlayChartResult struct {
	Track       *domain.TrackView  `json:"track"`
	QueueTracks []domain.TrackView `json:"queue_tracks"`
}

func (c *Client) PlayChartItem(ctx context.Context, itemID string) (*PlayChartResult, error) {
	var res PlayChartResult
	if _, err := c.doJSON(ctx, http.MethodPost, "/api/v1/charts/items/"+url.PathEscape(itemID)+"/play", map[string]any{}, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

func (c *Client) RefreshCharts(ctx context.Context) (int, error) {
	var res struct {
		Refreshed int `json:"refreshed"`
	}
	if _, err := c.doJSON(ctx, http.MethodPost, "/api/v1/charts/refresh", map[string]any{}, &res); err != nil {
		return 0, err
	}
	return res.Refreshed, nil
}

type LibraryBrowseResult struct {
	Items   []domain.TrackView `json:"items"`
	Total   int                `json:"total"`
	HasMore bool               `json:"has_more"`
}

func (c *Client) BrowseLibrary(ctx context.Context, q url.Values) (*LibraryBrowseResult, error) {
	var res LibraryBrowseResult
	if _, err := c.doJSON(ctx, http.MethodGet, "/api/v1/library/browse?"+q.Encode(), nil, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

func (c *Client) LibraryFacets(ctx context.Context, scope string) (*domain.LibraryFacets, error) {
	path := "/api/v1/library/facets"
	if scope != "" {
		path += "?scope=" + url.QueryEscape(scope)
	}
	var f domain.LibraryFacets
	if _, err := c.doJSON(ctx, http.MethodGet, path, nil, &f); err != nil {
		return nil, err
	}
	return &f, nil
}

func (c *Client) ListPlaylists(ctx context.Context) ([]domain.Playlist, error) {
	var res struct {
		Playlists []domain.Playlist `json:"playlists"`
	}
	if _, err := c.doJSON(ctx, http.MethodGet, "/api/v1/playlists", nil, &res); err != nil {
		return nil, err
	}
	return res.Playlists, nil
}

func (c *Client) GetPlaylist(ctx context.Context, id string) (*domain.Playlist, []domain.TrackView, error) {
	var res struct {
		Playlist *domain.Playlist   `json:"playlist"`
		Tracks   []domain.TrackView `json:"tracks"`
	}
	if _, err := c.doJSON(ctx, http.MethodGet, "/api/v1/playlists/"+url.PathEscape(id), nil, &res); err != nil {
		return nil, nil, err
	}
	return res.Playlist, res.Tracks, nil
}

func (c *Client) CreatePlaylist(ctx context.Context, name, desc string) (*domain.Playlist, error) {
	var pl domain.Playlist
	if _, err := c.doJSON(ctx, http.MethodPost, "/api/v1/playlists", map[string]string{
		"name":        name,
		"description": desc,
	}, &pl); err != nil {
		return nil, err
	}
	return &pl, nil
}

func (c *Client) DeletePlaylist(ctx context.Context, id string) error {
	_, err := c.doJSON(ctx, http.MethodDelete, "/api/v1/playlists/"+url.PathEscape(id), nil, nil)
	return err
}

func (c *Client) ClonePlaylist(ctx context.Context, id string) error {
	_, err := c.doJSON(ctx, http.MethodPost, "/api/v1/playlists/"+url.PathEscape(id)+"/clone", map[string]any{}, nil)
	return err
}

func (c *Client) AddTrackToPlaylist(ctx context.Context, pid, tid string) error {
	_, err := c.doJSON(ctx, http.MethodPost, "/api/v1/playlists/"+url.PathEscape(pid)+"/tracks", map[string]string{
		"track_id": tid,
	}, nil)
	return err
}

func (c *Client) RemoveTrackFromPlaylist(ctx context.Context, pid, tid string) error {
	_, err := c.doJSON(ctx, http.MethodDelete, "/api/v1/playlists/"+url.PathEscape(pid)+"/tracks/"+url.PathEscape(tid), nil, nil)
	return err
}

func (c *Client) StartImport(ctx context.Context, input, name string) error {
	_, err := c.doJSON(ctx, http.MethodPost, "/api/v1/imports", map[string]string{
		"input": input,
		"name":  name,
	}, nil)
	return err
}

func (c *Client) LocalSearch(ctx context.Context, query string, limit int) ([]domain.TrackView, error) {
	q := url.Values{"q": {query}, "limit": {strconv.Itoa(limit)}}
	var res struct {
		Tracks []domain.TrackView `json:"tracks"`
	}
	if _, err := c.doJSON(ctx, http.MethodGet, "/api/v1/search?"+q.Encode(), nil, &res); err != nil {
		return nil, err
	}
	return res.Tracks, nil
}

func (c *Client) UnifiedSearch(ctx context.Context, src, query string, page int) (*source.SearchResult, error) {
	q := url.Values{
		"source":    {src},
		"q":         {query},
		"page":      {strconv.Itoa(page)},
		"page_size": {"20"},
	}
	var res source.SearchResult
	if _, err := c.doJSON(ctx, http.MethodGet, "/api/v1/sources/search?"+q.Encode(), nil, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

// SourceInfoDTO mirrors /api/v1/sources response items.
type SourceInfoDTO struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Builtin bool   `json:"builtin"`
}

func (c *Client) ListSources(ctx context.Context) ([]SourceInfoDTO, error) {
	var res struct {
		Sources []SourceInfoDTO `json:"sources"`
	}
	if _, err := c.doJSON(ctx, http.MethodGet, "/api/v1/sources", nil, &res); err != nil {
		return nil, err
	}
	return res.Sources, nil
}

func (c *Client) PlaySearchItem(ctx context.Context, srcID, extID, title, author, cover string, durMS int64) (*domain.TrackView, error) {
	var res struct {
		Track *domain.TrackView `json:"track"`
	}
	if _, err := c.doJSON(ctx, http.MethodPost, "/api/v1/sources/play", map[string]any{
		"source_id":   srcID,
		"external_id": extID,
		"title":       title,
		"author":      author,
		"cover_url":   cover,
		"duration_ms": durMS,
	}, &res); err != nil {
		return nil, err
	}
	return res.Track, nil
}

func (c *Client) GetLyrics(ctx context.Context, trackID string, forceFetch bool) (*domain.LyricRecord, error) {
	var res struct {
		Lyrics *domain.LyricRecord `json:"lyrics"`
	}
	method := http.MethodGet
	path := "/api/v1/tracks/" + url.PathEscape(trackID) + "/lyrics"
	if forceFetch {
		method = http.MethodPost
		path += "/fetch"
	}
	if _, err := c.doJSON(ctx, method, path, nil, &res); err != nil {
		return nil, err
	}
	return res.Lyrics, nil
}

func (c *Client) GetTrack(ctx context.Context, id string) (*domain.TrackView, error) {
	var tv domain.TrackView
	if _, err := c.doJSON(ctx, http.MethodGet, "/api/v1/tracks/"+url.PathEscape(id), nil, &tv); err != nil {
		return nil, err
	}
	return &tv, nil
}

func (c *Client) SetStar(ctx context.Context, id string, starred bool) error {
	_, err := c.doJSON(ctx, http.MethodPost, "/api/v1/tracks/"+url.PathEscape(id)+"/star", map[string]bool{"starred": starred}, nil)
	return err
}

func (c *Client) SetDislike(ctx context.Context, id string, disliked bool) error {
	_, err := c.doJSON(ctx, http.MethodPost, "/api/v1/tracks/"+url.PathEscape(id)+"/dislike", map[string]bool{"disliked": disliked}, nil)
	return err
}

func (c *Client) SetPin(ctx context.Context, id string, pinned bool) error {
	_, err := c.doJSON(ctx, http.MethodPost, "/api/v1/tracks/"+url.PathEscape(id)+"/pin", map[string]bool{"pinned": pinned}, nil)
	return err
}

func (c *Client) CacheTrack(ctx context.Context, id string) error {
	_, err := c.doJSON(ctx, http.MethodPost, "/api/v1/tracks/"+url.PathEscape(id)+"/cache", map[string]any{}, nil)
	return err
}

func (c *Client) SwapArtistTitle(ctx context.Context, id string) error {
	_, err := c.doJSON(ctx, http.MethodPost, "/api/v1/tracks/"+url.PathEscape(id)+"/swap-artist-title", map[string]any{}, nil)
	return err
}

func (c *Client) RecordPlayEvent(ctx context.Context, trackID string, playedMS int64, eventType string) {
	_, _ = c.doJSON(ctx, http.MethodPost, "/api/v1/events/play", map[string]any{
		"track_id":   trackID,
		"played_ms":  playedMS,
		"event_type": eventType,
	}, nil)
}

func (c *Client) Prefetch(ctx context.Context, trackID string) {
	_, _ = c.doJSON(ctx, http.MethodPost, "/api/v1/playback/prefetch", map[string]string{
		"track_id": trackID,
	}, nil)
}

type CatalogStatusDTO struct {
	SyncEnabled   bool                 `json:"sync_enabled"`
	IntervalHours int                  `json:"interval_hours"`
	Running       bool                 `json:"running"`
	LastSyncAt    int64                `json:"last_sync_at"`
	LastAdded     int                  `json:"last_added"`
	LastError     string               `json:"last_error"`
	Stats         *domain.CatalogStats `json:"stats"`
}

func (c *Client) CatalogStatus(ctx context.Context) (*CatalogStatusDTO, error) {
	var res CatalogStatusDTO
	if _, err := c.doJSON(ctx, http.MethodGet, "/api/v1/admin/catalog/status", nil, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

func (c *Client) UpdateCatalogConfig(ctx context.Context, enabled *bool, hours *int) error {
	body := map[string]any{}
	if enabled != nil {
		body["sync_enabled"] = *enabled
	}
	if hours != nil {
		body["interval_hours"] = *hours
	}
	_, err := c.doJSON(ctx, http.MethodPut, "/api/v1/admin/catalog/config", body, nil)
	return err
}

func (c *Client) SyncCatalogNow(ctx context.Context) error {
	_, err := c.doJSON(ctx, http.MethodPost, "/api/v1/admin/catalog/sync", map[string]any{}, nil)
	return err
}

type CacheConfigDTO struct {
	CachePolicy string `json:"cache_policy"`
	MaxL2MB     int64  `json:"max_l2_mb"`
}

func (c *Client) GetCacheConfig(ctx context.Context) (*CacheConfigDTO, error) {
	var res CacheConfigDTO
	if _, err := c.doJSON(ctx, http.MethodGet, "/api/v1/config", nil, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

func (c *Client) UpdateCacheConfig(ctx context.Context, policy string, maxL2MB int64) error {
	body := map[string]any{}
	if policy != "" {
		body["policy"] = policy
	}
	if maxL2MB > 0 {
		body["max_l2_mb"] = maxL2MB
	}
	_, err := c.doJSON(ctx, http.MethodPut, "/api/v1/config/cache", body, nil)
	return err
}

type BiliGuardDTO struct {
	CircuitOpen      bool   `json:"circuit_open"`
	RemainingSec     int    `json:"remaining_sec"`
	LastRiskCode     int    `json:"last_risk_code"`
	LastRiskMsg      string `json:"last_risk_msg"`
	RequestsLastHour int    `json:"requests_last_hour"`
}

func (c *Client) BiliGuard(ctx context.Context) (*BiliGuardDTO, error) {
	var res BiliGuardDTO
	if _, err := c.doJSON(ctx, http.MethodGet, "/api/v1/sources/bilibili/guard", nil, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

func (c *Client) ResetBiliGuard(ctx context.Context) error {
	_, err := c.doJSON(ctx, http.MethodPost, "/api/v1/sources/bilibili/guard/reset", map[string]any{}, nil)
	return err
}

func (c *Client) SaveBiliCookie(ctx context.Context, sessData, biliJCT, dedeUserID string) error {
	_, err := c.doJSON(ctx, http.MethodPost, "/api/v1/sources/bilibili/cookie", map[string]string{
		"sessdata":     sessData,
		"bili_jct":     biliJCT,
		"dede_user_id": dedeUserID,
	}, nil)
	return err
}

func (c *Client) LogoutBili(ctx context.Context) error {
	_, err := c.doJSON(ctx, http.MethodDelete, "/api/v1/sources/bilibili/account", nil, nil)
	return err
}

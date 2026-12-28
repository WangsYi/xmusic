package rest

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"xmusic/internal/cache"
	"xmusic/internal/config"
	"xmusic/internal/domain"
	"xmusic/internal/metadata"
	"xmusic/internal/repo"
	"xmusic/internal/repo/sqlite"
	"xmusic/internal/source"
)

func newAuthTestServer(t *testing.T) (*Server, *sqlite.Store) {
	t.Helper()
	st, err := sqlite.Open(filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	key := []byte("0123456789abcdef0123456789abcdef")
	cfg := config.Default()
	cfg.SecretKey = key
	cfg.Storage.DataDir = t.TempDir()
	cfg.Storage.CacheDir = t.TempDir()
	_ = cfg.EnsureDirs()

	if err := st.EnsureDefaultAdminUser(t.Context(), "admin", "secretpass"); err != nil {
		t.Fatal(err)
	}

	reg := source.NewRegistry()
	cm := cache.NewManager(cfg, st, reg, nil)
	sc := metadata.NewCoverScraper(st, metadata.Options{CacheDir: cfg.Storage.CacheDir})
	srv := NewServer(cfg, st, reg, nil, nil, nil, nil, nil, nil, nil, cm, nil, nil, nil)
	srv.SetCoverScraper(sc)
	return srv, st
}

func firstCookie(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, ck := range rec.Result().Cookies() {
		if ck.Name == name {
			return ck
		}
	}
	return nil
}

func TestAuth_GuestMintRegisterUpgradeAndRBAC(t *testing.T) {
	srv, st := newAuthTestServer(t)
	h := srv.Handler()
	ctx := t.Context()

	// Seed 1 track for starring/playlist isolation tests.
	col := &domain.Collection{SourceID: "bilibili", ExternalID: "BVAUTH", Kind: "single", Title: "AuthCol"}
	_ = st.UpsertCollection(ctx, col)
	asset := &domain.MediaAsset{CollectionID: col.ID, SourceID: "bilibili", ExternalID: "BVAUTH", SubID: "1", Title: "晴天", DurationMS: 269000}
	_ = st.UpsertMediaAsset(ctx, asset)
	_ = st.UpsertTrack(ctx, &domain.Track{
		ID: "trk-1", AssetID: asset.ID, CollectionID: col.ID, Title: "晴天", Artist: "周杰伦", DurationMS: 269000,
		CoverURL: "", CoverScrapedAt: 12345,
	})

	// 1. Auto-guest minting via GET /api/v1/auth/me
	reqMe := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	recMe := httptest.NewRecorder()
	h.ServeHTTP(recMe, reqMe)
	if recMe.Code != http.StatusOK {
		t.Fatalf("auth/me failed: %d %s", recMe.Code, recMe.Body.String())
	}
	guestCookie := firstCookie(recMe, sessionCookieName)
	if guestCookie == nil || !guestCookie.HttpOnly {
		t.Fatalf("expected HttpOnly session cookie, got %+v", guestCookie)
	}
	var meResp struct {
		User authUserDTO `json:"user"`
	}
	_ = json.Unmarshal(recMe.Body.Bytes(), &meResp)
	if !meResp.User.IsGuest || meResp.User.Role != "guest" || !strings.HasPrefix(meResp.User.ID, "guest_") {
		t.Fatalf("unexpected guest user: %+v", meResp.User)
	}
	guestID := meResp.User.ID

	// 2. Guest stars track and creates a playlist.
	reqStar := httptest.NewRequest(http.MethodPost, "/api/v1/tracks/trk-1/star", bytes.NewBufferString(`{"starred":true}`))
	reqStar.AddCookie(guestCookie)
	recStar := httptest.NewRecorder()
	h.ServeHTTP(recStar, reqStar)
	if recStar.Code != http.StatusOK {
		t.Fatalf("guest star failed: %d %s", recStar.Code, recStar.Body.String())
	}

	reqPl := httptest.NewRequest(http.MethodPost, "/api/v1/playlists", bytes.NewBufferString(`{"name":"游客歌单"}`))
	reqPl.AddCookie(guestCookie)
	recPl := httptest.NewRecorder()
	h.ServeHTTP(recPl, reqPl)
	if recPl.Code != http.StatusCreated {
		t.Fatalf("guest create playlist failed: %d %s", recPl.Code, recPl.Body.String())
	}
	var pl domain.Playlist
	_ = json.Unmarshal(recPl.Body.Bytes(), &pl)
	if pl.UserID != guestID {
		t.Fatalf("expected playlist owned by %q, got %q", guestID, pl.UserID)
	}

	// Admin ('default') must NOT see guest's starred state or playlist.
	adminTracks, _ := st.ListTracks(ctx, repo.ListTracksFilter{UserID: repo.DefaultUserID, StarredOnly: true})
	if len(adminTracks) != 0 {
		t.Fatalf("expected guest star isolated from admin")
	}

	// 3. Guest is forbidden (403) on admin endpoints & POST /api/v1/index.
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/v1/admin/overview", ""},
		{http.MethodPost, "/api/v1/index", `{"input":"BV1xx411c7mD"}`},
		{http.MethodPost, "/api/v1/charts/refresh", ""},
		{http.MethodPut, "/api/v1/admin/extensions", `{"referer_rules":[]}`},
	} {
		req := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body))
		req.AddCookie(guestCookie)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for guest on %s %s, got %d", tc.method, tc.path, rec.Code)
		}
	}

	// 4. Register upgrades guest IN PLACE (same ID, role=user, stars & playlist preserved!).
	reqReg := httptest.NewRequest(http.MethodPost, "/api/v1/auth/register", bytes.NewBufferString(`{"username":"alice","password":"password123"}`))
	reqReg.AddCookie(guestCookie)
	recReg := httptest.NewRecorder()
	h.ServeHTTP(recReg, reqReg)
	if recReg.Code != http.StatusOK {
		t.Fatalf("register upgrade failed: %d %s", recReg.Code, recReg.Body.String())
	}
	userCookie := firstCookie(recReg, sessionCookieName)
	var regResp struct {
		User authUserDTO `json:"user"`
	}
	_ = json.Unmarshal(recReg.Body.Bytes(), &regResp)
	if regResp.User.ID != guestID || regResp.User.Username != "alice" || regResp.User.Role != "user" || regResp.User.IsGuest {
		t.Fatalf("expected in-place upgrade of %s, got %+v", guestID, regResp.User)
	}

	// Alice still sees starred track & playlist!
	reqStarred := httptest.NewRequest(http.MethodGet, "/api/v1/tracks?starred=1", nil)
	reqStarred.AddCookie(userCookie)
	recStarred := httptest.NewRecorder()
	h.ServeHTTP(recStarred, reqStarred)
	if !bytes.Contains(recStarred.Body.Bytes(), []byte("trk-1")) {
		t.Fatalf("expected upgraded user to inherit starred track: %s", recStarred.Body.String())
	}
	reqPls := httptest.NewRequest(http.MethodGet, "/api/v1/playlists", nil)
	reqPls.AddCookie(userCookie)
	recPls := httptest.NewRecorder()
	h.ServeHTTP(recPls, reqPls)
	if !bytes.Contains(recPls.Body.Bytes(), []byte("游客歌单")) {
		t.Fatalf("expected upgraded user to inherit playlist: %s", recPls.Body.String())
	}

	// Normal user is STILL forbidden (403) on admin endpoints!
	reqAdmDenied := httptest.NewRequest(http.MethodGet, "/api/v1/admin/overview", nil)
	reqAdmDenied.AddCookie(userCookie)
	recAdmDenied := httptest.NewRecorder()
	h.ServeHTTP(recAdmDenied, reqAdmDenied)
	if recAdmDenied.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for normal user on admin/overview, got %d", recAdmDenied.Code)
	}

	// 5. Listener-safe POST /api/v1/sources/play reuses existing track cleanly for guest/user.
	reqPlay := httptest.NewRequest(http.MethodPost, "/api/v1/sources/play", bytes.NewBufferString(`{"source_id":"bilibili","external_id":"BVAUTH"}`))
	reqPlay.AddCookie(userCookie)
	recPlay := httptest.NewRecorder()
	h.ServeHTTP(recPlay, reqPlay)
	if recPlay.Code != http.StatusOK || !bytes.Contains(recPlay.Body.Bytes(), []byte("trk-1")) {
		t.Fatalf("expected sources/play reuse of trk-1, got %d %s", recPlay.Code, recPlay.Body.String())
	}

	// 6. Admin login (using subsonic_password fallback) succeeds and grants admin access + retry_fallback scrape.
	reqLogin := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"username":"admin","password":"secretpass"}`))
	recLogin := httptest.NewRecorder()
	h.ServeHTTP(recLogin, reqLogin)
	if recLogin.Code != http.StatusOK {
		t.Fatalf("admin login failed: %d %s", recLogin.Code, recLogin.Body.String())
	}
	adminCookie := firstCookie(recLogin, sessionCookieName)
	var loginResp struct {
		User authUserDTO `json:"user"`
	}
	_ = json.Unmarshal(recLogin.Body.Bytes(), &loginResp)
	if loginResp.User.ID != repo.DefaultUserID || loginResp.User.Role != "admin" {
		t.Fatalf("expected admin id=default role=admin, got %+v", loginResp.User)
	}

	reqAdmOK := httptest.NewRequest(http.MethodGet, "/api/v1/admin/overview", nil)
	reqAdmOK.AddCookie(adminCookie)
	recAdmOK := httptest.NewRecorder()
	h.ServeHTTP(recAdmOK, reqAdmOK)
	if recAdmOK.Code != http.StatusOK {
		t.Fatalf("expected 200 for admin on overview, got %d %s", recAdmOK.Code, recAdmOK.Body.String())
	}

	// Retry fallback resets empty-cover track cover_scraped_at=0 and enqueues it!
	reqScrape := httptest.NewRequest(http.MethodPost, "/api/v1/admin/scrape-covers?retry_fallback=1", nil)
	reqScrape.AddCookie(adminCookie)
	recScrape := httptest.NewRecorder()
	h.ServeHTTP(recScrape, reqScrape)
	if recScrape.Code != http.StatusOK {
		t.Fatalf("scrape-covers retry_fallback failed: %d %s", recScrape.Code, recScrape.Body.String())
	}
	var scrapeResp struct {
		OK     bool `json:"ok"`
		Queued int  `json:"queued"`
	}
	_ = json.Unmarshal(recScrape.Body.Bytes(), &scrapeResp)
	if !scrapeResp.OK || scrapeResp.Queued != 1 {
		t.Fatalf("expected 1 empty-cover track re-queued, got %+v", scrapeResp)
	}
}

func TestStore_EnsureDefaultAdminMigratesLegacyID(t *testing.T) {
	st, err := sqlite.Open(filepath.Join(t.TempDir(), "migrate.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := t.Context()

	legacy := &domain.User{ID: "01OLDADMINID", Username: "admin", SubsonicPassword: "pw1", Role: "admin", Enabled: true}
	if err := st.CreateUser(ctx, legacy); err != nil {
		t.Fatal(err)
	}
	if err := st.EnsureDefaultAdminUser(ctx, "admin", "pw2"); err != nil {
		t.Fatal(err)
	}
	u, err := st.GetUserByUsername(ctx, "admin")
	if err != nil || u.ID != repo.DefaultUserID || u.Role != "admin" || u.SubsonicPassword != "pw1" {
		t.Fatalf("unexpected migrated admin user: %+v err=%v", u, err)
	}
}

func TestPlayEvent_CookielessDoesNotCreateGuest(t *testing.T) {
	srv, st := newAuthTestServer(t)
	h := srv.Handler()
	ctx := t.Context()

	beforeUsers, err := st.ListUsers(ctx)
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/events/play", bytes.NewBufferString(`{"track_id":"trk-1","played_ms":0,"completion_ratio":0,"end_reason":"started","client_type":"android"}`))
	req.RemoteAddr = "203.0.113.10:54321"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 ignored, got %d %s", rec.Code, rec.Body.String())
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte(`"ignored":true`)) {
		t.Fatalf("expected ignored:true body, got %s", rec.Body.String())
	}

	afterUsers, err := st.ListUsers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(afterUsers) != len(beforeUsers) {
		t.Fatalf("expected no guest user created, before=%d after=%d", len(beforeUsers), len(afterUsers))
	}
}

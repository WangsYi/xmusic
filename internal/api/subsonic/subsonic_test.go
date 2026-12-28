package subsonic

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"xmusic/internal/config"
	"xmusic/internal/domain"
	"xmusic/internal/lyrics"
	"xmusic/internal/repo/sqlite"
	"xmusic/internal/source"
)

func setupTestSubsonic(t *testing.T) (*Handler, *sqlite.Store) {
	t.Helper()
	st, err := sqlite.Open(filepath.Join(t.TempDir(), "sub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	ctx := context.Background()
	col := &domain.Collection{ID: "col1", SourceID: "bilibili", ExternalID: "BV1", Kind: "compilation", Title: "怀旧合集", UploaderName: "UP主"}
	_ = st.UpsertCollection(ctx, col)
	asset := &domain.MediaAsset{ID: "a1", CollectionID: col.ID, SourceID: "bilibili", ExternalID: "BV1", SubID: "1", Title: "怀旧合集", DurationMS: 300000}
	_ = st.UpsertMediaAsset(ctx, asset)
	tr := &domain.Track{ID: "t1", AssetID: asset.ID, CollectionID: col.ID, TrackNo: 1, Title: "晴天", Artist: "周杰伦", DurationMS: 269000, StartMS: 0, EndMS: 269000}
	_ = st.UpsertTrack(ctx, tr)

	lrcSvc := lyrics.NewService(st, source.NewRegistry())
	_, _ = lrcSvc.SaveManual(ctx, "t1", "[00:01.00]故事的小黄花\n[00:05.00]从出生那年就飘着", "", 100)

	h := NewHandler(config.SubsonicConfig{Enabled: true, Username: "admin", Password: "secret"}, st, nil, lrcSvc)
	return h, st
}

func tokenSalt(pass, salt string) string {
	sum := md5.Sum([]byte(pass + salt))
	return hex.EncodeToString(sum[:])
}

func TestSubsonic_AuthAndEndpoints(t *testing.T) {
	h, _ := setupTestSubsonic(t)
	tok := tokenSalt("secret", "abc123")

	// 1. Wrong password -> code 40
	req := httptest.NewRequest(http.MethodGet, "/rest/ping.view?u=admin&p=wrong&f=json", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	var bad map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &bad)
	sr := bad["subsonic-response"].(map[string]any)
	if sr["status"] != "failed" || sr["error"].(map[string]any)["code"].(float64) != 40 {
		t.Fatalf("expected auth error 40, got %s", w.Body.String())
	}

	// 2. Valid MD5 token+salt ping (JSON)
	req = httptest.NewRequest(http.MethodGet, "/rest/ping.view?u=admin&t="+tok+"&s=abc123&f=json", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if !strings.Contains(w.Body.String(), `"openSubsonic":true`) || !strings.Contains(w.Body.String(), `"status":"ok"`) {
		t.Fatalf("unexpected ping json: %s", w.Body.String())
	}

	// 3. Valid enc: hex auth ping (XML)
	encPass := hex.EncodeToString([]byte("secret"))
	req = httptest.NewRequest(http.MethodGet, "/rest/ping.view?u=admin&p=enc:"+encPass, nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if !strings.Contains(w.Body.String(), `status="ok"`) {
		t.Fatalf("unexpected ping xml: %s", w.Body.String())
	}

	// 4. getAlbumList2 & getAlbum
	req = httptest.NewRequest(http.MethodGet, "/rest/getAlbumList2.view?u=admin&t="+tok+"&s=abc123&f=json", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if !strings.Contains(w.Body.String(), "怀旧合集") {
		t.Fatalf("expected album list to contain 怀旧合集, got %s", w.Body.String())
	}

	// 5. search3 short CJK
	req = httptest.NewRequest(http.MethodGet, "/rest/search3.view?u=admin&t="+tok+"&s=abc123&query=%E6%99%B4%E5%A4%A9&f=json", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if !strings.Contains(w.Body.String(), "晴天") {
		t.Fatalf("expected search3 to return 晴天, got %s", w.Body.String())
	}

	// 6. star & getStarred2
	req = httptest.NewRequest(http.MethodGet, "/rest/star.view?u=admin&t="+tok+"&s=abc123&id=t1&f=json", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	req = httptest.NewRequest(http.MethodGet, "/rest/getStarred2.view?u=admin&t="+tok+"&s=abc123&f=json", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if !strings.Contains(w.Body.String(), `"id":"t1"`) {
		t.Fatalf("expected starred2 to include t1, got %s", w.Body.String())
	}

	// 7. getLyricsBySongId
	req = httptest.NewRequest(http.MethodGet, "/rest/getLyricsBySongId.view?u=admin&t="+tok+"&s=abc123&id=t1&f=json", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if !strings.Contains(w.Body.String(), "故事的小黄花") || !strings.Contains(w.Body.String(), `"synced":true`) {
		t.Fatalf("expected synced lyrics, got %s", w.Body.String())
	}

	// 8. scrobble
	req = httptest.NewRequest(http.MethodGet, "/rest/scrobble.view?u=admin&t="+tok+"&s=abc123&id=t1&f=json", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if !strings.Contains(w.Body.String(), `"status":"ok"`) {
		t.Fatalf("scrobble failed: %s", w.Body.String())
	}
}

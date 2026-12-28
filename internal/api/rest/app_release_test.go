package rest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestAppReleaseEndpoints_MissingAndPresent(t *testing.T) {
	dir := t.TempDir()
	srv := &Server{
		mux:                http.NewServeMux(),
		androidReleasesDir: dir,
	}
	srv.mux.HandleFunc("GET /api/v1/app/version", srv.handleAppVersion)
	srv.mux.HandleFunc("GET /app/xmusic-latest.apk", srv.handleDownloadAndroidAPK)
	h := srv.Handler()

	// 1. Missing APK -> available: false
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/app/version", nil)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var res struct {
		Android AndroidReleaseInfo `json:"android"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if res.Android.Available {
		t.Fatalf("expected available=false when apk missing")
	}

	// Missing APK download -> 404
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/app/xmusic-latest.apk", nil)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 when apk missing, got %d", rec.Code)
	}

	// 2. Present APK + latest.json
	apkBytes := []byte("PK\x03\x04fake-android-apk-content")
	if err := os.WriteFile(filepath.Join(dir, androidAPKFileName), apkBytes, 0644); err != nil {
		t.Fatalf("write apk failed: %v", err)
	}
	meta := map[string]any{
		"version_name":  "1.0.0",
		"version_code":  1,
		"sha256":        "deadbeef",
		"release_notes": "Initial Media3 release",
		"updated_at":    1798104000,
	}
	metaRaw, _ := json.Marshal(meta)
	if err := os.WriteFile(filepath.Join(dir, androidManifestFileName), metaRaw, 0644); err != nil {
		t.Fatalf("write meta failed: %v", err)
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/app/version", nil)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if !res.Android.Available || res.Android.VersionName != "1.0.0" || res.Android.VersionCode != 1 || res.Android.SizeBytes != int64(len(apkBytes)) || res.Android.DownloadURL != "/app/xmusic-latest.apk" || res.Android.SHA256 != "deadbeef" {
		t.Fatalf("unexpected release info: %+v", res.Android)
	}

	// HEAD download should return 200 with apk content type and NO gzip
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodHead, "/app/xmusic-latest.apk", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("HEAD expected 200, got %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/vnd.android.package-archive" {
		t.Fatalf("unexpected Content-Type: %q", ct)
	}
	if ce := rec.Header().Get("Content-Encoding"); ce != "" {
		t.Fatalf("expected no Content-Encoding for apk, got %q", ce)
	}

	// GET download should return exact bytes
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/app/xmusic-latest.apk", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET expected 200, got %d", rec.Code)
	}
	if rec.Header().Get("Content-Encoding") != "" {
		t.Fatalf("expected no gzip on apk download")
	}
	if string(rec.Body.Bytes()) != string(apkBytes) {
		t.Fatalf("downloaded bytes mismatch")
	}
}

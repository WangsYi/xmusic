package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDesktopMode_EmbeddedLoopbackServerAndAutoLocalAdmin(t *testing.T) {
	userDataDir := t.TempDir()

	rt, err := Start(context.Background(), Options{
		DesktopMode: true,
		UserDataDir: userDataDir,
	})
	if err != nil {
		t.Fatalf("app.Start DesktopMode failed: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = rt.Shutdown(ctx)
	})

	if !strings.HasPrefix(rt.Origin, "http://127.0.0.1:") {
		t.Fatalf("expected loopback origin, got %q", rt.Origin)
	}
	if _, err := os.Stat(filepath.Join(userDataDir, "data", "xmusic.db")); err != nil {
		t.Fatalf("expected SQLite DB inside userDataDir/data: %v", err)
	}
	for _, sub := range []string{"data", "cache", "archive", "plugins"} {
		if info, err := os.Stat(filepath.Join(userDataDir, sub)); err != nil || !info.IsDir() {
			t.Fatalf("expected %s directory under userDataDir: %v", sub, err)
		}
	}

	// 1. Live loopback GET /api/v1/auth/me returns local admin without login or ghost guest creation.
	resp, err := http.Get(rt.Origin + "/api/v1/auth/me")
	if err != nil {
		t.Fatalf("GET /api/v1/auth/me failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK from /api/v1/auth/me, got %d", resp.StatusCode)
	}
	var meResp struct {
		User struct {
			ID       string `json:"id"`
			Username string `json:"username"`
			Role     string `json:"role"`
			IsGuest  bool   `json:"is_guest"`
		} `json:"user"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&meResp); err != nil {
		t.Fatalf("decode auth/me: %v", err)
	}
	if meResp.User.ID != "default" || meResp.User.Role != "admin" || meResp.User.IsGuest {
		t.Fatalf("expected local admin user, got %+v", meResp.User)
	}

	// Ensure zero ghost guests were created.
	users, err := rt.Store.ListUsers(context.Background())
	if err != nil {
		t.Fatalf("list users: %v", err)
	}
	for _, u := range users {
		if u.IsGuest {
			t.Fatalf("unexpected ghost guest user created in DesktopMode: %+v", u)
		}
	}

	// 2. Live loopback admin endpoint succeeds without login cookie.
	admResp, err := http.Get(rt.Origin + "/api/v1/admin/overview")
	if err != nil {
		t.Fatalf("GET /api/v1/admin/overview failed: %v", err)
	}
	admResp.Body.Close()
	if admResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK for loopback admin overview, got %d", admResp.StatusCode)
	}

	// 3. Non-loopback or forwarded requests MUST NOT receive AutoLocalAdmin!
	h := rt.RestServer.Handler()
	nonLoopReq := httptest.NewRequest(http.MethodGet, "/api/v1/admin/overview", nil)
	nonLoopReq.RemoteAddr = "192.168.1.50:43210"
	nonLoopRec := httptest.NewRecorder()
	h.ServeHTTP(nonLoopRec, nonLoopReq)
	if nonLoopRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-loopback request, got %d", nonLoopRec.Code)
	}

	fwdReq := httptest.NewRequest(http.MethodGet, "/api/v1/admin/overview", nil)
	fwdReq.RemoteAddr = "127.0.0.1:43210"
	fwdReq.Header.Set("X-Forwarded-For", "203.0.113.9")
	fwdRec := httptest.NewRecorder()
	h.ServeHTTP(fwdRec, fwdReq)
	if fwdRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for forwarded loopback request, got %d", fwdRec.Code)
	}

	// 4. SPA fallback serves index.html cleanly for /desktop-lyrics and /mini-player (if web/dist exists).
	for _, route := range []string{"/desktop-lyrics", "/mini-player"} {
		spaResp, err := http.Get(rt.Origin + route)
		if err != nil {
			t.Fatalf("GET %s failed: %v", route, err)
		}
		spaResp.Body.Close()
		if spaResp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 OK for SPA route %s, got %d", route, spaResp.StatusCode)
		}
		if ct := spaResp.Header.Get("Content-Type"); !strings.Contains(ct, "text/html") {
			t.Fatalf("expected text/html for SPA route %s, got %q", route, ct)
		}
	}
}

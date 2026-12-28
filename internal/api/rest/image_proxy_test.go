package rest

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"xmusic/internal/ext"
	"xmusic/internal/pkg"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestHandleImageProxy_BlocksSSRF(t *testing.T) {
	srv := &Server{imgClient: pkg.NewSafeHTTPClient(5*time.Second, false)}
	cases := []string{
		"http://127.0.0.1/a.jpg",
		"http://localhost/a.jpg",
		"http://sub.localhost/a.jpg",
		"http://10.0.0.41/a.jpg",
		"http://192.168.1.1/a.jpg",
		"http://172.16.0.5/a.jpg",
		"http://169.254.169.254/latest/meta-data/",
		"http://[::1]/a.jpg",
		"http://0.0.0.0/a.jpg",
	}
	for _, target := range cases {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/proxy/image?url="+url.QueryEscape(target), nil)
		rec := httptest.NewRecorder()
		srv.handleImageProxy(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for %s, got %d", target, rec.Code)
		}
	}
}

func TestHandleImageProxy_InvalidURL(t *testing.T) {
	srv := &Server{imgClient: pkg.NewSafeHTTPClient(5*time.Second, false)}
	for _, target := range []string{"", "ftp://example.com/a.jpg", "file:///etc/passwd", "http:///nohost"} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/proxy/image?url="+url.QueryEscape(target), nil)
		rec := httptest.NewRecorder()
		srv.handleImageProxy(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for %q, got %d", target, rec.Code)
		}
	}
}

func TestHandleImageProxy_RefererAndContentType(t *testing.T) {
	var lastReferer string
	fakePNG := []byte{0x89, 0x50, 0x4e, 0x47}
	srv := &Server{
		imgClient: &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				lastReferer = r.Header.Get("Referer")
				ct := "image/png"
				if r.URL.Path == "/not-image" {
					ct = "text/html; charset=utf-8"
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{ct}},
					Body:       io.NopCloser(bytes.NewReader(fakePNG)),
				}, nil
			}),
		},
	}

	// Non-rule host: proxied, NO Referer header
	lastReferer = "sentinel"
	req := httptest.NewRequest(http.MethodGet, "/api/v1/proxy/image?url="+url.QueryEscape("https://cdn.example.net/cover.jpg"), nil)
	rec := httptest.NewRecorder()
	srv.handleImageProxy(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for external image, got %d", rec.Code)
	}
	if lastReferer != "" {
		t.Fatalf("expected empty Referer for unmatched host, got %q", lastReferer)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("expected nosniff header")
	}

	// User-configured RefererRule host: proxied WITH Referer header
	prevCfg := ext.CurrentConfig()
	ext.SetConfig(ext.Config{
		RefererRules: []ext.RefererRule{{HostSuffix: "img.example.org", Referer: "https://origin.example.org/"}},
	})
	defer ext.SetConfig(prevCfg)
	lastReferer = ""
	req = httptest.NewRequest(http.MethodGet, "/api/v1/proxy/image?url="+url.QueryEscape("https://sub.img.example.org/cover.jpg"), nil)
	rec = httptest.NewRecorder()
	srv.handleImageProxy(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for rule-matched image, got %d", rec.Code)
	}
	if lastReferer != "https://origin.example.org/" {
		t.Fatalf("expected configured Referer, got %q", lastReferer)
	}

	// Non-image Content-Type: rejected with 415
	req = httptest.NewRequest(http.MethodGet, "/api/v1/proxy/image?url="+url.QueryEscape("https://example.com/not-image"), nil)
	rec = httptest.NewRecorder()
	srv.handleImageProxy(rec, req)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for non-image content-type, got %d", rec.Code)
	}
}

func TestHandleImageProxy_CapsAt10MiB(t *testing.T) {
	oversize := bytes.Repeat([]byte("a"), int(maxProxiedImageBytes)+1024)
	srv := &Server{
		imgClient: &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"image/jpeg"}},
					Body:       io.NopCloser(bytes.NewReader(oversize)),
				}, nil
			}),
		},
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/proxy/image?url="+url.QueryEscape("https://cdn.example.com/big.jpg"), nil)
	rec := httptest.NewRecorder()
	srv.handleImageProxy(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if int64(rec.Body.Len()) != maxProxiedImageBytes {
		t.Fatalf("expected body capped at %d bytes, got %d", maxProxiedImageBytes, rec.Body.Len())
	}
}

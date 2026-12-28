package extractor

import (
	"context"
	"strings"
	"testing"

	"xmusic/internal/repo/sqlite"
	"xmusic/internal/source"
)

func TestRunner_SecurityValidation(t *testing.T) {
	if _, err := ValidateSearchPrefix("demo" + "search:"); err != nil {
		t.Fatalf("expected valid prefix, got %v", err)
	}
	for _, bad := range []string{"--exec", "demo:", "rm -rf;", "http://evil"} {
		if _, err := ValidateSearchPrefix(bad); err == nil {
			t.Fatalf("expected invalid prefix %q rejected", bad)
		}
	}
	for _, badURL := range []string{"file:///etc/passwd", "ftp://example.com/a", "--exec=whoami"} {
		if _, err := ValidateTargetURL(badURL); err == nil {
			t.Fatalf("expected invalid url %q rejected", badURL)
		}
	}
	if err := ValidateProxyURL("file:///tmp/x"); err == nil {
		t.Fatalf("expected invalid proxy scheme rejected")
	}
}

func TestManager_PersistSearchResolveAndBridge(t *testing.T) {
	st, err := sqlite.Open(t.TempDir() + "/ext.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	reg := source.NewRegistry()
	key := []byte("0123456789abcdef0123456789abcdef")

	mgr := NewManager("yt-dlp-stub", 2, st, reg, key)
	var seenArgs []string
	mgr.Runner().SetCommandFunc(func(ctx context.Context, bin string, args []string) ([]byte, error) {
		seenArgs = append([]string(nil), args...)
		target := args[len(args)-1]
		if strings.HasPrefix(target, "demosearch") {
			return []byte(`{"_type":"playlist","entries":[{"id":"1","title":"Song One","uploader":"Artist A","duration":185,"webpage_url":"https://media.example.org/watch/1"}]}`), nil
		}
		return []byte(`{"id":"1","title":"Song One","uploader":"Artist A","duration":185,"webpage_url":"https://media.example.org/watch/1","url":"https://cdn.example.org/audio.m4a","ext":"m4a","acodec":"opus","abr":128}`), nil
	})

	ctx := t.Context()
	full, err := mgr.Upsert(ctx, SourceConfig{
		ID:             "demo-ext",
		Name:           "Demo Extractor",
		Enabled:        true,
		SearchPrefix:   "demosearch:",
		AllowedDomains: []string{"media.example.org"},
		Referer:        "https://media.example.org/",
		CookiesTxt:     "netscape-cookie-line",
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(full.Sources) != 1 || !full.Sources[0].HasCookies || full.Sources[0].CookiesTxt != "" {
		t.Fatalf("expected sanitized cookie flag, got %+v", full.Sources)
	}

	// URL routing matches AllowedDomains.
	if ref, ok := mgr.ParseInput("https://sub.media.example.org/watch/1"); !ok || ref.SourceID != "demo-ext" {
		t.Fatalf("expected ParseInput match, got ref=%+v ok=%v", ref, ok)
	}
	if _, ok := mgr.ParseInput("https://other.example.com/watch/1"); ok {
		t.Fatalf("expected non-allowlisted domain rejected")
	}

	// Provider search uses "--" separator and never shell flags.
	prov, err := reg.Get("demo-ext")
	if err != nil {
		t.Fatal(err)
	}
	sr, err := prov.Search(ctx, source.SearchRequest{Keyword: "test song", Page: 1, PageSize: 10})
	if err != nil || len(sr.Items) != 1 || sr.Items[0].Title != "Song One" {
		t.Fatalf("unexpected search result: %+v err=%v", sr, err)
	}
	if len(seenArgs) < 2 || seenArgs[len(seenArgs)-2] != "--" || seenArgs[len(seenArgs)-1] != "demosearch10:test song" {
		t.Fatalf("expected safe '--' target separator, got %v", seenArgs)
	}

	// Stream resolve injects configured Referer header.
	info, err := prov.GetStreamInfo(ctx, source.SourceRef{SourceID: "demo-ext", ExternalID: "https://media.example.org/watch/1"}, source.StreamOption{Quality: "high"})
	if err != nil || info.URL != "https://cdn.example.org/audio.m4a" || info.Headers["Referer"] != "https://media.example.org/" {
		t.Fatalf("unexpected stream info: %+v err=%v", info, err)
	}

	// Reject domain outside allowlist.
	if _, err := prov.GetStreamInfo(ctx, source.SourceRef{SourceID: "demo-ext", ExternalID: "https://evil.example.net/x"}, source.StreamOption{}); err == nil {
		t.Fatalf("expected disallowed domain error")
	}

	// Bridge API works for controlled JS plugins.
	bRes, err := mgr.BridgeSearch(ctx, "demosearch:", "hello", 5)
	if err != nil || len(bRes.Items) != 1 {
		t.Fatalf("unexpected bridge search: %+v err=%v", bRes, err)
	}
	bStream, err := mgr.BridgeResolve(ctx, "https://media.example.org/watch/1", "high", "https://media.example.org/")
	if err != nil || bStream.URL == "" {
		t.Fatalf("unexpected bridge resolve: %+v err=%v", bStream, err)
	}

	// Reloading from SQLite restores source and encrypted cookies cleanly.
	reg2 := source.NewRegistry()
	mgr2 := NewManager("yt-dlp-stub", 2, st, reg2, key)
	if err := mgr2.LoadAll(ctx); err != nil {
		t.Fatal(err)
	}
	if st2 := mgr2.Status(); len(st2.Sources) != 1 || !st2.Sources[0].HasCookies {
		t.Fatalf("expected persisted source with encrypted cookie restored, got %+v", st2)
	}
}

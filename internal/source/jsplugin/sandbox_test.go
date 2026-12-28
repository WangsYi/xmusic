package jsplugin

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"xmusic/internal/source"
)

const demoPluginJS = `
module.exports = {
  platform: "DemoSource",
  version: "1.2.0",
  author: "XMusic",
  async search(query, page, type) {
    return {
      isEnd: true,
      data: [
        {
          id: "demo-1",
          title: "测试曲目 - " + query,
          artist: "测试歌手",
          duration: 215,
          artwork: ""
        }
      ]
    };
  },
  getMediaSource(item, quality) {
    return { url: "https://example.com/audio/" + item.id + ".mp3" };
  },
  getLyric(item) {
    return { rawLrc: "[00:00.00]Hello " + item.title };
  }
};
`

func TestPlugin_SearchStreamLyric(t *testing.T) {
	plug, err := NewPlugin(demoPluginJS, 3*time.Second, false)
	if err != nil {
		t.Fatalf("NewPlugin failed: %v", err)
	}
	if plug.ID() != "js-demosource" || plug.Version() != "1.2.0" {
		t.Fatalf("unexpected plugin meta: %s %s", plug.ID(), plug.Version())
	}

	res, err := plug.Search(context.Background(), source.SearchRequest{Keyword: "晴天", Page: 1})
	if err != nil || len(res.Items) != 1 || !strings.Contains(res.Items[0].Title, "晴天") {
		t.Fatalf("search failed: %+v err=%v", res, err)
	}
	if res.Items[0].DurationMS != 215000 {
		t.Fatalf("expected duration 215000, got %d", res.Items[0].DurationMS)
	}

	st, err := plug.GetStreamInfo(context.Background(), source.SourceRef{ExternalID: "demo-1"}, source.StreamOption{})
	if err != nil || st.URL != "https://example.com/audio/demo-1.mp3" {
		t.Fatalf("stream failed: %+v err=%v", st, err)
	}

	lrc, err := plug.GetLyrics(context.Background(), "晴天", "周杰伦", "demo-1")
	if err != nil || !strings.Contains(lrc, "[00:00.00]Hello") {
		t.Fatalf("lyric failed: %q err=%v", lrc, err)
	}
}

func TestPlugin_TimeoutInterruptsInfiniteLoop(t *testing.T) {
	loopJS := `
module.exports = {
  platform: "LoopBad",
  search() {
    while (true) {}
  }
};
`
	plug, err := NewPlugin(loopJS, 200*time.Millisecond, false)
	if err != nil {
		t.Fatalf("load failed: %v", err)
	}
	start := time.Now()
	_, err = plug.Search(context.Background(), source.SearchRequest{Keyword: "x"})
	if err == nil {
		t.Fatalf("expected timeout error")
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("timeout took too long: %v", time.Since(start))
	}
}

func TestPlugin_SSRFBlocked(t *testing.T) {
	ssrfJS := `
const axios = require("axios");
module.exports = {
  platform: "SSRFBad",
  search() {
    return axios.get("http://169.254.169.254/latest/meta-data/");
  }
};
`
	plug, err := NewPlugin(ssrfJS, 2*time.Second, false)
	if err != nil {
		t.Fatalf("load failed: %v", err)
	}
	_, err = plug.Search(context.Background(), source.SearchRequest{Keyword: "x"})
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "ssrf") {
		t.Fatalf("expected SSRF block error, got %v", err)
	}
}

type fakeExtractorBridge struct{}

func (fakeExtractorBridge) BridgeSearch(_ context.Context, prefix, query string, count int) (*source.SearchResult, error) {
	return &source.SearchResult{
		Items: []source.SearchItem{{
			ExternalID: "https://media.example.org/track/42",
			Title:      prefix + query,
			Author:     "BridgeArtist",
			DurationMS: 198000,
		}},
	}, nil
}

func (fakeExtractorBridge) BridgeResolve(_ context.Context, rawURL, quality, referer string) (*source.StreamInfo, error) {
	return &source.StreamInfo{
		URL:     rawURL + "?audio=1",
		Format:  "m4a",
		Codec:   "opus",
		Headers: map[string]string{"Referer": referer},
	}, nil
}

func (fakeExtractorBridge) BridgeProbe(_ context.Context, rawURL string, flatPlaylist bool, quality, referer string) (map[string]any, error) {
	return map[string]any{
		"is_playlist": flatPlaylist,
		"title":       "Probe Title",
		"entries":     []any{map[string]any{"id": "p1", "title": "Entry 1", "web_url": rawURL, "duration_ms": int64(180000)}},
	}, nil
}

func TestPlugin_ExtractorBridgePermissionGate(t *testing.T) {
	bridgeJS := `
module.exports = {
  platform: "ExtractorDemo",
  search(query) {
    return xmusic.extractor.search("demosearch:", query, 5);
  },
  getMediaSource(item) {
    return xmusic.extractor.resolve(item.id, { quality: "high", referer: "https://media.example.org/" });
  }
};
`
	plug, err := NewPlugin(bridgeJS, 3*time.Second, false)
	if err != nil {
		t.Fatalf("load failed: %v", err)
	}
	plug.SetExtractorBridge(fakeExtractorBridge{}, false)
	if _, err := plug.Search(context.Background(), source.SearchRequest{Keyword: "song"}); err == nil || !strings.Contains(err.Error(), "permission not granted") {
		t.Fatalf("expected permission denial error, got %v", err)
	}

	plug.SetExtractorBridge(fakeExtractorBridge{}, true)
	sr, err := plug.Search(context.Background(), source.SearchRequest{Keyword: "song"})
	if err != nil || len(sr.Items) != 1 || sr.Items[0].Title != "demosearch:song" {
		t.Fatalf("expected bridge search success, got %+v err=%v", sr, err)
	}
	info, err := plug.GetStreamInfo(context.Background(), source.SourceRef{ExternalID: sr.Items[0].ExternalID}, source.StreamOption{})
	if err != nil || info.URL != "https://media.example.org/track/42?audio=1" {
		t.Fatalf("expected bridge resolve success, got %+v err=%v", info, err)
	}
	if info.Format != "m4a" || info.Codec != "opus" || info.Headers["Referer"] != "https://media.example.org/" {
		t.Fatalf("expected bridge resolve metadata preserved, got %+v", info)
	}
}

func TestPlugin_ExtendedCapabilitiesAndRefererRules(t *testing.T) {
	extJS := `
module.exports = {
  platform: "FullCapDemo",
  version: "2.0.0",
  refererRules: [{ hostSuffix: "cdn.example.org", referer: "https://media.example.org/" }],
  matchInput(raw) {
    if (raw.indexOf("media.example.org/track/") >= 0) {
      return { external_id: raw };
    }
    return null;
  },
  getLyric(item) {
    return { rawLrc: "[00:00.00]Line 1", translation: "[00:00.00]译文", provider: "demo-lrc" };
  },
  getCover(title, artist) {
    return { cover_url: "https://cdn.example.org/cover.jpg", source: "demo-cover", score: 92 };
  },
  getCharts() {
    return [{ id: "chart-hot", name: "热歌榜", platform: "demo" }];
  },
  getChartTracks(chartId) {
    return [{ rank_no: 1, title: "Song A", artist: "Artist A", duration_ms: 210000 }];
  },
  getCatalog(cursor, pageSize) {
    return {
      items: [{ title: "Catalog Song", artist: "Cat Artist", duration_ms: 200000, tags: ["pop"] }],
      next_cursor: "2",
      has_more: true
    };
  },
  importPlaylist(rawURL) {
    return {
      platform: "demo",
      name: "Imported Demo",
      tracks: [{ title: "Imp Track", artist: "Imp Artist", duration_ms: 190000 }]
    };
  }
};
`
	plug, err := NewPlugin(extJS, 3*time.Second, false)
	if err != nil {
		t.Fatalf("NewPlugin failed: %v", err)
	}
	if got := plug.RefererRules(); len(got) != 1 || got[0].HostSuffix != "cdn.example.org" {
		t.Fatalf("unexpected referer rules: %+v", got)
	}
	if ref, ok, err := plug.MatchInput(context.Background(), "https://media.example.org/track/99"); err != nil || !ok || ref.SourceID != plug.ID() {
		t.Fatalf("MatchInput failed: %+v ok=%v err=%v", ref, ok, err)
	}
	det, err := plug.GetLyricDetail(context.Background(), "Song", "Artist", "1", 200000)
	if err != nil || det == nil || det.Translation != "[00:00.00]译文" || det.Provider != "demo-lrc" {
		t.Fatalf("GetLyricDetail failed: %+v err=%v", det, err)
	}
	cov, err := plug.GetCover(context.Background(), "Song", "Artist")
	if err != nil || cov == nil || cov.Score != 92 {
		t.Fatalf("GetCover failed: %+v err=%v", cov, err)
	}
	charts, err := plug.GetCharts(context.Background())
	if err != nil || len(charts) != 1 || charts[0].ID != "chart-hot" {
		t.Fatalf("GetCharts failed: %+v err=%v", charts, err)
	}
	ctracks, err := plug.GetChartTracks(context.Background(), "chart-hot")
	if err != nil || len(ctracks) != 1 || ctracks[0].Title != "Song A" {
		t.Fatalf("GetChartTracks failed: %+v err=%v", ctracks, err)
	}
	page, err := plug.GetCatalog(context.Background(), "", 10)
	if err != nil || page == nil || !page.HasMore || page.NextCursor != "2" || len(page.Items) != 1 {
		t.Fatalf("GetCatalog failed: %+v err=%v", page, err)
	}
	imp, err := plug.ImportPlaylist(context.Background(), "https://media.example.org/list/1")
	if err != nil || imp == nil || imp.Name != "Imported Demo" || len(imp.Tracks) != 1 {
		t.Fatalf("ImportPlaylist failed: %+v err=%v", imp, err)
	}
}

func TestSkillPluginTemplate_LoadsWithAllCapabilities(t *testing.T) {
	b, err := os.ReadFile("../../../skills/xmusic-plugin/assets/plugin-template.js")
	if err != nil {
		t.Fatalf("read plugin-template.js failed: %v", err)
	}
	plug, err := NewPlugin(string(b), 3*time.Second, false)
	if err != nil {
		t.Fatalf("plugin-template.js failed sandbox validation: %v", err)
	}
	wantCaps := source.CapSearch | source.CapResolveItem | source.CapResolveCollection |
		source.CapTimelineEvidence | source.CapStream | source.CapLyrics |
		source.CapCover | source.CapCharts | source.CapCatalog |
		source.CapImportPlaylist | source.CapMatchInput
	if plug.Capabilities() != wantCaps {
		t.Fatalf("template capabilities mismatch: got=%d want=%d", plug.Capabilities(), wantCaps)
	}
	if _, err := plug.Search(context.Background(), source.SearchRequest{Keyword: "demo", Page: 1}); err != nil {
		t.Fatalf("template Search failed: %v", err)
	}
	if _, err := plug.GetCharts(context.Background()); err != nil {
		t.Fatalf("template GetCharts failed: %v", err)
	}
	if _, err := plug.GetChartTracks(context.Background(), "example_hot"); err != nil {
		t.Fatalf("template GetChartTracks failed: %v", err)
	}
}

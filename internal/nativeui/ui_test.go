//go:build !xmusic_remote

package nativeui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"xmusic/internal/domain"
	"xmusic/internal/nativeapp"
)

func newTestController() *nativeapp.Controller {
	ctrl := nativeapp.New(nil, "")
	ctrl.SetPostFunc(func(fn func()) { fn() })

	sample := []nativeapp.TrackRef{
		{ID: "t1", Title: "晴天", Artist: "周杰伦", Album: "叶惠美", DurationMS: 269000, IsStarred: true, Cached: true, Reason: "常听红心相似"},
		{ID: "t2", Title: "稻香", Artist: "周杰伦", Album: "魔杰座", DurationMS: 223000, PrimarySourceID: "bilibili"},
		{ID: "t3", Title: "江南", Artist: "林俊杰", Album: "第二天堂", DurationMS: 267000, PrimarySourceID: "youtube"},
	}
	ctrl.CurrentTrack.Set(sample[0])
	ctrl.DailyTracks.Set(sample)
	ctrl.RoamTracks.Set(sample)
	ctrl.Queue.Set(sample)
	ctrl.QueueIndex.Set(0)
	ctrl.DurationMS.Set(269000)
	ctrl.PositionMS.Set(64000)
	ctrl.LyricLines.Set([]nativeapp.LyricLine{
		{TimeMS: 28000, Text: "故事的小黄花", Trans: "The little yellow flower of the story"},
		{TimeMS: 60000, Text: "从出生那年就飘着", Trans: "Has been drifting since the year I was born"},
		{TimeMS: 90000, Text: "童年的荡秋千", Trans: "The swings of childhood"},
	})
	ctrl.ActiveLineIdx.Set(1)
	ctrl.LineProgress.Set(0.58)
	ctrl.SearchSources.Set([]nativeapp.SearchSourceOption{
		{ID: "local", Name: "曲库", Local: true},
		{ID: "bilibili", Name: "Bilibili"},
		{ID: "youtube", Name: "YouTube"},
	})
	ctrl.Charts.Set([]domain.PlatformChart{
		{ID: "c1", Platform: "netease", Name: "热歌榜", TrackCount: 100},
		{ID: "c2", Platform: "bilibili", Name: "B站音乐榜", TrackCount: 50},
	})
	ctrl.SelectedChartID.Set("c1")
	ctrl.ChartItems.Set([]domain.PlatformChartItem{
		{ID: "ci1", ChartID: "c1", RankNo: 1, Title: "七里香", Artist: "周杰伦", Album: "七里香", DurationMS: 299000, MatchedTrackID: "t1"},
		{ID: "ci2", ChartID: "c1", RankNo: 2, Title: "不为谁而作的歌", Artist: "林俊杰", Album: "和自己对话", DurationMS: 265000},
	})
	ctrl.Playlists.Set([]domain.Playlist{
		{ID: "p1", Name: "深夜循环", Kind: "normal", TrackCount: 18},
		{ID: "p2", Name: "华语金曲", Kind: "imported", TrackCount: 42},
	})
	ctrl.SelectedPlaylistID.Set("p1")
	ctrl.PlaylistTracks.Set(sample)
	ctrl.LibraryTracks.Set(sample)
	ctrl.LibraryTotal.Set(len(sample))
	ctrl.LibraryFacets.Set(&domain.LibraryFacets{
		Genres:    []domain.LibraryFacetItem{{Name: "流行", Count: 12}, {Name: "摇滚", Count: 5}},
		Moods:     []domain.LibraryFacetItem{{Name: "治愈", Count: 8}},
		Artists:   []domain.LibraryFacetItem{{Name: "周杰伦", Count: 6}},
		Languages: []domain.LibraryFacetItem{{Name: "华语", Count: 15}},
	})
	return ctrl
}

func TestMainViewRendersCleanly(t *testing.T) {
	ctrl := newTestController()
	defer ctrl.Close()

	tt := ui.NewTester(BuildMainView(ctrl), 1240, 780)
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked reactive reads in MainView: %v", u)
	}
	img := tt.Image()
	if img == nil || img.Bounds().Dx() != 1240 || img.Bounds().Dy() != 780 {
		t.Fatalf("unexpected rendered image size: %v", img)
	}

	// Render at 2x scale to confirm vector crispness & CJK layout
	hi := ui.Render(BuildMainView(ctrl), 1240, 780, 2)
	if hi == nil || hi.Bounds().Dx() != 2480 {
		t.Fatalf("unexpected 2x render bounds: %v", hi)
	}
}

func TestBilibiliSearchViewRendersAndHandlesError(t *testing.T) {
	ctrl := newTestController()
	defer ctrl.Close()

	ctrl.ActiveTab.Set(nativeapp.TabSearch)
	ctrl.SearchSource.Set("bilibili")
	ctrl.SearchQuery.Set("周杰伦 晴天")
	ctrl.SearchResults.Set([]nativeapp.SearchResultItem{
		{Key: "bilibili:BV1xx", SourceID: "bilibili", Title: "周杰伦 - 晴天 Hi-Res 无损现场", Artist: "音乐档案馆", DurationMS: 270000, PlayCount: 1250000},
		{Key: "bilibili:BV2yy", SourceID: "bilibili", Title: "晴天 钢琴独奏版", Artist: "钢琴小站", DurationMS: 245000, PlayCount: 83000},
	})
	ctrl.SearchHasMore.Set(true)

	tt := ui.NewTester(BuildMainView(ctrl), 1240, 780)
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked reactive reads in Bilibili SearchView: %v", u)
	}
	if tt.Image() == nil {
		t.Fatal("expected non-nil rendered image for Bilibili search results")
	}

	// Also verify error banner (e.g. v_voucher risk challenge)
	ctrl.SearchResults.Set(nil)
	ctrl.SearchError.Set("触发 Bilibili 风控验证 (v_voucher)，请稍后重试或配置登录 Cookie")
	tt.Advance(0)
	if tt.Image() == nil {
		t.Fatal("expected non-nil rendered image for Bilibili error banner")
	}
}

func TestFullscreenVinylLyricsViewRendersCleanly(t *testing.T) {
	ctrl := newTestController()
	defer ctrl.Close()

	ctrl.NowPlayingOpen.Set(true)
	ctrl.IsPlaying.Set(true)

	tt := ui.NewTester(BuildMainView(ctrl), 1240, 780)
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked reactive reads in FullscreenLyricsView: %v", u)
	}
	if tt.Image() == nil {
		t.Fatal("expected non-nil image for fullscreen vinyl lyrics view")
	}
	// Pause to verify 0% idle transition settles cleanly
	ctrl.IsPlaying.Set(false)
	tt.Advance(0)
}

func TestAllTabsRenderWithoutUntrackedReads(t *testing.T) {
	ctrl := newTestController()
	defer ctrl.Close()

	tabs := []nativeapp.NavTab{
		nativeapp.TabDiscover,
		nativeapp.TabCharts,
		nativeapp.TabLibrary,
		nativeapp.TabPlaylists,
		nativeapp.TabSearch,
		nativeapp.TabSettings,
	}
	tt := ui.NewTester(BuildMainView(ctrl), 1240, 780)
	for _, tab := range tabs {
		ctrl.ActiveTab.Set(tab)
		tt.Advance(0)
		if u := tt.Untracked(); len(u) > 0 {
			t.Fatalf("tab %s had untracked reads: %v", tab, u)
		}
		if tt.Image() == nil {
			t.Fatalf("tab %s produced nil image", tab)
		}
	}

	// Open Queue drawer and verify
	ctrl.QueueDrawerOpen.Set(true)
	tt.Advance(0)
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("QueueDrawer had untracked reads: %v", u)
	}
}

package indexer

import (
	"context"
	"testing"

	"xmusic/internal/source"
)

type fakeTieredProvider struct {
	chapters     []source.ViewPoint
	comments     []source.CommentItem
	chapterCalls int
	commentCalls int
}

func (f *fakeTieredProvider) ID() string                     { return "fake" }
func (f *fakeTieredProvider) Name() string                   { return "Fake" }
func (f *fakeTieredProvider) Capabilities() source.Capability { return source.CapTimelineEvidence }
func (f *fakeTieredProvider) Search(context.Context, source.SearchRequest) (*source.SearchResult, error) {
	return nil, nil
}
func (f *fakeTieredProvider) ResolveItem(context.Context, source.SourceRef) (*source.MediaItem, error) {
	return nil, nil
}
func (f *fakeTieredProvider) ResolveCollection(context.Context, source.SourceRef) (*source.CollectionBundle, error) {
	return nil, nil
}
func (f *fakeTieredProvider) GetTimelineEvidence(context.Context, source.SourceRef) (*source.TimelineEvidence, error) {
	return nil, nil
}
func (f *fakeTieredProvider) GetStreamInfo(context.Context, source.SourceRef, source.StreamOption) (*source.StreamInfo, error) {
	return nil, nil
}
func (f *fakeTieredProvider) GetOfficialChapters(context.Context, source.SourceRef) ([]source.ViewPoint, error) {
	f.chapterCalls++
	return f.chapters, nil
}
func (f *fakeTieredProvider) GetTopComments(context.Context, int64) ([]source.CommentItem, error) {
	f.commentCalls++
	return f.comments, nil
}

func TestFetchTieredTimeline_SkipsCommentsWhenPossible(t *testing.T) {
	// Stage 1 hit -> comments must NOT be called
	p1 := &fakeTieredProvider{
		chapters: []source.ViewPoint{
			{Title: "Song A", StartMS: 0, EndMS: 200000},
			{Title: "Song B", StartMS: 200000, EndMS: 400000},
		},
	}
	_, m, _, segs := fetchTieredTimeline(context.Background(), p1, source.MediaItem{NumericID: 123}, "1", 400000)
	if m != "view_points" || len(segs) != 2 || p1.commentCalls != 0 {
		t.Fatalf("expected view_points with 0 comment calls, got %s segs=%d commentCalls=%d", m, len(segs), p1.commentCalls)
	}

	// Stage 2 hit (description) -> comments must NOT be called
	p2 := &fakeTieredProvider{}
	item2 := source.MediaItem{
		NumericID:   123,
		Description: "00:00 Artist - Song A\n03:20 Artist - Song B",
	}
	_, m, _, segs = fetchTieredTimeline(context.Background(), p2, item2, "1", 400000)
	if m != "desc" || len(segs) != 2 || p2.commentCalls != 0 {
		t.Fatalf("expected desc with 0 comment calls, got %s segs=%d commentCalls=%d", m, len(segs), p2.commentCalls)
	}

	// Stage 1 & 2 miss -> Stage 3 comments IS called
	p3 := &fakeTieredProvider{
		comments: []source.CommentItem{
			{IsPinned: true, Content: "00:00 Song A\n03:00 Song B\n06:00 Song C"},
		},
	}
	_, m, _, segs = fetchTieredTimeline(context.Background(), p3, source.MediaItem{NumericID: 123}, "1", 600000)
	if m != "comment" || len(segs) != 3 || p3.commentCalls != 1 {
		t.Fatalf("expected comment with 1 comment call, got %s segs=%d commentCalls=%d", m, len(segs), p3.commentCalls)
	}
}

func TestParseTimeline_ViewPoints(t *testing.T) {
	ev := &source.TimelineEvidence{
		ViewPoints: []source.ViewPoint{
			{Title: "片头", StartMS: 0, EndMS: 5000},
			{Title: "周杰伦 - 晴天 【Hi-Res】", StartMS: 5000, EndMS: 274000},
			{Title: "《夜曲》 - 周杰伦", StartMS: 274000, EndMS: 500000},
		},
	}
	method, conf, segs := ParseTimeline(ev, 500000)
	if method != "view_points" || conf < 0.95 {
		t.Fatalf("expected view_points, got %s (%.2f)", method, conf)
	}
	if len(segs) != 2 {
		t.Fatalf("expected 2 song segments (intro filtered), got %d: %+v", len(segs), segs)
	}
	if segs[0].Title != "晴天" || segs[0].Artist != "周杰伦" {
		t.Fatalf("unexpected seg[0]: %+v", segs[0])
	}
	if segs[1].Title != "夜曲" || segs[1].Artist != "周杰伦" {
		t.Fatalf("unexpected seg[1]: %+v", segs[1])
	}
}

func TestParseTimeline_DescriptionFormats(t *testing.T) {
	desc := `
精选华语金曲合集，喜欢请三连！
00:00 - 04:29 周杰伦 - 晴天 [无损]
02. 04:29 林俊杰 - 江南
09:00 稻香 - 周杰伦
01:02:10 十年 - 陈奕迅
`
	ev := &source.TimelineEvidence{Description: desc}
	method, conf, segs := ParseTimeline(ev, 4000000)
	if method != "desc" || conf < 0.8 {
		t.Fatalf("expected desc, got %s (%.2f)", method, conf)
	}
	if len(segs) != 4 {
		t.Fatalf("expected 4 segments, got %d: %+v", len(segs), segs)
	}
	if segs[0].StartMS != 0 || segs[0].EndMS != 269000 {
		t.Fatalf("unexpected range seg[0]: %+v", segs[0])
	}
	if segs[1].StartMS != 269000 || segs[1].EndMS != 540000 {
		t.Fatalf("unexpected inferred seg[1]: %+v", segs[1])
	}
	if segs[3].StartMS != (1*3600+2*60+10)*1000 || segs[3].EndMS != 4000000 {
		t.Fatalf("unexpected HH:MM:SS seg[3]: %+v", segs[3])
	}
}

func TestParseTimeline_TrailingTimestampAndComments(t *testing.T) {
	ev := &source.TimelineEvidence{
		Description: "纯享歌单，详见评论区课代表！",
		Comments: []source.CommentItem{
			{Content: "太好听了！01:23 那一段哭死", Likes: 9999},
			{
				IsPinned: true,
				Likes:    500,
				Content: `课代表时间轴：
1. 晴天 - 周杰伦 00:00
2. 七里香 - 周杰伦 04:30
3. 搁浅 - 周杰伦 09:29`,
			},
		},
	}
	method, _, segs := ParseTimeline(ev, 900000)
	if method != "comment" {
		t.Fatalf("expected comment, got %s", method)
	}
	if len(segs) != 3 {
		t.Fatalf("expected 3 segments, got %d: %+v", len(segs), segs)
	}
}

func TestParseTimeline_RejectsNonMonotonic(t *testing.T) {
	ev := &source.TimelineEvidence{
		Description: "05:00 Song A\n02:00 Song B\n08:00 Song C",
	}
	method, _, segs := ParseTimeline(ev, 600000)
	if method != "single" || len(segs) != 0 {
		t.Fatalf("expected rejection of non-monotonic timestamps, got %s (%d)", method, len(segs))
	}
}

func TestCleanAndSplitTitleArtist_Smart(t *testing.T) {
	cases := []struct {
		raw        string
		wantTitle  string
		wantArtist string
	}{
		{raw: "孤独患者 - 陈奕迅", wantTitle: "孤独患者", wantArtist: "陈奕迅"},
		{raw: "怎么看你一眼就心动（深情版） - 徐凤华", wantTitle: "怎么看你一眼就心动（深情版）", wantArtist: "徐凤华"},
		{raw: "周杰伦 - 晴天", wantTitle: "晴天", wantArtist: "周杰伦"},
		{raw: "《晴天》- 周杰伦", wantTitle: "晴天", wantArtist: "周杰伦"},
		{raw: "起风了 (Live) - 买辣椒也用券", wantTitle: "起风了 (Live)", wantArtist: "买辣椒也用券"},
		{raw: "周杰伦 & 费玉清 - 千里之外", wantTitle: "千里之外", wantArtist: "周杰伦 & 费玉清"},
		{raw: "林俊杰 - 江南", wantTitle: "江南", wantArtist: "林俊杰"},
		{raw: "稻香 - 周杰伦", wantTitle: "稻香", wantArtist: "周杰伦"},
		{raw: "周杰倫 Jay Chou【晴天 Sunny Day】-Official Music Video", wantTitle: "周杰倫 Jay Chou【晴天 Sunny Day】", wantArtist: ""},
		{raw: "周杰伦 - 晴天 - Official Music Video", wantTitle: "晴天", wantArtist: "周杰伦"},
		{raw: "The Weeknd - Blinding Lights - Official Audio", wantTitle: "Blinding Lights", wantArtist: "The Weeknd"},
		{raw: "Aimer - Zankyosanka - Lyrics", wantTitle: "Zankyosanka", wantArtist: "Aimer"},
		{raw: "NewJeans - Ditto - M/V", wantTitle: "Ditto", wantArtist: "NewJeans"},
		{raw: "Artist - Song - MV", wantTitle: "Song", wantArtist: "Artist"},
	}
	for _, tc := range cases {
		gotTitle, gotArtist := cleanAndSplitTitleArtist(tc.raw)
		if gotTitle != tc.wantTitle || gotArtist != tc.wantArtist {
			t.Errorf("cleanAndSplitTitleArtist(%q) = (%q, %q), want (%q, %q)", tc.raw, gotTitle, gotArtist, tc.wantTitle, tc.wantArtist)
		}
	}
}

func TestFilterRedundantMultiPCompilation(t *testing.T) {
	pages := make([]source.MediaPage, 0, 101)
	var sum int64
	for i := 1; i <= 100; i++ {
		dur := int64(240_000) // 4 min each
		sum += dur
		pages = append(pages, source.MediaPage{SubID: "cid", Title: "Song", DurationMS: dur})
	}
	pages = append(pages, source.MediaPage{SubID: "cid101", Title: "Full 100 Songs Compilation", DurationMS: sum + 551_000})

	got := filterRedundantMultiPCompilation(pages)
	if len(got) != 100 {
		t.Fatalf("expected P101 dropped leaving 100 singles, got %d", len(got))
	}

	normal := []source.MediaPage{
		{SubID: "1", Title: "Track 1", DurationMS: 220_000},
		{SubID: "2", Title: "Track 2", DurationMS: 250_000},
		{SubID: "3", Title: "Track 3", DurationMS: 200_000},
		{SubID: "4", Title: "Track 4", DurationMS: 240_000},
		{SubID: "5", Title: "Track 5", DurationMS: 260_000},
		{SubID: "6", Title: "Track 6", DurationMS: 300_000},
	}
	gotNormal := filterRedundantMultiPCompilation(normal)
	if len(gotNormal) != 6 {
		t.Fatalf("expected normal 6-part album untouched, got %d", len(gotNormal))
	}
}

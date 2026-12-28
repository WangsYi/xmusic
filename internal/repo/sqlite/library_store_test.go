package sqlite

import (
	"context"
	"reflect"
	"testing"

	"xmusic/internal/domain"
	"xmusic/internal/repo"
)

func TestSplitArtistsAndInitials(t *testing.T) {
	got := splitArtists("周杰伦 / 费玉清、未知歌手, 群星; Various Artists feat. Jay Chou & 林俊杰 ft. JJ Lin")
	want := []string{"周杰伦", "费玉清", "Jay Chou", "林俊杰", "JJ Lin"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("splitArtists mismatch:\n got=%#v\nwant=%#v", got, want)
	}

	// Dedup case-insensitively within same song.
	dedup := splitArtists("Queen / queen，QUEEN")
	if len(dedup) != 1 || dedup[0] != "Queen" {
		t.Fatalf("expected case-insensitive dedup, got %#v", dedup)
	}

	cases := map[string]string{
		"周杰伦":   "Z",
		"费玉清":   "F",
		"林俊杰":   "L",
		"陈奕迅":   "C",
		"邓紫棋":   "D",
		"薛之谦":   "X",
		"王菲":    "W",
		"陶喆":    "T",
		"阿信":    "A",
		"jay":   "J",
		"Queen": "Q",
		"123乐队": "#",
		"":      "#",
	}
	for name, expected := range cases {
		if gotInit := artistInitial(name); gotInit != expected {
			t.Errorf("artistInitial(%q) = %q, want %q", name, gotInit, expected)
		}
	}
}

func seedLibraryTestData(t *testing.T, s *Store) (colA, colB string) {
	t.Helper()
	ctx := context.Background()

	c1 := &domain.Collection{SourceID: "bilibili", ExternalID: "BV_LIB_1", Kind: "compilation", Title: "华语金曲合集", CoverURL: "https://img/col1.jpg"}
	c2 := &domain.Collection{SourceID: "youtube", ExternalID: "YT_LIB_2", Kind: "single", Title: "摇滚现场", CoverURL: "https://img/col2.jpg"}
	cEmpty := &domain.Collection{SourceID: "bilibili", ExternalID: "BV_EMPTY", Kind: "single", Title: "空合集"}
	for _, c := range []*domain.Collection{c1, c2, cEmpty} {
		if err := s.UpsertCollection(ctx, c); err != nil {
			t.Fatalf("upsert collection: %v", err)
		}
	}

	aCached := &domain.MediaAsset{CollectionID: c1.ID, SourceID: "bilibili", ExternalID: "BV_LIB_1", SubID: "1", Title: "AssetCached", DurationMS: 240000, CacheTier: "l2"}
	aUncached := &domain.MediaAsset{CollectionID: c2.ID, SourceID: "youtube", ExternalID: "YT_LIB_2", SubID: "1", Title: "AssetUncached", DurationMS: 220000, CacheTier: "none"}
	for _, a := range []*domain.MediaAsset{aCached, aUncached} {
		if err := s.UpsertMediaAsset(ctx, a); err != nil {
			t.Fatalf("upsert asset: %v", err)
		}
	}

	tracks := []*domain.Track{
		{
			ID:             "t1",
			AssetID:        aCached.ID,
			CollectionID:   c1.ID,
			TrackNo:        1,
			Title:          "千里之外",
			Artist:         "周杰伦 / 费玉清",
			Album:          "依然范特西",
			DurationMS:     256000,
			Language:       "国语",
			Genre:          "流行",
			Mood:           "怀旧",
			Scene:          "深夜",
			Era:            "2000s",
			IsVirtualSlice: false, // cached via assetCacheTier="l2"
			SliceCacheTier: "none",
			CoverURL:       "https://img/jay1.jpg",
			CreatedAt:      1000,
		},
		{
			ID:             "t2",
			AssetID:        aCached.ID,
			CollectionID:   c1.ID,
			TrackNo:        2,
			Title:          "晴天",
			Artist:         "周杰伦",
			Album:          "叶惠美",
			DurationMS:     269000,
			Language:       "国语",
			Genre:          "流行",
			Mood:           "伤感",
			Scene:          "通勤",
			Era:            "2000s",
			IsVirtualSlice: true, // virtual slice with slice_cache_tier='none' => NOT cached
			SliceCacheTier: "none",
			CoverURL:       "https://img/jay2.jpg",
			CreatedAt:      2000,
		},
		{
			ID:             "t3",
			AssetID:        aUncached.ID,
			CollectionID:   c2.ID,
			TrackNo:        1,
			Title:          "Bohemian Rhapsody",
			Artist:         "Queen",
			Album:          "A Night at the Opera",
			DurationMS:     354000,
			Language:       "英语",
			Genre:          "摇滚",
			Mood:           "热血",
			Scene:          "开车",
			Era:            "70s",
			IsVirtualSlice: true,
			SliceCacheTier: "l2", // slice cached => cached
			CoverURL:       "https://img/queen.jpg",
			CreatedAt:      3000,
		},
	}
	for _, tr := range tracks {
		if err := s.UpsertTrack(ctx, tr); err != nil {
			t.Fatalf("upsert track %s: %v", tr.ID, err)
		}
	}

	// Star t1 and t2 for default user; star t3 for user2 only.
	if err := s.SetTrackStarred(ctx, repo.DefaultUserID, "t1", true); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTrackStarred(ctx, repo.DefaultUserID, "t2", true); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTrackStarred(ctx, "user2", "t3", true); err != nil {
		t.Fatal(err)
	}

	// Play events on t2 so its popularity score increases.
	for i := 0; i < 4; i++ {
		if err := s.RecordPlayEvent(ctx, &domain.PlayEvent{
			UserID:          repo.DefaultUserID,
			TrackID:         "t2",
			PlayedMS:        200000,
			CompletionRatio: 0.9,
			EndReason:       "completed",
		}); err != nil {
			t.Fatal(err)
		}
	}

	// Tags on local tracks.
	tgClassic := &domain.Tag{ID: "tg1", Name: "KTV必点", Category: "custom"}
	tgGuitar := &domain.Tag{ID: "tg2", Name: "吉他", Category: "custom"}
	for _, tg := range []*domain.Tag{tgClassic, tgGuitar} {
		if err := s.UpsertTag(ctx, tg); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddTrackTag(ctx, "t1", tgClassic.ID, "user", 1.0); err != nil {
		t.Fatal(err)
	}
	if err := s.AddTrackTag(ctx, "t1", tgClassic.ID, "ai", 1.0); err != nil { // duplicate source should not double count
		t.Fatal(err)
	}
	if err := s.AddTrackTag(ctx, "t3", tgGuitar.ID, "user", 1.0); err != nil {
		t.Fatal(err)
	}

	// Catalog songs:
	// - cat_1: unlinked, shares artist "queen" (lowercase) & tag "ktv必点" (lowercase) to test case-insensitive merge
	// - cat_2: unlinked, disliked by default user
	// - cat_3: linked to t2 (matched_track_id = "t2") -> must be deduplicated in facets & browse
	// - cat_4: unlinked, high popularity (120) so it ranks above unplayed local tracks
	_, _, err := s.UpsertCatalogSongs(ctx, []domain.CatalogSong{
		{
			ID:             "cat_1",
			SourcePlatform: "netease",
			Title:          "We Will Rock You",
			Artist:         "queen",
			Album:          "News of the World",
			DurationMS:     122000,
			CoverURL:       "https://img/cat1.jpg",
			Language:       "英语",
			Genre:          "摇滚",
			Mood:           "热血",
			Scene:          "运动",
			Era:            "70s",
			Tags:           []string{"ktv必点", "合唱"},
			Popularity:     95,
		},
		{
			ID:             "cat_2",
			SourcePlatform: "netease",
			Title:          "Disliked Track",
			Artist:         "林俊杰",
			Language:       "国语",
			Genre:          "流行",
			Popularity:     99,
		},
		{
			ID:             "cat_3",
			SourcePlatform: "qq",
			Title:          "晴天",
			Artist:         "周杰伦",
			Language:       "国语",
			Genre:          "流行",
			Popularity:     98,
		},
		{
			ID:             "cat_4",
			SourcePlatform: "qq",
			Title:          "稻香",
			Artist:         "周杰伦",
			Album:          "魔杰座",
			Language:       "国语",
			Genre:          "流行",
			Mood:           "治愈",
			Scene:          "通勤",
			Era:            "2000s",
			Tags:           []string{"KTV必点"},
			Popularity:     120,
		},
	})
	if err != nil {
		t.Fatalf("upsert catalog songs: %v", err)
	}
	if err := s.LinkCatalogSongTrack(ctx, "cat_3", "t2"); err != nil {
		t.Fatalf("link catalog track: %v", err)
	}
	if err := s.SetCatalogDisliked(ctx, repo.DefaultUserID, "cat_2", true); err != nil {
		t.Fatalf("dislike catalog song: %v", err)
	}

	return c1.ID, c2.ID
}

func TestCountTracks(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	seedLibraryTestData(t, s)

	allCnt, err := s.CountTracks(ctx, repo.ListTracksFilter{UserID: repo.DefaultUserID})
	if err != nil || allCnt != 3 {
		t.Fatalf("CountTracks(all) = %d, err=%v; want 3", allCnt, err)
	}

	starredCnt, err := s.CountTracks(ctx, repo.ListTracksFilter{UserID: repo.DefaultUserID, StarredOnly: true})
	if err != nil || starredCnt != 2 {
		t.Fatalf("CountTracks(starred) = %d, err=%v; want 2", starredCnt, err)
	}

	user2Starred, err := s.CountTracks(ctx, repo.ListTracksFilter{UserID: "user2", StarredOnly: true})
	if err != nil || user2Starred != 1 {
		t.Fatalf("CountTracks(user2 starred) = %d, err=%v; want 1", user2Starred, err)
	}

	// t1 cached via non-virtual asset; t2 virtual slice uncached; t3 slice cached => 2 cached.
	cachedCnt, err := s.CountTracks(ctx, repo.ListTracksFilter{UserID: repo.DefaultUserID, CachedOnly: true})
	if err != nil || cachedCnt != 2 {
		t.Fatalf("CountTracks(cached) = %d, err=%v; want 2", cachedCnt, err)
	}

	bothCnt, err := s.CountTracks(ctx, repo.ListTracksFilter{UserID: repo.DefaultUserID, StarredOnly: true, CachedOnly: true})
	if err != nil || bothCnt != 1 {
		t.Fatalf("CountTracks(starred+cached) = %d, err=%v; want 1", bothCnt, err)
	}
}

func TestGetLibraryFacets(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	col1, _ := seedLibraryTestData(t, s)

	facets, err := s.GetLibraryFacets(ctx, repo.DefaultUserID, "all")
	if err != nil {
		t.Fatalf("GetLibraryFacets(all): %v", err)
	}
	if facets.Scope != "all" {
		t.Fatalf("scope = %q, want all", facets.Scope)
	}
	// Totals: Local=3, Catalog=3 (cat_1, cat_2, cat_4; cat_3 linked), All=6, Starred=2, Cached=2.
	wantTotals := domain.LibraryTotals{All: 6, Local: 3, Catalog: 3, Starred: 2, Cached: 2}
	if facets.Totals != wantTotals {
		t.Fatalf("totals = %+v, want %+v", facets.Totals, wantTotals)
	}

	// Artists: 周杰伦 has 3 (t1, t2, cat_4; cat_3 excluded because linked), Queen/queen merged to 2, 费玉清=1, 林俊杰=1.
	artistMap := make(map[string]domain.LibraryFacetItem)
	for _, a := range facets.Artists {
		artistMap[a.Name] = a
	}
	jay, ok := artistMap["周杰伦"]
	if !ok || jay.Count != 3 || jay.Initial != "Z" || jay.CoverURL == "" {
		t.Fatalf("unexpected 周杰伦 facet: %+v (ok=%v)", jay, ok)
	}
	// Queen (1) vs queen (1): tie-break lexicographically "Queen" < "queen".
	queen, ok := artistMap["Queen"]
	if !ok || queen.Count != 2 || queen.Initial != "Q" {
		t.Fatalf("unexpected Queen facet: %+v (ok=%v)", queen, ok)
	}
	fei, ok := artistMap["费玉清"]
	if !ok || fei.Count != 1 || fei.Initial != "F" {
		t.Fatalf("unexpected 费玉清 facet: %+v (ok=%v)", fei, ok)
	}

	// Tags: KTV必点 merged across t1 (1 distinct track), cat_1 ("ktv必点"), cat_4 ("KTV必点") => 3, preferred spelling "KTV必点".
	if len(facets.Tags) == 0 || facets.Tags[0].Name != "KTV必点" || facets.Tags[0].Count != 3 {
		t.Fatalf("unexpected top tag: %+v", facets.Tags)
	}

	// Collections: 2 non-empty collections (col1 with 2 tracks first, col2 with 1 track second; cEmpty excluded).
	if len(facets.Collections) != 2 || facets.Collections[0].ID != col1 || facets.Collections[0].Count != 2 || facets.Collections[0].Source != "bilibili" {
		t.Fatalf("unexpected collections facet: %+v", facets.Collections)
	}

	// Local-only scope excludes catalog_songs from facet counts.
	localFacets, err := s.GetLibraryFacets(ctx, repo.DefaultUserID, "local")
	if err != nil {
		t.Fatalf("GetLibraryFacets(local): %v", err)
	}
	if localFacets.Scope != "local" {
		t.Fatalf("scope = %q, want local", localFacets.Scope)
	}
	if len(localFacets.Artists) == 0 || localFacets.Artists[0].Name != "周杰伦" || localFacets.Artists[0].Count != 2 {
		t.Fatalf("expected 周杰伦 count=2 in local scope, got %+v", localFacets.Artists)
	}
}

func TestBrowseLibrary(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	col1, _ := seedLibraryTestData(t, s)

	// 1. Default all scope: 3 local + 2 unlinked non-disliked catalog (cat_1, cat_4; cat_2 disliked, cat_3 linked) = 5.
	allItems, total, err := s.BrowseLibrary(ctx, repo.LibraryBrowseFilter{
		UserID: repo.DefaultUserID,
		Scope:  "all",
		Limit:  2,
		Offset: 0,
	})
	if err != nil {
		t.Fatalf("BrowseLibrary(all): %v", err)
	}
	if total != 5 || len(allItems) != 2 {
		t.Fatalf("pagination page 1: len=%d total=%d, want len=2 total=5", len(allItems), total)
	}
	// Popularity ranking:
	// cat_4: 120
	// t2: 80 + 4*3 + 15(starred) = 107
	// t1: 80 + 10(cached) + 15(starred) = 105
	// cat_1: 95
	// t3: 80 + 10(cached) = 90
	if allItems[0].ID != "cat_4" || allItems[1].ID != "t2" {
		t.Fatalf("unexpected popularity order page 1: got [%s, %s], want [cat_4, t2]", allItems[0].ID, allItems[1].ID)
	}
	if allItems[0].PrimarySourceID != "catalog" || allItems[0].CollectionTitle != "云端发现" || allItems[0].Cached {
		t.Fatalf("unexpected catalog TrackView conversion: %+v", allItems[0])
	}

	// Page 2 (offset=2, limit=2) -> [t1, cat_1], and t1 should have hydrated tags!
	page2, total2, err := s.BrowseLibrary(ctx, repo.LibraryBrowseFilter{
		UserID: repo.DefaultUserID,
		Scope:  "all",
		Limit:  2,
		Offset: 2,
	})
	if err != nil || total2 != 5 || len(page2) != 2 {
		t.Fatalf("pagination page 2: len=%d total=%d err=%v", len(page2), total2, err)
	}
	if page2[0].ID != "t1" || len(page2[0].Tags) == 0 || page2[0].Tags[0].Name != "KTV必点" {
		t.Fatalf("expected t1 with hydrated tag KTV必点, got %+v", page2[0])
	}

	// 2. Multi-artist exact match: "费玉清" matches t1 ("周杰伦 / 费玉清").
	feiItems, feiTotal, err := s.BrowseLibrary(ctx, repo.LibraryBrowseFilter{
		UserID: repo.DefaultUserID,
		Artist: "费玉清",
	})
	if err != nil || feiTotal != 1 || feiItems[0].ID != "t1" {
		t.Fatalf("multi-artist match failed: total=%d items=%+v err=%v", feiTotal, feiItems, err)
	}

	// Artist prefix "F" also matches t1 via second split artist "费玉清".
	prefixItems, prefixTotal, err := s.BrowseLibrary(ctx, repo.LibraryBrowseFilter{
		UserID:       repo.DefaultUserID,
		ArtistPrefix: "f",
	})
	if err != nil || prefixTotal != 1 || prefixItems[0].ID != "t1" {
		t.Fatalf("artist_prefix F failed: total=%d items=%+v err=%v", prefixTotal, prefixItems, err)
	}

	// 3. Multi-dimension combo: language=国语 + genre=流行 + era=2000s + tag=KTV必点 + q=稻香 -> cat_4 only.
	combo, comboTotal, err := s.BrowseLibrary(ctx, repo.LibraryBrowseFilter{
		UserID:   repo.DefaultUserID,
		Language: "国语",
		Genre:    "流行",
		Era:      "2000s",
		Tag:      "ktv必点",
		Query:    "稻香",
	})
	if err != nil || comboTotal != 1 || combo[0].ID != "cat_4" {
		t.Fatalf("multi-dimension combo failed: total=%d items=%+v err=%v", comboTotal, combo, err)
	}

	// 4. Filter=starred restricts to local tracks (t1, t2) even when scope=all.
	starred, starredTotal, err := s.BrowseLibrary(ctx, repo.LibraryBrowseFilter{
		UserID: repo.DefaultUserID,
		Scope:  "all",
		Filter: "starred",
	})
	if err != nil || starredTotal != 2 {
		t.Fatalf("starred filter failed: total=%d len=%d err=%v", starredTotal, len(starred), err)
	}
	for _, it := range starred {
		if repo.IsCatalogID(it.ID) {
			t.Fatalf("starred filter must restrict to local tracks, got %s", it.ID)
		}
	}

	// 5. CollectionID restricts to local tracks in col1.
	colItems, colTotal, err := s.BrowseLibrary(ctx, repo.LibraryBrowseFilter{
		UserID:       repo.DefaultUserID,
		CollectionID: col1,
		Sort:         "recent",
	})
	if err != nil || colTotal != 2 || colItems[0].ID != "t2" || colItems[1].ID != "t1" {
		t.Fatalf("collection+recent failed: total=%d items=%+v err=%v", colTotal, colItems, err)
	}

	// 6. Title sort ascending.
	titleSorted, _, err := s.BrowseLibrary(ctx, repo.LibraryBrowseFilter{
		UserID: repo.DefaultUserID,
		Scope:  "local",
		Sort:   "title",
	})
	if err != nil || len(titleSorted) != 3 || titleSorted[0].ID != "t3" {
		t.Fatalf("title sort failed: items=%+v err=%v", titleSorted, err)
	}
}

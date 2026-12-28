package recommender

import (
	"context"
	"path/filepath"
	"testing"

	"xmusic/internal/ai"
	"xmusic/internal/domain"
	"xmusic/internal/repo"
	"xmusic/internal/repo/sqlite"
)

func TestScorePlayEvent_CompletionAware(t *testing.T) {
	// Listening 90% and pressing Next during outro must reward, not penalize.
	p, s, d := sqlite.ScorePlayEvent("mid_skip", 217000, 0.90)
	if p != 1 || s != 0 || d <= 0 {
		t.Fatalf("expected positive reward for high-completion mid_skip, got p=%d s=%d d=%v", p, s, d)
	}
	// Listening 65% must also be positive.
	p, s, d = sqlite.ScorePlayEvent("mid_skip", 140000, 0.65)
	if p != 1 || s != 0 || d <= 0 {
		t.Fatalf("expected positive reward for 65%% mid_skip, got p=%d s=%d d=%v", p, s, d)
	}
	// Short skip < 45s & < 30% is mild penalty.
	p, s, d = sqlite.ScorePlayEvent("mid_skip", 25000, 0.12)
	if p != 0 || s != 1 || d >= 0 {
		t.Fatalf("expected mild penalty for short mid_skip, got p=%d s=%d d=%v", p, s, d)
	}
	// Errors / stream starts must never penalize.
	for _, r := range []string{"error_skip", "stream", "started"} {
		p, s, d = sqlite.ScorePlayEvent(r, 0, 0)
		if p != 0 || s != 0 || d != 0 {
			t.Fatalf("expected zero delta for %s, got p=%d s=%d d=%v", r, p, s, d)
		}
	}
}

func TestRecommender_LanguageAliasAndMultiArtistAndPlaylists(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.Open(filepath.Join(t.TempDir(), "rec_v2.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	col := &domain.Collection{ID: "c1", SourceID: "bilibili", ExternalID: "BVV2", Kind: "single", Title: "Mix"}
	_ = st.UpsertCollection(ctx, col)
	asset := &domain.MediaAsset{ID: "a1", CollectionID: col.ID, SourceID: "bilibili", ExternalID: "BVV2", SubID: "1", Title: "Mix", DurationMS: 240000}
	_ = st.UpsertMediaAsset(ctx, asset)

	// User imported a NetEase playlist with Mandarin folk/pop songs (labeled 国语).
	pl := &domain.Playlist{ID: "pl_imp", UserID: repo.DefaultUserID, Name: "喜欢的音乐", Kind: "imported"}
	if err := st.CreatePlaylist(ctx, pl); err != nil {
		t.Fatal(err)
	}
	seedTrk := &domain.Track{ID: "seed_cn", AssetID: asset.ID, CollectionID: col.ID, Title: "一如年少模样", Artist: "陈鸿宇", Genre: "民谣", Mood: "怀旧", Language: "国语", DurationMS: 240000}
	_ = st.UpsertTrack(ctx, seedTrk)
	_ = st.AddPlaylistTrack(ctx, pl.ID, seedTrk.ID)

	// Starring a previously early-skipped track must rescue its affinity from negative.
	rescued := &domain.Track{ID: "rescued", AssetID: asset.ID, CollectionID: col.ID, Title: "庙堂之外", Artist: "陈楚生", Genre: "流行", Mood: "伤感", Language: "国语", DurationMS: 260000}
	_ = st.UpsertTrack(ctx, rescued)
	_ = st.RecordPlayEvent(ctx, &domain.PlayEvent{TrackID: rescued.ID, PlayedMS: 4000, CompletionRatio: 0.02, EndReason: "early_skip"})
	_ = st.SetTrackStarred(ctx, repo.DefaultUserID, rescued.ID, true)
	got, err := st.GetTrackForUser(ctx, repo.DefaultUserID, rescued.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.AffinityScore < 0 {
		t.Fatalf("expected starring to rescue negative affinity, got %v", got.AffinityScore)
	}

	// Catalog song labeled 华语 (alias of 国语) featuring 陳楚生 collab must outrank unrelated English rap.
	_, _, err = st.UpsertCatalogSongs(ctx, []domain.CatalogSong{
		{SourcePlatform: "netease", ExternalID: "1", Title: "巴拉莱卡", Artist: "张靓颖 / 陈楚生", Genre: "流行", Mood: "伤感", Language: "华语", DurationMS: 220000, Popularity: 80},
		{SourcePlatform: "netease", ExternalID: "2", Title: "Trap Banger", Artist: "RandomRapper", Genre: "说唱", Mood: "燃向", Language: "英语", DurationMS: 180000, Popularity: 100},
	})
	if err != nil {
		t.Fatal(err)
	}

	eng := NewEngine(st)
	// Attach in-memory multi-interest vector index:
	// cluster A = [1,0,0,0] (Mandarin folk/ballad), cluster B = [0,1,0,0], unrelated = [0,0,1,0].
	vi := ai.NewVectorIndex("test", 4)
	vi.Upsert("seed_cn", "h1", "cn folk", []float32{1, 0, 0, 0})
	vi.Upsert("rescued", "h2", "cn ballad", []float32{0.9, 0.2, 0, 0})
	catList, err := st.ListCatalogCandidates(ctx, repo.DefaultUserID, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, cs := range catList {
		if cs.Title == "巴拉莱卡" {
			vi.Upsert(cs.ID, "hc1", "collab", []float32{0.95, 0.1, 0, 0})
		} else {
			vi.Upsert(cs.ID, "hc2", "trap", []float32{0, 0, 1, 0})
		}
	}
	eng.SetVectorRecommender(vi)

	res, err := eng.Recommend(ctx, domain.RecommendRequest{Mode: "daily", UserID: repo.DefaultUserID, Limit: 4})
	if err != nil || len(res.Tracks) < 2 {
		t.Fatalf("unexpected recommend result: %+v err=%v", res, err)
	}
	catOrder := make([]string, 0)
	for _, tr := range res.Tracks {
		if repo.IsCatalogID(tr.ID) {
			catOrder = append(catOrder, tr.Title)
		}
	}
	if len(catOrder) < 2 || catOrder[0] != "巴拉莱卡" {
		t.Fatalf("expected 华语/collab/vector-matched 巴拉莱卡 to outrank Trap Banger, got %v", catOrder)
	}
}

func TestVectorIndex_MultiInterestClustering(t *testing.T) {
	vi := ai.NewVectorIndex("test", 4)
	// Two distinct user taste clusters: [1,0,0,0] and [0,1,0,0].
	vi.Upsert("s1", "h1", "folk", []float32{1, 0, 0, 0})
	vi.Upsert("s2", "h2", "rock", []float32{0, 1, 0, 0})
	vi.Upsert("cat_folk", "h3", "folk candidate", []float32{0.98, 0, 0.1, 0})
	vi.Upsert("cat_rock", "h4", "rock candidate", []float32{0, 0.98, 0.1, 0})
	vi.Upsert("cat_bad", "h5", "disliked cluster", []float32{0, 0, 1, 0})
	vi.Upsert("neg1", "h6", "dislike", []float32{0, 0, 1, 0})

	ids, scores, _ := vi.RecommendByTaste(map[string]float64{"s1": 3.0, "s2": 3.0}, map[string]float64{"neg1": 2.0}, 10)
	scoreByID := make(map[string]float32, len(ids))
	for i, id := range ids {
		scoreByID[id] = scores[i]
	}
	if scoreByID["cat_folk"] <= scoreByID["cat_bad"] || scoreByID["cat_rock"] <= scoreByID["cat_bad"] {
		t.Fatalf("expected both clusters to outrank disliked cluster, got %+v", scoreByID)
	}
}

func TestPlaylistTasteWeight_BySourceOrigin(t *testing.T) {
	wUser := playlistTasteWeight(domain.Playlist{Kind: "normal", SourceOrigin: "", Name: "通勤循环"}, 10)
	wImported := playlistTasteWeight(domain.Playlist{Kind: "imported", SourceOrigin: "netease:12345", Name: "唱"}, 10)
	if wUser != 2.0 || wImported != 2.0 {
		t.Fatalf("expected hand-created and imported playlists equal (2.0), got user=%.2f imported=%.2f", wUser, wImported)
	}
	wLiked := playlistTasteWeight(domain.Playlist{Kind: "normal", SourceOrigin: "", Name: "我喜欢的歌"}, 10)
	if wLiked != 2.6 {
		t.Fatalf("expected liked playlist weight 2.6, got %.2f", wLiked)
	}
	wCol := playlistTasteWeight(domain.Playlist{Kind: "normal", SourceOrigin: "collection:01ABC", Name: "2025年度抖音合集"}, 10)
	if wCol != 0.85 {
		t.Fatalf("expected downloaded collection dampened to 0.85 even with 年度 in title, got %.2f", wCol)
	}
	wColBig := playlistTasteWeight(domain.Playlist{Kind: "normal", SourceOrigin: "collection:01ABC", Name: "抖音100首"}, 100)
	if wColBig >= wCol {
		t.Fatalf("expected large collection scaled below 0.85, got %.3f", wColBig)
	}
	if got := playlistTasteWeight(domain.Playlist{Kind: "normal", SourceOrigin: repo.FavoritesPlaylistOrigin, Name: "喜欢的歌曲"}, 10); got != 0 {
		t.Fatalf("expected system:favorites skipped (0), got %.2f", got)
	}
}

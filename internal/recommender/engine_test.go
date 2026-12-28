package recommender

import (
	"context"
	"path/filepath"
	"testing"

	"xmusic/internal/domain"
	"xmusic/internal/repo"
	"xmusic/internal/repo/sqlite"
)

func TestRecommender_ModesAndDislikeGuardrail(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.Open(filepath.Join(t.TempDir(), "rec.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	col := &domain.Collection{ID: "c1", SourceID: "bilibili", ExternalID: "BVREC", Kind: "compilation", Title: "Mix"}
	_ = st.UpsertCollection(ctx, col)
	asset := &domain.MediaAsset{ID: "a1", CollectionID: col.ID, SourceID: "bilibili", ExternalID: "BVREC", SubID: "1", Title: "Mix", DurationMS: 600000}
	_ = st.UpsertMediaAsset(ctx, asset)

	tracks := []domain.Track{
		{ID: "fav1", AssetID: asset.ID, CollectionID: col.ID, Title: "晴天", Artist: "周杰伦", Genre: "流行", Mood: "怀旧"},
		{ID: "new1", AssetID: asset.ID, CollectionID: col.ID, Title: "Midnight Jazz", Artist: "Miles", Genre: "爵士", Scene: "深夜"},
		{ID: "bad1", AssetID: asset.ID, CollectionID: col.ID, Title: "Hated Song", Artist: "Bad", Genre: "流行"},
		{ID: "sim1", AssetID: asset.ID, CollectionID: col.ID, Title: "七里香", Artist: "周杰伦", Genre: "流行", Mood: "怀旧"},
	}
	for i := range tracks {
		_ = st.UpsertTrack(ctx, &tracks[i])
	}
	_ = st.SetTrackStarred(ctx, repo.DefaultUserID, "fav1", true)
	_ = st.RecordPlayEvent(ctx, &domain.PlayEvent{TrackID: "fav1", PlayedMS: 200000, CompletionRatio: 1, EndReason: "repeat"})
	_ = st.SetTrackDisliked(ctx, repo.DefaultUserID, "bad1", true)

	eng := NewEngine(st)

	// Familiar must put fav1 first and exclude bad1.
	fam, err := eng.Recommend(ctx, domain.RecommendRequest{Mode: "familiar", Limit: 10})
	if err != nil || len(fam.Tracks) != 3 {
		t.Fatalf("expected 3 non-disliked tracks, got %+v err=%v", fam, err)
	}
	if fam.Tracks[0].ID != "fav1" {
		t.Fatalf("expected fav1 top in familiar mode, got %s", fam.Tracks[0].ID)
	}
	for _, tr := range fam.Tracks {
		if tr.ID == "bad1" {
			t.Fatalf("disliked track bad1 must never be recommended")
		}
	}

	// Scene mode "深夜" must put new1 first.
	sc, err := eng.Recommend(ctx, domain.RecommendRequest{Mode: "scene", Vibe: "深夜", Limit: 10})
	if err != nil || sc.Tracks[0].ID != "new1" {
		t.Fatalf("expected new1 top for 深夜 scene, got %+v err=%v", sc, err)
	}

	// Similar mode seeded by fav1 must exclude fav1 and rank sim1 first.
	sim, err := eng.Recommend(ctx, domain.RecommendRequest{Mode: "similar", SeedTrackID: "fav1", Limit: 10})
	if err != nil || len(sim.Tracks) == 0 || sim.Tracks[0].ID != "sim1" {
		t.Fatalf("expected sim1 top for similar to fav1, got %+v err=%v", sim, err)
	}
}

func TestRecommender_ExcludeAndGuaranteedRefill(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.Open(filepath.Join(t.TempDir(), "rec_ex.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	col := &domain.Collection{ID: "c1", SourceID: "bilibili", ExternalID: "BVEX", Kind: "compilation", Title: "Mix"}
	_ = st.UpsertCollection(ctx, col)
	asset := &domain.MediaAsset{ID: "a1", CollectionID: col.ID, SourceID: "bilibili", ExternalID: "BVEX", SubID: "1", Title: "Mix", DurationMS: 600000}
	_ = st.UpsertMediaAsset(ctx, asset)

	ids := []string{"t1", "t2", "t3", "t4", "t5", "t6"}
	for _, id := range ids {
		_ = st.UpsertTrack(ctx, &domain.Track{ID: id, AssetID: asset.ID, CollectionID: col.ID, Title: id, Artist: "Artist-" + id})
	}
	_ = st.UpsertTrack(ctx, &domain.Track{ID: "bad", AssetID: asset.ID, CollectionID: col.ID, Title: "bad", Artist: "Bad"})
	_ = st.SetTrackDisliked(ctx, repo.DefaultUserID, "bad", true)

	eng := NewEngine(st)

	// Case 1: Enough non-excluded tracks -> zero overlap with exclude list.
	batch1, err := eng.Recommend(ctx, domain.RecommendRequest{Mode: "default", Limit: 3})
	if err != nil || len(batch1.Tracks) != 3 {
		t.Fatalf("expected 3 tracks in batch1, got %d err=%v", len(batch1.Tracks), err)
	}
	ex := make([]string, 0, 3)
	exSet := make(map[string]bool, 3)
	for _, tr := range batch1.Tracks {
		ex = append(ex, tr.ID)
		exSet[tr.ID] = true
	}
	batch2, err := eng.Recommend(ctx, domain.RecommendRequest{Mode: "default", Limit: 3, ExcludeIDs: ex})
	if err != nil || len(batch2.Tracks) != 3 {
		t.Fatalf("expected 3 tracks in batch2, got %d err=%v", len(batch2.Tracks), err)
	}
	for _, tr := range batch2.Tracks {
		if exSet[tr.ID] {
			t.Fatalf("expected excluded track %s not to appear when fresh tracks suffice", tr.ID)
		}
		if tr.ID == "bad" {
			t.Fatalf("disliked track bad must never be returned")
		}
	}

	// Case 2: All 6 non-disliked tracks excluded -> fallback refills cleanly up to limit, never returning disliked.
	refill, err := eng.Recommend(ctx, domain.RecommendRequest{Mode: "default", Limit: 4, ExcludeIDs: ids})
	if err != nil || len(refill.Tracks) != 4 {
		t.Fatalf("expected 4 fallback refill tracks, got %d err=%v", len(refill.Tracks), err)
	}
	for _, tr := range refill.Tracks {
		if tr.ID == "bad" {
			t.Fatalf("disliked track bad must never appear in fallback refill")
		}
	}
}

func TestRecommender_DailyDeterministicAndRefresh(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.Open(filepath.Join(t.TempDir(), "rec_daily.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	col := &domain.Collection{ID: "c1", SourceID: "bilibili", ExternalID: "BVDAILY", Kind: "compilation", Title: "Mix"}
	_ = st.UpsertCollection(ctx, col)
	asset := &domain.MediaAsset{ID: "a1", CollectionID: col.ID, SourceID: "bilibili", ExternalID: "BVDAILY", SubID: "1", Title: "Mix", DurationMS: 600000}
	_ = st.UpsertMediaAsset(ctx, asset)

	for i := 0; i < 25; i++ {
		id := "d" + string(rune('a'+i))
		_ = st.UpsertTrack(ctx, &domain.Track{ID: id, AssetID: asset.ID, CollectionID: col.ID, Title: id, Artist: "Artist-" + id})
	}
	_ = st.UpsertTrack(ctx, &domain.Track{ID: "bad", AssetID: asset.ID, CollectionID: col.ID, Title: "bad", Artist: "Bad"})
	_ = st.SetTrackDisliked(ctx, repo.DefaultUserID, "bad", true)

	eng := NewEngine(st)

	r1, err := eng.Recommend(ctx, domain.RecommendRequest{Mode: "daily", UserID: repo.DefaultUserID})
	if err != nil {
		t.Fatal(err)
	}
	if len(r1.Tracks) != 20 {
		t.Fatalf("expected default daily limit 20, got %d", len(r1.Tracks))
	}
	r2, err := eng.Recommend(ctx, domain.RecommendRequest{Mode: "daily", UserID: repo.DefaultUserID})
	if err != nil {
		t.Fatal(err)
	}
	if len(r2.Tracks) != 20 {
		t.Fatalf("expected 20 tracks on second daily call, got %d", len(r2.Tracks))
	}
	for i := range r1.Tracks {
		if r1.Tracks[i].ID == "bad" {
			t.Fatalf("disliked track bad must never appear in daily recommendations")
		}
		if r1.Tracks[i].ID != r2.Tracks[i].ID {
			t.Fatalf("expected deterministic daily order at index %d: %s vs %s", i, r1.Tracks[i].ID, r2.Tracks[i].ID)
		}
	}

	rRef, err := eng.Recommend(ctx, domain.RecommendRequest{Mode: "daily", UserID: repo.DefaultUserID, Refresh: true})
	if err != nil || len(rRef.Tracks) != 20 {
		t.Fatalf("expected 20 tracks on daily refresh, got %d err=%v", len(rRef.Tracks), err)
	}
}

func TestRecommender_DefaultRoamVariety(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.Open(filepath.Join(t.TempDir(), "rec_var.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	col := &domain.Collection{ID: "c1", SourceID: "bilibili", ExternalID: "BVVAR", Kind: "compilation", Title: "Mix"}
	_ = st.UpsertCollection(ctx, col)
	asset := &domain.MediaAsset{ID: "a1", CollectionID: col.ID, SourceID: "bilibili", ExternalID: "BVVAR", SubID: "1", Title: "Mix", DurationMS: 600000}
	_ = st.UpsertMediaAsset(ctx, asset)

	for i := 0; i < 30; i++ {
		id := "v" + string(rune('a'+(i%26))) + string(rune('0'+(i/26)))
		_ = st.UpsertTrack(ctx, &domain.Track{ID: id, AssetID: asset.ID, CollectionID: col.ID, Title: id, Artist: "Artist-" + id})
		if i < 6 {
			// Give a small subset starred/played boost so static score skew exists.
			_ = st.SetTrackStarred(ctx, repo.DefaultUserID, id, true)
		}
	}

	eng := NewEngine(st)
	seenTop5 := make(map[string]bool)
	uniqueTop5Tracks := make(map[string]bool)
	for run := 0; run < 6; run++ {
		res, err := eng.Recommend(ctx, domain.RecommendRequest{Mode: "default", UserID: repo.DefaultUserID, Limit: 10})
		if err != nil || len(res.Tracks) < 5 {
			t.Fatalf("run %d failed: %v (len=%d)", run, err, len(res.Tracks))
		}
		sig := ""
		for i := 0; i < 5; i++ {
			sig += res.Tracks[i].ID + ","
			uniqueTop5Tracks[res.Tracks[i].ID] = true
		}
		seenTop5[sig] = true
	}
	if len(seenTop5) < 2 {
		t.Fatalf("expected varied top-5 across 6 roam calls, got only %d distinct order(s)", len(seenTop5))
	}
	if len(uniqueTop5Tracks) < 8 {
		t.Fatalf("expected broad track variety in top-5 across 6 calls, got only %d unique tracks", len(uniqueTop5Tracks))
	}
}

func TestRecommender_CatalogBlendingAndFamiliarIsolation(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.Open(filepath.Join(t.TempDir(), "rec_cat.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	col := &domain.Collection{ID: "c1", SourceID: "bilibili", ExternalID: "BVCAT", Kind: "single", Title: "Local"}
	_ = st.UpsertCollection(ctx, col)
	asset := &domain.MediaAsset{ID: "a1", CollectionID: col.ID, SourceID: "bilibili", ExternalID: "BVCAT", SubID: "1", Title: "Local"}
	_ = st.UpsertMediaAsset(ctx, asset)

	for i := 0; i < 4; i++ {
		id := "loc_" + string(rune('a'+i))
		_ = st.UpsertTrack(ctx, &domain.Track{ID: id, AssetID: asset.ID, CollectionID: col.ID, Title: "Local " + id, Artist: "LocArtist " + id, Genre: "粤语流行", Language: "粤语"})
		if i == 0 {
			_ = st.SetTrackStarred(ctx, repo.DefaultUserID, id, true)
		}
	}

	var catSongs []domain.CatalogSong
	// Duplicate of loc_a must be skipped by recommender.
	catSongs = append(catSongs, domain.CatalogSong{
		SourcePlatform: "netease",
		Title:          "Local loc_a",
		Artist:         "LocArtist loc_a",
		Genre:          "粤语流行",
		Language:       "粤语",
		Popularity:     99,
	})
	for i := 0; i < 16; i++ {
		catSongs = append(catSongs, domain.CatalogSong{
			SourcePlatform: "netease",
			Title:          "Catalog Song " + string(rune('A'+i)),
			Artist:         "CatArtist " + string(rune('A'+i)),
			Genre:          "粤语流行",
			Language:       "粤语",
			Popularity:     90 - float64(i),
		})
	}
	if _, _, err := st.UpsertCatalogSongs(ctx, catSongs); err != nil {
		t.Fatal(err)
	}

	eng := NewEngine(st)

	// 1. Familiar mode stays strictly local-only.
	fam, err := eng.Recommend(ctx, domain.RecommendRequest{Mode: "familiar", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	for _, tr := range fam.Tracks {
		if repo.IsCatalogID(tr.ID) {
			t.Fatalf("familiar mode must not include catalog song %s", tr.ID)
		}
	}

	// 2. Default roam blends catalog and local tracks cleanly without duplicates.
	roam, err := eng.Recommend(ctx, domain.RecommendRequest{Mode: "default", Limit: 10})
	if err != nil || len(roam.Tracks) != 10 {
		t.Fatalf("expected 10 roam tracks, got %d err=%v", len(roam.Tracks), err)
	}
	catCount, locCount := 0, 0
	for _, tr := range roam.Tracks {
		if tr.Title == "Local loc_a" && repo.IsCatalogID(tr.ID) {
			t.Fatalf("catalog duplicate of local track loc_a leaked into roam")
		}
		if repo.IsCatalogID(tr.ID) {
			catCount++
		} else {
			locCount++
		}
	}
	if catCount == 0 || locCount == 0 {
		t.Fatalf("expected both catalog and local tracks in roam, got cat=%d loc=%d", catCount, locCount)
	}

	// 3. Discovery mode strongly favors catalog songs.
	disc, err := eng.Recommend(ctx, domain.RecommendRequest{Mode: "discovery", Limit: 10})
	if err != nil || len(disc.Tracks) != 10 {
		t.Fatalf("expected 10 discovery tracks, got %d err=%v", len(disc.Tracks), err)
	}
	discCat := 0
	for _, tr := range disc.Tracks {
		if repo.IsCatalogID(tr.ID) {
			discCat++
		}
	}
	if discCat < 6 {
		t.Fatalf("expected discovery mode to strongly favor catalog (>=6/10), got %d", discCat)
	}

	// 4. Daily mode is deterministic for same user+day.
	d1, err := eng.Recommend(ctx, domain.RecommendRequest{Mode: "daily", UserID: repo.DefaultUserID, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	d2, err := eng.Recommend(ctx, domain.RecommendRequest{Mode: "daily", UserID: repo.DefaultUserID, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	for i := range d1.Tracks {
		if d1.Tracks[i].ID != d2.Tracks[i].ID {
			t.Fatalf("daily mode not deterministic at index %d: %s vs %s", i, d1.Tracks[i].ID, d2.Tracks[i].ID)
		}
	}
}

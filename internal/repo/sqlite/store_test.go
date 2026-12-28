package sqlite

import (
	"context"
	"path/filepath"
	"testing"

	"xmusic/internal/domain"
	"xmusic/internal/repo"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestStoreCRUD_SearchAndManualLock(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)

	col := &domain.Collection{
		SourceID:   "bilibili",
		ExternalID: "BV1TEST",
		Kind:       "compilation",
		Title:      "华语经典怀旧合集",
	}
	if err := s.UpsertCollection(ctx, col); err != nil {
		t.Fatalf("upsert collection: %v", err)
	}

	asset := &domain.MediaAsset{
		CollectionID: col.ID,
		SourceID:     "bilibili",
		ExternalID:   "BV1TEST",
		SubID:        "1001",
		Title:        "华语经典怀旧合集",
		DurationMS:   600000,
		ParseMethod:  "desc",
	}
	if err := s.UpsertMediaAsset(ctx, asset); err != nil {
		t.Fatalf("upsert asset: %v", err)
	}

	t1 := domain.Track{
		ID:             "trk1",
		AssetID:        asset.ID,
		CollectionID:   col.ID,
		TrackNo:        1,
		Title:          "晴天",
		Artist:         "周杰伦",
		Album:          "叶惠美",
		StartMS:        0,
		EndMS:          269000,
		IsVirtualSlice: true,
	}
	t2 := domain.Track{
		ID:             "trk2",
		AssetID:        asset.ID,
		CollectionID:   col.ID,
		TrackNo:        2,
		Title:          "Bohemian Rhapsody",
		Artist:         "Queen",
		Album:          "A Night at the Opera",
		StartMS:        269000,
		EndMS:          600000,
		IsVirtualSlice: true,
	}
	srcs := []domain.TrackSource{
		{TrackID: t1.ID, SourceID: "bilibili", ExternalID: "BV1TEST", SubID: "1001"},
		{TrackID: t2.ID, SourceID: "bilibili", ExternalID: "BV1TEST", SubID: "1001"},
	}

	replaced, err := s.ReplaceAssetTracks(ctx, asset.ID, []domain.Track{t1, t2}, srcs, false)
	if err != nil || !replaced {
		t.Fatalf("replace tracks failed: replaced=%v err=%v", replaced, err)
	}

	// Short 2-char CJK search must work via LIKE fallback.
	resShort, err := s.SearchTracks(ctx, "晴天", 10, 0)
	if err != nil || len(resShort) != 1 || resShort[0].ID != "trk1" {
		t.Fatalf("short CJK search failed: len=%d err=%v", len(resShort), err)
	}

	// >=3 char search works via FTS5 trigram.
	resFTS, err := s.SearchTracks(ctx, "Bohemian", 10, 0)
	if err != nil || len(resFTS) != 1 || resFTS[0].ID != "trk2" {
		t.Fatalf("FTS5 search failed: len=%d err=%v", len(resFTS), err)
	}

	// Search by collection title should match virtual slice tracks.
	resCol, err := s.SearchTracks(ctx, "华语经典", 10, 0)
	if err != nil || len(resCol) != 2 {
		t.Fatalf("collection title search failed: len=%d err=%v", len(resCol), err)
	}

	// Manual lock protects tracks from non-forced re-index.
	t1.IsManualLocked = true
	t1.Title = "晴天 (Live)"
	if replaced, err := s.ReplaceAssetTracks(ctx, asset.ID, []domain.Track{t1}, nil, true); err != nil || !replaced {
		t.Fatalf("forced replace failed: %v", err)
	}
	if replaced, err := s.ReplaceAssetTracks(ctx, asset.ID, []domain.Track{t2}, nil, false); err != nil || replaced {
		t.Fatalf("expected locked asset to refuse non-forced replace: replaced=%v err=%v", replaced, err)
	}
	got, err := s.GetTrack(ctx, "trk1")
	if err != nil || got.Title != "晴天 (Live)" {
		t.Fatalf("expected locked track preserved, got %+v err=%v", got, err)
	}
}

func TestStorePlaylistStarPlayAndEviction(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)

	col := &domain.Collection{SourceID: "bilibili", ExternalID: "BV2", Kind: "single", Title: "Col2"}
	if err := s.UpsertCollection(ctx, col); err != nil {
		t.Fatal(err)
	}
	asset := &domain.MediaAsset{CollectionID: col.ID, SourceID: "bilibili", ExternalID: "BV2", SubID: "1", Title: "Asset", DurationMS: 100000}
	if err := s.UpsertMediaAsset(ctx, asset); err != nil {
		t.Fatal(err)
	}
	t1 := &domain.Track{ID: "p1", AssetID: asset.ID, CollectionID: col.ID, Title: "Pinned", SliceCacheTier: "l2", SliceCachePath: "/tmp/p1.m4a", SliceSizeBytes: 1024, IsPinned: true}
	t2 := &domain.Track{ID: "p2", AssetID: asset.ID, CollectionID: col.ID, Title: "Starred", SliceCacheTier: "l2", SliceCachePath: "/tmp/p2.m4a", SliceSizeBytes: 1024}
	t3 := &domain.Track{ID: "p3", AssetID: asset.ID, CollectionID: col.ID, Title: "EvictMe", SliceCacheTier: "l2", SliceCachePath: "/tmp/p3.m4a", SliceSizeBytes: 1024}
	for _, tr := range []*domain.Track{t1, t2, t3} {
		if err := s.UpsertTrack(ctx, tr); err != nil {
			t.Fatal(err)
		}
	}

	if err := s.SetTrackStarred(ctx, repo.DefaultUserID, "p2", true); err != nil {
		t.Fatal(err)
	}

	evictable, err := s.ListEvictableSlices(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(evictable) != 1 || evictable[0].ID != "p3" {
		t.Fatalf("expected only p3 evictable, got %+v", evictable)
	}

	pl := &domain.Playlist{Name: "Favorites"}
	if err := s.CreatePlaylist(ctx, pl); err != nil {
		t.Fatal(err)
	}
	if err := s.AddPlaylistTrack(ctx, pl.ID, "p1"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddPlaylistTrack(ctx, pl.ID, "p2"); err != nil {
		t.Fatal(err)
	}
	plTracks, err := s.ListPlaylistTracks(ctx, pl.ID)
	if err != nil || len(plTracks) != 2 {
		t.Fatalf("expected 2 playlist tracks, got %d err=%v", len(plTracks), err)
	}

	if err := s.RecordPlayEvent(ctx, &domain.PlayEvent{TrackID: "p3", PlayedMS: 90000, CompletionRatio: 0.9, EndReason: "completed"}); err != nil {
		t.Fatal(err)
	}
	st, err := s.GetTrackState(ctx, repo.DefaultUserID, "p3")
	if err != nil || st.PlayCount != 1 || st.AffinityScore <= 0 {
		t.Fatalf("unexpected play state: %+v err=%v", st, err)
	}
}

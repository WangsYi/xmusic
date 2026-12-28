package sqlite

import (
	"context"
	"testing"

	"xmusic/internal/domain"
	"xmusic/internal/repo"
)

func TestPhase3_TagsDislikeAndImports(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)

	col := &domain.Collection{SourceID: "bilibili", ExternalID: "BV3", Kind: "single", Title: "Col3"}
	_ = s.UpsertCollection(ctx, col)
	asset := &domain.MediaAsset{CollectionID: col.ID, SourceID: "bilibili", ExternalID: "BV3", SubID: "1", Title: "A", DurationMS: 200000}
	_ = s.UpsertMediaAsset(ctx, asset)
	tr := &domain.Track{ID: "tr-p3", AssetID: asset.ID, CollectionID: col.ID, Title: "Rainy Jazz", Artist: "Nujabes", DurationMS: 200000, Genre: "爵士", Scene: "深夜"}
	if err := s.UpsertTrack(ctx, tr); err != nil {
		t.Fatal(err)
	}

	tag := &domain.Tag{Name: "雨天", Category: "scene"}
	if err := s.UpsertTag(ctx, tag); err != nil {
		t.Fatal(err)
	}
	if err := s.AddTrackTag(ctx, tr.ID, tag.ID, "user", 1.0); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetTrack(ctx, tr.ID)
	if err != nil || len(got.Tags) != 1 || got.Tags[0].Name != "雨天" || got.Genre != "爵士" {
		t.Fatalf("unexpected track tags/taxonomy: %+v err=%v", got, err)
	}

	if err := s.SetTrackDisliked(ctx, repo.DefaultUserID, tr.ID, true); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetTrack(ctx, tr.ID)
	if !got.IsDisliked {
		t.Fatalf("expected IsDisliked=true")
	}

	job := &domain.ImportJob{Platform: "text", SourceURLOrName: "Test Import", TotalCount: 1}
	if err := s.CreateImportJob(ctx, job); err != nil {
		t.Fatal(err)
	}
	item := domain.ImportItem{
		JobID:      job.ID,
		OrderIndex: 1,
		RawTitle:   "Rainy Jazz",
		RawArtist:  "Nujabes",
		Status:     "review",
		BestScore:  72,
		Candidates: []domain.ImportCandidate{{SourceID: "bilibili", ExternalID: "BV3", Title: "Rainy Jazz", Score: 72}},
	}
	if err := s.InsertImportItems(ctx, []domain.ImportItem{item}); err != nil {
		t.Fatal(err)
	}
	listed, err := s.ListImportItems(ctx, job.ID)
	if err != nil || len(listed) != 1 || len(listed[0].Candidates) != 1 {
		t.Fatalf("unexpected import items: %+v err=%v", listed, err)
	}

	// Admin & multi-user tests
	u := &domain.User{Username: "alice", SubsonicPassword: "pw1", Role: "user", Enabled: true}
	if err := s.CreateUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	gotU, err := s.GetUserByUsername(ctx, "alice")
	if err != nil || !gotU.Enabled || gotU.SubsonicPassword != "pw1" {
		t.Fatalf("unexpected user: %+v err=%v", gotU, err)
	}

	_ = s.EnqueueCacheJob(ctx, &domain.CacheJob{AssetID: asset.ID, TrackID: tr.ID, Priority: 10})
	jobs, _ := s.ListCacheJobs(ctx, 10)
	if len(jobs) != 1 {
		t.Fatalf("expected 1 cache job, got %d", len(jobs))
	}
	_ = s.UpdateCacheJob(ctx, jobs[0].ID, "failed", 0, 3, 0, "boom")
	if n, _ := s.RetryFailedCacheJobs(ctx); n != 1 {
		t.Fatalf("expected 1 retried job, got %d", n)
	}
	counts, err := s.GetLibraryCounts(ctx)
	if err != nil || counts.Tracks != 1 || counts.Users != 1 || counts.Tags != 1 || counts.Imports != 1 {
		t.Fatalf("unexpected counts: %+v err=%v", counts, err)
	}
}

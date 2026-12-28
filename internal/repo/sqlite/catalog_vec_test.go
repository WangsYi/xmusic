package sqlite

import (
	"context"
	"path/filepath"
	"testing"

	"xmusic/internal/domain"
)

func TestListCatalogSongsNeedingVector(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "cat_vec.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()

	songs := []domain.CatalogSong{
		{ID: "cat_1", SourcePlatform: "netease", Title: "Song 1", Artist: "A", Popularity: 90},
		{ID: "cat_2", SourcePlatform: "netease", Title: "Song 2", Artist: "B", Popularity: 80},
		{ID: "cat_3", SourcePlatform: "netease", Title: "Song 3", Artist: "C", Popularity: 70},
	}
	if _, _, err := st.UpsertCatalogSongs(ctx, songs); err != nil {
		t.Fatal(err)
	}
	// Mark cat_1 as already tagged & embedded, cat_2 as tagged ONLY (no embedding), cat_3 untagged & no embedding
	if err := st.UpdateCatalogSongAI(ctx, "cat_1", "流行", "治愈", "深夜", "国语", "2020s", []string{"t"}, "s", 100); err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateCatalogSongAI(ctx, "cat_2", "流行", "伤感", "深夜", "国语", "2020s", []string{"t"}, "s", 100); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertCatalogEmbedding(ctx, &domain.CatalogEmbedding{
		CatalogID:  "cat_1",
		Model:      "gemini-embedding-001",
		Dim:        768,
		DocHash:    "h1",
		DocText:    "doc1",
		VectorBlob: []byte{1, 2, 3, 4},
	}); err != nil {
		t.Fatal(err)
	}

	need, err := st.ListCatalogSongsNeedingVector(ctx, "gemini-embedding-001", 768, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(need) != 2 || need[0].ID != "cat_2" || need[1].ID != "cat_3" {
		t.Fatalf("expected [cat_2 cat_3] needing vectors, got %+v", need)
	}
}

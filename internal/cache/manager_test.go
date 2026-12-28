package cache

import (
	"bytes"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"xmusic/internal/config"
	"xmusic/internal/domain"
	"xmusic/internal/repo/sqlite"
	"xmusic/internal/source"
)

func TestParseEBUR128Output(t *testing.T) {
	sample := `
[Parsed_ebur128_0 @ 0x1] t: 10.0  TARGET:-23 LUFS  M: -11.2 S: -11.5  I: -11.8 LUFS  LRA: 4.0 LU
[Parsed_ebur128_0 @ 0x1] Summary:
  Integrated loudness:
    I:         -10.5 LUFS
    Threshold: -20.6 LUFS
  Loudness range:
    LRA:         5.1 LU
  True peak:
    Peak:       -0.4 dBFS
`
	lufs, peak, rg, err := ParseEBUR128Output(sample)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if math.Abs(lufs-(-10.5)) > 0.01 {
		t.Fatalf("expected lufs -10.5, got %.2f", lufs)
	}
	if math.Abs(peak-(-0.4)) > 0.01 {
		t.Fatalf("expected peak -0.4, got %.2f", peak)
	}
	if math.Abs(rg-(-3.5)) > 0.01 {
		t.Fatalf("expected replayGain -3.5, got %.2f", rg)
	}
}

func TestEnsureAssetCached_RemuxesFragmentedDASHToFaststartM4A(t *testing.T) {
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed on PATH")
	}

	tmpDir := t.TempDir()
	fragPath := filepath.Join(tmpDir, "frag.m4s")
	genCmd := exec.Command(ffmpegPath,
		"-y", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=2",
		"-c:a", "aac", "-b:a", "128k",
		"-movflags", "frag_keyframe+empty_moov+default_base_moof",
		"-f", "mp4",
		fragPath,
	)
	if out, err := genCmd.CombinedOutput(); err != nil {
		t.Fatalf("generate fragmented dash fixture failed: %v: %s", err, string(out))
	}
	fragBytes, err := os.ReadFile(fragPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(fragBytes, []byte("moof")) {
		t.Fatal("expected fixture to be fragmented MP4 containing moof box")
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mp4")
		_, _ = w.Write(fragBytes)
	}))
	defer srv.Close()

	cfg := config.Default()
	cfg.Storage.DataDir = filepath.Join(tmpDir, "data")
	cfg.Storage.CacheDir = filepath.Join(tmpDir, "cache")
	cfg.Storage.ArchiveDir = filepath.Join(tmpDir, "archive")
	cfg.Storage.PluginsDir = filepath.Join(tmpDir, "plugins")
	cfg.Cache.FFmpegPath = ffmpegPath
	cfg.SourceGuard.DownloadLimitKBPS = 0
	if err := cfg.EnsureDirs(); err != nil {
		t.Fatal(err)
	}

	st, err := sqlite.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	ctx := t.Context()
	col := &domain.Collection{SourceID: "bilibili", ExternalID: "BVREMUX", Kind: "single", Title: "RemuxCol"}
	if err := st.UpsertCollection(ctx, col); err != nil {
		t.Fatal(err)
	}
	asset := &domain.MediaAsset{CollectionID: col.ID, SourceID: "bilibili", ExternalID: "BVREMUX", SubID: "1", Title: "Tone", DurationMS: 2000}
	if err := st.UpsertMediaAsset(ctx, asset); err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(cfg, st, source.NewRegistry(), nil)
	outPath, err := mgr.EnsureAssetCached(ctx, asset, &source.StreamInfo{URL: srv.URL})
	if err != nil {
		t.Fatalf("EnsureAssetCached failed: %v", err)
	}

	outBytes, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(outBytes, []byte("moof")) {
		t.Fatalf("expected remuxed progressive M4A without moof fragments")
	}
	moovIdx := bytes.Index(outBytes, []byte("moov"))
	mdatIdx := bytes.Index(outBytes, []byte("mdat"))
	if moovIdx < 0 || mdatIdx < 0 || moovIdx > mdatIdx {
		t.Fatalf("expected +faststart layout with moov before mdat, moov=%d mdat=%d", moovIdx, mdatIdx)
	}
	// Stored DB size should match actual remuxed file size.
	updated, err := st.GetMediaAsset(ctx, asset.ID)
	if err != nil || updated.CacheSizeBytes != int64(len(outBytes)) {
		t.Fatalf("expected DB cache_size_bytes=%d, got %+v err=%v", len(outBytes), updated, err)
	}
}

func TestSliceAssetVirtualTracks_AutoSplitsCompilationIntoSingles(t *testing.T) {
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed on PATH")
	}

	tmpDir := t.TempDir()
	cfg := config.Default()
	cfg.Storage.DataDir = filepath.Join(tmpDir, "data")
	cfg.Storage.CacheDir = filepath.Join(tmpDir, "cache")
	cfg.Storage.ArchiveDir = filepath.Join(tmpDir, "archive")
	cfg.Storage.PluginsDir = filepath.Join(tmpDir, "plugins")
	cfg.Cache.FFmpegPath = ffmpegPath
	if err := cfg.EnsureDirs(); err != nil {
		t.Fatal(err)
	}

	compPath := filepath.Join(cfg.AssetsDir(), "asset_comp.m4a")
	genCmd := exec.Command(ffmpegPath,
		"-y", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=9",
		"-c:a", "aac", "-b:a", "128k",
		"-movflags", "+faststart",
		compPath,
	)
	if out, err := genCmd.CombinedOutput(); err != nil {
		t.Fatalf("generate compilation fixture failed: %v: %s", err, string(out))
	}

	st, err := sqlite.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	ctx := t.Context()
	col := &domain.Collection{SourceID: "bilibili", ExternalID: "BVCOMP", Kind: "compilation", Title: "Comp"}
	if err := st.UpsertCollection(ctx, col); err != nil {
		t.Fatal(err)
	}
	asset := &domain.MediaAsset{
		ID:           "asset_comp",
		CollectionID: col.ID,
		SourceID:     "bilibili",
		ExternalID:   "BVCOMP",
		Title:        "Comp 9s",
		DurationMS:   9000,
		CacheTier:    "l2",
		CachePath:    compPath,
	}
	if err := st.UpsertMediaAsset(ctx, asset); err != nil {
		t.Fatal(err)
	}

	for i, seg := range [][2]int64{{0, 3000}, {3000, 6000}, {6000, 9000}} {
		tr := &domain.Track{
			ID:             "slice_" + string(rune('a'+i)),
			AssetID:        asset.ID,
			CollectionID:   col.ID,
			TrackNo:        i + 1,
			Title:          "Single " + string(rune('A'+i)),
			DurationMS:     3000,
			StartMS:        seg[0],
			EndMS:          seg[1],
			IsVirtualSlice: true,
		}
		if err := st.UpsertTrack(ctx, tr); err != nil {
			t.Fatal(err)
		}
	}

	mgr := NewManager(cfg, st, source.NewRegistry(), nil)
	sliced, err := mgr.SliceAssetVirtualTracks(ctx, asset)
	if err != nil || sliced != 3 {
		t.Fatalf("expected 3 tracks sliced cleanly, got sliced=%d err=%v", sliced, err)
	}

	tracks, err := st.ListTracksByAsset(ctx, asset.ID)
	if err != nil || len(tracks) != 3 {
		t.Fatalf("unexpected tracks: %+v err=%v", tracks, err)
	}
	for _, tr := range tracks {
		if tr.SliceCacheTier != "l2" || !fileExists(tr.SliceCachePath) {
			t.Fatalf("expected standalone cached slice for %s, got tier=%s path=%s", tr.ID, tr.SliceCacheTier, tr.SliceCachePath)
		}
	}

	// Parent compilation file must be deleted and DB cache cleared after all singles verified sliced.
	if fileExists(compPath) {
		t.Fatalf("expected parent compilation file %s deleted after slicing", compPath)
	}
	updatedAsset, err := st.GetMediaAsset(ctx, asset.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updatedAsset.CacheTier != "none" || updatedAsset.CachePath != "" || updatedAsset.CacheSizeBytes != 0 {
		t.Fatalf("expected parent asset cache cleared, got %+v", updatedAsset)
	}

	// Auto-created playlist named after original compilation title must contain all 3 tracks.
	pls, err := st.ListPlaylists(ctx, "default")
	if err != nil {
		t.Fatal(err)
	}
	var found *domain.Playlist
	for i := range pls {
		if pls[i].SourceOrigin == "collection:"+col.ID && pls[i].Name == "Comp" {
			found = &pls[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("expected auto-created playlist 'Comp', got %+v", pls)
	}
	plTracks, err := st.ListPlaylistTracks(ctx, found.ID)
	if err != nil || len(plTracks) != 3 {
		t.Fatalf("expected 3 tracks in auto-playlist, got %d err=%v", len(plTracks), err)
	}
}

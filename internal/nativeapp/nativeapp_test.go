//go:build !xmusic_remote

package nativeapp

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"

	"xmusic/internal/app"
	"xmusic/internal/domain"
	"xmusic/internal/repo/sqlite"
	"xmusic/internal/source"
)

func TestParseLRCAndFindActive(t *testing.T) {
	mainLRC := "[ti:晴天]\r\n[ar:周杰伦]\r\n[offset:200]\r\n[00:10.00]故事的小黄花\r\n[00:20.50][00:40.50]刮风这天\r\n[00:30.000]我试过握着你手\r\n"
	transLRC := "[00:10.10]Little yellow flower\n[00:20.60]On a windy day\n"
	romajiLRC := "[00:10.00]gu shi de xiao huang hua\n"

	lines, offset := ParseLRC(mainLRC, transLRC, romajiLRC)
	if offset != 200 {
		t.Fatalf("expected offset 200, got %d", offset)
	}
	if len(lines) != 4 {
		t.Fatalf("expected 4 sorted lines, got %d: %+v", len(lines), lines)
	}
	if lines[0].TimeMS != 10000 || lines[0].Trans != "Little yellow flower" || lines[0].Romaji != "gu shi de xiao huang hua" {
		t.Fatalf("unexpected line[0]: %+v", lines[0])
	}
	if lines[1].TimeMS != 20500 || lines[1].Text != "刮风这天" || lines[1].Trans != "On a windy day" {
		t.Fatalf("unexpected line[1]: %+v", lines[1])
	}
	if lines[2].TimeMS != 30000 || lines[3].TimeMS != 40500 {
		t.Fatalf("multi-timestamp not sorted properly: %+v", lines)
	}

	// Before first line.
	idx, prog := FindActiveLyric(lines, 5000, 0, 60000)
	if idx != -1 || prog != 0 {
		t.Fatalf("expected -1,0 before start, got %d,%f", idx, prog)
	}

	// Midpoint of first line (10000..20500 -> 15250).
	idx, prog = FindActiveLyric(lines, 15250, 0, 60000)
	if idx != 0 || math.Abs(prog-0.5) > 0.01 {
		t.Fatalf("expected idx=0 prog~0.5, got %d,%f", idx, prog)
	}

	// With positive offset +500ms, posMS=9600 => eff=10100 => line 0 active!
	idx, _ = FindActiveLyric(lines, 9600, 500, 60000)
	if idx != 0 {
		t.Fatalf("expected offset to activate line 0, got %d", idx)
	}

	// Last line progress to duration.
	idx, prog = FindActiveLyric(lines, 50250, 0, 60000)
	if idx != 3 || math.Abs(prog-0.5) > 0.01 {
		t.Fatalf("expected last line idx=3 prog~0.5, got %d,%f", idx, prog)
	}
}

func TestExtractAmbientPalette(t *testing.T) {
	// Split image: left vibrant crimson, right vibrant royal blue.
	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			if x < 36 {
				img.SetNRGBA(x, y, color.NRGBA{R: 220, G: 36, B: 72, A: 255})
			} else {
				img.SetNRGBA(x, y, color.NRGBA{R: 30, G: 96, B: 230, A: 255})
			}
		}
	}
	pal := ExtractAmbientPalette(img)
	if pal[0][0] < 160 || pal[0][2] > 120 {
		t.Fatalf("expected dominant crimson primary, got %+v", pal[0])
	}
	if pal[1][2] < 160 {
		t.Fatalf("expected contrasting blue secondary, got %+v", pal[1])
	}

	// Empty bytes -> default palette.
	if def := ExtractAmbientPaletteFromBytes(nil); def != DefaultAmbientPalette {
		t.Fatalf("expected default palette for empty bytes, got %+v", def)
	}

	// Monochrome image should still return a valid bounded pair.
	gray := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			gray.SetNRGBA(x, y, color.NRGBA{R: 120, G: 120, B: 120, A: 255})
		}
	}
	gpal := ExtractAmbientPalette(gray)
	if gpal[0][0] == 0 && gpal[1][0] == 0 {
		t.Fatalf("unexpected black monochrome palette: %+v", gpal)
	}
}

func TestNativePrefsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	def := LoadNativePrefs(dir)
	if def.Volume != 0.85 || def.PlayMode != PlayModeSequence || !def.Autoplay {
		t.Fatalf("unexpected defaults: %+v", def)
	}

	custom := NativePrefs{
		LyricsPrefs: LyricsPrefs{
			FontSize:        99, // clamped to 48
			DualLine:        true,
			ShowTranslation: false,
			Theme:           "invalid", // normalized to rose
			Opacity:         0.1,       // clamped to 0.3
			Align:           "left",
			Backdrop:        true,
		},
		LyricsLocked:      true,
		Volume:            1.5, // clamped to 1
		Muted:             true,
		PlayMode:          PlayModeShuffle,
		Autoplay:          false,
		ReplayGainEnabled: true,
		LastTab:           TabCharts,
		MiniAlwaysOnTop:   false,
		MiniExpanded:      true,
		LyricsPos:         WindowPos{X: 120, Y: 680, Set: true},
		MiniPos:           WindowPos{X: 900, Y: 400, Set: true},
	}
	if err := SaveNativePrefs(dir, custom); err != nil {
		t.Fatalf("SaveNativePrefs failed: %v", err)
	}
	got := LoadNativePrefs(dir)
	if got.LyricsPrefs.FontSize != 48 || got.LyricsPrefs.Theme != "rose" || got.LyricsPrefs.Opacity != 0.3 || got.LyricsPrefs.Align != "left" {
		t.Fatalf("lyrics prefs normalization failed: %+v", got.LyricsPrefs)
	}
	if got.Volume != 1 || !got.Muted || !got.LyricsLocked || got.PlayMode != PlayModeShuffle || got.LastTab != TabCharts {
		t.Fatalf("unexpected loaded prefs: %+v", got)
	}
	if !got.LyricsPos.Set || got.LyricsPos.X != 120 || got.MiniPos.Y != 400 {
		t.Fatalf("window positions not preserved: %+v %+v", got.LyricsPos, got.MiniPos)
	}
	// Ensure no leftover .tmp file.
	if _, err := os.Stat(filepath.Join(dir, "native-prefs.json.tmp")); !os.IsNotExist(err) {
		t.Fatalf("leftover tmp file after atomic save")
	}
}

func TestEmbeddedIconsValidPNG(t *testing.T) {
	checks := []struct {
		name string
		data []byte
		size int
	}{
		{"app", AppIconPNG(), 64},
		{"prev", ThumbPrevIconPNG(), 24},
		{"play", ThumbPlayIconPNG(), 24},
		{"pause", ThumbPauseIconPNG(), 24},
		{"next", ThumbNextIconPNG(), 24},
	}
	for _, ch := range checks {
		img, err := png.Decode(bytes.NewReader(ch.data))
		if err != nil {
			t.Fatalf("%s icon invalid PNG: %v", ch.name, err)
		}
		if img.Bounds().Dx() != ch.size || img.Bounds().Dy() != ch.size {
			t.Fatalf("%s icon expected %dx%d, got %v", ch.name, ch.size, ch.size, img.Bounds())
		}
	}
	tray, _ := TrayIconPNG()
	if _, err := png.Decode(bytes.NewReader(tray)); err != nil {
		t.Fatalf("tray icon invalid PNG: %v", err)
	}
}

type stubProvider struct {
	id     string
	name   string
	result *source.SearchResult
	err    error
}

func (p *stubProvider) ID() string                     { return p.id }
func (p *stubProvider) Name() string                   { return p.name }
func (p *stubProvider) Capabilities() source.Capability { return source.CapSearch }
func (p *stubProvider) Search(_ context.Context, _ source.SearchRequest) (*source.SearchResult, error) {
	return p.result, p.err
}
func (p *stubProvider) ResolveItem(context.Context, source.SourceRef) (*source.MediaItem, error) {
	return nil, errors.New("not implemented")
}
func (p *stubProvider) ResolveCollection(context.Context, source.SourceRef) (*source.CollectionBundle, error) {
	return nil, errors.New("not implemented")
}
func (p *stubProvider) GetTimelineEvidence(context.Context, source.SourceRef) (*source.TimelineEvidence, error) {
	return nil, errors.New("not implemented")
}
func (p *stubProvider) GetStreamInfo(context.Context, source.SourceRef, source.StreamOption) (*source.StreamInfo, error) {
	return nil, errors.New("not implemented")
}

func TestSearchRoutingAndErrors(t *testing.T) {
	dir := t.TempDir()
	store, err := sqlite.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer store.Close()

	// Seed one local track.
	_ = store.UpsertCollection(context.Background(), &domain.Collection{ID: "c1", SourceID: "bilibili", ExternalID: "BV1xx", Title: "Col"})
	_ = store.UpsertMediaAsset(context.Background(), &domain.MediaAsset{ID: "a1", CollectionID: "c1", SourceID: "bilibili", ExternalID: "BV1xx", Title: "Asset"})
	_ = store.UpsertTrack(context.Background(), &domain.Track{ID: "t1", AssetID: "a1", CollectionID: "c1", Title: "晴天", Artist: "周杰伦", DurationMS: 269000})

	reg := source.NewRegistry()
	reg.Register(&stubProvider{
		id:   "bilibili",
		name: "Bilibili",
		result: &source.SearchResult{
			Items:   []source.SearchItem{{SourceID: "bilibili", ExternalID: "BV123", Title: "晴天 Live", Author: "UP"}},
			HasMore: true,
		},
	})
	reg.Register(&stubProvider{
		id:   "youtube",
		name: "YouTube",
		err:  errors.New("v_voucher risk challenge"),
	})

	rt := &app.Runtime{
		Store:       store,
		Registry:    reg,
		UserDataDir: dir,
	}
	ctrl := New(rt, "")
	defer ctrl.Close()

	// 1. Local search.
	items, _, err := ctrl.execSearch("local", "晴天", 1)
	if err != nil || len(items) != 1 || !items[0].IsLocal || items[0].Title != "晴天" {
		t.Fatalf("unexpected local search result: len=%d err=%v items=%+v", len(items), err, items)
	}

	// 2. Bilibili search.
	items, hasMore, err := ctrl.execSearch("bilibili", "晴天", 1)
	if err != nil || len(items) != 1 || items[0].IsLocal || !hasMore || items[0].Remote.ExternalID != "BV123" {
		t.Fatalf("unexpected bilibili search result: len=%d hasMore=%v err=%v", len(items), hasMore, err)
	}

	// 3. YouTube error must propagate clearly, never silent empty list!
	_, _, err = ctrl.execSearch("youtube", "晴天", 1)
	if err == nil || err.Error() != "v_voucher risk challenge" {
		t.Fatalf("expected surfaced error, got %v", err)
	}

	// 4. Unknown source returns error.
	if _, _, err := ctrl.execSearch("missing", "q", 1); err == nil {
		t.Fatalf("expected error for missing source")
	}
}

func TestOverlayHooksAndQueueTransitions(t *testing.T) {
	dir := t.TempDir()
	ctrl := New(&app.Runtime{UserDataDir: dir}, "")
	defer ctrl.Close()

	var lyricsShown, lyricsHidden, miniShown, lockedVal bool
	ctrl.SetOverlayHooks(OverlayHooks{
		ShowLyrics:      func() { lyricsShown = true },
		HideLyrics:      func() { lyricsHidden = true },
		ShowMini:        func() { miniShown = true },
		SetLyricsLocked: func(v bool) { lockedVal = v },
	})

	if !ctrl.ToggleDesktopLyrics() || !lyricsShown {
		t.Fatalf("expected lyrics overlay shown")
	}
	if ctrl.ToggleDesktopLyrics() || !lyricsHidden {
		t.Fatalf("expected lyrics overlay hidden")
	}
	if !ctrl.ToggleMiniPlayer() || !miniShown {
		t.Fatalf("expected mini overlay shown")
	}
	ctrl.SetLyricsLocked(true)
	if !lockedVal || !ctrl.LyricsLocked.Peek() {
		t.Fatalf("expected lyrics locked")
	}

	// Queue removal adjusts queueIdx properly.
	ctrl.mu.Lock()
	ctrl.queue = []TrackRef{{ID: "a"}, {ID: "b"}, {ID: "c"}}
	ctrl.queueIdx = 2
	ctrl.mu.Unlock()
	ctrl.RemoveFromQueue(0)
	if ctrl.QueueIndex.Peek() != 1 || len(ctrl.Queue.Peek()) != 2 {
		t.Fatalf("expected idx=1 len=2 after removing before current, got idx=%d len=%d", ctrl.QueueIndex.Peek(), len(ctrl.Queue.Peek()))
	}

	// Play mode cycling.
	ctrl.SetPlayMode(PlayModeSequence)
	ctrl.CyclePlayMode()
	if ctrl.PlayMode.Peek() != PlayModeShuffle {
		t.Fatalf("expected shuffle, got %s", ctrl.PlayMode.Peek())
	}
	ctrl.CyclePlayMode()
	if ctrl.PlayMode.Peek() != PlayModeRepeat {
		t.Fatalf("expected repeat, got %s", ctrl.PlayMode.Peek())
	}
	ctrl.CyclePlayMode()
	if ctrl.PlayMode.Peek() != PlayModeSequence {
		t.Fatalf("expected sequence, got %s", ctrl.PlayMode.Peek())
	}
}

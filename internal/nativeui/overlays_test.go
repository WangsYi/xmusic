//go:build !xmusic_remote

package nativeui

import (
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"xmusic/internal/nativeapp"
)

func newTestOverlayController(t *testing.T) *nativeapp.Controller {
	t.Helper()
	ctrl := nativeapp.New(nil, "")
	ctrl.SetPostFunc(func(fn func()) { fn() })
	t.Cleanup(func() { ctrl.Close() })

	tr1 := nativeapp.TrackRef{
		ID:         "trk-1",
		Title:      "晴天",
		Artist:     "周杰伦",
		Album:      "叶惠美",
		DurationMS: 269000,
		IsStarred:  true,
	}
	tr2 := nativeapp.TrackRef{
		ID:         "trk-2",
		Title:      "稻香",
		Artist:     "周杰伦",
		Album:      "魔杰座",
		DurationMS: 223000,
	}
	tr3 := nativeapp.TrackRef{
		ID:         "trk-3",
		Title:      "江南",
		Artist:     "林俊杰",
		Album:      "第二天堂",
		DurationMS: 268000,
	}
	ctrl.CurrentTrack.Set(tr1)
	ctrl.Queue.Set([]nativeapp.TrackRef{tr1, tr2, tr3})
	ctrl.QueueIndex.Set(0)
	ctrl.IsPlaying.Set(true)
	ctrl.DurationMS.Set(269000)
	ctrl.PositionMS.Set(64000)
	ctrl.LyricLines.Set([]nativeapp.LyricLine{
		{TimeMS: 0, Text: "故事的小黄花", Trans: "The little yellow flower in the story"},
		{TimeMS: 3500, Text: "从出生那年就飘着", Trans: "Floating since the year I was born"},
		{TimeMS: 7200, Text: "童年的荡秋千", Trans: "The swing set of childhood"},
		{TimeMS: 11000, Text: "随记忆一直晃到现在", Trans: "Still swaying in memory until today"},
	})
	ctrl.ActiveLineIdx.Set(1)
	ctrl.LineProgress.Set(0.58)
	ctrl.AmbientColors.Set(nativeapp.AmbientPalette{
		{225, 29, 72},
		{56, 189, 248},
	})
	ctrl.AudioLevels.Set(nativeapp.AudioLevels{RMS: 0.45, Peak: 0.72, Bass: 0.60, Mid: 0.48, High: 0.35})
	return ctrl
}

func assertCornerTransparent(t *testing.T, label string, img interface{ RGBAAt(x, y int) color.RGBA }) {
	t.Helper()
	px := img.RGBAAt(1, 1)
	if px.A != 0 {
		t.Fatalf("%s: expected transparent outer corner pixel (alpha=0), got RGBA=%+v", label, px)
	}
}

func TestDesktopLyricsNormalLockedHoverAndThemes(t *testing.T) {
	ctrl := newTestOverlayController(t)

	// Normal unlocked state
	tt := ui.NewTester(BuildDesktopLyricsView(ctrl), OverlayLyricsWidth, OverlayLyricsHeight)
	tt.Frame()
	if u := tt.Untracked(); len(u) != 0 {
		t.Fatalf("desktop lyrics normal: expected 0 untracked reads, got %v", u)
	}
	assertCornerTransparent(t, "desktop lyrics normal", tt.Image())

	// Hover toolbar state
	ttHover := ui.NewTester(buildDesktopLyricsView(ctrl, true), OverlayLyricsWidth, OverlayLyricsHeight)
	ttHover.Frame()
	if u := ttHover.Untracked(); len(u) != 0 {
		t.Fatalf("desktop lyrics hover: expected 0 untracked reads, got %v", u)
	}
	assertCornerTransparent(t, "desktop lyrics hover", ttHover.Image())

	// Locked state hides all chrome even if hovered
	ctrl.LyricsLocked.Set(true)
	ttLocked := ui.NewTester(buildDesktopLyricsView(ctrl, true), OverlayLyricsWidth, OverlayLyricsHeight)
	ttLocked.Frame()
	if u := ttLocked.Untracked(); len(u) != 0 {
		t.Fatalf("desktop lyrics locked: expected 0 untracked reads, got %v", u)
	}
	assertCornerTransparent(t, "desktop lyrics locked", ttLocked.Image())
	ctrl.LyricsLocked.Set(false)

	// All 5 color themes + backdrop + left align
	themes := []string{"rose", "amber", "cyan", "snow", "emerald"}
	for _, th := range themes {
		p := nativeapp.DefaultLyricsPrefs()
		p.Theme = th
		p.Backdrop = th == "snow"
		if th == "cyan" {
			p.Align = "left"
		}
		ctrl.LyricsPrefs.Set(p)
		img := ui.Render(BuildDesktopLyricsView(ctrl), OverlayLyricsWidth, OverlayLyricsHeight, 1)
		if img == nil || img.Bounds().Dx() != OverlayLyricsWidth || img.Bounds().Dy() != OverlayLyricsHeight {
			t.Fatalf("theme %s: unexpected render bounds %v", th, img.Bounds())
		}
		assertCornerTransparent(t, "desktop lyrics theme "+th, img)
	}

	// Fallback "歌曲名 — 歌手" when no lyric lines exist
	ctrl.LyricLines.Set(nil)
	ctrl.ActiveLineIdx.Set(-1)
	ttFallback := ui.NewTester(BuildDesktopLyricsView(ctrl), OverlayLyricsWidth, OverlayLyricsHeight)
	ttFallback.Frame()
	if u := ttFallback.Untracked(); len(u) != 0 {
		t.Fatalf("desktop lyrics fallback: expected 0 untracked reads, got %v", u)
	}
	assertCornerTransparent(t, "desktop lyrics fallback", ttFallback.Image())
}

func TestMiniPlayerCompactAndExpandedTabs(t *testing.T) {
	ctrl := newTestOverlayController(t)

	// Compact 360x112
	ctrl.MiniExpanded.Set(false)
	ttCompact := ui.NewTester(BuildMiniPlayerView(ctrl), OverlayMiniWidth, OverlayMiniCompactHeight)
	ttCompact.Frame()
	if u := ttCompact.Untracked(); len(u) != 0 {
		t.Fatalf("mini compact: expected 0 untracked reads, got %v", u)
	}
	assertCornerTransparent(t, "mini compact", ttCompact.Image())

	// Expanded 360x360 - Lyrics tab
	ctrl.MiniExpanded.Set(true)
	ttLyrics := ui.NewTester(buildMiniPlayerView(ctrl, ovMiniTabLyrics), OverlayMiniWidth, OverlayMiniExpandedHeight)
	ttLyrics.Frame()
	if u := ttLyrics.Untracked(); len(u) != 0 {
		t.Fatalf("mini expanded lyrics: expected 0 untracked reads, got %v", u)
	}
	assertCornerTransparent(t, "mini expanded lyrics", ttLyrics.Image())

	// Expanded 360x360 - Queue tab
	ttQueue := ui.NewTester(buildMiniPlayerView(ctrl, ovMiniTabQueue), OverlayMiniWidth, OverlayMiniExpandedHeight)
	ttQueue.Frame()
	if u := ttQueue.Untracked(); len(u) != 0 {
		t.Fatalf("mini expanded queue: expected 0 untracked reads, got %v", u)
	}
	assertCornerTransparent(t, "mini expanded queue", ttQueue.Image())

	// Render sanity
	img := ui.Render(BuildMiniPlayerView(ctrl), OverlayMiniWidth, OverlayMiniExpandedHeight, 1)
	if img == nil || img.Bounds().Dx() != OverlayMiniWidth || img.Bounds().Dy() != OverlayMiniExpandedHeight {
		t.Fatalf("mini render: unexpected bounds %v", img.Bounds())
	}
	assertCornerTransparent(t, "mini render expanded", img)
}

func TestMinimalStripRendersCleanly(t *testing.T) {
	ctrl := newTestOverlayController(t)
	tt := ui.NewTester(BuildMinimalStripView(ctrl), OverlayStripWidth, OverlayStripHeight)
	tt.Frame()
	if u := tt.Untracked(); len(u) != 0 {
		t.Fatalf("minimal strip: expected 0 untracked reads, got %v", u)
	}
	assertCornerTransparent(t, "minimal strip", tt.Image())
	allText := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(allText, "晴天") || !strings.Contains(allText, "从出生那年就飘着") {
		t.Fatalf("expected title and live lyric in minimal strip, got: %s", allText)
	}
	if outDir := os.Getenv("XMUSIC_STRIP_PREVIEW"); outDir != "" {
		_ = os.MkdirAll(outDir, 0o755)
		if f, err := os.Create(filepath.Join(outDir, "strip_preview.png")); err == nil {
			_ = png.Encode(f, tt.Image())
			_ = f.Close()
		}
	}
}

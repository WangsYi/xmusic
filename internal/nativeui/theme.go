package nativeui

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"xmusic/internal/nativeapp"
)

// Obsidian studio palette — high-contrast commercial dark desktop aesthetic.
var (
	colBase        = style.Hex("#0c0c0f")
	colSidebar     = style.Hex("#101014")
	colElevated    = style.Hex("#141418")
	colCard        = style.Hex("#18181f")
	colCardHover   = style.Hex("#20202a")
	colInput       = style.RGBA(255, 255, 255, 0.055)
	colInputHover  = style.RGBA(255, 255, 255, 0.085)
	colInputFocus  = style.RGBA(255, 255, 255, 0.11)
	colGlass       = style.RGBA(16, 16, 22, 0.90)
	colGlassStrong = style.RGBA(20, 20, 27, 0.95)
	colOverlayDim  = style.RGBA(6, 6, 9, 0.68)

	colBorder       = style.RGBA(255, 255, 255, 0.075)
	colBorderStrong = style.RGBA(255, 255, 255, 0.14)

	colRose       = style.Hex("#FA2D48")
	colRoseHover  = style.Hex("#FF4059")
	colRosePress  = style.Hex("#DF213B")
	colRoseSoft   = style.RGBA(250, 45, 72, 0.16)
	colRoseBorder = style.RGBA(250, 45, 72, 0.42)

	colTextPrimary   = style.Hex("#F5F5F7")
	colTextSecondary = style.Hex("#A1A1AA")
	colTextMuted     = style.Hex("#6E6E78")
	colWhite         = style.Hex("#FFFFFF")

	colEmerald     = style.Hex("#34D399")
	colEmeraldSoft = style.RGBA(52, 211, 153, 0.15)
	colAmber       = style.Hex("#FBBF24")
	colAmberSoft   = style.RGBA(251, 191, 36, 0.15)
	colCyan        = style.Hex("#22D3EE")
	colCyanSoft    = style.RGBA(34, 211, 238, 0.15)
	colSnow        = style.Hex("#F8FAFC")
	colDangerSoft  = style.RGBA(250, 45, 72, 0.14)

	colRowHover  = style.RGBA(255, 255, 255, 0.05)
	colRowActive = style.RGBA(250, 45, 72, 0.12)
	colHoverSoft = style.RGBA(255, 255, 255, 0.07)
	colPressSoft = style.RGBA(255, 255, 255, 0.12)
)

// Reusable micro-interaction transitions.
var (
	trFast = &ui.Transition{
		Animation: ui.Animation{Duration: 130 * time.Millisecond, Ease: ui.EaseOut},
		Colors:    true,
		Opacity:   true,
		Pose:      true,
	}
	trInteractive = &ui.Transition{
		Animation: ui.Animation{Duration: 170 * time.Millisecond, Ease: ui.EaseOut},
		Colors:    true,
		Opacity:   true,
		Pose:      true,
		Shadow:    true,
	}
	trSpring = &ui.Transition{
		Animation: ui.Animation{Spring: ui.SpringOptions{Duration: 260 * time.Millisecond, Bounce: 0.16}},
		Colors:    true,
		Opacity:   true,
		Pose:      true,
		Shadow:    true,
	}
	trPanel = &ui.Transition{
		Animation: ui.Animation{Duration: 240 * time.Millisecond, Ease: ui.EaseOut},
		Opacity:   true,
		Pose:      true,
		Colors:    true,
	}
	trDrawer = &ui.Transition{
		Animation: ui.Animation{Spring: ui.SpringOptions{Duration: 300 * time.Millisecond, Bounce: 0.08}},
		Opacity:   true,
		Pose:      true,
	}
	trPageEnter = &ui.Transition{
		Animation: ui.Animation{Duration: 220 * time.Millisecond, Ease: ui.EaseOut},
		Opacity:   true,
		Pose:      true,
	}
	trBackdrop = &ui.Transition{
		Animation: ui.Animation{Duration: 180 * time.Millisecond, Ease: ui.EaseOut},
		Opacity:   true,
	}
)

// Shared package-level gradients so style comparisons stay zero-alloc.
var (
	gradBrand = ui.LinearGradient{
		From:  style.Hex("#FF4F68"),
		To:    style.Hex("#E11D48"),
		Angle: 135,
		Oklab: true,
	}
	gradCoverPlaceholder = ui.LinearGradient{
		From:  style.Hex("#262235"),
		To:    style.Hex("#14141C"),
		Angle: 145,
		Oklab: true,
	}
	gradVinylDisc = ui.ConicGradient{
		Angle: 18,
		Stops: []ui.GradientStop{
			{Color: style.Hex("#0F0F12"), At: 0.00},
			{Color: style.Hex("#2A2A32"), At: 0.11},
			{Color: style.Hex("#0B0B0E"), At: 0.23},
			{Color: style.Hex("#1B1B22"), At: 0.36},
			{Color: style.Hex("#0E0E12"), At: 0.50},
			{Color: style.Hex("#2E2E38"), At: 0.62},
			{Color: style.Hex("#0B0B0E"), At: 0.74},
			{Color: style.Hex("#1D1D24"), At: 0.87},
			{Color: style.Hex("#0F0F12"), At: 1.00},
		},
	}
	gradLyricFade = ui.LinearGradient{
		Angle: 180,
		Stops: []ui.GradientStop{
			{Color: style.Transparent, At: 0.0},
			{Color: colWhite, At: 0.14},
			{Color: colWhite, At: 0.86},
			{Color: style.Transparent, At: 1.0},
		},
	}
	gradRoseFill = ui.LinearGradient{
		From:  style.Hex("#FF4B64"),
		To:    style.Hex("#FA2D48"),
		Angle: 90,
		Oklab: true,
	}
)

// ApplyStudioTheme configures the dark Obsidian design tokens on the window context.
func ApplyStudioTheme(c *ui.Context) {
	if c == nil {
		return
	}
	t := ui.DarkTheme()
	t.Dark = true
	t.Background = colBase
	t.Surface = colCard
	t.SurfaceHover = colCardHover
	t.SurfacePressed = style.Hex("#282834")
	t.Border = colBorder
	t.Text = colTextPrimary
	t.TextMuted = colTextSecondary
	t.Accent = colRose
	t.AccentHover = colRoseHover
	t.AccentPressed = colRosePress
	t.AccentText = colWhite
	t.Danger = colRose
	t.Warning = colAmber
	t.Success = colEmerald
	t.Selection = style.RGBA(250, 45, 72, 0.30)
	t.Focus = colRoseBorder
	t.FocusRingWidth = 1.5
	t.FocusRingOffset = 1
	t.Scrollbar = style.RGBA(255, 255, 255, 0.16)
	t.ScrollbarWidth = 6
	c.SetTheme(t)
}

func ambientColor(p nativeapp.AmbientPalette, idx int, alpha float32) style.Color {
	if idx < 0 || idx > 1 {
		idx = 0
	}
	c := p[idx]
	return style.RGBA(c[0], c[1], c[2], alpha)
}

func makeAmbientHeroGradient(p nativeapp.AmbientPalette) ui.LinearGradient {
	return ui.LinearGradient{
		Angle: 135,
		Oklab: true,
		Stops: []ui.GradientStop{
			{Color: ambientColor(p, 0, 0.36), At: 0.0},
			{Color: ambientColor(p, 1, 0.22), At: 0.52},
			{Color: style.RGBA(14, 14, 19, 0.92), At: 1.0},
		},
	}
}

func makeAmbientStageGradient(p nativeapp.AmbientPalette) ui.LinearGradient {
	return ui.LinearGradient{
		Angle: 155,
		Oklab: true,
		Stops: []ui.GradientStop{
			{Color: ambientColor(p, 0, 0.44).Over(colBase), At: 0.0},
			{Color: ambientColor(p, 1, 0.32).Over(colBase), At: 0.48},
			{Color: style.Hex("#09090C"), At: 1.0},
		},
	}
}

func formatDuration(ms int64) string {
	if ms <= 0 {
		return "0:00"
	}
	sec := ms / 1000
	m := sec / 60
	s := sec % 60
	if m >= 60 {
		h := m / 60
		m = m % 60
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}

func formatPlayCount(n int64) string {
	if n <= 0 {
		return ""
	}
	if n >= 100_000_000 {
		return fmt.Sprintf("%.1f亿", float64(n)/100_000_000)
	}
	if n >= 10_000 {
		return fmt.Sprintf("%.1f万", float64(n)/10_000)
	}
	return fmt.Sprintf("%d", n)
}

func sourceShortLabel(id string) string {
	switch strings.ToLower(strings.TrimSpace(id)) {
	case "", "local":
		return "曲库"
	case "bilibili", "bili":
		return "Bilibili"
	case "youtube", "yt":
		return "YouTube"
	case "netease":
		return "网易云"
	case "qq":
		return "QQ音乐"
	case "douyin":
		return "抖音"
	case "apple":
		return "Apple"
	default:
		return id
	}
}

func platformFilterLabel(p string) string {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "all", "":
		return "全部"
	case "netease":
		return "网易云"
	case "qq":
		return "QQ音乐"
	case "douyin":
		return "抖音"
	case "apple":
		return "Apple Music"
	case "bilibili", "bili":
		return "B站"
	default:
		return p
	}
}

func roamModeLabel(m nativeapp.RoamMode) string {
	switch m {
	case nativeapp.RoamFamiliar:
		return "熟悉"
	case nativeapp.RoamExplore:
		return "探索"
	case nativeapp.RoamScene:
		return "场景"
	case nativeapp.RoamHeart:
		return "心动"
	default:
		return "默认"
	}
}

func lyricsThemeAccent(theme string) style.Color {
	switch strings.ToLower(strings.TrimSpace(theme)) {
	case "amber":
		return colAmber
	case "cyan":
		return colCyan
	case "snow":
		return colSnow
	case "emerald":
		return colEmerald
	default:
		return colRose
	}
}

// BrandMark renders the crisp XMusic rounded-square gradient app logo.
func BrandMark(size float32) ui.Element {
	return ui.Box().Style(
		style.Width(size),
		style.Height(size),
		style.Radius(size*0.26),
		style.Shrink(0),
		ui.GradientFill(gradBrand),
		style.Shadow(style.BoxShadow{X: 0, Y: 4, Blur: 12, Color: style.RGBA(250, 45, 72, 0.35)}),
	).Draw(func(p *ui.Painter, r ui.Rect) {
		paintIcon(p, "music", ui.Rect{
			X: r.X + r.W*0.22,
			Y: r.Y + r.H*0.22,
			W: r.W * 0.56,
			H: r.H * 0.56,
		}, colWhite)
	})
}

// VectorIcon draws a crisp geometric vector icon using ui.Painter (zero emojis).
func VectorIcon(name string, size float32, col style.Color) ui.Element {
	return ui.Box().Style(
		style.Width(size),
		style.Height(size),
		style.Shrink(0),
	).Draw(func(p *ui.Painter, r ui.Rect) {
		paintIcon(p, name, r, col)
	})
}

// DynamicVectorIcon draws a vector icon whose name and color update reactively.
func DynamicVectorIcon(size float32, spec func() (string, style.Color)) ui.Element {
	return ui.Box().Style(
		style.Width(size),
		style.Height(size),
		style.Shrink(0),
	).Draw(func(p *ui.Painter, r ui.Rect) {
		name, col := spec()
		paintIcon(p, name, r, col)
	})
}

// strokeSeg renders an arbitrary (including diagonal) line segment using ui.Path.
// Note: Painter.Line only draws axis-aligned rectangles, so strokeSeg must be used for icons/tonearms.
func strokeSeg(p *ui.Painter, x0, y0, x1, y1, width float32, c style.Color) {
	var seg ui.Path
	seg.MoveTo(x0, y0).LineTo(x1, y1)
	p.StrokePath(&seg, width, c)
}

// paintIcon renders crisp 24×24-normalized stroke/fill vector icons.
func paintIcon(p *ui.Painter, name string, r ui.Rect, col style.Color) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	sc := min(r.W, r.H) / 24.0
	ox := r.X + (r.W-24*sc)/2
	oy := r.Y + (r.H-24*sc)/2
	px := func(x float32) float32 { return ox + x*sc }
	py := func(y float32) float32 { return oy + y*sc }
	sw := max(1.35, 1.85*sc)

	var path ui.Path
	switch name {
	case "play":
		path.MoveTo(px(7), py(4.5)).LineTo(px(19.5), py(12)).LineTo(px(7), py(19.5)).Close()
		p.FillPath(&path, col)
	case "pause":
		p.Fill(ui.Rect{X: px(6.5), Y: py(4.5), W: 4.2 * sc, H: 15 * sc}, col, 1.2*sc)
		p.Fill(ui.Rect{X: px(13.3), Y: py(4.5), W: 4.2 * sc, H: 15 * sc}, col, 1.2*sc)
	case "prev":
		p.Fill(ui.Rect{X: px(5.2), Y: py(5.5), W: 2.3 * sc, H: 13 * sc}, col, 1*sc)
		path.MoveTo(px(18.5), py(5.5)).LineTo(px(8.5), py(12)).LineTo(px(18.5), py(18.5)).Close()
		p.FillPath(&path, col)
	case "next":
		p.Fill(ui.Rect{X: px(16.5), Y: py(5.5), W: 2.3 * sc, H: 13 * sc}, col, 1*sc)
		path.MoveTo(px(5.5), py(5.5)).LineTo(px(15.5), py(12)).LineTo(px(5.5), py(18.5)).Close()
		p.FillPath(&path, col)
	case "stop":
		p.Fill(ui.Rect{X: px(6), Y: py(6), W: 12 * sc, H: 12 * sc}, col, 2.2*sc)
	case "music":
		// Beamed eighth notes.
		path.Circle(px(8.2), py(17.2), 2.8*sc)
		path.Circle(px(16.8), py(15.4), 2.8*sc)
		p.FillPath(&path, col)
		strokeSeg(p, px(10.5), py(16.8), px(10.5), py(6.8), sw*1.15, col)
		strokeSeg(p, px(19.1), py(15.0), px(19.1), py(5.0), sw*1.15, col)
		strokeSeg(p, px(10.5), py(6.8), px(19.1), py(5.0), sw*1.45, col)
	case "heart":
		path.MoveTo(px(12), py(20))
		path.QuadTo(px(4), py(14.6), px(4), py(9.2))
		path.QuadTo(px(4), py(5), px(8.2), py(5))
		path.QuadTo(px(10.8), py(5), px(12), py(7.2))
		path.QuadTo(px(13.2), py(5), px(15.8), py(5))
		path.QuadTo(px(20), py(5), px(20), py(9.2))
		path.QuadTo(px(20), py(14.6), px(12), py(20))
		path.Close()
		p.StrokePath(&path, sw, col)
	case "heart_fill":
		path.MoveTo(px(12), py(20))
		path.QuadTo(px(4), py(14.6), px(4), py(9.2))
		path.QuadTo(px(4), py(5), px(8.2), py(5))
		path.QuadTo(px(10.8), py(5), px(12), py(7.2))
		path.QuadTo(px(13.2), py(5), px(15.8), py(5))
		path.QuadTo(px(20), py(5), px(20), py(9.2))
		path.QuadTo(px(20), py(14.6), px(12), py(20))
		path.Close()
		p.FillPath(&path, col)
	case "dislike":
		path.Circle(px(12), py(12), 8.5*sc)
		p.StrokePath(&path, sw, col)
		strokeSeg(p, px(6.5), py(6.5), px(17.5), py(17.5), sw, col)
	case "roam", "compass":
		path.Circle(px(12), py(12), 8.5*sc)
		p.StrokePath(&path, sw, col)
		var needle ui.Path
		needle.MoveTo(px(15.8), py(8.2)).LineTo(px(13.2), py(13.2)).LineTo(px(8.2), py(15.8)).LineTo(px(10.8), py(10.8)).Close()
		p.FillPath(&needle, col)
	case "chart":
		p.Fill(ui.Rect{X: px(4.5), Y: py(12.5), W: 3.4 * sc, H: 7.0 * sc}, col, 1*sc)
		p.Fill(ui.Rect{X: px(10.3), Y: py(5.5), W: 3.4 * sc, H: 14.0 * sc}, col, 1*sc)
		p.Fill(ui.Rect{X: px(16.1), Y: py(9.5), W: 3.4 * sc, H: 10.0 * sc}, col, 1*sc)
	case "library":
		strokeSeg(p, px(5), py(6), px(5), py(19), sw*1.1, col)
		strokeSeg(p, px(10), py(5), px(10), py(19), sw*1.1, col)
		strokeSeg(p, px(14.8), py(6.5), px(19.2), py(18.5), sw*1.1, col)
		strokeSeg(p, px(3.5), py(19.2), px(20.5), py(19.2), sw*0.9, col)
	case "playlist":
		strokeSeg(p, px(4), py(7), px(14), py(7), sw, col)
		strokeSeg(p, px(4), py(12), px(14), py(12), sw, col)
		strokeSeg(p, px(4), py(17), px(10), py(17), sw, col)
		strokeSeg(p, px(17), py(10), px(17), py(18), sw, col)
		path.Circle(px(15.2), py(18), 2.1*sc)
		p.FillPath(&path, col)
	case "queue":
		strokeSeg(p, px(4), py(7), px(20), py(7), sw, col)
		strokeSeg(p, px(4), py(12), px(16), py(12), sw, col)
		strokeSeg(p, px(4), py(17), px(12), py(17), sw, col)
		var tri ui.Path
		tri.MoveTo(px(16.2), py(14.5)).LineTo(px(20.5), py(17)).LineTo(px(16.2), py(19.5)).Close()
		p.FillPath(&tri, col)
	case "search":
		path.Circle(px(10.8), py(10.8), 6.2*sc)
		p.StrokePath(&path, sw, col)
		strokeSeg(p, px(15.5), py(15.5), px(20), py(20), sw*1.15, col)
	case "settings":
		path.Circle(px(12), py(12), 3.3*sc)
		p.StrokePath(&path, sw, col)
		var outer ui.Path
		outer.Circle(px(12), py(12), 7.2*sc)
		p.StrokePath(&outer, sw, col)
		for i := 0; i < 8; i++ {
			a := float64(i) * math.Pi / 4
			strokeSeg(p,
				px(12+float32(math.Cos(a))*7.2), py(12+float32(math.Sin(a))*7.2),
				px(12+float32(math.Cos(a))*9.6), py(12+float32(math.Sin(a))*9.6),
				sw*1.1, col,
			)
		}
	case "shuffle":
		strokeSeg(p, px(4), py(7), px(8.5), py(7), sw, col)
		strokeSeg(p, px(8.5), py(7), px(15.5), py(17), sw, col)
		strokeSeg(p, px(15.5), py(17), px(20), py(17), sw, col)
		strokeSeg(p, px(4), py(17), px(8.5), py(17), sw, col)
		strokeSeg(p, px(8.5), py(17), px(15.5), py(7), sw, col)
		strokeSeg(p, px(15.5), py(7), px(20), py(7), sw, col)
		strokeSeg(p, px(17.5), py(4.8), px(20), py(7), sw, col)
		strokeSeg(p, px(17.5), py(9.2), px(20), py(7), sw, col)
		strokeSeg(p, px(17.5), py(14.8), px(20), py(17), sw, col)
		strokeSeg(p, px(17.5), py(19.2), px(20), py(17), sw, col)
	case "repeat":
		p.Border(ui.Rect{X: px(4.5), Y: py(6.5), W: 15 * sc, H: 11 * sc}, col, sw, 4*sc)
		strokeSeg(p, px(16.5), py(4.3), px(19.2), py(6.5), sw, col)
		strokeSeg(p, px(16.5), py(8.7), px(19.2), py(6.5), sw, col)
		p.Fill(ui.Rect{X: px(10.8), Y: py(9.4), W: 2.4 * sc, H: 5.2 * sc}, col, 0.8*sc)
	case "sequence":
		strokeSeg(p, px(4), py(8), px(19), py(8), sw, col)
		strokeSeg(p, px(16), py(5.2), px(19.4), py(8), sw, col)
		strokeSeg(p, px(16), py(10.8), px(19.4), py(8), sw, col)
		strokeSeg(p, px(20), py(16), px(5), py(16), sw, col)
		strokeSeg(p, px(8), py(13.2), px(4.6), py(16), sw, col)
		strokeSeg(p, px(8), py(18.8), px(4.6), py(16), sw, col)
	case "volume":
		path.MoveTo(px(4), py(9.5)).LineTo(px(8), py(9.5)).LineTo(px(12.5), py(5.5)).LineTo(px(12.5), py(18.5)).LineTo(px(8), py(14.5)).LineTo(px(4), py(14.5)).Close()
		p.FillPath(&path, col)
		var wave1, wave2 ui.Path
		wave1.MoveTo(px(15.5), py(9.2)).QuadTo(px(17.8), py(12), px(15.5), py(14.8))
		wave2.MoveTo(px(18.2), py(6.5)).QuadTo(px(21.8), py(12), px(18.2), py(17.5))
		p.StrokePath(&wave1, sw, col)
		p.StrokePath(&wave2, sw, col)
	case "volume_mute":
		path.MoveTo(px(4), py(9.5)).LineTo(px(8), py(9.5)).LineTo(px(12.5), py(5.5)).LineTo(px(12.5), py(18.5)).LineTo(px(8), py(14.5)).LineTo(px(4), py(14.5)).Close()
		p.FillPath(&path, col)
		strokeSeg(p, px(15.5), py(9.2), px(20.2), py(14.8), sw, col)
		strokeSeg(p, px(20.2), py(9.2), px(15.5), py(14.8), sw, col)
	case "plus":
		strokeSeg(p, px(12), py(5), px(12), py(19), sw, col)
		strokeSeg(p, px(5), py(12), px(19), py(12), sw, col)
	case "minus":
		strokeSeg(p, px(5.5), py(12), px(18.5), py(12), sw, col)
	case "x":
		strokeSeg(p, px(6), py(6), px(18), py(18), sw, col)
		strokeSeg(p, px(18), py(6), px(6), py(18), sw, col)
	case "check":
		strokeSeg(p, px(5), py(12.5), px(9.8), py(17.3), sw*1.1, col)
		strokeSeg(p, px(9.8), py(17.3), px(19), py(6.8), sw*1.1, col)
	case "refresh":
		var arc ui.Path
		arc.MoveTo(px(18.5), py(9.5)).QuadTo(px(15.5), py(4), px(9.2), py(5.5))
		arc.QuadTo(px(4.2), py(7.2), px(4.5), py(12.8))
		arc.QuadTo(px(5), py(18.5), px(11.5), py(19.2))
		arc.QuadTo(px(16.8), py(19.5), px(19), py(14.8))
		p.StrokePath(&arc, sw, col)
		strokeSeg(p, px(15.2), py(9.5), px(19.2), py(9.8), sw, col)
		strokeSeg(p, px(19.2), py(9.8), px(19.2), py(5.8), sw, col)
	case "download":
		strokeSeg(p, px(12), py(4.5), px(12), py(15), sw, col)
		strokeSeg(p, px(7.5), py(10.8), px(12), py(15.3), sw, col)
		strokeSeg(p, px(16.5), py(10.8), px(12), py(15.3), sw, col)
		strokeSeg(p, px(5), py(19), px(19), py(19), sw, col)
	case "trash":
		strokeSeg(p, px(4.5), py(7), px(19.5), py(7), sw, col)
		strokeSeg(p, px(9), py(4.5), px(15), py(4.5), sw, col)
		p.Border(ui.Rect{X: px(6.5), Y: py(7), W: 11 * sc, H: 12.5 * sc}, col, sw, 1.8*sc)
		strokeSeg(p, px(10), py(10.5), px(10), py(16), sw*0.9, col)
		strokeSeg(p, px(14), py(10.5), px(14), py(16), sw*0.9, col)
	case "pin":
		strokeSeg(p, px(12), py(14.5), px(12), py(20.5), sw, col)
		path.MoveTo(px(8), py(5)).LineTo(px(16), py(5)).LineTo(px(15), py(10)).LineTo(px(18), py(14.5)).LineTo(px(6), py(14.5)).LineTo(px(9), py(10)).Close()
		p.StrokePath(&path, sw, col)
	case "disc":
		path.Circle(px(12), py(12), 8.5*sc)
		p.StrokePath(&path, sw, col)
		var inner ui.Path
		inner.Circle(px(12), py(12), 2.8*sc)
		p.StrokePath(&inner, sw, col)
	case "strip":
		p.Border(ui.Rect{X: px(3), Y: py(8), W: 18 * sc, H: 8 * sc}, col, sw, 4*sc)
		p.Fill(ui.Rect{X: px(6), Y: py(11), W: 5 * sc, H: 2 * sc}, col, 1*sc)
		p.Fill(ui.Rect{X: px(12.5), Y: py(11), W: 5.5 * sc, H: 2 * sc}, col, 1*sc)
	case "mini":
		p.Border(ui.Rect{X: px(3.5), Y: py(4.8), W: 17 * sc, H: 14.4 * sc}, col, sw, 2.5*sc)
		p.Fill(ui.Rect{X: px(11.5), Y: py(11.2), W: 6.5 * sc, H: 5.5 * sc}, col, 1.2*sc)
	case "chevron_down":
		strokeSeg(p, px(6), py(9), px(12), py(15), sw, col)
		strokeSeg(p, px(12), py(15), px(18), py(9), sw, col)
	case "chevron_up":
		strokeSeg(p, px(6), py(15), px(12), py(9), sw, col)
		strokeSeg(p, px(12), py(9), px(18), py(15), sw, col)
	case "chevron_left":
		strokeSeg(p, px(15), py(6), px(9), py(12), sw, col)
		strokeSeg(p, px(9), py(12), px(15), py(18), sw, col)
	case "chevron_right":
		strokeSeg(p, px(9), py(6), px(15), py(12), sw, col)
		strokeSeg(p, px(15), py(12), px(9), py(18), sw, col)
	case "maximize":
		p.Border(ui.Rect{X: px(5.5), Y: py(5.5), W: 13 * sc, H: 13 * sc}, col, sw, 1.5*sc)
	case "restore":
		p.Border(ui.Rect{X: px(4.5), Y: py(7.5), W: 11 * sc, H: 11 * sc}, col, sw, 1.2*sc)
		strokeSeg(p, px(8), py(7.5), px(8), py(4.5), sw, col)
		strokeSeg(p, px(8), py(4.5), px(19.5), py(4.5), sw, col)
		strokeSeg(p, px(19.5), py(4.5), px(19.5), py(16), sw, col)
		strokeSeg(p, px(19.5), py(16), px(15.5), py(16), sw, col)
	case "sparkles":
		path.MoveTo(px(12), py(3.5)).LineTo(px(14.2), py(9.8)).LineTo(px(20.5), py(12)).LineTo(px(14.2), py(14.2)).LineTo(px(12), py(20.5)).LineTo(px(9.8), py(14.2)).LineTo(px(3.5), py(12)).LineTo(px(9.8), py(9.8)).Close()
		p.FillPath(&path, col)
	case "globe":
		path.Circle(px(12), py(12), 8.5*sc)
		p.StrokePath(&path, sw, col)
		strokeSeg(p, px(3.8), py(12), px(20.2), py(12), sw*0.9, col)
		var mer ui.Path
		mer.MoveTo(px(12), py(3.5)).QuadTo(px(16.5), py(12), px(12), py(20.5)).QuadTo(px(7.5), py(12), px(12), py(3.5))
		p.StrokePath(&mer, sw*0.9, col)
	case "alert":
		path.MoveTo(px(12), py(4)).LineTo(px(20.5), py(19)).LineTo(px(3.5), py(19)).Close()
		p.StrokePath(&path, sw, col)
		strokeSeg(p, px(12), py(9.5), px(12), py(14), sw, col)
		p.Fill(ui.Rect{X: px(11.1), Y: py(15.8), W: 1.8 * sc, H: 1.8 * sc}, col, 1*sc)
	case "command":
		p.Border(ui.Rect{X: px(5), Y: py(5), W: 4.5 * sc, H: 4.5 * sc}, col, sw, 2*sc)
		p.Border(ui.Rect{X: px(14.5), Y: py(5), W: 4.5 * sc, H: 4.5 * sc}, col, sw, 2*sc)
		p.Border(ui.Rect{X: px(5), Y: py(14.5), W: 4.5 * sc, H: 4.5 * sc}, col, sw, 2*sc)
		p.Border(ui.Rect{X: px(14.5), Y: py(14.5), W: 4.5 * sc, H: 4.5 * sc}, col, sw, 2*sc)
		p.Border(ui.Rect{X: px(9.5), Y: py(9.5), W: 5 * sc, H: 5 * sc}, col, sw, 0.5*sc)
	case "sliders":
		strokeSeg(p, px(4), py(7), px(20), py(7), sw, col)
		strokeSeg(p, px(4), py(12), px(20), py(12), sw, col)
		strokeSeg(p, px(4), py(17), px(20), py(17), sw, col)
		p.Fill(ui.Rect{X: px(8), Y: py(5), W: 3 * sc, H: 4 * sc}, col, 1.5*sc)
		p.Fill(ui.Rect{X: px(14), Y: py(10), W: 3 * sc, H: 4 * sc}, col, 1.5*sc)
		p.Fill(ui.Rect{X: px(6), Y: py(15), W: 3 * sc, H: 4 * sc}, col, 1.5*sc)
	case "swap":
		strokeSeg(p, px(5), py(9), px(19), py(9), sw, col)
		strokeSeg(p, px(15.5), py(5.8), px(19), py(9), sw, col)
		strokeSeg(p, px(19), py(15), px(5), py(15), sw, col)
		strokeSeg(p, px(8.5), py(18.2), px(5), py(15), sw, col)
	case "clock":
		path.Circle(px(12), py(12), 8.5*sc)
		p.StrokePath(&path, sw, col)
		strokeSeg(p, px(12), py(7.2), px(12), py(12.2), sw, col)
		strokeSeg(p, px(12), py(12.2), px(15.8), py(14.5), sw, col)
	case "wifi":
		var w1, w2 ui.Path
		w1.MoveTo(px(4.5), py(10)).QuadTo(px(12), py(3.5), px(19.5), py(10))
		w2.MoveTo(px(7.8), py(13.5)).QuadTo(px(12), py(9.2), px(16.2), py(13.5))
		p.StrokePath(&w1, sw, col)
		p.StrokePath(&w2, sw, col)
		p.Fill(ui.Rect{X: px(10.6), Y: py(16.2), W: 2.8 * sc, H: 2.8 * sc}, col, 1.4*sc)
	case "info":
		path.Circle(px(12), py(12), 8.5*sc)
		p.StrokePath(&path, sw, col)
		p.Fill(ui.Rect{X: px(11.1), Y: py(7), W: 1.8 * sc, H: 1.8 * sc}, col, 0.9*sc)
		strokeSeg(p, px(12), py(11), px(12), py(16.8), sw, col)
	default:
		path.Circle(px(12), py(12), 4*sc)
		p.FillPath(&path, col)
	}
}

// IconButton creates a sleek hoverable circular/rounded icon button.
func IconButton(icon string, btnSize, iconSize float32, tip string, active func() bool, onClick func()) ui.Element {
	el := ui.Box().Style(
		style.Width(btnSize),
		style.Height(btnSize),
		style.Radius(btnSize*0.5),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Shrink(0),
		style.Cursor(style.CursorPointer),
		ui.Animate(trSpring),
		style.Dynamic(func() style.Attr {
			if active != nil && active() {
				return style.Background(colRoseSoft)
			}
			return style.Background(style.Transparent)
		}),
		style.Hover(style.Background(colHoverSoft), style.Scale(1.08)),
		style.Pressed(style.Background(colPressSoft), style.Scale(0.90)),
	)
	if tip != "" {
		el.Tooltip(tip)
	}
	if onClick != nil {
		el.OnClick(onClick)
	}
	el.Children(func() {
		DynamicVectorIcon(iconSize, func() (string, style.Color) {
			if active != nil && active() {
				return icon, colRose
			}
			return icon, colTextSecondary
		})
	})
	return el
}

// PillButton creates a compact rounded filter/mode pill with active rose accent.
func PillButton(label string, active func() bool, onClick func()) ui.Element {
	el := ui.Box().Style(
		style.Padding(5, 13),
		style.Radius(999),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Shrink(0),
		style.Cursor(style.CursorPointer),
		style.BorderWidth(1),
		ui.Animate(trSpring),
		style.Dynamic(func() style.Attr {
			if active != nil && active() {
				return style.Of(
					style.Background(colRoseSoft),
					style.BorderColor(colRoseBorder),
				)
			}
			return style.Of(
				style.Background(style.RGBA(255, 255, 255, 0.04)),
				style.BorderColor(colBorder),
			)
		}),
		style.Hover(style.Background(style.RGBA(255, 255, 255, 0.09)), style.Scale(1.03)),
		style.Pressed(style.Scale(0.95)),
	)
	if onClick != nil {
		el.OnClick(onClick)
	}
	el.Children(func() {
		ui.Text(label).Style(
			style.FontSize(12),
			style.FontWeight(style.Medium),
			style.NoWrap(true),
			style.Dynamic(func() style.Attr {
				if active != nil && active() {
					return style.TextColor(style.Hex("#FF7B8E"))
				}
				return style.TextColor(colTextSecondary)
			}),
		)
	})
	return el
}

// ActionButton renders a sleek primary rose or subtle secondary button with optional vector icon.
func ActionButton(label, icon string, primary bool, onClick func()) ui.Element {
	bg := style.RGBA(255, 255, 255, 0.065)
	bgHover := style.RGBA(255, 255, 255, 0.115)
	fg := colTextPrimary
	border := colBorder
	if primary {
		bg = colRose
		bgHover = colRoseHover
		fg = colWhite
		border = style.Transparent
	}
	el := ui.Row().Style(
		style.Gap(6),
		style.Padding(7, 15),
		style.Radius(999),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Shrink(0),
		style.Cursor(style.CursorPointer),
		style.Background(bg),
		style.BorderWidth(1),
		style.BorderColor(border),
		ui.Animate(trSpring),
		style.Hover(style.Background(bgHover), style.Scale(1.03)),
		style.Pressed(style.Scale(0.95)),
	)
	if primary {
		el.Style(style.Shadow(style.BoxShadow{X: 0, Y: 4, Blur: 14, Color: style.RGBA(250, 45, 72, 0.30)}))
	}
	if onClick != nil {
		el.OnClick(onClick)
	}
	el.Children(func() {
		if icon != "" {
			VectorIcon(icon, 14, fg)
		}
		ui.Text(label).Style(
			style.FontSize(12.5),
			style.FontWeight(style.Semibold),
			style.TextColor(fg),
			style.NoWrap(true),
		)
	})
	return el
}

// CoverArt renders rounded cover artwork from CoverCache (reactively updated via CoverTick)
// with a rich dark studio placeholder gradient while loading or missing.
func CoverArt(ctrl *nativeapp.Controller, url string, size, radius float32) ui.Element {
	return CoverArtDynamic(ctrl, func() string { return url }, size, radius)
}

// CoverArtDynamic renders cover art whose URL comes from a reactive getter.
func CoverArtDynamic(ctrl *nativeapp.Controller, urlFn func() string, size, radius float32) ui.Element {
	return ui.Box().Style(
		style.Width(size),
		style.Height(size),
		style.Radius(radius),
		style.Overflow(style.Clip),
		style.Shrink(0),
		style.BorderWidth(1),
		style.BorderColor(style.RGBA(255, 255, 255, 0.08)),
		ui.GradientFill(gradCoverPlaceholder),
	).Children(func() {
		ui.Dynamic(func() {
			var bmp *ui.Bitmap
			if ctrl != nil {
				_ = ctrl.CoverTick.Get()
				u := urlFn()
				if u != "" {
					bmp = ctrl.CoverBitmap(u)
				}
			}
			if bmp != nil {
				ui.Image(bmp).Fit(ui.Cover).Style(
					style.Size(style.Fill, style.Fill),
				)
				return
			}
			// Stylish minimal placeholder glyph.
			ui.Box().Style(
				style.Size(style.Fill, style.Fill),
				style.Align(style.Center),
				style.Justify(style.Center),
			).Children(func() {
				VectorIcon("music", max(16, size*0.36), style.RGBA(255, 255, 255, 0.22))
			})
		})
	})
}

// EqualizerBars draws 3 smooth animated equalizer bars while isPlaying() is true.
// When paused, p.AnimationFrame() is NOT called — 0% idle CPU.
func EqualizerBars(isPlaying func() bool, col style.Color, height float32) ui.Element {
	return ui.Box().Style(
		style.Width(14),
		style.Height(height),
		style.Shrink(0),
	).Draw(func(p *ui.Painter, r ui.Rect) {
		playing := isPlaying != nil && isPlaying()
		barW := float32(2.6)
		gap := float32(2.4)
		totalW := barW*3 + gap*2
		startX := r.X + (r.W-totalW)/2
		if !playing {
			for i := 0; i < 3; i++ {
				h := height * 0.26
				if i == 1 {
					h = height * 0.42
				}
				p.Fill(ui.Rect{
					X: startX + float32(i)*(barW+gap),
					Y: r.Y + r.H - h,
					W: barW,
					H: h,
				}, col.Alpha(0.75), 1.3)
			}
			return
		}
		t := float64(p.Now().UnixMilli()) / 1000.0
		phases := [3]float64{0.0, 1.9, 3.6}
		speeds := [3]float64{7.4, 9.2, 6.3}
		for i := 0; i < 3; i++ {
			v := 0.28 + 0.68*(0.5+0.5*math.Sin(t*speeds[i]+phases[i]))
			h := max(3, float32(v)*r.H)
			p.Fill(ui.Rect{
				X: startX + float32(i)*(barW+gap),
				Y: r.Y + r.H - h,
				W: barW,
				H: h,
			}, col, 1.3)
		}
		p.AnimationFrame()
	})
}

// AudioReactiveBars renders a sleek 3-band PCM meter (Bass, Mid, High) driven by ctrl.AudioLevels.
// Uses zero CPU when paused.
func AudioReactiveBars(ctrl *nativeapp.Controller, height float32) ui.Element {
	return ui.Box().Style(
		style.Width(22),
		style.Height(height),
		style.Shrink(0),
	).Tooltip("实时音频频谱").Draw(func(p *ui.Painter, r ui.Rect) {
		playing := ctrl != nil && ctrl.IsPlaying.Get()
		var lv nativeapp.AudioLevels
		if ctrl != nil {
			lv = ctrl.AudioLevels.Get()
		}
		bands := [3]float32{lv.Bass, lv.Mid, lv.High}
		barW := float32(3.4)
		gap := float32(3.0)
		totalW := barW*3 + gap*2
		startX := r.X + (r.W-totalW)/2
		cols := [3]style.Color{
			style.Hex("#FA2D48"),
			style.Hex("#FF6479"),
			style.Hex("#FFA0AE"),
		}
		for i := 0; i < 3; i++ {
			v := float32(0.16)
			if playing {
				raw := bands[i]
				if raw < 0.08 {
					// Subtle breathing baseline when silent / PCM not yet arrived.
					raw = 0.22 + 0.12*float32(i%2)
				}
				v = min(1.0, max(0.18, raw*1.45))
			}
			h := max(3.5, v*r.H)
			c := cols[i]
			if !playing {
				c = style.RGBA(255, 255, 255, 0.22)
			}
			p.Fill(ui.Rect{
				X: startX + float32(i)*(barW+gap),
				Y: r.Y + r.H - h,
				W: barW,
				H: h,
			}, c, 1.7)
		}
	})
}

// SectionHeading renders a crisp section title and optional muted subtitle.
func SectionHeading(title, subtitle string) ui.Element {
	return ui.Column().Style(style.Gap(2)).Children(func() {
		ui.Text(title).Style(
			style.FontSize(18),
			style.FontWeight(style.Bold),
			style.TextColor(colTextPrimary),
			style.LetterSpacing(-0.2),
		)
		if subtitle != "" {
			ui.Text(subtitle).Style(
				style.FontSize(12),
				style.TextColor(colTextMuted),
			)
		}
	})
}

// EmptyState displays a refined centered empty/hint card.
func EmptyState(icon, title, subtitle, actionLabel string, onAction func()) ui.Element {
	return ui.Column().Style(
		style.Width(style.Fill),
		style.Padding(48, 24),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Gap(12),
	).Children(func() {
		ui.Box().Style(
			style.Size(52, 52),
			style.Radius(26),
			style.Background(style.RGBA(255, 255, 255, 0.04)),
			style.BorderWidth(1),
			style.BorderColor(colBorder),
			style.Align(style.Center),
			style.Justify(style.Center),
		).Children(func() {
			VectorIcon(icon, 24, colTextMuted)
		})
		ui.Text(title).Style(
			style.FontSize(15),
			style.FontWeight(style.Semibold),
			style.TextColor(colTextPrimary),
		)
		if subtitle != "" {
			ui.Text(subtitle).Style(
				style.FontSize(12.5),
				style.TextColor(colTextMuted),
				style.TextAlign(style.Center),
			)
		}
		if actionLabel != "" && onAction != nil {
			ui.Box().Style(style.Padding(6, 0, 0, 0)).Children(func() {
				ActionButton(actionLabel, "", false, onAction)
			})
		}
	})
}

// SourceBadge draws a tiny translucent platform badge pill.
func SourceBadge(sourceID string) ui.Element {
	label := sourceShortLabel(sourceID)
	bg := style.RGBA(255, 255, 255, 0.07)
	fg := colTextSecondary
	switch strings.ToLower(sourceID) {
	case "bilibili", "bili":
		bg = style.RGBA(34, 211, 238, 0.14)
		fg = colCyan
	case "youtube", "yt":
		bg = style.RGBA(250, 45, 72, 0.15)
		fg = style.Hex("#FF7B8E")
	}
	return ui.Box().Style(
		style.Padding(2, 6),
		style.Radius(4),
		style.Background(bg),
		style.Shrink(0),
	).Children(func() {
		ui.Text(label).Style(
			style.FontSize(10),
			style.FontWeight(style.Semibold),
			style.TextColor(fg),
			style.NoWrap(true),
		)
	})
}

// ShowTrackContextMenu returns a Menu builder for right-clicking any track row.
func TrackContextMenu(ctrl *nativeapp.Controller, tr nativeapp.TrackRef, extra func(m *ui.Menu)) func(m *ui.Menu) {
	return func(m *ui.Menu) {
		m.Item("立即播放").OnClick(func() { ctrl.PlayTrack(tr) })
		starLabel := "红心收藏"
		if tr.IsStarred {
			starLabel = "取消红心"
		}
		m.Item(starLabel).OnClick(func() { ctrl.ToggleStar(tr.ID) })
		pls := ctrl.Playlists.Peek()
		if len(pls) > 0 && !tr.IsCatalog {
			m.Submenu("添加到歌单", func(sub *ui.Menu) {
				for _, pl := range pls {
					if pl.Kind == "smart" {
						continue
					}
					pid := pl.ID
					sub.Item(pl.Name).OnClick(func() { ctrl.AddTrackToPlaylist(pid, tr.ID) })
				}
			})
		}
		m.Separator()
		if !tr.IsCatalog {
			m.Item("离线缓存").OnClick(func() { ctrl.CacheTrack(tr.ID) })
			m.Item("交换歌手 / 歌名").OnClick(func() { ctrl.SwapArtistTitle(tr.ID) })
			pinLabel := "置顶曲目"
			if tr.IsPinned {
				pinLabel = "取消置顶"
			}
			m.Item(pinLabel).OnClick(func() { ctrl.TogglePin(tr.ID) })
		}
		m.Item("复制歌名与歌手").OnClick(func() {
			text := tr.Title
			if tr.Artist != "" {
				text += " - " + tr.Artist
			}
			ui.Current().WriteClipboard(text)
		})
		if extra != nil {
			m.Separator()
			extra(m)
		}
		m.Separator()
		m.Item("不再推荐此类").Danger().OnClick(func() { ctrl.ToggleDislike(tr.ID) })
	}
}

// ToastOverlay displays transient bottom-center floating notifications above the player bar.
func ToastOverlay(ctrl *nativeapp.Controller) ui.Element {
	return ui.Box().Style(
		style.Position(style.Absolute),
		style.Left(0),
		style.Right(0),
		style.Bottom(98),
		style.ZIndex(90),
		style.Align(style.Center),
		style.Justify(style.Center),
	).Children(func() {
		ui.Show(func() bool {
			return ctrl.Toast.Get().Text != ""
		}, func() {
			ui.Row().Style(
				style.Gap(8),
				style.Padding(9, 16),
				style.Radius(999),
				style.Align(style.Center),
				style.BorderWidth(1),
				style.Shadow(style.BoxShadow{X: 0, Y: 10, Blur: 28, Color: style.RGBA(0, 0, 0, 0.55)}),
				ui.Animate(trSpring),
				style.Enter(style.Y(14), style.Opacity(0), style.Scale(0.94)),
				style.Exit(style.Y(10), style.Opacity(0), style.Scale(0.96)),
				style.Dynamic(func() style.Attr {
					t := ctrl.Toast.Get()
					if t.IsError {
						return style.Of(
							style.Background(style.RGBA(42, 16, 22, 0.96)),
							style.BorderColor(colRoseBorder),
						)
					}
					return style.Of(
						style.Background(colGlassStrong),
						style.BorderColor(colBorderStrong),
					)
				}),
			).Children(func() {
				DynamicVectorIcon(14, func() (string, style.Color) {
					if ctrl.Toast.Get().IsError {
						return "alert", colRose
					}
					return "check", colEmerald
				})
				ui.Text(func() string {
					return ctrl.Toast.Get().Text
				}).Style(
					style.FontSize(12.5),
					style.FontWeight(style.Medium),
					style.TextColor(colTextPrimary),
					style.NoWrap(true),
				)
			})
		})
	})
}

// InteractiveScrubBar builds a smooth click-and-drag seek bar with rose gradient fill.
func InteractiveScrubBar(ctrl *nativeapp.Controller, barHeight float32) ui.Element {
	hovering := ui.NewSignal(false)
	dragging := ui.NewSignal(false)
	dragFrac := ui.NewSignal(0.0)
	var barWidth float32

	return ui.Box().Style(
		style.Width(style.Fill),
		style.Height(max(barHeight, 16)),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Cursor(style.CursorPointer),
	).OnHover(func(in bool) {
		hovering.Set(in)
	}).OnPointer(func(ev ui.PointerEvent) {
		if barWidth <= 0 {
			return
		}
		frac := float64(ev.X / barWidth)
		if frac < 0 {
			frac = 0
		} else if frac > 1 {
			frac = 1
		}
		switch ev.Kind {
		case ui.PointerPress:
			dragging.Set(true)
			dragFrac.Set(frac)
		case ui.PointerMove:
			if dragging.Peek() {
				dragFrac.Set(frac)
			}
		case ui.PointerRelease:
			if dragging.Peek() {
				dragging.Set(false)
				dur := ctrl.DurationMS.Peek()
				if dur > 0 {
					ctrl.Seek(int64(frac * float64(dur)))
				}
			}
		case ui.PointerCancel:
			dragging.Set(false)
		}
	}).Draw(func(p *ui.Painter, r ui.Rect) {
		barWidth = r.W
		var frac float32
		if dragging.Get() {
			frac = float32(dragFrac.Get())
		} else {
			dur := ctrl.DurationMS.Get()
			pos := ctrl.PositionMS.Get()
			if dur > 0 {
				frac = float32(pos) / float32(dur)
			}
		}
		if frac < 0 {
			frac = 0
		} else if frac > 1 {
			frac = 1
		}
		active := hovering.Get() || dragging.Get()
		th := float32(3.2)
		if active {
			th = 5.0
		}
		ty := r.Y + (r.H-th)/2
		track := ui.Rect{X: r.X, Y: ty, W: r.W, H: th}
		p.Fill(track, style.RGBA(255, 255, 255, 0.14), th/2)
		fillW := r.W * frac
		if fillW > 0 {
			p.FillGradient(ui.Rect{X: r.X, Y: ty, W: fillW, H: th}, gradRoseFill, th/2)
		}
		if active {
			knobR := float32(6.0)
			if dragging.Get() {
				knobR = 7.0
			}
			kx := r.X + fillW
			p.Shadow(ui.Rect{X: kx - knobR, Y: r.Y + r.H/2 - knobR, W: knobR * 2, H: knobR * 2}, knobR, 0, 1, 6, 0, style.RGBA(0, 0, 0, 0.45))
			p.Fill(ui.Rect{X: kx - knobR, Y: r.Y + r.H/2 - knobR, W: knobR * 2, H: knobR * 2}, colWhite, knobR)
		}
	})
}

// TrackRowView renders a consistent commercial track row inside lists/shelves.
func TrackRowView(ctrl *nativeapp.Controller, idx int, tr nativeapp.TrackRef, showCover bool, onPlay func(), extraMenu func(m *ui.Menu)) ui.Element {
	return TrackRowViewDynamic(ctrl, func() int { return idx }, tr, showCover, onPlay, extraMenu)
}

// TrackRowViewDynamic renders a track row whose display index is tracked reactively (ideal for ui.List).
func TrackRowViewDynamic(ctrl *nativeapp.Controller, idxFn func() int, tr nativeapp.TrackRef, showCover bool, onPlay func(), extraMenu func(m *ui.Menu)) ui.Element {
	isCurrent := func() bool {
		cur := ctrl.CurrentTrack.Get()
		return cur.ID != "" && cur.ID == tr.ID
	}
	isCurPlaying := func() bool {
		return isCurrent() && ctrl.IsPlaying.Get()
	}

	row := ui.Row().Style(
		style.Width(style.Fill),
		style.Height(56),
		style.Padding(0, 14),
		style.Gap(12),
		style.Align(style.Center),
		style.Radius(10),
		style.Cursor(style.CursorPointer),
		ui.Animate(trFast),
		style.Dynamic(func() style.Attr {
			if isCurrent() {
				return style.Background(colRowActive)
			}
			return style.Background(style.Transparent)
		}),
		style.Hover(style.Background(colRowHover)),
	)
	if onPlay != nil {
		row.OnClick(onPlay)
	}
	row.ContextMenu(TrackContextMenu(ctrl, tr, extraMenu))

	row.Children(func() {
		// Index or live animated equalizer.
		ui.Box().Style(
			style.Width(28),
			style.Align(style.Center),
			style.Justify(style.Center),
			style.Shrink(0),
		).Children(func() {
			ui.Show(isCurrent, func() {
				EqualizerBars(isCurPlaying, colRose, 14)
			}, func() {
				ui.Text(func() string {
					return fmt.Sprintf("%02d", idxFn()+1)
				}).Style(
					style.FontSize(12),
					style.FontWeight(style.Semibold),
					style.Dynamic(func() style.Attr {
						switch idxFn() {
						case 0:
							return style.TextColor(colRose)
						case 1:
							return style.TextColor(colAmber)
						case 2:
							return style.TextColor(colCyan)
						default:
							return style.TextColor(colTextMuted)
						}
					}),
				)
			})
		})

		if showCover {
			CoverArt(ctrl, tr.CoverURL, 38, 7)
		}

		// Title + Artist
		ui.Column().Style(
			style.Grow(1),
			style.MinWidth(0),
			style.Gap(2),
		).Children(func() {
			ui.Row().Style(style.Gap(6), style.Align(style.Center), style.MinWidth(0)).Children(func() {
				ui.Text(tr.Title).Style(
					style.FontSize(13.5),
					style.FontWeight(style.Medium),
					style.NoWrap(true),
					style.Ellipsis("…"),
					style.Dynamic(func() style.Attr {
						if isCurrent() {
							return style.TextColor(style.Hex("#FF6E82"))
						}
						return style.TextColor(colTextPrimary)
					}),
				)
				if tr.Cached {
					ui.Box().Style(
						style.Padding(1, 5),
						style.Radius(3),
						style.Background(colEmeraldSoft),
						style.Shrink(0),
					).Children(func() {
						ui.Text("缓存").Style(style.FontSize(9.5), style.FontWeight(style.Semibold), style.TextColor(colEmerald))
					})
				}
				if tr.PrimarySourceID != "" && tr.PrimarySourceID != "local" {
					SourceBadge(tr.PrimarySourceID)
				}
			})
			sub := tr.Artist
			if tr.Album != "" {
				if sub != "" {
					sub += " · " + tr.Album
				} else {
					sub = tr.Album
				}
			}
			if sub == "" {
				sub = "未知艺术家"
			}
			ui.Text(sub).Style(
				style.FontSize(11.5),
				style.TextColor(colTextMuted),
				style.NoWrap(true),
				style.Ellipsis("…"),
			)
		})

		// Heart button
		ui.Box().Style(
			style.Size(28, 28),
			style.Radius(14),
			style.Align(style.Center),
			style.Justify(style.Center),
			style.Shrink(0),
			ui.Animate(trSpring),
			style.Hover(style.Background(colHoverSoft), style.Scale(1.14)),
			style.Pressed(style.Scale(0.88)),
		).OnClick(func() {
			ctrl.ToggleStar(tr.ID)
		}).Children(func() {
			if tr.IsStarred {
				VectorIcon("heart_fill", 14, colRose)
			} else {
				VectorIcon("heart", 14, colTextMuted)
			}
		})

		// Duration
		ui.Text(formatDuration(tr.DurationMS)).Style(
			style.Width(44),
			style.TextAlign(style.End),
			style.FontSize(12),
			style.TextColor(colTextMuted),
			style.Shrink(0),
		)
	})
	return row
}

package nativeui

import (
	"fmt"
	"math"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"xmusic/internal/nativeapp"
)

const (
	OverlayLyricsWidth  = 780
	OverlayLyricsHeight = 160
)

type ovLyricsTheme struct {
	id     string
	label  string
	base   s.Color // unfilled text color
	fill   s.Color // karaoke sweep foreground color
	stroke s.Color // crisp outline color for legibility on any wallpaper
	shadow s.Color // soft drop shadow under text glyphs
	glow   s.Color // subtle halo on sung portion
	swatch s.Color // dot color in toolbar
	accent s.Color // active pill/underline highlight
}

var ovLyricsThemes = []ovLyricsTheme{
	{
		id:     "rose",
		label:  "玫瑰红",
		base:   s.RGBA(245, 245, 247, 0.90),
		fill:   s.Hex("#FF4D6A"),
		stroke: s.RGBA(12, 12, 16, 0.88),
		shadow: s.RGBA(0, 0, 0, 0.72),
		glow:   s.RGBA(250, 45, 72, 0.52),
		swatch: s.Hex("#FA2D48"),
		accent: s.Hex("#FF647C"),
	},
	{
		id:     "amber",
		label:  "琥珀金",
		base:   s.RGBA(252, 248, 238, 0.90),
		fill:   s.Hex("#FFB833"),
		stroke: s.RGBA(18, 12, 4, 0.88),
		shadow: s.RGBA(0, 0, 0, 0.72),
		glow:   s.RGBA(245, 158, 11, 0.50),
		swatch: s.Hex("#F59E0B"),
		accent: s.Hex("#FCD34D"),
	},
	{
		id:     "cyan",
		label:  "冰湖青",
		base:   s.RGBA(240, 250, 255, 0.90),
		fill:   s.Hex("#38D9F5"),
		stroke: s.RGBA(6, 16, 24, 0.88),
		shadow: s.RGBA(0, 0, 0, 0.72),
		glow:   s.RGBA(34, 211, 238, 0.48),
		swatch: s.Hex("#06B6D4"),
		accent: s.Hex("#67E8F9"),
	},
	{
		id:     "snow",
		label:  "霜雪白",
		base:   s.RGBA(212, 216, 224, 0.72),
		fill:   s.Hex("#FFFFFF"),
		stroke: s.RGBA(10, 10, 14, 0.92),
		shadow: s.RGBA(0, 0, 0, 0.78),
		glow:   s.RGBA(255, 255, 255, 0.46),
		swatch: s.Hex("#F5F5F7"),
		accent: s.Hex("#E4E4E7"),
	},
	{
		id:     "emerald",
		label:  "翡翠绿",
		base:   s.RGBA(236, 253, 245, 0.90),
		fill:   s.Hex("#34D399"),
		stroke: s.RGBA(4, 20, 14, 0.88),
		shadow: s.RGBA(0, 0, 0, 0.72),
		glow:   s.RGBA(16, 185, 129, 0.50),
		swatch: s.Hex("#10B981"),
		accent: s.Hex("#6EE7B7"),
	},
}

func ovResolveLyricsTheme(id string) ovLyricsTheme {
	key := strings.ToLower(strings.TrimSpace(id))
	for _, t := range ovLyricsThemes {
		if t.id == key {
			return t
		}
	}
	return ovLyricsThemes[0]
}

// BuildDesktopLyricsView returns a pure-Go transparent Desktop Lyrics overlay view (780x160).
func BuildDesktopLyricsView(ctrl *nativeapp.Controller) func() {
	return buildDesktopLyricsView(ctrl, false)
}

func buildDesktopLyricsView(ctrl *nativeapp.Controller, forceHover bool) func() {
	return func() {
		c := ui.Current()
		c.Root().Style(s.Background(s.Transparent))

		hovered := ui.NewSignal(forceHover)
		showToolbar := ui.NewMemo(func() bool {
			if ctrl.LyricsLocked.Get() {
				return false
			}
			return forceHover || hovered.Get()
		})

		primaryText := ui.NewMemo(func() string {
			lines := ctrl.LyricLines.Get()
			idx := ctrl.ActiveLineIdx.Get()
			if idx >= 0 && idx < len(lines) {
				if txt := strings.TrimSpace(lines[idx].Text); txt != "" {
					return txt
				}
			}
			tr := ctrl.CurrentTrack.Get()
			if strings.TrimSpace(tr.Title) != "" {
				if strings.TrimSpace(tr.Artist) != "" {
					return tr.Title + " — " + tr.Artist
				}
				return tr.Title
			}
			return "XMusic · 暂无播放"
		})

		secondaryText := ui.NewMemo(func() string {
			prefs := ctrl.LyricsPrefs.Get()
			lines := ctrl.LyricLines.Get()
			idx := ctrl.ActiveLineIdx.Get()
			if len(lines) == 0 || idx < 0 || idx >= len(lines) {
				return ""
			}
			if prefs.ShowTranslation {
				if tr := strings.TrimSpace(lines[idx].Trans); tr != "" {
					return tr
				}
			}
			if prefs.DualLine {
				if next := idx + 1; next < len(lines) {
					return strings.TrimSpace(lines[next].Text)
				}
			}
			return ""
		})

		sweepProgress := ui.NewMemo(func() float64 {
			lines := ctrl.LyricLines.Get()
			idx := ctrl.ActiveLineIdx.Get()
			if len(lines) == 0 || idx < 0 || idx >= len(lines) {
				return 0
			}
			p := ctrl.LineProgress.Get()
			if p < 0 {
				return 0
			}
			if p > 1 {
				return 1
			}
			return p
		})

		root := ui.Box().Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Background(s.Transparent),
			s.Direction(s.Vertical),
			s.Justify(s.Start),
			s.Align(s.Stretch),
			s.Padding(8, 18, 10, 18),
			s.Gap(10), // generous clearance between hover toolbar and lyrics
		).OnHover(func(in bool) {
			if !forceHover {
				hovered.Set(in)
			}
		})

		root.Children(func() {
			// Fixed-height toolbar slot so lyrics never jump vertically on hover.
			ui.Box().Style(
				s.Width(s.Fill),
				s.Height(36),
				s.Direction(s.Horizontal),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Background(s.Transparent),
			).Children(func() {
				ui.Show(showToolbar, func() {
					ovBuildLyricsToolbar(ctrl)
				})
			})

			// Draggable lyric stage (transparent outer box, optional frosted pill backdrop).
			stage := ui.Box().Style(
				s.Width(s.Fill),
				s.Grow(1),
				s.MinWidth(0),
				s.Direction(s.Vertical),
				s.Justify(s.Center),
				s.Background(s.Transparent),
				s.Align(func() s.Alignment {
					if ctrl.LyricsPrefs.Get().Align == "left" {
						return s.Start
					}
					return s.Center
				}),
			)
			stage.DragWindow()

			stage.Children(func() {
				card := ui.Box().Style(
					s.MaxWidth(s.Fill),
					s.Direction(s.Vertical),
					s.Gap(4),
					s.Align(func() s.Alignment {
						if ctrl.LyricsPrefs.Get().Align == "left" {
							return s.Start
						}
						return s.Center
					}),
					s.Opacity(func() float32 {
						return float32(ctrl.LyricsPrefs.Get().Opacity)
					}),
					s.Dynamic(func() s.Attr {
						if ctrl.LyricsPrefs.Get().Backdrop {
							return s.Of(
								s.Background(s.RGBA(12, 12, 16, 0.72)),
								s.Radius(14),
								s.BorderWidth(1),
								s.BorderColor(s.RGBA(255, 255, 255, 0.14)),
								s.Padding(8, 22, 10, 22),
							)
						}
						return s.Of(
							s.Background(s.Transparent),
							s.Padding(2, 6, 2, 6),
						)
					}),
				)
				card.DragWindow()

				card.Children(func() {
					// Primary karaoke line: stacked base outline + ClipInset foreground sweep.
					ui.Box().Style(
						s.MaxWidth(s.Fill),
						s.Direction(s.Stacked),
						s.Justify(func() s.Alignment {
							if ctrl.LyricsPrefs.Get().Align == "left" {
								return s.Start
							}
							return s.Center
						}),
						s.Align(s.Center),
					).Children(func() {
						// Base (unfilled) lyric text with crisp stroke + drop shadow.
						ui.Text(primaryText).Style(
							s.NoWrap(true),
							s.Ellipsis("…"),
							s.FontWeight(s.Bold),
							s.LetterSpacing(0.4),
							s.FontSize(func() float32 {
								return float32(ctrl.LyricsPrefs.Get().FontSize)
							}),
							s.TextAlign(func() s.Alignment {
								if ctrl.LyricsPrefs.Get().Align == "left" {
									return s.Start
								}
								return s.Center
							}),
							s.TextColor(func() s.Color {
								return ovResolveLyricsTheme(ctrl.LyricsPrefs.Get().Theme).base
							}),
							s.Dynamic(func() s.Attr {
								th := ovResolveLyricsTheme(ctrl.LyricsPrefs.Get().Theme)
								return s.Of(
									ui.TextStroke(2.4, th.stroke),
									ui.TextShadow(0, 2, 6, th.shadow),
								)
							}),
						)

						// Foreground karaoke sweep layer clipped strictly to progress percentage.
						ui.Box().Style(
							s.Background(s.Transparent),
							s.ClipInset(func() s.Inset {
								p := sweepProgress.Get()
								if p <= 0 {
									return s.Inset{Right: 100, Percent: true}
								}
								if p >= 1 {
									return s.Inset{Right: 0.001, Percent: true}
								}
								return s.Inset{Right: float32((1.0 - p) * 100.0), Percent: true}
							}),
						).Children(func() {
							ui.Text(primaryText).Style(
								s.NoWrap(true),
								s.Ellipsis("…"),
								s.FontWeight(s.Bold),
								s.LetterSpacing(0.4),
								s.FontSize(func() float32 {
									return float32(ctrl.LyricsPrefs.Get().FontSize)
								}),
								s.TextAlign(func() s.Alignment {
									if ctrl.LyricsPrefs.Get().Align == "left" {
										return s.Start
									}
									return s.Center
								}),
								s.TextColor(func() s.Color {
									return ovResolveLyricsTheme(ctrl.LyricsPrefs.Get().Theme).fill
								}),
								s.Dynamic(func() s.Attr {
									th := ovResolveLyricsTheme(ctrl.LyricsPrefs.Get().Theme)
									return s.Of(
										ui.TextStroke(1.6, th.stroke),
										ui.TextShadow(0, 1, 8, th.glow),
									)
								}),
							)
						})
					})

					// Secondary line (translation or next lyric line when dual-line enabled).
					hasSecondary := ui.NewMemo(func() bool {
						return secondaryText.Get() != ""
					})
					ui.Show(hasSecondary, func() {
						ui.Text(secondaryText).Style(
							s.NoWrap(true),
							s.Ellipsis("…"),
							s.FontWeight(s.Medium),
							s.FontSize(func() float32 {
								fs := float32(ctrl.LyricsPrefs.Get().FontSize)
								return float32(math.Max(12, math.Min(22, float64(fs)*0.56)))
							}),
							s.TextAlign(func() s.Alignment {
								if ctrl.LyricsPrefs.Get().Align == "left" {
									return s.Start
								}
								return s.Center
							}),
							s.TextColor(s.RGBA(236, 238, 244, 0.88)),
							s.Dynamic(func() s.Attr {
								th := ovResolveLyricsTheme(ctrl.LyricsPrefs.Get().Theme)
								return s.Of(
									ui.TextStroke(1.8, th.stroke),
									ui.TextShadow(0, 1, 4, th.shadow),
								)
							}),
						)
					})
				})
			})
		})
	}
}

func ovBuildLyricsToolbar(ctrl *nativeapp.Controller) {
	bar := ui.Row().Style(
		s.Height(32),
		s.Padding(0, 10, 0, 10),
		s.Gap(4),
		s.Align(s.Center),
		s.Radius(16),
		s.Background(s.RGBA(18, 18, 24, 0.88)),
		s.BorderWidth(1),
		s.BorderColor(s.RGBA(255, 255, 255, 0.14)),
		s.Shadow(s.BoxShadow{Y: 6, Blur: 18, Color: s.RGBA(0, 0, 0, 0.42)}),
	)

	bar.Children(func() {
		// Transport controls
		ovToolIconBtn("prev", "上一首", false, func() { ctrl.Prev() })
		ui.Show(ctrl.IsPlaying, func() {
			ovToolIconBtn("pause", "暂停", true, func() { ctrl.TogglePlay() })
		}, func() {
			ovToolIconBtn("play", "播放", true, func() { ctrl.TogglePlay() })
		})
		ovToolIconBtn("next", "下一首", false, func() { ctrl.Next() })

		ovDivider()

		// Font size controls
		ovToolTextBtn("A-", "缩小字号", func() bool { return false }, func() {
			p := ctrl.LyricsPrefs.Peek()
			p.FontSize -= 2
			ctrl.UpdateLyricsPrefs(p)
		})
		ovToolTextBtn("A+", "放大字号", func() bool { return false }, func() {
			p := ctrl.LyricsPrefs.Peek()
			p.FontSize += 2
			ctrl.UpdateLyricsPrefs(p)
		})

		ovDivider()

		// 5 Color theme dots
		for _, th := range ovLyricsThemes {
			theme := th
			ui.Box().Style(
				s.Width(18),
				s.Height(18),
				s.Radius(9),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(s.RGBA(255, 255, 255, 0.14))),
				s.Dynamic(func() s.Attr {
					if ctrl.LyricsPrefs.Get().Theme == theme.id {
						return s.Of(
							s.BorderWidth(1.5),
							s.BorderColor(s.RGBA(255, 255, 255, 0.90)),
						)
					}
					return s.Of(s.BorderWidth(0))
				}),
			).OnClick(func() {
				p := ctrl.LyricsPrefs.Peek()
				p.Theme = theme.id
				ctrl.UpdateLyricsPrefs(p)
			}).Children(func() {
				ui.Box().Style(
					s.Width(10),
					s.Height(10),
					s.Radius(5),
					s.Background(theme.swatch),
				)
			})
		}

		ovDivider()

		// Layout & display toggles
		ovToolTextBtn("双", "双行歌词", func() bool {
			return ctrl.LyricsPrefs.Get().DualLine
		}, func() {
			p := ctrl.LyricsPrefs.Peek()
			p.DualLine = !p.DualLine
			ctrl.UpdateLyricsPrefs(p)
		})
		ovToolTextBtn("译", "显示翻译", func() bool {
			return ctrl.LyricsPrefs.Get().ShowTranslation
		}, func() {
			p := ctrl.LyricsPrefs.Peek()
			p.ShowTranslation = !p.ShowTranslation
			ctrl.UpdateLyricsPrefs(p)
		})
		ovToolTextBtn("底", "磨砂底衬", func() bool {
			return ctrl.LyricsPrefs.Get().Backdrop
		}, func() {
			p := ctrl.LyricsPrefs.Peek()
			p.Backdrop = !p.Backdrop
			ctrl.UpdateLyricsPrefs(p)
		})
		ovToolTextBtn(func() string {
			if ctrl.LyricsPrefs.Get().Align == "left" {
				return "左"
			}
			return "中"
		}, "对齐方式", func() bool { return false }, func() {
			p := ctrl.LyricsPrefs.Peek()
			if p.Align == "left" {
				p.Align = "center"
			} else {
				p.Align = "left"
			}
			ctrl.UpdateLyricsPrefs(p)
		})

		ovDivider()

		// Lock (click-through) & Close
		ovToolIconBtn("lock", "锁定歌词（鼠标穿透）", false, func() {
			ctrl.SetLyricsLocked(true)
		})
		ovToolIconBtn("close", "关闭桌面歌词", false, func() {
			ctrl.ToggleDesktopLyrics()
		})
	})
}

func ovDivider() {
	ui.Box().Style(
		s.Width(1),
		s.Height(14),
		s.Margin(0, 3, 0, 3),
		s.Background(s.RGBA(255, 255, 255, 0.14)),
	)
}

func ovToolIconBtn(kind, tip string, accent bool, onClick func()) ui.Element {
	_ = tip
	el := ui.Box().Style(
		s.Width(24),
		s.Height(24),
		s.Radius(12),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(s.RGBA(255, 255, 255, 0.16))),
		s.Pressed(s.Background(s.RGBA(255, 255, 255, 0.24))),
	).OnClick(onClick)
	if accent {
		el.Style(
			s.Background(s.RGBA(250, 45, 72, 0.88)),
			s.Hover(s.Background(s.Hex("#FF405A"))),
		)
	}
	el.Children(func() {
		col := s.RGBA(240, 240, 245, 0.92)
		if accent {
			col = s.Hex("#FFFFFF")
		}
		ovDrawVectorIcon(kind, 13, col)
	})
	return el
}

func ovToolTextBtn[V ui.StringValue](label V, tip string, active func() bool, onClick func()) ui.Element {
	_ = tip
	return ui.Box().Style(
		s.Height(22),
		s.Padding(0, 6, 0, 6),
		s.Radius(11),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(s.RGBA(255, 255, 255, 0.14))),
		s.Pressed(s.Background(s.RGBA(255, 255, 255, 0.22))),
		s.Dynamic(func() s.Attr {
			if active != nil && active() {
				return s.Of(s.Background(s.RGBA(250, 45, 72, 0.28)))
			}
			return s.Of(s.Background(s.Transparent))
		}),
	).OnClick(onClick).Children(func() {
		ui.Text(label).Style(
			s.FontSize(11),
			s.FontWeight(s.Semibold),
			s.NoWrap(true),
			s.TextColor(func() s.Color {
				if active != nil && active() {
					return s.Hex("#FF647C")
				}
				return s.RGBA(230, 232, 238, 0.90)
			}),
		)
	})
}

// ovFormatMS formats milliseconds as mm:ss.
func ovFormatMS(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	total := ms / 1000
	m := total / 60
	sec := total % 60
	return fmt.Sprintf("%02d:%02d", m, sec)
}

// ovStrokeSeg strokes a true diagonal or axis-aligned segment via ui.Path.
// (mygo/ui's Painter.Line only draws axis-aligned rectangles.)
func ovStrokeSeg(p *ui.Painter, x0, y0, x1, y1, width float32, c s.Color) {
	var seg ui.Path
	seg.MoveTo(x0, y0).LineTo(x1, y1)
	p.StrokePath(&seg, width, c)
}

// ovDrawVectorIcon renders crisp anti-aliased icons using ui.Painter (zero emoji).
func ovDrawVectorIcon(kind string, size float32, c s.Color) ui.Element {
	return ovDrawVectorIconColorFn(kind, size, func() s.Color { return c })
}

// ovDrawVectorIconColorFn renders crisp anti-aliased icons whose color updates reactively.
func ovDrawVectorIconColorFn(kind string, size float32, colorFn func() s.Color) ui.Element {
	return ui.Box().Style(
		s.Width(size),
		s.Height(size),
		s.Background(s.Transparent),
	).Draw(func(p *ui.Painter, r ui.Rect) {
		c := colorFn()
		cx := r.X + r.W/2
		cy := r.Y + r.H/2
		sz := float32(math.Min(float64(r.W), float64(r.H)))
		sw := float32(math.Max(1.3, float64(sz)*0.115))

		switch kind {
		case "play":
			var path ui.Path
			path.MoveTo(cx-sz*0.24, cy-sz*0.32)
			path.LineTo(cx+sz*0.32, cy)
			path.LineTo(cx-sz*0.24, cy+sz*0.32)
			path.Close()
			p.FillPath(&path, c)
		case "pause":
			bw := sz * 0.18
			bh := sz * 0.56
			p.Fill(ui.Rect{X: cx - sz*0.26, Y: cy - bh/2, W: bw, H: bh}, c, 1)
			p.Fill(ui.Rect{X: cx + sz*0.08, Y: cy - bh/2, W: bw, H: bh}, c, 1)
		case "prev":
			p.Fill(ui.Rect{X: cx - sz*0.33, Y: cy - sz*0.29, W: sz * 0.11, H: sz * 0.58}, c, 0.8)
			var path ui.Path
			path.MoveTo(cx+sz*0.30, cy-sz*0.30)
			path.LineTo(cx-sz*0.18, cy)
			path.LineTo(cx+sz*0.30, cy+sz*0.30)
			path.Close()
			p.FillPath(&path, c)
		case "next":
			p.Fill(ui.Rect{X: cx + sz*0.22, Y: cy - sz*0.29, W: sz * 0.11, H: sz * 0.58}, c, 0.8)
			var path ui.Path
			path.MoveTo(cx-sz*0.30, cy-sz*0.30)
			path.LineTo(cx+sz*0.18, cy)
			path.LineTo(cx-sz*0.30, cy+sz*0.30)
			path.Close()
			p.FillPath(&path, c)
		case "close":
			d := sz * 0.27
			ovStrokeSeg(p, cx-d, cy-d, cx+d, cy+d, sw, c)
			ovStrokeSeg(p, cx+d, cy-d, cx-d, cy+d, sw, c)
		case "lock":
			// Padlock body
			p.Fill(ui.Rect{X: cx - sz*0.28, Y: cy - sz*0.04, W: sz * 0.56, H: sz * 0.40}, c, 1.5)
			// Shackle arch
			var shackle ui.Path
			shackle.MoveTo(cx-sz*0.16, cy-sz*0.04)
			shackle.LineTo(cx-sz*0.16, cy-sz*0.22)
			shackle.QuadTo(cx, cy-sz*0.42, cx+sz*0.16, cy-sz*0.22)
			shackle.LineTo(cx+sz*0.16, cy-sz*0.04)
			p.StrokePath(&shackle, sw, c)
		case "pin":
			ovStrokeSeg(p, cx, cy+sz*0.34, cx, cy+sz*0.06, sw, c)
			var head ui.Path
			head.MoveTo(cx-sz*0.20, cy-sz*0.30)
			head.LineTo(cx+sz*0.20, cy-sz*0.30)
			head.LineTo(cx+sz*0.14, cy-sz*0.04)
			head.LineTo(cx+sz*0.28, cy+sz*0.08)
			head.LineTo(cx-sz*0.28, cy+sz*0.08)
			head.LineTo(cx-sz*0.14, cy-sz*0.04)
			head.Close()
			p.FillPath(&head, c)
		case "expand":
			d := sz * 0.26
			var chev ui.Path
			chev.MoveTo(cx-d, cy-sz*0.12)
			chev.LineTo(cx, cy+sz*0.16)
			chev.LineTo(cx+d, cy-sz*0.12)
			p.StrokePath(&chev, sw, c)
		case "collapse":
			d := sz * 0.26
			var chev ui.Path
			chev.MoveTo(cx-d, cy+sz*0.12)
			chev.LineTo(cx, cy-sz*0.16)
			chev.LineTo(cx+d, cy+sz*0.12)
			p.StrokePath(&chev, sw, c)
		case "restore":
			// Window restore / pop-out frame with crisp diagonal arrow
			var box ui.Path
			box.MoveTo(cx-sz*0.28, cy-sz*0.14)
			box.LineTo(cx-sz*0.28, cy+sz*0.28)
			box.LineTo(cx+sz*0.28, cy+sz*0.28)
			box.LineTo(cx+sz*0.28, cy-sz*0.14)
			box.Close()
			p.StrokePath(&box, sw*0.9, c)
			ovStrokeSeg(p, cx-sz*0.28, cy-sz*0.14, cx+sz*0.28, cy-sz*0.14, sw*1.1, c)
			// Diagonal arrow + small arrowhead
			ovStrokeSeg(p, cx-sz*0.11, cy+sz*0.16, cx+sz*0.15, cy-sz*0.08, sw*0.85, c)
			var tip ui.Path
			tip.MoveTo(cx+sz*0.01, cy-sz*0.08)
			tip.LineTo(cx+sz*0.15, cy-sz*0.08)
			tip.LineTo(cx+sz*0.15, cy+sz*0.06)
			p.StrokePath(&tip, sw*0.85, c)
		case "heart":
			var h ui.Path
			h.MoveTo(cx, cy+sz*0.30)
			h.QuadTo(cx-sz*0.42, cy+sz*0.02, cx-sz*0.26, cy-sz*0.22)
			h.QuadTo(cx-sz*0.12, cy-sz*0.36, cx, cy-sz*0.16)
			h.QuadTo(cx+sz*0.12, cy-sz*0.36, cx+sz*0.26, cy-sz*0.22)
			h.QuadTo(cx+sz*0.42, cy+sz*0.02, cx, cy+sz*0.30)
			h.Close()
			p.StrokePath(&h, sw, c)
		case "heart-filled":
			var h ui.Path
			h.MoveTo(cx, cy+sz*0.30)
			h.QuadTo(cx-sz*0.42, cy+sz*0.02, cx-sz*0.26, cy-sz*0.22)
			h.QuadTo(cx-sz*0.12, cy-sz*0.36, cx, cy-sz*0.16)
			h.QuadTo(cx+sz*0.12, cy-sz*0.36, cx+sz*0.26, cy-sz*0.22)
			h.QuadTo(cx+sz*0.42, cy+sz*0.02, cx, cy+sz*0.30)
			h.Close()
			p.FillPath(&h, c)
		case "strip":
			p.Border(ui.Rect{X: cx - sz*0.42, Y: cy - sz*0.18, W: sz * 0.84, H: sz * 0.36}, c, sw, sz*0.18)
			p.Fill(ui.Rect{X: cx - sz*0.26, Y: cy - sz*0.04, W: sz * 0.22, H: sz * 0.08}, c, 0.8)
			p.Fill(ui.Rect{X: cx + sz*0.04, Y: cy - sz*0.04, W: sz * 0.24, H: sz * 0.08}, c, 0.8)
		case "mini":
			p.Border(ui.Rect{X: cx - sz*0.38, Y: cy - sz*0.30, W: sz * 0.76, H: sz * 0.60}, c, sw, 1.8)
			p.Fill(ui.Rect{X: cx + sz*0.02, Y: cy - sz*0.02, W: sz * 0.26, H: sz * 0.22}, c, 1)
		case "note":
			var stem ui.Path
			stem.MoveTo(cx-sz*0.10, cy+sz*0.18)
			stem.LineTo(cx-sz*0.10, cy-sz*0.26)
			stem.LineTo(cx+sz*0.24, cy-sz*0.34)
			stem.LineTo(cx+sz*0.24, cy+sz*0.10)
			p.StrokePath(&stem, sw, c)
			var h1 ui.Path
			h1.Circle(cx-sz*0.18, cy+sz*0.20, sz*0.11)
			p.FillPath(&h1, c)
			var h2 ui.Path
			h2.Circle(cx+sz*0.16, cy+sz*0.12, sz*0.11)
			p.FillPath(&h2, c)
		}
	})
}

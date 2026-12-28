package nativeui

import (
	"math"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"xmusic/internal/nativeapp"
)

const (
	OverlayStripWidth  = 480
	OverlayStripHeight = 56
)

// BuildMinimalStripView returns an ultra-compact floating capsule bar that shows
// ONLY the song title and current live synced lyric by default.
// Hovering smoothly reveals minimal transport & window-mode switch controls.
func BuildMinimalStripView(ctrl *nativeapp.Controller) func() {
	return func() {
		c := ui.Current()
		c.Root().Style(s.Background(s.Transparent))

		hovered := ui.NewSignal(false)

		titleText := ui.NewMemo(func() string {
			tr := ctrl.CurrentTrack.Get()
			if t := strings.TrimSpace(tr.Title); t != "" {
				return t
			}
			return "XMusic"
		})

		lyricText := ui.NewMemo(func() string {
			lines := ctrl.LyricLines.Get()
			idx := ctrl.ActiveLineIdx.Get()
			if idx >= 0 && idx < len(lines) {
				if txt := strings.TrimSpace(lines[idx].Text); txt != "" {
					return txt
				}
			}
			tr := ctrl.CurrentTrack.Get()
			if a := strings.TrimSpace(tr.Artist); a != "" {
				return a
			}
			return "等待播放"
		})

		hasActiveLyric := ui.NewMemo(func() bool {
			lines := ctrl.LyricLines.Get()
			idx := ctrl.ActiveLineIdx.Get()
			return idx >= 0 && idx < len(lines) && strings.TrimSpace(lines[idx].Text) != ""
		})

		// Outer transparent viewport margin for clean rounded pill silhouette on Win10/Linux.
		ui.Box().Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Background(s.Transparent),
			s.Padding(4),
		).Children(func() {
			pill := ui.Box().Style(
				s.Width(s.Fill),
				s.Height(s.Fill),
				s.Radius(24),
				s.Overflow(s.Clip),
				s.Background(s.RGBA(14, 14, 20, 0.90)),
				s.BorderWidth(1),
				s.BorderColor(s.RGBA(255, 255, 255, 0.14)),
				s.Direction(s.Stacked),
				s.Shadow(s.BoxShadow{Y: 2, Blur: 6, Color: s.RGBA(0, 0, 0, 0.30)}),
			)
			pill.OnHover(func(over bool) { hovered.Set(over) })

			pill.Children(func() {
				// Subtle cover-tinted ambient wash inside capsule.
				ui.Box().Style(
					s.Width(s.Fill),
					s.Height(s.Fill),
					s.Background(s.Transparent),
				).Draw(func(p *ui.Painter, r ui.Rect) {
					pal := ctrl.AmbientColors.Get()
					c0 := s.RGBA(pal[0][0], pal[0][1], pal[0][2], 0.24)
					p.FillRadialGradient(r, ui.RadialGradient{
						Center: ui.Point{X: 0.08, Y: 0.50},
						Radius: float32(math.Max(float64(r.W)*0.45, 120)),
						Oklab:  true,
						Stops: []ui.GradientStop{
							{Color: c0, At: 0},
							{Color: s.Transparent, At: 1},
						},
					}, 24)
				})

				// Main content row (draggable anywhere except buttons).
				row := ui.Row().Style(
					s.Width(s.Fill),
					s.Height(s.Fill),
					s.Padding(0, 14, 0, 8),
					s.Gap(10),
					s.Align(s.Center),
					s.Background(s.Transparent),
				)
				row.DragWindow()

				row.Children(func() {
					// Tiny 32x32 cover circle — click restores Main Window.
					ui.Box().Style(
						s.Width(32),
						s.Height(32),
						s.Radius(16),
						s.Overflow(s.Clip),
						s.Shrink(0),
						s.Cursor(s.CursorPointer),
						s.Background(s.RGBA(255, 255, 255, 0.08)),
						s.BorderWidth(1),
						s.BorderColor(s.RGBA(255, 255, 255, 0.14)),
						s.Align(s.Center),
						s.Justify(s.Center),
					).Tooltip("点击返回主窗口").OnClick(func() {
						ctrl.ShowMain()
					}).Children(func() {
						ui.Dynamic(func() {
							_ = ctrl.CoverTick.Get()
							tr := ctrl.CurrentTrack.Get()
							if bmp := ctrl.CoverBitmap(tr.CoverURL); bmp != nil {
								ui.Image(bmp).Fit(ui.Cover).Style(s.Width(32), s.Height(32))
								return
							}
							ovMiniEQBars(ctrl)
						})
					})

					// Title + separator + live synced lyric (the ONLY text shown at rest!)
					ui.Row().Style(
						s.Grow(1),
						s.MinWidth(0),
						s.Gap(8),
						s.Align(s.Center),
					).Children(func() {
						ui.Text(titleText).Style(
							s.MaxWidth(150),
							s.Shrink(0),
							s.NoWrap(true),
							s.Ellipsis("…"),
							s.FontSize(12.5),
							s.FontWeight(s.Semibold),
							s.TextColor(s.Hex("#F5F5F7")),
						)

						ui.Box().Style(
							s.Width(3),
							s.Height(3),
							s.Radius(1.5),
							s.Shrink(0),
							s.Background(s.RGBA(255, 255, 255, 0.30)),
						)

						ui.Text(lyricText).Style(
							s.Grow(1),
							s.MinWidth(0),
							s.NoWrap(true),
							s.Ellipsis("…"),
							s.FontSize(12.5),
							s.TextColor(func() s.Color {
								if hasActiveLyric.Get() {
									return s.Hex("#FF7A90")
								}
								return s.RGBA(212, 212, 216, 0.85)
							}),
						)
					})
				})

				// Hover-only overlaid compact controls on the right edge (zero layout shift at rest).
				ui.Show(hovered, func() {
					ui.Box().Style(
						s.Position(s.Absolute),
						s.Right(8),
						s.Top(0),
						s.Bottom(0),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Background(s.Transparent),
					).Children(func() {
						ui.Row().Style(
							s.Gap(3),
							s.Padding(4, 6),
							s.Radius(999),
							s.Align(s.Center),
							s.Background(s.RGBA(18, 18, 24, 0.96)),
							s.BorderWidth(1),
							s.BorderColor(s.RGBA(255, 255, 255, 0.14)),
							ui.Animate(trSpring),
							s.Enter(s.Opacity(0), s.X(10), s.Scale(0.95)),
							s.Exit(s.Opacity(0), s.X(8), s.Scale(0.96)),
						).Children(func() {
							ovMiniTransportBtn("prev", 22, 12, false, func() { ctrl.Prev() })

							ui.Box().Style(
								s.Width(24),
								s.Height(24),
								s.Radius(12),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Cursor(s.CursorPointer),
								s.Background(s.Hex("#FA2D48")),
								s.Hover(s.Background(s.Hex("#FF425E"))),
							).OnClick(func() { ctrl.TogglePlay() }).Children(func() {
								ui.Show(ctrl.IsPlaying, func() {
									ovDrawVectorIcon("pause", 11, s.Hex("#FFFFFF"))
								}, func() {
									ovDrawVectorIcon("play", 11, s.Hex("#FFFFFF"))
								})
							})

							ovMiniTransportBtn("next", 22, 12, false, func() { ctrl.Next() })

							ui.Box().Style(
								s.Width(1),
								s.Height(12),
								s.Margin(0, 2, 0, 2),
								s.Background(s.RGBA(255, 255, 255, 0.16)),
							)

							ovMiniMicroIconBtn("mini", func() bool { return false }, func() {
								ctrl.ShowMiniMode()
							})
							ovMiniMicroIconBtn("restore", func() bool { return false }, func() {
								ctrl.ShowMain()
							})
						})
					})
				})

				// Ultra-thin bottom progress hairline (1.5px, subtle rose).
				ui.Box().Style(
					s.Position(s.Absolute),
					s.Left(0),
					s.Right(0),
					s.Bottom(1),
					s.Height(2),
					s.Background(s.Transparent),
				).Draw(func(p *ui.Painter, r ui.Rect) {
					dur := ctrl.DurationMS.Get()
					if dur <= 0 {
						return
					}
					pos := ctrl.PositionMS.Get()
					frac := float32(pos) / float32(dur)
					if frac < 0 {
						frac = 0
					}
					if frac > 1 {
						frac = 1
					}
					trackW := r.W - 48
					if trackW <= 0 {
						return
					}
					p.Fill(ui.Rect{X: r.X + 24, Y: r.Y, W: trackW * frac, H: 1.5}, s.RGBA(250, 45, 72, 0.80), 1)
				})
			})
		})
	}
}

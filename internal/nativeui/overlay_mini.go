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
	OverlayMiniWidth          = 360
	OverlayMiniCompactHeight  = 112
	OverlayMiniExpandedHeight = 360
)

type ovMiniTab string

const (
	ovMiniTabLyrics ovMiniTab = "lyrics"
	ovMiniTabQueue  ovMiniTab = "queue"
)

// BuildMiniPlayerView returns a pure-Go floating Mini Player view (360x112 compact ↔ 360x360 expanded).
func BuildMiniPlayerView(ctrl *nativeapp.Controller) func() {
	return buildMiniPlayerView(ctrl, ovMiniTabLyrics)
}

func buildMiniPlayerView(ctrl *nativeapp.Controller, initialTab ovMiniTab) func() {
	return func() {
		c := ui.Current()
		c.Root().Style(s.Background(s.Transparent))

		activeTab := ui.NewSignal(initialTab)
		scrubHover := ui.NewSignal(false)

		progressFrac := ui.NewMemo(func() float64 {
			dur := ctrl.DurationMS.Get()
			if dur <= 0 {
				return 0
			}
			pos := ctrl.PositionMS.Get()
			if pos <= 0 {
				return 0
			}
			if pos >= dur {
				return 1
			}
			return float64(pos) / float64(dur)
		})

		subtitleText := ui.NewMemo(func() string {
			tr := ctrl.CurrentTrack.Get()
			lines := ctrl.LyricLines.Get()
			idx := ctrl.ActiveLineIdx.Get()
			if idx >= 0 && idx < len(lines) {
				if txt := strings.TrimSpace(lines[idx].Text); txt != "" {
					return txt
				}
			}
			if strings.TrimSpace(tr.Artist) != "" {
				return tr.Artist
			}
			return "点击封面返回主窗口"
		})

		titleText := ui.NewMemo(func() string {
			tr := ctrl.CurrentTrack.Get()
			if strings.TrimSpace(tr.Title) != "" {
				return tr.Title
			}
			return "XMusic"
		})

		timeLabel := ui.NewMemo(func() string {
			pos := ctrl.PositionMS.Get()
			dur := ctrl.DurationMS.Get()
			return ovFormatMS(pos) + " / " + ovFormatMS(dur)
		})

		// Outer transparent viewport padding lets rounded card corners breathe cleanly on Win10/Linux.
		ui.Box().Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Background(s.Transparent),
			s.Padding(6),
		).Children(func() {
			card := ui.Box().Style(
				s.Width(s.Fill),
				s.Height(s.Fill),
				s.Radius(16),
				s.Overflow(s.Clip),
				s.Background(s.RGBA(14, 14, 20, 0.94)),
				s.BorderWidth(1),
				s.BorderColor(s.RGBA(255, 255, 255, 0.12)),
				s.Direction(s.Stacked),
				s.Shadow(s.BoxShadow{Y: 2, Blur: 6, Color: s.RGBA(0, 0, 0, 0.28)}),
			)

			card.Children(func() {
				// Ambient cover-tinted glow layer behind card contents.
				ui.Box().Style(
					s.Width(s.Fill),
					s.Height(s.Fill),
					s.Background(s.Transparent),
				).Draw(func(p *ui.Painter, r ui.Rect) {
					pal := ctrl.AmbientColors.Get()
					c0 := s.RGBA(pal[0][0], pal[0][1], pal[0][2], 0.24)
					c1 := s.RGBA(pal[1][0], pal[1][1], pal[1][2], 0.14)
					p.FillRadialGradient(r, ui.RadialGradient{
						Center: ui.Point{X: 0.16, Y: 0.25},
						Radius: float32(math.Max(float64(r.W), 220) * 0.72),
						Oklab:  true,
						Stops: []ui.GradientStop{
							{Color: c0, At: 0},
							{Color: c1, At: 0.55},
							{Color: s.Transparent, At: 1},
						},
					}, 16)
				})

				// Main vertical content stack.
				ui.Column().Style(
					s.Width(s.Fill),
					s.Height(s.Fill),
					s.Background(s.Transparent),
				).Children(func() {
					// Compact player header (100px height inside 6px outer padding => 112px window).
					header := ui.Column().Style(
						s.Width(s.Fill),
						s.Height(98),
						s.Padding(12, 12, 6, 12),
						s.Justify(s.SpaceBetween),
						s.Background(s.Transparent),
					)
					header.DragWindow()

					header.Children(func() {
						topRow := ui.Row().Style(
							s.Width(s.Fill),
							s.Grow(1),
							s.Gap(11),
							s.Align(s.Center),
						)
						topRow.DragWindow()

						topRow.Children(func() {
							// 68x68 rounded cover art — clicking restores main window.
							ovMiniCover(ctrl)

							// Metadata + window controls + transport row.
							metaCol := ui.Column().Style(
								s.Grow(1),
								s.MinWidth(0),
								s.Height(68),
								s.Justify(s.SpaceBetween),
							)
							metaCol.DragWindow()

							metaCol.Children(func() {
								// Row 1: Title + Top-right micro buttons (Pin / 词 / Expand / Restore / Close)
								ui.Row().Style(
									s.Width(s.Fill),
									s.Align(s.Center),
									s.Justify(s.SpaceBetween),
									s.Gap(6),
								).Children(func() {
									ui.Text(titleText).Style(
										s.Grow(1),
										s.MinWidth(0),
										s.NoWrap(true),
										s.Ellipsis("…"),
										s.FontSize(13.5),
										s.FontWeight(s.Semibold),
										s.TextColor(s.Hex("#F5F5F7")),
									)

									ui.Row().Style(s.Gap(2), s.Align(s.Center), s.Shrink(0)).Children(func() {
										ovMiniMicroIconBtn("pin", func() bool {
											return ctrl.MiniAlwaysOnTop.Get()
										}, func() {
											ctrl.SetMiniAlwaysOnTop(!ctrl.MiniAlwaysOnTop.Peek())
										})
										ovMiniMicroTextBtn("词", func() bool {
											return ctrl.LyricsVisible.Get()
										}, func() {
											ctrl.ToggleDesktopLyrics()
										})
										ovMiniMicroToggleExpandBtn(ctrl)
										ovMiniMicroIconBtn("strip", func() bool { return false }, func() {
											ctrl.ShowStripMode()
										})
										ovMiniMicroIconBtn("restore", func() bool { return false }, func() {
											ctrl.ShowMain()
										})
										ovMiniMicroIconBtn("close", func() bool { return false }, func() {
											ctrl.ShowMain()
										})
									})
								})

								// Row 2: Live lyric or artist
								ui.Text(subtitleText).Style(
									s.Width(s.Fill),
									s.NoWrap(true),
									s.Ellipsis("…"),
									s.FontSize(11.5),
									s.TextColor(func() s.Color {
										if len(ctrl.LyricLines.Get()) > 0 && ctrl.ActiveLineIdx.Get() >= 0 {
											return s.Hex("#FF7A90")
										}
										return s.RGBA(161, 161, 170, 0.95)
									}),
								)

								// Row 3: Star / Prev / Play-Pause / Next + compact time
								ui.Row().Style(
									s.Width(s.Fill),
									s.Align(s.Center),
									s.Justify(s.SpaceBetween),
								).Children(func() {
									ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
										// Star toggle
										ui.Box().Style(
											s.Width(22),
											s.Height(22),
											s.Radius(11),
											s.Align(s.Center),
											s.Justify(s.Center),
											s.Cursor(s.CursorPointer),
											s.Hover(s.Background(s.RGBA(255, 255, 255, 0.12))),
										).OnClick(func() {
											tr := ctrl.CurrentTrack.Peek()
											if tr.ID != "" {
												ctrl.ToggleStar(tr.ID)
											}
										}).Children(func() {
											starred := ui.NewMemo(func() bool {
												return ctrl.CurrentTrack.Get().IsStarred
											})
											ui.Show(starred, func() {
												ovDrawVectorIcon("heart-filled", 13, s.Hex("#FA2D48"))
											}, func() {
												ovDrawVectorIcon("heart", 13, s.RGBA(212, 212, 216, 0.85))
											})
										})

										// Prev
										ovMiniTransportBtn("prev", 22, 13, false, func() { ctrl.Prev() })

										// Play / Pause circle
										ui.Box().Style(
											s.Width(26),
											s.Height(26),
											s.Radius(13),
											s.Align(s.Center),
											s.Justify(s.Center),
											s.Cursor(s.CursorPointer),
											s.Background(s.Hex("#FA2D48")),
											ui.Animate(trSpring),
											s.Hover(s.Background(s.Hex("#FF425E")), s.Scale(1.08)),
											s.Pressed(s.Background(s.Hex("#E11D48")), s.Scale(0.90)),
										).OnClick(func() {
											ctrl.TogglePlay()
										}).Children(func() {
											ui.Show(ctrl.IsPlaying, func() {
												ovDrawVectorIcon("pause", 12, s.Hex("#FFFFFF"))
											}, func() {
												ovDrawVectorIcon("play", 12, s.Hex("#FFFFFF"))
											})
										})

										// Next
										ovMiniTransportBtn("next", 22, 13, false, func() { ctrl.Next() })
									})

									ui.Text(timeLabel).Style(
										s.FontSize(10.5),
										s.NoWrap(true),
										s.TextColor(s.RGBA(161, 161, 170, 0.82)),
									)
								})
							})
						})

						// Bottom scrub bar (interactive hit area)
						scrub := ui.Box().Style(
							s.Width(s.Fill),
							s.Height(10),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Cursor(s.CursorPointer),
						).OnHover(func(in bool) {
							scrubHover.Set(in)
						})
						scrub.OnPointer(func(ev ui.PointerEvent) {
							if ev.Kind != ui.PointerPress && ev.Kind != ui.PointerMove {
								return
							}
							if ev.Kind == ui.PointerMove && ev.Button != 0 {
								return
							}
							b := scrub.Bounds()
							if b.W <= 0 {
								return
							}
							dur := ctrl.DurationMS.Peek()
							if dur <= 0 {
								return
							}
							frac := float64(ev.X) / float64(b.W)
							if frac < 0 {
								frac = 0
							} else if frac > 1 {
								frac = 1
							}
							ctrl.Seek(int64(frac * float64(dur)))
						})
						scrub.Children(func() {
							ui.Box().Style(
								s.Width(s.Fill),
								s.Height(func() float32 {
									if scrubHover.Get() {
										return 4
									}
									return 3
								}),
								s.Radius(2),
								s.Background(s.RGBA(255, 255, 255, 0.14)),
								s.Overflow(s.Clip),
							).Children(func() {
								ui.Box().Style(
									s.Height(s.Fill),
									s.Width(func() s.Length {
										return s.Percent(float32(progressFrac.Get() * 100))
									}),
									s.Background(s.Hex("#FA2D48")),
									s.Radius(2),
								)
							})
						})
					})

					// Expanded drawer (歌词 / 队列) — visible when MiniExpanded is true.
					ui.Show(ctrl.MiniExpanded, func() {
						ovBuildMiniDrawer(ctrl, activeTab)
					})
				})
			})
		})
	}
}

func ovMiniCover(ctrl *nativeapp.Controller) {
	coverSrc := ui.NewMemo(func() ui.ImageSource {
		_ = ctrl.CoverTick.Get()
		url := ctrl.CurrentTrack.Get().CoverURL
		if url == "" {
			return nil
		}
		if bmp := ctrl.CoverBitmap(url); bmp != nil {
			return bmp
		}
		return nil
	})
	hasCover := ui.NewMemo(func() bool {
		return coverSrc.Get() != nil
	})

	ui.Box().Style(
		s.Width(68),
		s.Height(68),
		s.Shrink(0),
		s.Radius(10),
		s.Overflow(s.Clip),
		s.Cursor(s.CursorPointer),
		s.BorderWidth(1),
		s.BorderColor(s.RGBA(255, 255, 255, 0.14)),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Background(s.RGBA(26, 26, 36, 0.96)),
		ui.Animate(trSpring),
		s.Hover(s.BorderColor(s.RGBA(250, 45, 72, 0.65)), s.Scale(1.04)),
		s.Pressed(s.Scale(0.95)),
	).OnClick(func() {
		ctrl.ShowMain()
	}).Children(func() {
		ui.Show(hasCover, func() {
			ui.Image(coverSrc).Fit(ui.Cover).Style(
				s.Width(68),
				s.Height(68),
				s.Radius(10),
			)
		}, func() {
			ui.Box().Style(
				s.Width(68),
				s.Height(68),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Background(s.Transparent),
			).Draw(func(p *ui.Painter, r ui.Rect) {
				pal := ctrl.AmbientColors.Get()
				p.FillGradient(r, ui.LinearGradient{
					From:  s.RGBA(pal[0][0], pal[0][1], pal[0][2], 0.55),
					To:    s.RGBA(pal[1][0], pal[1][1], pal[1][2], 0.45),
					Angle: 135,
					Oklab: true,
				}, 10)
			}).Children(func() {
				ovDrawVectorIcon("note", 24, s.RGBA(255, 255, 255, 0.82))
			})
		})
	})
}

func ovMiniMicroIconBtn(kind string, active func() bool, onClick func()) {
	ui.Box().Style(
		s.Width(20),
		s.Height(20),
		s.Radius(6),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(s.RGBA(255, 255, 255, 0.14))),
		s.Dynamic(func() s.Attr {
			if active != nil && active() {
				return s.Of(s.Background(s.RGBA(250, 45, 72, 0.24)))
			}
			return s.Of(s.Background(s.Transparent))
		}),
	).OnClick(onClick).Children(func() {
		ovDrawVectorIconColorFn(kind, 11.5, func() s.Color {
			if active != nil && active() {
				return s.Hex("#FF647C")
			}
			return s.RGBA(205, 208, 218, 0.85)
		})
	})
}

func ovMiniMicroTextBtn(label string, active func() bool, onClick func()) {
	ui.Box().Style(
		s.Width(20),
		s.Height(20),
		s.Radius(6),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(s.RGBA(255, 255, 255, 0.14))),
		s.Dynamic(func() s.Attr {
			if active != nil && active() {
				return s.Of(s.Background(s.RGBA(250, 45, 72, 0.24)))
			}
			return s.Of(s.Background(s.Transparent))
		}),
	).OnClick(onClick).Children(func() {
		ui.Text(label).Style(
			s.FontSize(10.5),
			s.FontWeight(s.Semibold),
			s.TextColor(func() s.Color {
				if active != nil && active() {
					return s.Hex("#FF647C")
				}
				return s.RGBA(205, 208, 218, 0.88)
			}),
		)
	})
}

func ovMiniMicroToggleExpandBtn(ctrl *nativeapp.Controller) {
	ui.Box().Style(
		s.Width(20),
		s.Height(20),
		s.Radius(6),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(s.RGBA(255, 255, 255, 0.14))),
	).OnClick(func() {
		ctrl.SetMiniExpanded(!ctrl.MiniExpanded.Peek())
	}).Children(func() {
		ui.Show(ctrl.MiniExpanded, func() {
			ovDrawVectorIcon("collapse", 11.5, s.RGBA(205, 208, 218, 0.90))
		}, func() {
			ovDrawVectorIcon("expand", 11.5, s.RGBA(205, 208, 218, 0.90))
		})
	})
}

func ovMiniTransportBtn(kind string, boxSize, iconSize float32, accent bool, onClick func()) {
	_ = accent
	ui.Box().Style(
		s.Width(boxSize),
		s.Height(boxSize),
		s.Radius(boxSize/2),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(s.RGBA(255, 255, 255, 0.14))),
		s.Pressed(s.Background(s.RGBA(255, 255, 255, 0.22))),
	).OnClick(onClick).Children(func() {
		ovDrawVectorIcon(kind, iconSize, s.Hex("#F5F5F7"))
	})
}

func ovBuildMiniDrawer(ctrl *nativeapp.Controller, activeTab *ui.Signal[ovMiniTab]) {
	ui.Column().Style(
		s.Width(s.Fill),
		s.Grow(1),
		s.MinHeight(0),
		s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(s.RGBA(255, 255, 255, 0.08)),
		s.Background(s.RGBA(10, 10, 14, 0.55)),
		ui.Animate(trPageEnter),
		s.Enter(s.Opacity(0), s.Y(8)),
		s.Exit(s.Opacity(0), s.Y(6)),
	).Children(func() {
		// Tab bar: 歌词 | 队列
		queueCount := ui.NewMemo(func() string {
			n := len(ctrl.Queue.Get())
			if n <= 0 {
				return "队列"
			}
			return fmt.Sprintf("队列 (%d)", n)
		})

		ui.Row().Style(
			s.Width(s.Fill),
			s.Height(34),
			s.Padding(0, 12, 0, 12),
			s.Gap(8),
			s.Align(s.Center),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(s.RGBA(255, 255, 255, 0.06)),
		).Children(func() {
			ovMiniDrawerTabBtn("歌词", ovMiniTabLyrics, activeTab)
			ovMiniDrawerTabBtn(queueCount, ovMiniTabQueue, activeTab)
		})

		// Body
		isLyrics := ui.NewMemo(func() bool {
			return activeTab.Get() == ovMiniTabLyrics
		})
		ui.Show(isLyrics, func() {
			ovBuildMiniLyricsTab(ctrl)
		}, func() {
			ovBuildMiniQueueTab(ctrl)
		})
	})
}

func ovMiniDrawerTabBtn[V ui.StringValue](label V, tab ovMiniTab, active *ui.Signal[ovMiniTab]) {
	ui.Box().Style(
		s.Height(24),
		s.Padding(0, 10, 0, 10),
		s.Radius(12),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(s.RGBA(255, 255, 255, 0.08))),
		s.Dynamic(func() s.Attr {
			if active.Get() == tab {
				return s.Of(s.Background(s.RGBA(250, 45, 72, 0.22)))
			}
			return s.Of(s.Background(s.Transparent))
		}),
	).OnClick(func() {
		active.Set(tab)
	}).Children(func() {
		ui.Text(label).Style(
			s.FontSize(12),
			s.FontWeight(s.Semibold),
			s.TextColor(func() s.Color {
				if active.Get() == tab {
					return s.Hex("#FF647C")
				}
				return s.RGBA(180, 182, 192, 0.85)
			}),
		)
	})
}

func ovBuildMiniLyricsTab(ctrl *nativeapp.Controller) {
	hasLines := ui.NewMemo(func() bool {
		return len(ctrl.LyricLines.Get()) > 0
	})

	ui.Show(hasLines, func() {
		ui.ScrollView().Style(
			s.Width(s.Fill),
			s.Grow(1),
			s.MinHeight(0),
			s.Padding(8, 12, 10, 12),
		).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				ui.For(ctrl.LyricLines, func(l nativeapp.LyricLine) string {
					return fmt.Sprintf("%d:%s", l.TimeMS, l.Text)
				}, func(line nativeapp.LyricLine) {
					isActive := ui.NewMemo(func() bool {
						idx := ctrl.ActiveLineIdx.Get()
						lines := ctrl.LyricLines.Get()
						return idx >= 0 && idx < len(lines) && lines[idx].TimeMS == line.TimeMS && lines[idx].Text == line.Text
					})
					row := ui.Row().Style(
						s.Width(s.Fill),
						s.Padding(5, 8, 5, 8),
						s.Radius(8),
						s.Gap(8),
						s.Align(s.Center),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(s.RGBA(255, 255, 255, 0.08))),
						s.Dynamic(func() s.Attr {
							if isActive.Get() {
								return s.Of(s.Background(s.RGBA(250, 45, 72, 0.14)))
							}
							return s.Of(s.Background(s.Transparent))
						}),
					).OnClick(func() {
						ctrl.Seek(line.TimeMS)
					})
					row.Children(func() {
						// Rose active indicator bar
						ui.Box().Style(
							s.Width(2.5),
							s.Height(14),
							s.Radius(2),
							s.Shrink(0),
							s.Background(func() s.Color {
								if isActive.Get() {
									return s.Hex("#FA2D48")
								}
								return s.Transparent
							}),
						)
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
							ui.Text(line.Text).Style(
								s.Width(s.Fill),
								s.NoWrap(true),
								s.Ellipsis("…"),
								s.FontSize(func() float32 {
									if isActive.Get() {
										return 13
									}
									return 12
								}),
								s.FontWeight(func() s.Weight {
									if isActive.Get() {
										return s.Bold
									}
									return s.Regular
								}),
								s.TextColor(func() s.Color {
									if isActive.Get() {
										return s.Hex("#F5F5F7")
									}
									return s.RGBA(180, 184, 194, 0.72)
								}),
							)
							if strings.TrimSpace(line.Trans) != "" {
								ui.Text(line.Trans).Style(
									s.Width(s.Fill),
									s.NoWrap(true),
									s.Ellipsis("…"),
									s.FontSize(10.5),
									s.TextColor(s.RGBA(148, 152, 164, 0.72)),
								)
							}
						})
					})
				})
			})
		})
	}, func() {
		ui.Box().Style(
			s.Width(s.Fill),
			s.Grow(1),
			s.Align(s.Center),
			s.Justify(s.Center),
		).Children(func() {
			ui.Text("暂无歌词").Style(
				s.FontSize(12),
				s.TextColor(s.RGBA(161, 161, 170, 0.65)),
			)
		})
	})
}

func ovBuildMiniQueueTab(ctrl *nativeapp.Controller) {
	hasQueue := ui.NewMemo(func() bool {
		return len(ctrl.Queue.Get()) > 0
	})

	type queueEntry struct {
		Index int
		Track nativeapp.TrackRef
	}
	entries := func() []queueEntry {
		q := ctrl.Queue.Get()
		out := make([]queueEntry, len(q))
		for i, tr := range q {
			out[i] = queueEntry{Index: i, Track: tr}
		}
		return out
	}

	ui.Show(hasQueue, func() {
		ui.ScrollView().Style(
			s.Width(s.Fill),
			s.Grow(1),
			s.MinHeight(0),
			s.Padding(6, 10, 10, 10),
		).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				ui.For(entries, func(e queueEntry) string {
					return fmt.Sprintf("%d:%s", e.Index, e.Track.ID)
				}, func(e queueEntry) {
					isCurrent := ui.NewMemo(func() bool {
						return ctrl.QueueIndex.Get() == e.Index
					})
					row := ui.Row().Style(
						s.Width(s.Fill),
						s.Height(36),
						s.Padding(0, 8, 0, 8),
						s.Radius(8),
						s.Gap(8),
						s.Align(s.Center),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(s.RGBA(255, 255, 255, 0.08))),
						s.Dynamic(func() s.Attr {
							if isCurrent.Get() {
								return s.Of(s.Background(s.RGBA(250, 45, 72, 0.14)))
							}
							return s.Of(s.Background(s.Transparent))
						}),
					).OnClick(func() {
						ctrl.PlayQueueIndex(e.Index)
					})
					row.Children(func() {
						// Index number or live 3-bar mini equalizer on active track.
						ui.Box().Style(
							s.Width(20),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Shrink(0),
						).Children(func() {
							ui.Show(isCurrent, func() {
								ovMiniEQBars(ctrl)
							}, func() {
								ui.Text(fmt.Sprintf("%d", e.Index+1)).Style(
									s.FontSize(11),
									s.TextColor(s.RGBA(148, 152, 164, 0.72)),
								)
							})
						})

						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
							ui.Text(e.Track.Title).Style(
								s.Width(s.Fill),
								s.NoWrap(true),
								s.Ellipsis("…"),
								s.FontSize(12),
								s.FontWeight(func() s.Weight {
									if isCurrent.Get() {
										return s.Semibold
									}
									return s.Regular
								}),
								s.TextColor(func() s.Color {
									if isCurrent.Get() {
										return s.Hex("#FF647C")
									}
									return s.Hex("#F5F5F7")
								}),
							)
							if strings.TrimSpace(e.Track.Artist) != "" {
								ui.Text(e.Track.Artist).Style(
									s.Width(s.Fill),
									s.NoWrap(true),
									s.Ellipsis("…"),
									s.FontSize(10.5),
									s.TextColor(s.RGBA(161, 161, 170, 0.78)),
								)
							}
						})

						if e.Track.DurationMS > 0 {
							ui.Text(ovFormatMS(e.Track.DurationMS)).Style(
								s.FontSize(10.5),
								s.Shrink(0),
								s.TextColor(s.RGBA(148, 152, 164, 0.70)),
							)
						}
					})
				})
			})
		})
	}, func() {
		ui.Box().Style(
			s.Width(s.Fill),
			s.Grow(1),
			s.Align(s.Center),
			s.Justify(s.Center),
		).Children(func() {
			ui.Text("播放队列为空").Style(
				s.FontSize(12),
				s.TextColor(s.RGBA(161, 161, 170, 0.65)),
			)
		})
	})
}

func ovMiniEQBars(ctrl *nativeapp.Controller) {
	ui.Box().Style(
		s.Width(14),
		s.Height(12),
		s.Background(s.Transparent),
	).Draw(func(p *ui.Painter, r ui.Rect) {
		lv := ctrl.AudioLevels.Get()
		playing := ctrl.IsPlaying.Get()
		var h1, h2, h3 float32 = 0.35, 0.62, 0.45
		if playing {
			h1 = float32(math.Max(0.25, math.Min(1.0, 0.32+float64(lv.Bass)*1.4)))
			h2 = float32(math.Max(0.30, math.Min(1.0, 0.45+float64(lv.Mid)*1.5)))
			h3 = float32(math.Max(0.25, math.Min(1.0, 0.28+float64(lv.High)*1.6)))
		}
		col := s.Hex("#FA2D48")
		bw := float32(2.6)
		gap := float32(2.2)
		x0 := r.X + (r.W-(bw*3+gap*2))/2
		for i, hf := range []float32{h1, h2, h3} {
			bh := r.H * hf
			p.Fill(ui.Rect{
				X: x0 + float32(i)*(bw+gap),
				Y: r.Y + r.H - bh,
				W: bw,
				H: bh,
			}, col, 1.2)
		}
	})
}

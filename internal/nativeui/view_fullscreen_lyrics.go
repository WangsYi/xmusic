package nativeui

import (
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"xmusic/internal/nativeapp"
)

// BuildFullscreenLyricsView renders the immersive Apple Music-style fullscreen Now Playing stage:
//   - Dynamic OKLab cover-tinted ambient backdrop
//   - Spinning conic-gradient Vinyl disc (ui.Loop + ui.LivePose) + pivoting tonearm, toggleable to Large Cover
//   - Smooth karaoke lyrics with el.Mask top/bottom edge fade, s.ClipInset progressive wipe sweep,
//     click-to-seek, translation/romaji, and -0.5s / +0.5s offset tweak
//   - Bottom transport bar with interactive scrub bar + 3-band PCM audio-reactive bars
func BuildFullscreenLyricsView(ctrl *nativeapp.Controller) {
	showVinyl := ui.NewSignal(true)
	showTrans := ui.NewSignal(true)
	lyricScroll := ui.Element{}

	ui.Show(ctrl.NowPlayingOpen, func() {
		// GPU-composited spinning loop driven strictly while playing (0% idle CPU when paused).
		spinProgress := ui.Loop(16*time.Second, ui.Linear)
		ui.Effect(func() {
			if ctrl.IsPlaying.Get() {
				spinProgress.Play([]ui.Keyframe{
					{Value: spinProgress.Peek()},
					{At: 16 * time.Second, Value: spinProgress.Peek() + 1.0, Ease: ui.Linear},
				}, ui.KeyframeOptions{Repeat: ui.RepeatForever})
			} else {
				spinProgress.Stop()
			}
		})

		// Smooth spring-animated tonearm angle between parked (-0.52) and playing (-0.24).
		armAngleAnim := ui.Spring(func() float32 {
			if ctrl.IsPlaying.Get() {
				return -0.24
			}
			return -0.52
		}, ui.SpringOptions{Duration: 420 * time.Millisecond, Bounce: 0.14})

		// Auto-scroll active lyric line toward the vertical center of the stage.
		ui.Watch(func() int { return ctrl.ActiveLineIdx.Get() }, func(idx, _ int) {
			if idx < 0 || lyricScroll == (ui.Element{}) {
				return
			}
			targetY := float32(idx)*64.0 - 150.0
			if targetY < 0 {
				targetY = 0
			}
			lyricScroll.ScrollTo(0, targetY, ui.Animation{Duration: 340 * time.Millisecond, Ease: ui.EaseOut})
		})

		ui.Box().Style(
			style.Position(style.Absolute),
			style.Insets(0),
			style.ZIndex(70),
			style.Overflow(style.Clip),
			ui.Animate(trDrawer),
			style.Enter(style.Y(28), style.Opacity(0)),
			style.Exit(style.Y(28), style.Opacity(0)),
			style.Dynamic(func() style.Attr {
				return ui.GradientFill(makeAmbientStageGradient(ctrl.AmbientColors.Get()))
			}),
		).Children(func() {
			// Full-bleed soft OKLab ambient glow orbs (no hard box clip boundaries).
			ui.Box().Style(
				style.Position(style.Absolute),
				style.Insets(0),
			).Draw(func(p *ui.Painter, r ui.Rect) {
				pal := ctrl.AmbientColors.Get()
				maxDim := max(r.W, r.H)
				p.FillRadialGradient(r, ui.RadialGradient{
					Center: ui.Point{X: 0.22, Y: 0.26},
					Radius: maxDim * 0.56,
					Oklab:  true,
					Stops: []ui.GradientStop{
						{Color: ambientColor(pal, 0, 0.34), At: 0.0},
						{Color: ambientColor(pal, 0, 0.12), At: 0.50},
						{Color: style.Transparent, At: 1.0},
					},
				}, 0)
				p.FillRadialGradient(r, ui.RadialGradient{
					Center: ui.Point{X: 0.80, Y: 0.78},
					Radius: maxDim * 0.54,
					Oklab:  true,
					Stops: []ui.GradientStop{
						{Color: ambientColor(pal, 1, 0.28), At: 0.0},
						{Color: ambientColor(pal, 1, 0.09), At: 0.52},
						{Color: style.Transparent, At: 1.0},
					},
				}, 0)
			})

			// Main vertical layout: top bar + split stage + bottom transport
			ui.Column().Style(
				style.Size(style.Fill, style.Fill),
				style.Padding(18, 34, 22, 34),
				style.Gap(16),
			).Children(func() {
				// --- Top Control Bar ---
				ui.Row().Style(
					style.Width(style.Fill),
					style.Height(40),
					style.Align(style.Center),
					style.Justify(style.SpaceBetween),
					style.Shrink(0),
				).Children(func() {
					ui.Row().Style(
						style.Gap(6),
						style.Padding(6, 12),
						style.Radius(999),
						style.Background(style.RGBA(255, 255, 255, 0.08)),
						style.BorderWidth(1),
						style.BorderColor(style.RGBA(255, 255, 255, 0.12)),
						style.Align(style.Center),
						style.Cursor(style.CursorPointer),
						style.Hover(style.Background(style.RGBA(255, 255, 255, 0.14))),
					).OnClick(func() {
						ctrl.SetNowPlayingOpen(false)
					}).Children(func() {
						VectorIcon("chevron_down", 15, colTextPrimary)
						ui.Text("收起").Style(style.FontSize(12), style.FontWeight(style.Medium), style.TextColor(colTextPrimary))
					})

					ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
						PillButton("黑胶唱片", func() bool { return showVinyl.Get() }, func() { showVinyl.Set(true) })
						PillButton("大图封面", func() bool { return !showVinyl.Get() }, func() { showVinyl.Set(false) })
						PillButton("译文", func() bool { return showTrans.Get() }, func() { showTrans.Set(!showTrans.Peek()) })
						IconButton("refresh", 32, 14, "重新匹配歌词", nil, func() {
							ctrl.RefetchLyrics()
						})
					})
				})

				// --- Split Center Stage ---
				ui.Row().Style(
					style.Grow(1),
					style.Width(style.Fill),
					style.MinHeight(0),
					style.Gap(48),
					style.Align(style.Center),
				).Children(func() {
					// LEFT: Vinyl Disc / Large Cover + Track Metadata
					ui.Column().Style(
						style.Width(390),
						style.Shrink(0),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Gap(22),
					).Children(func() {
						ui.Show(showVinyl, func() {
							// Turntable stage holding platter + pivoting tonearm
							ui.Box().Style(
								style.Size(336, 336),
								style.Align(style.Center),
								style.Justify(style.Center),
							).Children(func() {
								// Outer ambient platter ring with centered metallic spindle
								ui.Box().Style(
									style.Size(320, 320),
									style.Radius(160),
									style.Background(style.RGBA(255, 255, 255, 0.05)),
									style.BorderWidth(1),
									style.BorderColor(style.RGBA(255, 255, 255, 0.12)),
									style.Shadow(style.BoxShadow{X: 0, Y: 24, Blur: 60, Color: style.RGBA(0, 0, 0, 0.65)}),
									style.Align(style.Center),
									style.Justify(style.Center),
								).DrawOver(func(p *ui.Painter, r ui.Rect) {
									cx, cy := r.X+r.W/2, r.Y+r.H/2
									p.Fill(ui.Rect{X: cx - 9, Y: cy - 9, W: 18, H: 18}, style.Hex("#141418"), 9)
									p.Border(ui.Rect{X: cx - 9, Y: cy - 9, W: 18, H: 18}, style.RGBA(255, 255, 255, 0.45), 2.2, 9)
								}).Children(func() {
									// Spinning conic-gradient vinyl record
									ui.Box().Style(
										style.Size(296, 296),
										style.Radius(148),
										style.Align(style.Center),
										style.Justify(style.Center),
										ui.GradientFill(gradVinylDisc),
										ui.LivePose(func() style.Transform {
											return style.Transform{Rotate: spinProgress.Get() * 360.0}
										}),
									).Draw(func(p *ui.Painter, r ui.Rect) {
										cx, cy := r.X+r.W/2, r.Y+r.H/2
										for i := 0; i < 6; i++ {
											rad := r.W * (0.46 - float32(i)*0.036)
											var groove ui.Path
											groove.Circle(cx, cy, rad)
											alpha := float32(0.045)
											if i%2 == 0 {
												alpha = 0.08
											}
											p.StrokePath(&groove, 0.75, style.RGBA(255, 255, 255, alpha))
										}
									}).Children(func() {
										// Center album art label
										CoverArtDynamic(ctrl, func() string {
											return ctrl.CurrentTrack.Get().CoverURL
										}, 144, 72)
									})
								})

								// Pivoting brushed-metal Tonearm (drawn with strokeSeg for true angled geometry)
								ui.Box().Style(
									style.Position(style.Absolute),
									style.Top(0),
									style.Right(4),
									style.Size(140, 190),
									style.ZIndex(5),
								).Draw(func(p *ui.Painter, r ui.Rect) {
									pivotX, pivotY := r.X+r.W-26, r.Y+24
									armAngle := float64(armAngleAnim.Get())
									armLen := float32(142)
									endX := pivotX + float32(math.Sin(armAngle))*armLen
									endY := pivotY + float32(math.Cos(armAngle))*armLen
									headX := endX - float32(math.Cos(armAngle))*15
									headY := endY + float32(math.Sin(armAngle))*15

									// Pivot housing
									p.Shadow(ui.Rect{X: pivotX - 18, Y: pivotY - 18, W: 36, H: 36}, 18, 0, 6, 14, 0, style.RGBA(0, 0, 0, 0.55))
									p.Fill(ui.Rect{X: pivotX - 16, Y: pivotY - 16, W: 32, H: 32}, style.Hex("#2A2A34"), 16)
									p.Border(ui.Rect{X: pivotX - 16, Y: pivotY - 16, W: 32, H: 32}, style.RGBA(255, 255, 255, 0.24), 1.5, 16)
									p.Fill(ui.Rect{X: pivotX - 6, Y: pivotY - 6, W: 12, H: 12}, style.Hex("#D4D4DC"), 6)

									// Angled arm tube shadow + brushed metallic shaft
									strokeSeg(p, pivotX+2, pivotY+4, endX+2, endY+4, 6.0, style.RGBA(0, 0, 0, 0.42))
									strokeSeg(p, pivotX, pivotY, endX, endY, 4.4, style.Hex("#D4D4DD"))
									// Headshell cartridge & stylus accent
									strokeSeg(p, endX, endY, headX, headY, 8.5, style.Hex("#1E1E26"))
									strokeSeg(p, endX, endY, headX, headY, 2.2, colRose)
								})
							})
						}, func() {
							// Large crisp rounded album cover
							ui.Box().Style(
								style.Radius(20),
								style.Shadow(style.BoxShadow{X: 0, Y: 28, Blur: 64, Color: style.RGBA(0, 0, 0, 0.65)}),
								ui.Animate(trSpring),
								style.Enter(style.Scale(0.92), style.Opacity(0)),
							).Children(func() {
								CoverArtDynamic(ctrl, func() string {
									return ctrl.CurrentTrack.Get().CoverURL
								}, 318, 20)
							})
						})

						// Track Title / Artist / Quick Actions
						ui.Column().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(5)).Children(func() {
							ui.Text(func() string {
								t := ctrl.CurrentTrack.Get().Title
								if t == "" {
									return "未在播放"
								}
								return t
							}).Style(
								style.FontSize(24),
								style.FontWeight(style.Bold),
								style.TextColor(colTextPrimary),
								style.TextAlign(style.Center),
								style.NoWrap(true),
								style.Ellipsis("…"),
							)
							ui.Text(func() string {
								tr := ctrl.CurrentTrack.Get()
								if tr.Artist == "" && tr.Album == "" {
									return "选择一首歌曲开启沉浸体验"
								}
								if tr.Album != "" {
									return tr.Artist + " · " + tr.Album
								}
								return tr.Artist
							}).Style(
								style.FontSize(13.5),
								style.TextColor(colTextSecondary),
								style.TextAlign(style.Center),
								style.NoWrap(true),
								style.Ellipsis("…"),
							)
							ui.Row().Style(style.Gap(10), style.Padding(8, 0, 0, 0), style.Align(style.Center)).Children(func() {
								IconButton("heart", 36, 17, "红心收藏", func() bool {
									return ctrl.CurrentTrack.Get().IsStarred
								}, func() {
									cur := ctrl.CurrentTrack.Peek()
									if cur.ID != "" {
										ctrl.ToggleStar(cur.ID)
									}
								})
								IconButton("dislike", 36, 16, "不再推荐", nil, func() {
									cur := ctrl.CurrentTrack.Peek()
									if cur.ID != "" {
										ctrl.ToggleDislike(cur.ID)
									}
								})
								IconButton("download", 36, 16, "离线缓存", nil, func() {
									cur := ctrl.CurrentTrack.Peek()
									if cur.ID != "" {
										ctrl.CacheTrack(cur.ID)
									}
								})
								// Lyric offset tweak pill (-0.5s / +0.5s)
								ui.Row().Style(
									style.Gap(4),
									style.Padding(3, 8),
									style.Radius(999),
									style.Background(style.RGBA(255, 255, 255, 0.08)),
									style.BorderWidth(1),
									style.BorderColor(style.RGBA(255, 255, 255, 0.12)),
									style.Align(style.Center),
								).Children(func() {
									ui.Box().Style(
										style.Padding(2, 6),
										style.Radius(6),
										style.Cursor(style.CursorPointer),
										style.Hover(style.Background(colHoverSoft)),
									).OnClick(func() {
										ctrl.AdjustLyricOffset(-500)
									}).Children(func() {
										ui.Text("-0.5s").Style(style.FontSize(11), style.TextColor(colTextSecondary))
									})
									ui.Text(func() string {
										off := ctrl.LyricOffsetMS.Get()
										return fmt.Sprintf("%+.1fs", float64(off)/1000.0)
									}).Style(style.FontSize(11), style.FontWeight(style.Medium), style.TextColor(colTextPrimary), style.Width(38), style.TextAlign(style.Center))
									ui.Box().Style(
										style.Padding(2, 6),
										style.Radius(6),
										style.Cursor(style.CursorPointer),
										style.Hover(style.Background(colHoverSoft)),
									).OnClick(func() {
										ctrl.AdjustLyricOffset(500)
									}).Children(func() {
										ui.Text("+0.5s").Style(style.FontSize(11), style.TextColor(colTextSecondary))
									})
								})
							})
						})
					})

					// RIGHT: Smooth karaoke lyrics stage with el.Mask top/bottom fade
					ui.Box().Style(
						style.Grow(1),
						style.Height(style.Fill),
						style.MinWidth(0),
						style.MinHeight(0),
					).Mask(ui.Mask{Image: gradLyricFade}).Children(func() {
						lyricScroll = ui.ScrollView().Style(
							style.Size(style.Fill, style.Fill),
							style.Overflow(style.Scroll),
						)
						lyricScroll.Children(func() {
							ui.Dynamic(func() {
								lines := ctrl.LyricLines.Get()
								if len(lines) == 0 {
									msg := "暂无滚动歌词"
									sub := "纯音乐或正在匹配歌词"
									if ctrl.LyricsLoading.Get() {
										msg = "正在匹配歌词…"
										sub = "请稍候片刻"
									} else if errMsg := ctrl.LyricsError.Get(); errMsg != "" {
										msg = "歌词加载失败"
										sub = errMsg
									}
									EmptyState("sparkles", msg, sub, "重新匹配", func() {
										ctrl.RefetchLyrics()
									})
									return
								}

								ui.Column().Style(
									style.Width(style.Fill),
									style.Padding(140, 12, 180, 12),
									style.Gap(18),
								).Children(func() {
									for i, ln := range lines {
										idx := i
										line := ln
										isActive := func() bool {
											return ctrl.ActiveLineIdx.Get() == idx
										}
										ui.Column().Style(
											style.Width(style.Fill),
											style.Gap(4),
											style.Padding(6, 12),
											style.Radius(12),
											style.Cursor(style.CursorPointer),
											ui.Animate(trInteractive),
											style.Hover(style.Background(style.RGBA(255, 255, 255, 0.06))),
										).OnClick(func() {
											ctrl.Seek(line.TimeMS)
										}).Children(func() {
											// Karaoke wipe layer shrink-wrapped to text width using s.Direction(s.Stacked)
											ui.Box().Style(
												style.MaxWidth(style.Fill),
												style.Direction(style.Stacked),
												style.Justify(style.Start),
												style.Align(style.Start),
											).Children(func() {
												// Base text layer
												ui.Text(line.Text).Style(
													style.FontSize(22),
													style.FontWeight(style.Medium),
													style.LineHeight(1.38),
													style.Dynamic(func() style.Attr {
														if isActive() {
															return style.Of(
																style.FontSize(28),
																style.FontWeight(style.Bold),
																style.TextColor(style.RGBA(255, 255, 255, 0.34)),
															)
														}
														diff := idx - ctrl.ActiveLineIdx.Get()
														if diff < 0 {
															diff = -diff
														}
														alpha := float32(0.42)
														if diff == 1 {
															alpha = 0.54
														} else if diff > 3 {
															alpha = 0.24
														}
														return style.TextColor(style.RGBA(255, 255, 255, alpha))
													}),
												)
												// Bright white karaoke sweep clipped strictly to the text box width
												ui.Show(isActive, func() {
													ui.Box().Style(
														style.Background(style.Transparent),
														style.ClipInset(func() style.Inset {
															prog := ctrl.LineProgress.Get()
															if prog <= 0 {
																return style.Inset{Right: 100, Percent: true}
															}
															if prog >= 1 {
																return style.Inset{Right: 0.001, Percent: true}
															}
															return style.Inset{Right: float32((1.0 - prog) * 100.0), Percent: true}
														}),
													).Children(func() {
														ui.Text(line.Text).Style(
															style.FontSize(28),
															style.FontWeight(style.Bold),
															style.LineHeight(1.38),
															style.TextColor(colWhite),
															ui.TextShadow(0, 1, 6, style.RGBA(250, 45, 72, 0.22)),
														)
													})
												})
											})

											// Optional translation line
											ui.Show(func() bool {
												return showTrans.Get() && line.Trans != ""
											}, func() {
												ui.Text(line.Trans).Style(
													style.FontSize(14),
													style.Dynamic(func() style.Attr {
														if isActive() {
															return style.TextColor(style.RGBA(255, 255, 255, 0.78))
														}
														return style.TextColor(style.RGBA(255, 255, 255, 0.32))
													}),
												)
											})
										})
									}
								})
							})
						})
					})
				})

				// --- Bottom Immersive Transport Bar ---
				ui.Column().Style(
					style.Width(style.Fill),
					style.Gap(10),
					style.Shrink(0),
				).Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Center)).Children(func() {
						ui.Text(func() string {
							return formatDuration(ctrl.PositionMS.Get())
						}).Style(style.Width(42), style.FontSize(11.5), style.TextColor(colTextSecondary))
						ui.Box().Style(style.Grow(1)).Children(func() {
							InteractiveScrubBar(ctrl, 18)
						})
						ui.Text(func() string {
							return formatDuration(ctrl.DurationMS.Get())
						}).Style(style.Width(42), style.TextAlign(style.End), style.FontSize(11.5), style.TextColor(colTextSecondary))
					})

					ui.Row().Style(
						style.Width(style.Fill),
						style.Align(style.Center),
						style.Justify(style.SpaceBetween),
					).Children(func() {
						// Left spacer / audio-reactive PCM visualizer
						ui.Row().Style(style.Width(180), style.Gap(10), style.Align(style.Center)).Children(func() {
							AudioReactiveBars(ctrl, 20)
							ui.Text(func() string {
								if ctrl.IsPlaying.Get() {
									return "实时频谱 · 播放中"
								}
								return "已暂停"
							}).Style(style.FontSize(11.5), style.TextColor(colTextMuted))
						})

						// Center main transport controls
						ui.Row().Style(style.Gap(16), style.Align(style.Center)).Children(func() {
							modeIcon := func() (string, style.Color) {
								switch ctrl.PlayMode.Get() {
								case nativeapp.PlayModeShuffle:
									return "shuffle", colRose
								case nativeapp.PlayModeRepeat:
									return "repeat", colRose
								default:
									return "sequence", colTextSecondary
								}
							}
							ui.Box().Style(
								style.Size(34, 34),
								style.Radius(17),
								style.Align(style.Center),
								style.Justify(style.Center),
								style.Cursor(style.CursorPointer),
								style.Hover(style.Background(colHoverSoft)),
							).OnClick(func() { ctrl.CyclePlayMode() }).Children(func() {
								DynamicVectorIcon(16, modeIcon)
							})

							IconButton("prev", 40, 20, "上一首", nil, func() { ctrl.Prev() })
							ui.Box().Style(
								style.Size(52, 52),
								style.Radius(26),
								style.Background(colWhite),
								style.Align(style.Center),
								style.Justify(style.Center),
								style.Cursor(style.CursorPointer),
								style.Shadow(style.BoxShadow{X: 0, Y: 8, Blur: 24, Color: style.RGBA(0, 0, 0, 0.45)}),
								ui.Animate(trSpring),
								style.Hover(style.Scale(1.08)),
								style.Pressed(style.Scale(0.91)),
							).OnClick(func() { ctrl.TogglePlay() }).Children(func() {
								DynamicVectorIcon(20, func() (string, style.Color) {
									if ctrl.IsPlaying.Get() {
										return "pause", colBase
									}
									return "play", colBase
								})
							})
							IconButton("next", 40, 20, "下一首", nil, func() { ctrl.Next() })
							IconButton("queue", 36, 16, "播放队列", func() bool {
								return ctrl.QueueDrawerOpen.Get()
							}, func() {
								ctrl.SetQueueDrawerOpen(!ctrl.QueueDrawerOpen.Peek())
							})
						})

						// Right volume control
						ui.Row().Style(style.Width(180), style.Gap(8), style.Align(style.Center), style.Justify(style.End)).Children(func() {
							IconButton("volume", 30, 15, "静音", func() bool {
								return ctrl.Muted.Get()
							}, func() {
								ctrl.ToggleMute()
							})
							ui.Slider(ctrl.Volume, 0, 1).Style(style.Width(100))
						})
					})
				})
			})
		})
	})
}

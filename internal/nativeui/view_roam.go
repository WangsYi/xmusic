package nativeui

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"xmusic/internal/nativeapp"
)

// BuildRoamView renders the Hero 私人漫游 stage with OKLab cover ambient gradient,
// spinning vinyl / cover preview, mode pills, and the 20-song 今日推荐 shelf.
func BuildRoamView(ctrl *nativeapp.Controller) {
	vinylSpin := ui.Keyframes([]ui.Keyframe{
		{Value: 0},
		{At: 16 * time.Second, Value: 360, Ease: ui.Linear},
	}, ui.KeyframeOptions{Repeat: ui.RepeatForever})
	// Keep 0% idle CPU when paused.
	ui.Effect(func() {
		if ctrl.IsPlaying.Get() {
			vinylSpin.Play([]ui.Keyframe{
				{Value: vinylSpin.Peek()},
				{At: 16 * time.Second, Value: vinylSpin.Peek() + 360, Ease: ui.Linear},
			}, ui.KeyframeOptions{Repeat: ui.RepeatForever})
		} else {
			vinylSpin.Stop()
		}
	})

	useVinyl := ui.NewSignal(true)
	modes := []nativeapp.RoamMode{
		nativeapp.RoamDefault,
		nativeapp.RoamFamiliar,
		nativeapp.RoamExplore,
		nativeapp.RoamScene,
		nativeapp.RoamHeart,
	}

	ui.ScrollView().Style(
		style.Size(style.Fill, style.Fill),
		style.Overflow(style.Scroll),
		ui.Animate(trPageEnter),
		style.Enter(style.Opacity(0), style.Y(10)),
	).Children(func() {
		ui.Column().Style(
			style.Width(style.Fill),
			style.Padding(20, 28, 36, 28),
			style.Gap(28),
		).Children(func() {
			// --- Hero 私人漫游 Card ---
			ui.Box().Style(
				style.Width(style.Fill),
				style.Radius(20),
				style.Overflow(style.Clip),
				style.BorderWidth(1),
				style.BorderColor(style.RGBA(255, 255, 255, 0.09)),
				style.Shadow(style.BoxShadow{X: 0, Y: 18, Blur: 48, Color: style.RGBA(0, 0, 0, 0.45)}),
				ui.Animate(trSpring),
				style.Enter(style.Opacity(0), style.Y(10), style.Scale(0.985)),
				style.Dynamic(func() style.Attr {
					return ui.GradientFill(makeAmbientHeroGradient(ctrl.AmbientColors.Get()))
				}),
			).Children(func() {
				// Smooth decorative radial ambient glow behind artwork (no hard clip edge).
				ui.Box().Style(
					style.Position(style.Absolute),
					style.Insets(0),
				).Draw(func(p *ui.Painter, r ui.Rect) {
					pal := ctrl.AmbientColors.Get()
					p.FillRadialGradient(r, ui.RadialGradient{
						Center: ui.Point{X: 0.16, Y: 0.45},
						Radius: min(r.W*0.48, 360),
						Oklab:  true,
						Stops: []ui.GradientStop{
							{Color: ambientColor(pal, 0, 0.28), At: 0.0},
							{Color: ambientColor(pal, 1, 0.10), At: 0.52},
							{Color: style.Transparent, At: 1.0},
						},
					}, 0)
				})

				ui.Row().Style(
					style.Width(style.Fill),
					style.Padding(26, 30),
					style.Gap(28),
					style.Align(style.Center),
				).Children(func() {
					// Left: Spinning mini vinyl disc OR crisp rounded cover art (click to toggle fullscreen lyrics).
					ui.Box().Style(
						style.Size(192, 192),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Shrink(0),
						style.Cursor(style.CursorPointer),
					).Tooltip("点击展开沉浸歌词").OnClick(func() {
						ctrl.SetNowPlayingOpen(true)
					}).Children(func() {
						ui.Show(useVinyl, func() {
							// Outer dark vinyl platter with conic sheen & centered spindle pin.
							ui.Box().Style(
								style.Size(186, 186),
								style.Radius(93),
								style.Align(style.Center),
								style.Justify(style.Center),
								style.BorderWidth(2),
								style.BorderColor(style.RGBA(255, 255, 255, 0.12)),
								style.Shadow(style.BoxShadow{X: 0, Y: 12, Blur: 32, Color: style.RGBA(0, 0, 0, 0.65)}),
								ui.GradientFill(gradVinylDisc),
								ui.LivePose(ui.AnimatedPose{Rotate: vinylSpin}),
							).Draw(func(p *ui.Painter, r ui.Rect) {
								cx, cy := r.X+r.W/2, r.Y+r.H/2
								for _, frac := range []float32{0.44, 0.39, 0.34, 0.29} {
									var g ui.Path
									g.Circle(cx, cy, r.W*frac)
									p.StrokePath(&g, 0.7, style.RGBA(255, 255, 255, 0.055))
								}
							}).DrawOver(func(p *ui.Painter, r ui.Rect) {
								cx, cy := r.X+r.W/2, r.Y+r.H/2
								p.Fill(ui.Rect{X: cx - 7, Y: cy - 7, W: 14, H: 14}, colBase, 7)
								p.Border(ui.Rect{X: cx - 7, Y: cy - 7, W: 14, H: 14}, style.RGBA(255, 255, 255, 0.36), 1.8, 7)
							}).Children(func() {
								CoverArtDynamic(ctrl, func() string {
									cur := ctrl.CurrentTrack.Get()
									if cur.CoverURL != "" {
										return cur.CoverURL
									}
									roam := ctrl.RoamTracks.Get()
									if len(roam) > 0 {
										return roam[0].CoverURL
									}
									return ""
								}, 96, 48)
							})
						}, func() {
							ui.Box().Style(
								style.Shadow(style.BoxShadow{X: 0, Y: 12, Blur: 30, Color: style.RGBA(0, 0, 0, 0.55)}),
								style.Radius(16),
							).Children(func() {
								CoverArtDynamic(ctrl, func() string {
									cur := ctrl.CurrentTrack.Get()
									if cur.CoverURL != "" {
										return cur.CoverURL
									}
									roam := ctrl.RoamTracks.Get()
									if len(roam) > 0 {
										return roam[0].CoverURL
									}
									return ""
								}, 178, 16)
							})
						})

						// Small corner switch pill (唱片 / 封面)
						ui.Box().Style(
							style.Position(style.Absolute),
							style.Right(0),
							style.Bottom(0),
							style.Padding(4, 9),
							style.Radius(999),
							style.Background(style.RGBA(12, 12, 16, 0.85)),
							style.BorderWidth(1),
							style.BorderColor(colBorderStrong),
							style.ZIndex(4),
							style.Cursor(style.CursorPointer),
							style.Hover(style.Background(colCardHover)),
						).OnClick(func() {
							useVinyl.Set(!useVinyl.Peek())
						}).Children(func() {
							ui.Text(func() string {
								if useVinyl.Get() {
									return "封面"
								}
								return "唱片"
							}).Style(style.FontSize(10.5), style.FontWeight(style.Medium), style.TextColor(colTextSecondary))
						})
					})

					// Right: Hero metadata, mode pills, controls.
					ui.Column().Style(
						style.Grow(1),
						style.MinWidth(0),
						style.Gap(12),
					).Children(func() {
						// Eyebrow tag row
						ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
							ui.Row().Style(
								style.Gap(5),
								style.Padding(3, 10),
								style.Radius(999),
								style.Background(colRoseSoft),
								style.BorderWidth(1),
								style.BorderColor(colRoseBorder),
								style.Align(style.Center),
							).Children(func() {
								VectorIcon("sparkles", 12, style.Hex("#FF7B8E"))
								ui.Text("私人漫游").Style(
									style.FontSize(11),
									style.FontWeight(style.Semibold),
									style.TextColor(style.Hex("#FF8A9B")),
								)
							})
							ui.Show(func() bool {
								cur := ctrl.CurrentTrack.Get()
								return cur.Reason != ""
							}, func() {
								ui.Text(func() string {
									return ctrl.CurrentTrack.Get().Reason
								}).Style(style.FontSize(11.5), style.TextColor(colTextSecondary))
							})
						})

						// Hero title & artist
						ui.Column().Style(style.Gap(4), style.MinWidth(0)).Children(func() {
							ui.Text(func() string {
								cur := ctrl.CurrentTrack.Get()
								if cur.Title != "" {
									return cur.Title
								}
								roam := ctrl.RoamTracks.Get()
								if len(roam) > 0 {
									return roam[0].Title
								}
								return "探索你的专属声景"
							}).Style(
								style.FontSize(30),
								style.FontWeight(style.Bold),
								style.TextColor(colTextPrimary),
								style.LetterSpacing(-0.6),
								style.NoWrap(true),
								style.Ellipsis("…"),
							)
							ui.Text(func() string {
								cur := ctrl.CurrentTrack.Get()
								if cur.Artist != "" {
									s := cur.Artist
									if cur.Album != "" {
										s += " · " + cur.Album
									}
									return s
								}
								roam := ctrl.RoamTracks.Get()
								if len(roam) > 0 && roam[0].Artist != "" {
									return roam[0].Artist
								}
								return "根据你的听歌品味实时编排下一首"
							}).Style(
								style.FontSize(14),
								style.TextColor(colTextSecondary),
								style.NoWrap(true),
								style.Ellipsis("…"),
							)
						})

						// Live lyric preview line
						ui.Show(func() bool {
							return ctrl.CurrentLyricText.Get() != "" && ctrl.CurrentTrack.Get().ID != ""
						}, func() {
							ui.Text(func() string {
								return ctrl.CurrentLyricText.Get()
							}).Style(
								style.FontSize(13),
								style.TextColor(style.RGBA(255, 255, 255, 0.72)),
								style.NoWrap(true),
								style.Ellipsis("…"),
							)
						})

						// Roam mode selector pills
						ui.Row().Style(style.Gap(7), style.Wrap(true), style.Padding(2, 0)).Children(func() {
							for _, m := range modes {
								mode := m
								PillButton(roamModeLabel(mode), func() bool {
									return ctrl.RoamMode.Get() == mode
								}, func() {
									ctrl.SetRoamMode(mode)
								})
							}
						})

						// Primary playback controls row
						ui.Row().Style(style.Gap(10), style.Align(style.Center), style.Padding(4, 0, 0, 0)).Children(func() {
							// Big play/pause CTA
							ui.Row().Style(
								style.Gap(8),
								style.Padding(10, 22),
								style.Radius(999),
								style.Background(colRose),
								style.Align(style.Center),
								style.Cursor(style.CursorPointer),
								style.Shadow(style.BoxShadow{X: 0, Y: 6, Blur: 20, Color: style.RGBA(250, 45, 72, 0.40)}),
								ui.Animate(trSpring),
								style.Hover(style.Background(colRoseHover), style.Scale(1.04)),
								style.Pressed(style.Scale(0.94)),
							).OnClick(func() {
								cur := ctrl.CurrentTrack.Peek()
								if cur.ID != "" {
									ctrl.TogglePlay()
									return
								}
								roam := ctrl.RoamTracks.Peek()
								if len(roam) > 0 {
									ctrl.PlayQueue(roam, 0)
									return
								}
								ctrl.RefreshDiscover(true)
							}).Children(func() {
								DynamicVectorIcon(15, func() (string, style.Color) {
									if ctrl.IsPlaying.Get() {
										return "pause", colWhite
									}
									return "play", colWhite
								})
								ui.Text(func() string {
									if ctrl.IsPlaying.Get() {
										return "暂停漫游"
									}
									return "开始漫游"
								}).Style(style.FontSize(13.5), style.FontWeight(style.Semibold), style.TextColor(colWhite))
							})

							IconButton("heart", 38, 17, "红心收藏", func() bool {
								return ctrl.CurrentTrack.Get().IsStarred
							}, func() {
								cur := ctrl.CurrentTrack.Peek()
								if cur.ID != "" {
									ctrl.ToggleStar(cur.ID)
								}
							})
							IconButton("dislike", 38, 16, "不喜欢并切歌", nil, func() {
								cur := ctrl.CurrentTrack.Peek()
								if cur.ID != "" {
									ctrl.ToggleDislike(cur.ID)
								}
							})
							IconButton("next", 38, 17, "跳过下一首", nil, func() {
								ctrl.Next()
							})
							IconButton("refresh", 36, 15, "换一批推荐", nil, func() {
								ctrl.RefreshDiscover(true)
							})
						})
					})
				})
			})

			// --- 今日推荐 20-song card shelf ---
			ui.Column().Style(style.Gap(14)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
					SectionHeading("今日推荐", "每天为你精选 20 首契合口味的曲目")
					ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
						ActionButton("播放全部", "play", false, func() {
							daily := ctrl.DailyTracks.Peek()
							if len(daily) > 0 {
								ctrl.PlayQueue(daily, 0)
							}
						})
					})
				})

				ui.Dynamic(func() {
					daily := ctrl.DailyTracks.Get()
					loading := ctrl.DiscoverLoading.Get()
					if len(daily) == 0 {
						if loading {
							EmptyState("sparkles", "正在编排今日歌单…", "结合近期听歌记录与红心偏好", "", nil)
						} else {
							EmptyState("music", "暂无推荐曲目", "点击右上角刷新推荐，或在顶部搜索 Bilibili / YouTube 歌曲", "刷新推荐", func() {
								ctrl.RefreshDiscover(true)
							})
						}
						return
					}
					ui.ScrollView().Style(
						style.Width(style.Fill),
						style.Overflow(style.ScrollX),
					).Children(func() {
						ui.Row().Style(
							style.Gap(14),
							style.Padding(4, 2, 10, 2),
						).Children(func() {
							for i, tr := range daily {
								idx := i
								track := tr
								ui.Column().Style(
									style.Width(152),
									style.Shrink(0),
									style.Padding(10),
									style.Gap(8),
									style.Radius(14),
									style.Background(colElevated),
									style.BorderWidth(1),
									style.BorderColor(colBorder),
									style.Cursor(style.CursorPointer),
									ui.Animate(trSpring),
									style.Hover(style.Background(colCardHover), style.BorderColor(colBorderStrong), style.Translate(0, -4), style.Scale(1.02)),
									style.Pressed(style.Scale(0.97)),
								).OnClick(func() {
									ctrl.PlayQueue(daily, idx)
								}).ContextMenu(TrackContextMenu(ctrl, track, nil)).Children(func() {
									ui.Box().Style(style.Size(130, 130)).Children(func() {
										CoverArt(ctrl, track.CoverURL, 130, 10)
										// Bottom-right rank pill
										ui.Box().Style(
											style.Position(style.Absolute),
											style.Left(6),
											style.Top(6),
											style.Padding(2, 6),
											style.Radius(6),
											style.Background(style.RGBA(12, 12, 16, 0.78)),
										).Children(func() {
											ui.Text(fmt.Sprintf("%02d", idx+1)).Style(
												style.FontSize(10),
												style.FontWeight(style.Bold),
												style.TextColor(colTextPrimary),
											)
										})
									})
									ui.Column().Style(style.Gap(2), style.MinWidth(0)).Children(func() {
										ui.Text(track.Title).Style(
											style.FontSize(12.5),
											style.FontWeight(style.Semibold),
											style.TextColor(colTextPrimary),
											style.NoWrap(true),
											style.Ellipsis("…"),
										)
										ui.Text(track.Artist).Style(
											style.FontSize(11),
											style.TextColor(colTextMuted),
											style.NoWrap(true),
											style.Ellipsis("…"),
										)
									})
								})
							}
						})
					})
				})
			})

			// --- 漫游候选队列 ---
			ui.Dynamic(func() {
				roam := ctrl.RoamTracks.Get()
				if len(roam) == 0 {
					return
				}
				ui.Column().Style(style.Gap(10)).Children(func() {
					SectionHeading("漫游候选", fmt.Sprintf("当前「%s」模式共 %d 首", roamModeLabel(ctrl.RoamMode.Get()), len(roam)))
					ui.Column().Style(
						style.Width(style.Fill),
						style.Padding(6),
						style.Radius(16),
						style.Background(colElevated),
						style.BorderWidth(1),
						style.BorderColor(colBorder),
						style.Gap(2),
					).Children(func() {
						limit := min(len(roam), 10)
						for i := 0; i < limit; i++ {
							idx := i
							TrackRowView(ctrl, idx, roam[idx], true, func() {
								ctrl.PlayQueue(roam, idx)
							}, nil)
						}
					})
				})
			})
		})
	})
}

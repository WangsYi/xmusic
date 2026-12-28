package nativeui

import (
	"fmt"
	"runtime"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"xmusic/internal/nativeapp"
)

// BuildMainView builds the root pure-Go GPU desktop UI for XMusic.
// It uses zero WebView/HTML/CSS/JS and keeps idle CPU near 0% when paused.
func BuildMainView(ctrl *nativeapp.Controller) func() {
	return func() {
		ctx := ui.Current()
		ApplyStudioTheme(ctx)
		if ctrl != nil {
			ctrl.AttachUI(ctx)
		}

		paletteOpen := ui.NewSignal(false)
		searchDraft := ui.NewSignal(ctrl.SearchQuery.Peek())
		searchSrc := ui.NewSignal(ctrl.SearchSource.Peek())
		isCompact := ui.NewMemo(func() bool {
			if runtime.GOOS == "android" || runtime.GOOS == "ios" {
				return true
			}
			w := ctx.Size().Get().Width
			return w > 0 && w < 720
		})

		ui.Watch(func() string { return ctrl.SearchQuery.Get() }, func(v, _ string) {
			if searchDraft.Peek() != v {
				searchDraft.Set(v)
			}
		})
		ui.Watch(func() string { return ctrl.SearchSource.Get() }, func(v, _ string) {
			if v != "" && searchSrc.Peek() != v {
				searchSrc.Set(v)
			}
		})

		// Global window shortcuts (Cmd+K / Ctrl+K command palette, Escape closes overlays)
		ui.Shortcut(ui.Cmd, ui.KeyK, func() {
			paletteOpen.Set(!paletteOpen.Peek())
		})
		ui.Shortcut(0, ui.KeyEscape, func() {
			if paletteOpen.Peek() {
				paletteOpen.Set(false)
			} else if ctrl.QueueDrawerOpen.Peek() {
				ctrl.SetQueueDrawerOpen(false)
			} else if ctrl.NowPlayingOpen.Peek() {
				ctrl.SetNowPlayingOpen(false)
			}
		})

		submitTopSearch := func() {
			q := searchDraft.Peek()
			src := searchSrc.Peek()
			if src == "" {
				src = "local"
			}
			ctrl.SetTab(nativeapp.TabSearch)
			ctrl.Search(src, q, false)
		}

		// Root container with Obsidian background
		ui.Box().Style(
			style.Size(style.Fill, style.Fill),
			style.Background(colBase),
			style.Overflow(style.Clip),
		).Children(func() {
			// Primary workspace layout: Sidebar | (TitleBar + Content) above Floating Player Bar
			ui.Row().Style(style.Size(style.Fill, style.Fill)).Children(func() {
				ui.Show(func() bool { return !isCompact.Get() }, func() {
					buildSidebar(ctrl)
				})

				// Right column: Custom frameless TitleBar + active view + space for Player Bar
				ui.Column().Style(
					style.Grow(1),
					style.Height(style.Fill),
					style.MinWidth(0),
					style.MinHeight(0),
					style.Background(colBase),
				).Children(func() {
					ui.Show(func() bool { return !isCompact.Get() }, func() {
						buildTitleBar(ctx, ctrl, searchDraft, searchSrc, submitTopSearch, func() {
							paletteOpen.Set(true)
						})
					})

					// Animated main content area (leaves bottom padding for player bar + optional mobile nav)
					ui.Box().Style(
						style.Grow(1),
						style.Width(style.Fill),
						style.MinHeight(0),
						style.Dynamic(func() style.Attr {
							if isCompact.Get() {
								return style.Padding(0, 0, 128, 0)
							}
							return style.Padding(0, 0, 82, 0)
						}),
						style.Overflow(style.Clip),
					).Children(func() {
						ui.Dynamic(func() {
							tab := ctrl.ActiveTab.Get()
							switch tab {
							case nativeapp.TabCharts:
								BuildChartsView(ctrl)
							case nativeapp.TabLibrary:
								BuildLibraryView(ctrl)
							case nativeapp.TabPlaylists:
								BuildPlaylistsView(ctrl)
							case nativeapp.TabSearch:
								BuildSearchView(ctrl)
							case nativeapp.TabSettings:
								BuildSettingsView(ctrl)
							default:
								BuildRoamView(ctrl)
							}
						})
					})
				})
			})

			// Floating glass bottom Player Bar (desktop) OR compact player + bottom tab bar (mobile)
			ui.Show(func() bool { return isCompact.Get() }, func() {
				buildMobileBottomChrome(ctrl)
			}, func() {
				buildPlayerBar(ctrl)
			})

			// Slide-in Queue Drawer overlay
			BuildQueueDrawer(ctrl)

			// Apple Music-style Fullscreen Vinyl Lyrics stage
			BuildFullscreenLyricsView(ctrl)

			// Ctrl+K / Cmd+K Spotlight Command Palette
			BuildCommandPalette(ctrl, paletteOpen)

			// Transient Toast overlay
			ToastOverlay(ctrl)
		})
	}
}

func buildTitleBar(
	ctx *ui.Context,
	ctrl *nativeapp.Controller,
	searchDraft *ui.Signal[string],
	searchSrc *ui.Signal[string],
	onSearch func(),
	onOpenPalette func(),
) {
	tb := ctx.TitleBar()

	ui.Row().DragWindow().Style(
		style.Width(style.Fill),
		style.Shrink(0),
		style.Align(style.Center),
		style.Justify(style.SpaceBetween),
		style.Gap(12),
		style.Background(style.RGBA(12, 12, 15, 0.86)),
		style.BorderWidth(0, 0, 1, 0),
		style.BorderColor(colBorder),
		style.Dynamic(func() style.Attr {
			b := tb.Get()
			h := max(b.Height, float32(54))
			padR := float32(16)
			if b.Right > 0 {
				padR = b.Right + 10
			} else if runtime.GOOS != "darwin" {
				padR = 8
			}
			return style.Of(
				style.Height(h),
				style.Padding(0, padR, 0, 16),
			)
		}),
	).Children(func() {
		// Left subtle spacer / current view pill
		ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Shrink(0)).Children(func() {
			ui.Text(func() string {
				switch ctrl.ActiveTab.Get() {
				case nativeapp.TabCharts:
					return "热歌榜单"
				case nativeapp.TabLibrary:
					return "我的曲库"
				case nativeapp.TabPlaylists:
					return "我的歌单"
				case nativeapp.TabSearch:
					return "全网搜索"
				case nativeapp.TabSettings:
					return "设置中心"
				default:
					return "私人漫游"
				}
			}).Style(
				style.FontSize(13.5),
				style.FontWeight(style.Semibold),
				style.TextColor(colTextSecondary),
				style.NoWrap(true),
			)
		})

		// Prominent centered live Search box with 曲库 / Bilibili / YouTube source pills
		ui.Row().Style(
			style.Grow(1),
			style.MaxWidth(560),
			style.Height(36),
			style.Padding(0, 8, 0, 6),
			style.Gap(6),
			style.Radius(999),
			style.Align(style.Center),
			style.Background(colInput),
			style.BorderWidth(1),
			style.BorderColor(colBorder),
			ui.Animate(trFast),
			style.Hover(style.Background(colInputHover), style.BorderColor(colBorderStrong)),
		).Children(func() {
			// Compact source switcher pills inside search bar
			ui.Row().Style(
				style.Gap(2),
				style.Padding(2),
				style.Radius(999),
				style.Background(style.RGBA(0, 0, 0, 0.28)),
				style.Shrink(0),
			).Children(func() {
				for _, opt := range []struct{ id, label string }{
					{"local", "曲库"},
					{"bilibili", "B站"},
					{"youtube", "YT"},
				} {
					o := opt
					ui.Box().Style(
						style.Padding(3, 8),
						style.Radius(999),
						style.Cursor(style.CursorPointer),
						style.Dynamic(func() style.Attr {
							if searchSrc.Get() == o.id {
								return style.Background(colRose)
							}
							return style.Background(style.Transparent)
						}),
					).OnClick(func() {
						searchSrc.Set(o.id)
						if searchDraft.Peek() != "" {
							onSearch()
						}
					}).Children(func() {
						ui.Text(o.label).Style(
							style.FontSize(10.5),
							style.FontWeight(style.Semibold),
							style.NoWrap(true),
							style.Dynamic(func() style.Attr {
								if searchSrc.Get() == o.id {
									return style.TextColor(colWhite)
								}
								return style.TextColor(colTextMuted)
							}),
						)
					})
				}
			})

			VectorIcon("search", 13.5, colTextMuted)
			ui.TextInput(searchDraft).
				Placeholder("搜索歌曲、歌手或 BV 号…").
				OnSubmit(onSearch).
				Style(
					style.Grow(1),
					style.Background(style.Transparent),
					style.BorderWidth(0),
					style.FontSize(12.5),
					style.TextColor(colTextPrimary),
				)

			ui.Show(func() bool { return searchDraft.Get() != "" }, func() {
				IconButton("x", 22, 11, "清空", nil, func() {
					searchDraft.Set("")
					ctrl.Search(searchSrc.Peek(), "", false)
				})
			})

			// Ctrl+K shortcut chip opening Command Palette
			ui.Box().Style(
				style.Padding(2, 6),
				style.Radius(5),
				style.Background(style.RGBA(255, 255, 255, 0.06)),
				style.BorderWidth(1),
				style.BorderColor(colBorder),
				style.Shrink(0),
				style.Cursor(style.CursorPointer),
				style.Hover(style.Background(colHoverSoft)),
			).Tooltip("打开命令面板").OnClick(onOpenPalette).Children(func() {
				label := "Ctrl+K"
				if runtime.GOOS == "darwin" {
					label = "⌘K"
				}
				ui.Text(label).Style(style.FontSize(10), style.TextColor(colTextMuted))
			})
		})

		// Right tools: Desktop Lyrics "词" toggle & Mini Player toggle & Maximize button support
		ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Shrink(0)).Children(func() {
			// "词" Desktop Lyrics toggle pill
			ui.Box().Style(
				style.Size(28, 28),
				style.Radius(8),
				style.Align(style.Center),
				style.Justify(style.Center),
				style.Cursor(style.CursorPointer),
				style.BorderWidth(1),
				ui.Animate(trSpring),
				style.Dynamic(func() style.Attr {
					if ctrl.LyricsVisible.Get() {
						return style.Of(style.Background(colRoseSoft), style.BorderColor(colRoseBorder))
					}
					return style.Of(style.Background(style.Transparent), style.BorderColor(style.Transparent))
				}),
				style.Hover(style.Background(colHoverSoft), style.Scale(1.06)),
				style.Pressed(style.Scale(0.92)),
			).Tooltip("开关桌面歌词 (Ctrl+Alt+L)").OnClick(func() {
				ctrl.ToggleDesktopLyrics()
			}).Children(func() {
				ui.Text("词").Style(
					style.FontSize(13),
					style.FontWeight(style.Bold),
					style.Dynamic(func() style.Attr {
						if ctrl.LyricsVisible.Get() {
							return style.TextColor(colRose)
						}
						return style.TextColor(colTextSecondary)
					}),
				)
			})

			IconButton("strip", 28, 14, "极简歌词条 (Ctrl+Alt+S)", func() bool {
				return ctrl.StripVisible.Get()
			}, func() {
				ctrl.ShowStripMode()
			})

			IconButton("mini", 28, 14, "迷你播放器 / 小窗 (Ctrl+Alt+M)", func() bool {
				return ctrl.MiniVisible.Get()
			}, func() {
				ctrl.ShowMiniMode()
			})

			// Custom Windows/Linux window controls (minimize, maximize/restore, close to tray).
			// macOS keeps its native traffic lights via TitleBarHiddenInset.
			ui.Show(func() bool { return runtime.GOOS != "darwin" && tb.Get().Right == 0 }, func() {
				maximized := ui.NewSignal(ctrl.IsMainMaximized())
				ui.Watch(func() ui.Size { return ctx.Size().Get() }, func(_, _ ui.Size) {
					m := ctrl.IsMainMaximized()
					if maximized.Peek() != m {
						maximized.Set(m)
					}
				})

				ui.Row().Style(
					style.Gap(2),
					style.Align(style.Center),
					style.Padding(0, 0, 0, 6),
					style.BorderWidth(0, 0, 0, 1),
					style.BorderColor(colBorder),
				).Children(func() {
					// Minimize
					ui.Box().Style(
						style.Size(34, 28),
						style.Radius(6),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Cursor(style.CursorPointer),
						style.Hover(style.Background(colHoverSoft)),
						style.Pressed(style.Background(style.RGBA(255, 255, 255, 0.14))),
					).Tooltip("最小化").OnClick(func() {
						ctrl.MinimizeMain()
					}).Children(func() {
						VectorIcon("minus", 12, colTextSecondary)
					})

					// Maximize / Restore (with Win11 Snap Layouts support)
					ui.Box().MaximizeButton().Style(
						style.Size(34, 28),
						style.Radius(6),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Cursor(style.CursorPointer),
						style.Hover(style.Background(colHoverSoft)),
						style.Pressed(style.Background(style.RGBA(255, 255, 255, 0.14))),
					).Tooltip("最大化 / 还原").OnClick(func() {
						maximized.Set(ctrl.ToggleMaximizeMain())
					}).Children(func() {
						ui.Dynamic(func() {
							if maximized.Get() {
								VectorIcon("restore", 11.5, colTextSecondary)
							} else {
								VectorIcon("maximize", 11.5, colTextSecondary)
							}
						})
					})

					// Close (hides to system tray)
					ui.Box().Style(
						style.Size(34, 28),
						style.Radius(6),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Cursor(style.CursorPointer),
						style.Hover(style.Background(style.Hex("#E81123"))),
						style.Pressed(style.Background(style.Hex("#C50F1F"))),
					).Tooltip("关闭（最小化到托盘）").OnClick(func() {
						ctrl.CloseMain()
					}).Children(func() {
						VectorIcon("x", 12, colTextSecondary)
					})
				})
			})
		})
	})
}

func buildSidebar(ctrl *nativeapp.Controller) {
	ctx := ui.Current()
	tb := ctx.TitleBar()

	navItems := []struct {
		tab   nativeapp.NavTab
		icon  string
		label string
	}{
		{nativeapp.TabDiscover, "roam", "私人漫游"},
		{nativeapp.TabCharts, "chart", "热歌榜单"},
		{nativeapp.TabLibrary, "library", "我的曲库"},
		{nativeapp.TabPlaylists, "playlist", "我的歌单"},
		{nativeapp.TabSearch, "search", "全网搜索"},
		{nativeapp.TabSettings, "settings", "设置中心"},
	}

	ui.Column().Style(
		style.Width(216),
		style.Height(style.Fill),
		style.Shrink(0),
		style.Background(colSidebar),
		style.BorderWidth(0, 1, 0, 0),
		style.BorderColor(colBorder),
		style.Padding(0, 12, 92, 12),
		style.Gap(6),
	).Children(func() {
		// Top brand header (clears macOS traffic lights when present)
		ui.Row().DragWindow().Style(
			style.Width(style.Fill),
			style.Align(style.Center),
			style.Gap(10),
			style.Shrink(0),
			style.Dynamic(func() style.Attr {
				b := tb.Get()
				topPad := float32(12)
				if b.ControlsLeft > 0 && b.Bottom > 0 {
					topPad = b.Bottom + 10
				}
				return style.Padding(topPad, 6, 12, 6)
			}),
		).Children(func() {
			BrandMark(28)
			ui.Column().Style(style.Gap(0)).Children(func() {
				ui.Text("XMusic").Style(
					style.FontSize(15),
					style.FontWeight(style.Bold),
					style.TextColor(colTextPrimary),
					style.LetterSpacing(-0.2),
				)
				ui.Text("NATIVE GPU").Style(
					style.FontSize(9),
					style.FontWeight(style.Semibold),
					style.TextColor(colTextMuted),
					style.LetterSpacing(0.8),
				)
			})
		})

		// Primary navigation links
		ui.Column().Style(style.Gap(3)).Children(func() {
			for _, it := range navItems {
				item := it
				isAct := func() bool {
					return ctrl.ActiveTab.Get() == item.tab
				}
				ui.Row().Style(
					style.Width(style.Fill),
					style.Height(36),
					style.Padding(0, 12),
					style.Gap(10),
					style.Radius(10),
					style.Align(style.Center),
					style.Cursor(style.CursorPointer),
					ui.Animate(trSpring),
					style.Dynamic(func() style.Attr {
						if isAct() {
							return style.Background(colRoseSoft)
						}
						return style.Background(style.Transparent)
					}),
					style.Hover(style.Background(colHoverSoft), style.Translate(2, 0)),
					style.Pressed(style.Scale(0.97)),
				).OnClick(func() {
					ctrl.SetTab(item.tab)
				}).Children(func() {
					// Left animated rose accent bar
					ui.Box().Style(
						style.Width(3),
						style.Height(16),
						style.Radius(1.5),
						ui.Animate(trSpring),
						style.Dynamic(func() style.Attr {
							if isAct() {
								return style.Of(style.Background(colRose), style.ScaleY(1))
							}
							return style.Of(style.Background(style.Transparent), style.ScaleY(0.3))
						}),
					)
					DynamicVectorIcon(16, func() (string, style.Color) {
						if isAct() {
							return item.icon, colRose
						}
						return item.icon, colTextSecondary
					})
					ui.Text(item.label).Style(
						style.FontSize(13),
						style.NoWrap(true),
						style.Dynamic(func() style.Attr {
							if isAct() {
								return style.Of(style.FontWeight(style.Semibold), style.TextColor(colTextPrimary))
							}
							return style.Of(style.FontWeight(style.Medium), style.TextColor(colTextSecondary))
						}),
					)
				})
			}
		})

		// Divider
		ui.Box().Style(
			style.Width(style.Fill),
			style.Height(1),
			style.Background(colBorder),
			style.Padding(0),
		)

		// Quick Playlists section
		ui.Text("快捷歌单").Style(
			style.Padding(6, 10, 2, 10),
			style.FontSize(10.5),
			style.FontWeight(style.Semibold),
			style.TextColor(colTextMuted),
			style.LetterSpacing(0.4),
		)

		ui.ScrollView().Style(
			style.Grow(1),
			style.Width(style.Fill),
			style.MinHeight(0),
			style.Overflow(style.Scroll),
		).Children(func() {
			ui.Dynamic(func() {
				pls := ctrl.Playlists.Get()
				if len(pls) == 0 {
					ui.Text("暂无歌单").Style(
						style.Padding(8, 12),
						style.FontSize(12),
						style.TextColor(colTextMuted),
					)
					return
				}
				limit := min(len(pls), 10)
				ui.Column().Style(style.Gap(2)).Children(func() {
					for i := 0; i < limit; i++ {
						pl := pls[i]
						isSel := func() bool {
							return ctrl.ActiveTab.Get() == nativeapp.TabPlaylists && ctrl.SelectedPlaylistID.Get() == pl.ID
						}
						ui.Row().Style(
							style.Width(style.Fill),
							style.Height(30),
							style.Padding(0, 10),
							style.Gap(8),
							style.Radius(8),
							style.Align(style.Center),
							style.Justify(style.SpaceBetween),
							style.Cursor(style.CursorPointer),
							ui.Animate(trFast),
							style.Dynamic(func() style.Attr {
								if isSel() {
									return style.Background(colHoverSoft)
								}
								return style.Background(style.Transparent)
							}),
							style.Hover(style.Background(colRowHover), style.Translate(2, 0)),
						).OnClick(func() {
							ctrl.SelectPlaylist(pl.ID)
							ctrl.SetTab(nativeapp.TabPlaylists)
						}).Children(func() {
							ui.Row().Style(style.Gap(7), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Children(func() {
								VectorIcon("playlist", 13, colTextMuted)
								ui.Text(pl.Name).Style(
									style.FontSize(12),
									style.TextColor(colTextSecondary),
									style.NoWrap(true),
									style.Ellipsis("…"),
								)
							})
							if pl.TrackCount > 0 {
								ui.Text(fmt.Sprintf("%d", pl.TrackCount)).Style(
									style.FontSize(10.5),
									style.TextColor(colTextMuted),
									style.Shrink(0),
								)
							}
						})
					}
				})
			})
		})

		// Compact bottom audio engine status badge
		ui.Row().Style(
			style.Width(style.Fill),
			style.Padding(6, 10),
			style.Gap(7),
			style.Radius(8),
			style.Background(style.RGBA(255, 255, 255, 0.03)),
			style.BorderWidth(1),
			style.BorderColor(colBorder),
			style.Align(style.Center),
			style.Shrink(0),
		).Children(func() {
			ui.Box().Style(
				style.Size(7, 7),
				style.Radius(3.5),
				style.Dynamic(func() style.Attr {
					if ctrl.FFmpegAvailable.Get() {
						return style.Background(colEmerald)
					}
					return style.Background(colAmber)
				}),
			)
			ui.Text(func() string {
				if ctrl.FFmpegAvailable.Get() {
					return "音频引擎就绪"
				}
				return "未检测到 FFmpeg"
			}).Style(style.FontSize(11), style.TextColor(colTextMuted))
		})
	})
}

func buildPlayerBar(ctrl *nativeapp.Controller) {
	ui.Box().Style(
		style.Position(style.Absolute),
		style.Left(0),
		style.Right(0),
		style.Bottom(0),
		style.Height(82),
		style.ZIndex(50),
		style.Background(colGlass),
		style.BorderWidth(1, 0, 0, 0),
		style.BorderColor(colBorderStrong),
		style.Shadow(style.BoxShadow{X: 0, Y: -10, Blur: 32, Color: style.RGBA(0, 0, 0, 0.5)}),
	).Children(func() {
		ui.Row().Style(
			style.Size(style.Fill, style.Fill),
			style.Padding(0, 20),
			style.Gap(16),
			style.Align(style.Center),
			style.Justify(style.SpaceBetween),
		).Children(func() {
			// --- Left: Cover + Title/Artist + Heart ---
			ui.Row().Style(
				style.Width(280),
				style.Gap(12),
				style.Align(style.Center),
				style.Shrink(0),
				style.MinWidth(0),
			).Children(func() {
				ui.Box().Style(
					style.Cursor(style.CursorPointer),
					style.Radius(9),
					ui.Animate(trSpring),
					style.Hover(style.Scale(1.07)),
					style.Pressed(style.Scale(0.95)),
				).Tooltip("展开沉浸黑胶歌词").OnClick(func() {
					ctrl.SetNowPlayingOpen(!ctrl.NowPlayingOpen.Peek())
				}).Children(func() {
					CoverArtDynamic(ctrl, func() string {
						return ctrl.CurrentTrack.Get().CoverURL
					}, 50, 9)
				})

				ui.Column().Style(
					style.Grow(1),
					style.MinWidth(0),
					style.Gap(2),
					style.Cursor(style.CursorPointer),
				).OnClick(func() {
					ctrl.SetNowPlayingOpen(!ctrl.NowPlayingOpen.Peek())
				}).Children(func() {
					ui.Text(func() string {
						t := ctrl.CurrentTrack.Get().Title
						if t == "" {
							return "XMusic"
						}
						return t
					}).Style(
						style.FontSize(13.5),
						style.FontWeight(style.Semibold),
						style.TextColor(colTextPrimary),
						style.NoWrap(true),
						style.Ellipsis("…"),
					)
					ui.Text(func() string {
						tr := ctrl.CurrentTrack.Get()
						if tr.Artist != "" {
							return tr.Artist
						}
						if ctrl.IsBuffering.Get() {
							return "缓冲中…"
						}
						return "点击漫游或搜索播放"
					}).Style(
						style.FontSize(11.5),
						style.TextColor(colTextMuted),
						style.NoWrap(true),
						style.Ellipsis("…"),
					)
				})

				IconButton("heart", 30, 15, "红心收藏", func() bool {
					return ctrl.CurrentTrack.Get().IsStarred
				}, func() {
					cur := ctrl.CurrentTrack.Peek()
					if cur.ID != "" {
						ctrl.ToggleStar(cur.ID)
					}
				})
			})

			// --- Center: Transport + Interactive Scrub Bar ---
			ui.Column().Style(
				style.Grow(1),
				style.MaxWidth(520),
				style.Align(style.Center),
				style.Justify(style.Center),
				style.Gap(4),
			).Children(func() {
				ui.Row().Style(style.Gap(14), style.Align(style.Center)).Children(func() {
					// Play Mode cycle button
					ui.Box().Style(
						style.Size(28, 28),
						style.Radius(14),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Cursor(style.CursorPointer),
						style.Hover(style.Background(colHoverSoft)),
					).Tooltip("切换播放模式").OnClick(func() {
						ctrl.CyclePlayMode()
					}).Children(func() {
						DynamicVectorIcon(14, func() (string, style.Color) {
							switch ctrl.PlayMode.Get() {
							case nativeapp.PlayModeShuffle:
								return "shuffle", colRose
							case nativeapp.PlayModeRepeat:
								return "repeat", colRose
							default:
								return "sequence", colTextSecondary
							}
						})
					})

					IconButton("prev", 32, 16, "上一首", nil, func() { ctrl.Prev() })

					// Big Rose Play/Pause Button
					ui.Box().Style(
						style.Size(38, 38),
						style.Radius(19),
						style.Background(colRose),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Cursor(style.CursorPointer),
						style.Shadow(style.BoxShadow{X: 0, Y: 4, Blur: 14, Color: style.RGBA(250, 45, 72, 0.42)}),
						ui.Animate(trSpring),
						style.Hover(style.Background(colRoseHover), style.Scale(1.09)),
						style.Pressed(style.Scale(0.90)),
					).OnClick(func() { ctrl.TogglePlay() }).Children(func() {
						DynamicVectorIcon(16, func() (string, style.Color) {
							if ctrl.IsPlaying.Get() {
								return "pause", colWhite
							}
							return "play", colWhite
						})
					})

					IconButton("next", 32, 16, "下一首", nil, func() { ctrl.Next() })
					IconButton("dislike", 28, 13, "不喜欢并跳过", nil, func() {
						cur := ctrl.CurrentTrack.Peek()
						if cur.ID != "" {
							ctrl.ToggleDislike(cur.ID)
						}
					})
				})

				// Elapsed | Interactive Scrub Bar | Duration
				ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Center)).Children(func() {
					ui.Text(func() string {
						return formatDuration(ctrl.PositionMS.Get())
					}).Style(style.Width(36), style.TextAlign(style.End), style.FontSize(10.5), style.TextColor(colTextMuted))
					ui.Box().Style(style.Grow(1)).Children(func() {
						InteractiveScrubBar(ctrl, 16)
					})
					ui.Text(func() string {
						return formatDuration(ctrl.DurationMS.Get())
					}).Style(style.Width(36), style.FontSize(10.5), style.TextColor(colTextMuted))
				})
			})

			// --- Right: Audio-Reactive PCM Bars + Lyrics/Mini + Scroll-Wheel Volume + Queue ---
			ui.Row().Style(
				style.Width(280),
				style.Gap(8),
				style.Align(style.Center),
				style.Justify(style.End),
				style.Shrink(0),
			).Children(func() {
				AudioReactiveBars(ctrl, 18)

				// "词" button toggles Desktop Lyrics
				ui.Box().Style(
					style.Size(28, 28),
					style.Radius(8),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.Cursor(style.CursorPointer),
					style.Dynamic(func() style.Attr {
						if ctrl.LyricsVisible.Get() {
							return style.Background(colRoseSoft)
						}
						return style.Background(style.Transparent)
					}),
					style.Hover(style.Background(colHoverSoft)),
				).Tooltip("桌面歌词").OnClick(func() {
					ctrl.ToggleDesktopLyrics()
				}).Children(func() {
					ui.Text("词").Style(
						style.FontSize(12.5),
						style.FontWeight(style.Bold),
						style.Dynamic(func() style.Attr {
							if ctrl.LyricsVisible.Get() {
								return style.TextColor(colRose)
							}
							return style.TextColor(colTextSecondary)
						}),
					)
				})

				IconButton("mini", 28, 14, "迷你播放器", func() bool {
					return ctrl.MiniVisible.Get()
				}, func() {
					ctrl.ToggleMiniPlayer()
				})

				// Volume zone with mouse scroll-wheel volume adjustment
				ui.Row().Style(
					style.Gap(5),
					style.Align(style.Center),
					style.Padding(4, 2),
				).OnScroll(func(ev ui.ScrollEvent) bool {
					delta := -0.05
					if ev.DY < 0 {
						delta = 0.05
					}
					ctrl.SetVolume(ctrl.Volume.Peek() + delta)
					return true
				}).Children(func() {
					ui.Box().Style(
						style.Width(26),
						style.Height(26),
						style.Radius(13),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Cursor(style.CursorPointer),
						style.Hover(style.Background(colHoverSoft)),
					).Tooltip("静音 / 取消静音").OnClick(func() {
						ctrl.ToggleMute()
					}).Children(func() {
						DynamicVectorIcon(14, func() (string, style.Color) {
							if ctrl.Muted.Get() || ctrl.Volume.Get() <= 0.01 {
								return "volume_mute", colTextMuted
							}
							return "volume", colTextSecondary
						})
					})
					ui.Slider(ctrl.Volume, 0, 1).Style(style.Width(76))
				})

				IconButton("queue", 30, 15, "播放队列", func() bool {
					return ctrl.QueueDrawerOpen.Get()
				}, func() {
					ctrl.SetQueueDrawerOpen(!ctrl.QueueDrawerOpen.Peek())
				})
			})
		})
	})
}

func buildMobileBottomChrome(ctrl *nativeapp.Controller) {
	ui.Column().Style(
		style.Position(style.Absolute),
		style.Left(0),
		style.Right(0),
		style.Bottom(0),
		style.ZIndex(50),
		style.Background(colGlassStrong),
		style.BorderWidth(1, 0, 0, 0),
		style.BorderColor(colBorderStrong),
		style.Shadow(style.BoxShadow{X: 0, Y: -8, Blur: 24, Color: style.RGBA(0, 0, 0, 0.5)}),
	).Children(func() {
		// Thin top progress hairline
		ui.Box().Style(
			style.Width(style.Fill),
			style.Height(2),
			style.Background(style.RGBA(255, 255, 255, 0.08)),
		).Draw(func(p *ui.Painter, r ui.Rect) {
			dur := ctrl.DurationMS.Get()
			if dur <= 0 {
				return
			}
			pos := ctrl.PositionMS.Get()
			frac := float32(pos) / float32(dur)
			if frac < 0 {
				frac = 0
			} else if frac > 1 {
				frac = 1
			}
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W * frac, H: r.H}, colRose, 1)
		})

		// Compact mini player row
		ui.Row().Style(
			style.Width(style.Fill),
			style.Height(62),
			style.Padding(0, 14),
			style.Gap(10),
			style.Align(style.Center),
			style.Justify(style.SpaceBetween),
		).Children(func() {
			ui.Row().Style(
				style.Grow(1),
				style.MinWidth(0),
				style.Gap(10),
				style.Align(style.Center),
				style.Cursor(style.CursorPointer),
			).OnClick(func() {
				ctrl.SetNowPlayingOpen(true)
			}).Children(func() {
				CoverArtDynamic(ctrl, func() string {
					return ctrl.CurrentTrack.Get().CoverURL
				}, 42, 8)
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
					ui.Text(func() string {
						if t := ctrl.CurrentTrack.Get().Title; t != "" {
							return t
						}
						return "XMusic Local"
					}).Style(
						style.FontSize(13.5),
						style.FontWeight(style.Semibold),
						style.TextColor(colTextPrimary),
						style.NoWrap(true),
						style.Ellipsis("…"),
					)
					ui.Text(func() string {
						tr := ctrl.CurrentTrack.Get()
						if tr.Artist != "" {
							return tr.Artist
						}
						return "纯本地 · 零服务器"
					}).Style(
						style.FontSize(11),
						style.TextColor(colTextMuted),
						style.NoWrap(true),
						style.Ellipsis("…"),
					)
				})
			})

			ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Shrink(0)).Children(func() {
				IconButton("prev", 34, 15, "上一首", nil, func() { ctrl.Prev() })
				ui.Box().Style(
					style.Size(36, 36),
					style.Radius(18),
					style.Background(colRose),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.Cursor(style.CursorPointer),
					ui.Animate(trSpring),
					style.Pressed(style.Scale(0.90)),
				).OnClick(func() { ctrl.TogglePlay() }).Children(func() {
					DynamicVectorIcon(15, func() (string, style.Color) {
						if ctrl.IsPlaying.Get() {
							return "pause", colWhite
						}
						return "play", colWhite
					})
				})
				IconButton("next", 34, 15, "下一首", nil, func() { ctrl.Next() })
			})
		})

		// Compact bottom navigation tab bar
		navItems := []struct {
			tab   nativeapp.NavTab
			icon  string
			label string
		}{
			{nativeapp.TabDiscover, "roam", "漫游"},
			{nativeapp.TabCharts, "chart", "榜单"},
			{nativeapp.TabLibrary, "library", "曲库"},
			{nativeapp.TabPlaylists, "playlist", "歌单"},
			{nativeapp.TabSearch, "search", "搜索"},
			{nativeapp.TabSettings, "settings", "设置"},
		}
		ui.Row().Style(
			style.Width(style.Fill),
			style.Height(58),
			style.Padding(2, 6, 6, 6),
			style.BorderWidth(1, 0, 0, 0),
			style.BorderColor(colBorder),
			style.Align(style.Center),
			style.Justify(style.SpaceAround),
		).Children(func() {
			for _, it := range navItems {
				item := it
				isAct := func() bool { return ctrl.ActiveTab.Get() == item.tab }
				ui.Column().Style(
					style.Grow(1),
					style.Height(style.Fill),
					style.Radius(10),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.Gap(2),
					style.Cursor(style.CursorPointer),
					ui.Animate(trFast),
					style.Dynamic(func() style.Attr {
						if isAct() {
							return style.Background(colRoseSoft)
						}
						return style.Background(style.Transparent)
					}),
				).OnClick(func() {
					ctrl.SetTab(item.tab)
				}).Children(func() {
					DynamicVectorIcon(18, func() (string, style.Color) {
						if isAct() {
							return item.icon, colRose
						}
						return item.icon, colTextSecondary
					})
					ui.Text(item.label).Style(
						style.FontSize(10.5),
						style.NoWrap(true),
						style.Dynamic(func() style.Attr {
							if isAct() {
								return style.Of(style.FontWeight(style.Semibold), style.TextColor(colRose))
							}
							return style.Of(style.FontWeight(style.Medium), style.TextColor(colTextMuted))
						}),
					)
				})
			}
		})
	})
}

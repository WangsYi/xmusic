package nativeui

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"xmusic/internal/nativeapp"
)

// BuildCommandPalette renders the Ctrl+K / Cmd+K spotlight modal searching
// local library + Bilibili + YouTube, quick playlists, and app actions.
func BuildCommandPalette(ctrl *nativeapp.Controller, open *ui.Signal[bool]) {
	query := ui.NewSignal("")
	src := ui.NewSignal("local")
	var inputEl *ui.TextInputElement

	closePalette := func() {
		open.Set(false)
	}

	ui.Watch(func() bool { return open.Get() }, func(isOpen, _ bool) {
		if isOpen && inputEl != nil {
			inputEl.Focus()
		}
	})

	runQuery := func() {
		q := strings.TrimSpace(query.Peek())
		if q == "" {
			return
		}
		ctrl.Search(src.Peek(), q, false)
	}

	ui.Show(open, func() {
		ui.Box().Style(
			style.Position(style.Absolute),
			style.Insets(0),
			style.ZIndex(80),
			style.Align(style.Center),
			style.Justify(style.Start),
			style.Padding(86, 24, 24, 24),
		).Children(func() {
			// Backdrop click to dismiss
			ui.Box().Style(
				style.Position(style.Absolute),
				style.Insets(0),
				style.Background(colOverlayDim),
				ui.Animate(trBackdrop),
				style.Enter(style.Opacity(0)),
				style.Exit(style.Opacity(0)),
			).OnClick(closePalette)

			// Glass spotlight dialog
			ui.Column().Style(
				style.Width(640),
				style.MaxHeight(520),
				style.Radius(18),
				style.Background(colGlassStrong),
				style.BorderWidth(1),
				style.BorderColor(colBorderStrong),
				style.Shadow(style.BoxShadow{X: 0, Y: 28, Blur: 70, Color: style.RGBA(0, 0, 0, 0.72)}),
				style.Overflow(style.Clip),
				style.ZIndex(2),
				ui.Animate(trSpring),
				style.Enter(style.Scale(0.94), style.Opacity(0), style.Y(-12)),
				style.Exit(style.Scale(0.97), style.Opacity(0), style.Y(-6)),
			).Children(func() {
				// Search input header
				ui.Row().Style(
					style.Width(style.Fill),
					style.Padding(12, 16),
					style.Gap(10),
					style.Align(style.Center),
					style.BorderWidth(0, 0, 1, 0),
					style.BorderColor(colBorder),
				).Children(func() {
					VectorIcon("search", 18, colRose)
					inputEl = ui.TextInput(query).
						Placeholder("搜索曲库 / Bilibili / YouTube，或输入指令…").
						OnSubmit(runQuery)
					inputEl.Style(
						style.Grow(1),
						style.Background(style.Transparent),
						style.BorderWidth(0),
						style.FontSize(14.5),
						style.TextColor(colTextPrimary),
					)
					ui.Box().Style(
						style.Padding(2, 7),
						style.Radius(5),
						style.Background(style.RGBA(255, 255, 255, 0.08)),
						style.Cursor(style.CursorPointer),
					).OnClick(closePalette).Children(func() {
						ui.Text("ESC").Style(style.FontSize(10.5), style.TextColor(colTextMuted))
					})
				})

				// Source pills
				ui.Row().Style(
					style.Width(style.Fill),
					style.Padding(8, 16),
					style.Gap(8),
					style.Align(style.Center),
					style.BorderWidth(0, 0, 1, 0),
					style.BorderColor(colBorder),
				).Children(func() {
					for _, opt := range []struct{ id, label string }{
						{"local", "曲库"},
						{"bilibili", "Bilibili"},
						{"youtube", "YouTube"},
					} {
						o := opt
						PillButton(o.label, func() bool {
							return src.Get() == o.id
						}, func() {
							src.Set(o.id)
							if strings.TrimSpace(query.Peek()) != "" {
								ctrl.Search(o.id, query.Peek(), false)
							}
						})
					}
					ui.Box().Style(style.Grow(1))
					ui.Box().Style(
						style.Padding(4, 10),
						style.Radius(6),
						style.Background(colRoseSoft),
						style.Cursor(style.CursorPointer),
					).OnClick(func() {
						runQuery()
						ctrl.SetTab(nativeapp.TabSearch)
						closePalette()
					}).Children(func() {
						ui.Text("在搜索页打开").Style(style.FontSize(11), style.FontWeight(style.Medium), style.TextColor(style.Hex("#FF8A9B")))
					})
				})

				// Scrollable results & quick commands
				ui.ScrollView().Style(
					style.Grow(1),
					style.Width(style.Fill),
					style.Overflow(style.Scroll),
				).Children(func() {
					ui.Column().Style(style.Width(style.Fill), style.Padding(10), style.Gap(4)).Children(func() {
						// Live search results when query is non-empty
						ui.Dynamic(func() {
							q := strings.TrimSpace(query.Get())
							if q == "" {
								return
							}
							hits := ctrl.SearchResults.Get()
							errMsg := ctrl.SearchError.Get()
							if errMsg != "" {
								ui.Row().Style(
									style.Padding(10, 12),
									style.Radius(10),
									style.Background(colDangerSoft),
									style.Gap(8),
									style.Align(style.Center),
								).Children(func() {
									VectorIcon("alert", 14, colRose)
									ui.Text(errMsg).Style(style.FontSize(12), style.TextColor(style.Hex("#FFA4B1")))
								})
								return
							}
							if len(hits) > 0 {
								ui.Text("搜索结果（回车搜索当前源）").Style(
									style.Padding(4, 10),
									style.FontSize(11),
									style.FontWeight(style.Semibold),
									style.TextColor(colTextMuted),
								)
								limit := min(len(hits), 6)
								for i := 0; i < limit; i++ {
									it := hits[i]
									ui.Row().Style(
										style.Width(style.Fill),
										style.Padding(8, 10),
										style.Gap(10),
										style.Radius(10),
										style.Align(style.Center),
										style.Cursor(style.CursorPointer),
										style.Hover(style.Background(colRowHover)),
									).OnClick(func() {
										ctrl.PlaySearchItem(it)
										closePalette()
									}).Children(func() {
										CoverArt(ctrl, it.CoverURL, 32, 6)
										ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
											ui.Text(it.Title).Style(style.FontSize(12.5), style.FontWeight(style.Medium), style.TextColor(colTextPrimary), style.NoWrap(true), style.Ellipsis("…"))
											ui.Text(it.Artist).Style(style.FontSize(11), style.TextColor(colTextMuted), style.NoWrap(true), style.Ellipsis("…"))
										})
										SourceBadge(it.SourceID)
									})
								}
							}
						})

						// Quick actions
						ui.Text("快捷操作").Style(
							style.Padding(6, 10, 2, 10),
							style.FontSize(11),
							style.FontWeight(style.Semibold),
							style.TextColor(colTextMuted),
						)
						actions := []struct {
							icon, label, hint string
							run               func()
						}{
							{"sparkles", "打开 / 关闭桌面歌词", "Ctrl+Alt+L", func() { ctrl.ToggleDesktopLyrics() }},
							{"pin", "锁定 / 解锁桌面歌词（穿透）", "Ctrl+Alt+K", func() { ctrl.ToggleLyricsLocked() }},
							{"mini", "打开 / 关闭迷你播放器", "Ctrl+Alt+M", func() { ctrl.ToggleMiniPlayer() }},
							{"disc", "展开沉浸黑胶歌词", "", func() { ctrl.SetNowPlayingOpen(true) }},
							{"play", "播放 / 暂停", "Ctrl+Alt+Space", func() { ctrl.TogglePlay() }},
							{"next", "下一首", "Ctrl+Alt+→", func() { ctrl.Next() }},
							{"refresh", "刷新私人漫游推荐", "", func() { ctrl.RefreshDiscover(true); ctrl.SetTab(nativeapp.TabDiscover) }},
							{"settings", "打开设置中心", "", func() { ctrl.SetTab(nativeapp.TabSettings) }},
						}
						for _, act := range actions {
							a := act
							ui.Row().Style(
								style.Width(style.Fill),
								style.Padding(8, 12),
								style.Gap(10),
								style.Radius(10),
								style.Align(style.Center),
								style.Justify(style.SpaceBetween),
								style.Cursor(style.CursorPointer),
								style.Hover(style.Background(colRowHover)),
							).OnClick(func() {
								a.run()
								closePalette()
							}).Children(func() {
								ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
									VectorIcon(a.icon, 15, colTextSecondary)
									ui.Text(a.label).Style(style.FontSize(13), style.TextColor(colTextPrimary))
								})
								if a.hint != "" {
									ui.Text(a.hint).Style(style.FontSize(11), style.TextColor(colTextMuted))
								}
							})
						}

						// Quick playlists
						ui.Dynamic(func() {
							pls := ctrl.Playlists.Get()
							if len(pls) == 0 {
								return
							}
							ui.Text("快速跳转歌单").Style(
								style.Padding(8, 10, 2, 10),
								style.FontSize(11),
								style.FontWeight(style.Semibold),
								style.TextColor(colTextMuted),
							)
							limit := min(len(pls), 5)
							for i := 0; i < limit; i++ {
								pl := pls[i]
								ui.Row().Style(
									style.Width(style.Fill),
									style.Padding(7, 12),
									style.Gap(10),
									style.Radius(10),
									style.Align(style.Center),
									style.Cursor(style.CursorPointer),
									style.Hover(style.Background(colRowHover)),
								).OnClick(func() {
									ctrl.SelectPlaylist(pl.ID)
									ctrl.SetTab(nativeapp.TabPlaylists)
									closePalette()
								}).Children(func() {
									VectorIcon("playlist", 14, colTextMuted)
									ui.Text(pl.Name).Style(style.FontSize(12.5), style.TextColor(colTextPrimary))
								})
							}
						})
					})
				})
			})
		})
	})
}

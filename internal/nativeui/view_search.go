package nativeui

import (
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"xmusic/internal/nativeapp"
)

// BuildSearchView renders the unified multi-source search screen supporting
// 曲库 (local) / Bilibili / YouTube / plugin sources, error retry banners, and pagination.
func BuildSearchView(ctrl *nativeapp.Controller) {
	queryDraft := ui.NewSignal(ctrl.SearchQuery.Peek())
	// Keep local draft synchronized when search is triggered from titlebar or palette.
	ui.Watch(func() string { return ctrl.SearchQuery.Get() }, func(v, _ string) {
		if queryDraft.Peek() != v {
			queryDraft.Set(v)
		}
	})

	runSearch := func(src string) {
		if src == "" {
			src = ctrl.SearchSource.Peek()
		}
		ctrl.Search(src, queryDraft.Peek(), false)
	}

	ui.Column().Style(
		style.Size(style.Fill, style.Fill),
		style.Padding(18, 28, 12, 28),
		style.Gap(14),
		ui.Animate(trPageEnter),
		style.Enter(style.Opacity(0), style.Y(10)),
	).Children(func() {
		// Search header bar
		ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Center), style.Shrink(0)).Children(func() {
			ui.Row().Style(
				style.Grow(1),
				style.Height(42),
				style.Padding(0, 14),
				style.Gap(10),
				style.Align(style.Center),
				style.Radius(12),
				style.Background(colInput),
				style.BorderWidth(1),
				style.BorderColor(colBorder),
			).Children(func() {
				VectorIcon("search", 16, colTextMuted)
				ui.TextInput(queryDraft).
					Placeholder("输入歌名、歌手、BV 号或关键词（支持中文输入法）").
					OnSubmit(func() { runSearch("") }).
					Style(
						style.Grow(1),
						style.Background(style.Transparent),
						style.BorderWidth(0),
						style.FontSize(13.5),
						style.TextColor(colTextPrimary),
					)
				ui.Show(func() bool { return queryDraft.Get() != "" }, func() {
					IconButton("x", 24, 12, "清空", nil, func() {
						queryDraft.Set("")
						ctrl.Search(ctrl.SearchSource.Peek(), "", false)
					})
				})
			})
			ActionButton("搜索", "search", true, func() { runSearch("") })
		})

		// Source switcher pills: 曲库 / Bilibili / YouTube (+ dynamic plugins)
		ui.Dynamic(func() {
			sources := ctrl.SearchSources.Get()
			if len(sources) == 0 {
				sources = []nativeapp.SearchSourceOption{
					{ID: "local", Name: "曲库", Local: true},
					{ID: "bilibili", Name: "Bilibili"},
					{ID: "youtube", Name: "YouTube"},
				}
			}
			ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
				for _, opt := range sources {
					sOpt := opt
					label := sOpt.Name
					if sOpt.ID == "local" {
						label = "曲库"
					}
					PillButton(label, func() bool {
						return ctrl.SearchSource.Get() == sOpt.ID
					}, func() {
						ctrl.Search(sOpt.ID, queryDraft.Peek(), false)
					})
				}
				ui.Show(func() bool {
					return ctrl.SearchQuery.Get() != "" && !ctrl.SearchLoading.Get() && ctrl.SearchError.Get() == ""
				}, func() {
					ui.Text(func() string {
						return fmt.Sprintf("找到 %d 条结果", len(ctrl.SearchResults.Get()))
					}).Style(
						style.FontSize(12),
						style.TextColor(colTextMuted),
						style.Padding(0, 0, 0, 6),
					)
				})
			})
		})

		// Error / Bilibili v_voucher retry banner
		ui.Show(func() bool {
			return ctrl.SearchError.Get() != ""
		}, func() {
			ui.Row().Style(
				style.Width(style.Fill),
				style.Padding(12, 16),
				style.Radius(12),
				style.Background(colDangerSoft),
				style.BorderWidth(1),
				style.BorderColor(colRoseBorder),
				style.Align(style.Center),
				style.Justify(style.SpaceBetween),
				style.Gap(12),
				style.Shrink(0),
				ui.Animate(trSpring),
				style.Enter(style.Opacity(0), style.Y(-8), style.Scale(0.98)),
				style.Exit(style.Opacity(0), style.Y(-6)),
			).Children(func() {
				ui.Row().Style(style.Gap(10), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Children(func() {
					VectorIcon("alert", 18, colRose)
					ui.Column().Style(style.Gap(2), style.MinWidth(0)).Children(func() {
						ui.Text(func() string {
							return sourceShortLabel(ctrl.SearchSource.Get()) + " 搜索遇到问题"
						}).Style(style.FontSize(13), style.FontWeight(style.Semibold), style.TextColor(colTextPrimary))
						ui.Text(func() string {
							return ctrl.SearchError.Get()
						}).Style(style.FontSize(12), style.TextColor(style.Hex("#FFA4B1")))
					})
				})
				ui.Row().Style(style.Gap(8), style.Shrink(0)).Children(func() {
					ActionButton("重试", "refresh", true, func() {
						runSearch(ctrl.SearchSource.Peek())
					})
				})
			})
		})

		// Results container
		ui.Box().Style(
			style.Grow(1),
			style.Width(style.Fill),
			style.MinHeight(0),
			style.Radius(14),
			style.Background(colElevated),
			style.BorderWidth(1),
			style.BorderColor(colBorder),
			style.Overflow(style.Clip),
		).Children(func() {
			ui.Show(func() bool {
				return len(ctrl.SearchResults.Get()) == 0
			}, func() {
				ui.Dynamic(func() {
					if ctrl.SearchLoading.Get() {
						EmptyState("search", "正在搜索 "+sourceShortLabel(ctrl.SearchSource.Get())+"…", "请稍候片刻", "", nil)
						return
					}
					if ctrl.SearchQuery.Get() == "" {
						EmptyState("globe", "跨源搜索音乐", "支持本地曲库、Bilibili 和 YouTube 一键搜播", "", nil)
						return
					}
					if ctrl.SearchError.Get() == "" {
						EmptyState("search", "未找到匹配结果", "换个关键词，或切换到 Bilibili / YouTube 试试", "切到 Bilibili", func() {
							ctrl.Search("bilibili", ctrl.SearchQuery.Peek(), false)
						})
					}
				})
			}, func() {
				ui.Column().Style(style.Size(style.Fill, style.Fill)).Children(func() {
					ui.List(ctrl.SearchResults, func(it nativeapp.SearchResultItem) string {
						return it.Key
					}, func(it nativeapp.SearchResultItem, lr ui.ListRow) {
						row := ui.Row().Style(
							style.Width(style.Fill),
							style.Height(62),
							style.Padding(0, 14),
							style.Gap(12),
							style.Align(style.Center),
							style.Cursor(style.CursorPointer),
							style.Hover(style.Background(colRowHover)),
						).OnClick(func() {
							ctrl.PlaySearchItem(it)
						})
						if it.IsLocal && it.Track != nil {
							row.ContextMenu(TrackContextMenu(ctrl, *it.Track, nil))
						} else {
							row.ContextMenu(func(m *ui.Menu) {
								m.Item("播放 / 导入并播放").OnClick(func() { ctrl.PlaySearchItem(it) })
								m.Item("复制标题与作者").OnClick(func() {
									ui.Current().WriteClipboard(it.Title + " - " + it.Artist)
								})
							})
						}
						row.Children(func() {
							CoverArt(ctrl, it.CoverURL, 44, 8)
							ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
								ui.Row().Style(style.Gap(6), style.Align(style.Center), style.MinWidth(0)).Children(func() {
									ui.Text(it.Title).Style(
										style.FontSize(13.5),
										style.FontWeight(style.Medium),
										style.TextColor(colTextPrimary),
										style.NoWrap(true),
										style.Ellipsis("…"),
									)
									SourceBadge(it.SourceID)
									if it.IsCollection {
										ui.Box().Style(
											style.Padding(1, 5),
											style.Radius(4),
											style.Background(colAmberSoft),
											style.Shrink(0),
										).Children(func() {
											ui.Text("合集").Style(style.FontSize(9.5), style.FontWeight(style.Semibold), style.TextColor(colAmber))
										})
									}
								})
								meta := it.Artist
								if pc := formatPlayCount(it.PlayCount); pc != "" {
									if meta != "" {
										meta += " · " + pc + " 播放"
									} else {
										meta = pc + " 播放"
									}
								}
								ui.Text(meta).Style(
									style.FontSize(11.5),
									style.TextColor(colTextMuted),
									style.NoWrap(true),
									style.Ellipsis("…"),
								)
							})
							ui.Text(formatDuration(it.DurationMS)).Style(
								style.Width(48),
								style.TextAlign(style.End),
								style.FontSize(12),
								style.TextColor(colTextMuted),
								style.Shrink(0),
							)
							IconButton("play", 30, 13, "播放", nil, func() {
								ctrl.PlaySearchItem(it)
							})
						})
					}).RowHeight(62).Overscan(6).Style(
						style.Grow(1),
						style.Width(style.Fill),
						style.MinHeight(0),
					)

					// Pagination footer: 查看更多
					ui.Show(func() bool {
						return ctrl.SearchHasMore.Get()
					}, func() {
						ui.Box().Style(
							style.Width(style.Fill),
							style.Padding(10),
							style.Align(style.Center),
							style.Justify(style.Center),
							style.BorderWidth(1, 0, 0, 0),
							style.BorderColor(colBorder),
						).Children(func() {
							ActionButton("查看更多", "chevron_down", false, func() {
								ctrl.Search(ctrl.SearchSource.Peek(), ctrl.SearchQuery.Peek(), true)
							})
						})
					})
				})
			})
		})
	})
}

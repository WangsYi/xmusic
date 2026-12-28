package nativeui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"xmusic/internal/domain"
	"xmusic/internal/nativeapp"
)

// BuildChartsView renders the compact heat-chart browser:
// platform filter pills -> 92px horizontal chart cover shelf -> single-row header -> virtualized ranked tracks.
func BuildChartsView(ctrl *nativeapp.Controller) {
	platformFilter := ui.NewSignal("all")
	platforms := []string{"all", "netease", "qq", "douyin", "apple", "bilibili"}

	ui.Column().Style(
		style.Size(style.Fill, style.Fill),
		style.Padding(18, 28, 12, 28),
		style.Gap(14),
		ui.Animate(trPageEnter),
		style.Enter(style.Opacity(0), style.Y(10)),
	).Children(func() {
		// Platform filter bar + refresh
		ui.Row().Style(
			style.Width(style.Fill),
			style.Align(style.Center),
			style.Justify(style.SpaceBetween),
			style.Gap(12),
		).Children(func() {
			ui.Row().Style(style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
				for _, pl := range platforms {
					pKey := pl
					PillButton(platformFilterLabel(pKey), func() bool {
						return platformFilter.Get() == pKey
					}, func() {
						platformFilter.Set(pKey)
					})
				}
			})
			IconButton("refresh", 34, 15, "刷新榜单", nil, func() {
				ctrl.RefreshCharts()
			})
		})

		// Compact horizontal 92px chart cover shelf
		ui.Dynamic(func() {
			all := ctrl.Charts.Get()
			pf := platformFilter.Get()
			filtered := make([]domain.PlatformChart, 0, len(all))
			for _, ch := range all {
				if pf == "all" || strings.EqualFold(ch.Platform, pf) {
					filtered = append(filtered, ch)
				}
			}
			if len(filtered) == 0 {
				return
			}
			ui.ScrollView().Style(
				style.Width(style.Fill),
				style.Overflow(style.ScrollX),
				style.Shrink(0),
			).Children(func() {
				ui.Row().Style(style.Gap(12), style.Padding(3, 2, 6, 2)).Children(func() {
					for _, ch := range filtered {
						chart := ch
						isSelected := func() bool {
							return ctrl.SelectedChartID.Get() == chart.ID
						}
						ui.Column().Style(
							style.Width(96),
							style.Shrink(0),
							style.Gap(6),
							style.Align(style.Center),
							style.Cursor(style.CursorPointer),
							ui.Animate(trSpring),
							style.Hover(style.Translate(0, -3), style.Scale(1.04)),
							style.Pressed(style.Scale(0.96)),
						).OnClick(func() {
							ctrl.SelectChart(chart.ID)
						}).Children(func() {
							ui.Box().Style(
								style.Size(92, 92),
								style.Radius(14),
								style.Padding(2),
								style.BorderWidth(2),
								style.Dynamic(func() style.Attr {
									if isSelected() {
										return style.Of(
											style.BorderColor(colRose),
											style.Shadow(style.BoxShadow{X: 0, Y: 6, Blur: 18, Color: style.RGBA(250, 45, 72, 0.35)}),
										)
									}
									return style.BorderColor(style.Transparent)
								}),
							).Children(func() {
								CoverArt(ctrl, chart.CoverURL, 84, 11)
								ui.Box().Style(
									style.Position(style.Absolute),
									style.Left(6),
									style.Top(6),
								).Children(func() {
									SourceBadge(chart.Platform)
								})
							})
							ui.Text(chart.Name).Style(
								style.Width(94),
								style.FontSize(11.5),
								style.FontWeight(style.Medium),
								style.TextAlign(style.Center),
								style.NoWrap(true),
								style.Ellipsis("…"),
								style.Dynamic(func() style.Attr {
									if isSelected() {
										return style.TextColor(colTextPrimary)
									}
									return style.TextColor(colTextSecondary)
								}),
							)
						})
					}
				})
			})
		})

		// Compact single-row chart header + 播放全部
		ui.Row().Style(
			style.Width(style.Fill),
			style.Padding(8, 14),
			style.Radius(12),
			style.Background(colElevated),
			style.BorderWidth(1),
			style.BorderColor(colBorder),
			style.Align(style.Center),
			style.Justify(style.SpaceBetween),
			style.Gap(12),
			style.Shrink(0),
		).Children(func() {
			ui.Row().Style(style.Gap(10), style.Align(style.Center), style.MinWidth(0)).Children(func() {
				ui.Text(func() string {
					selID := ctrl.SelectedChartID.Get()
					for _, ch := range ctrl.Charts.Get() {
						if ch.ID == selID {
							return ch.Name
						}
					}
					return "热歌榜单"
				}).Style(
					style.FontSize(16),
					style.FontWeight(style.Bold),
					style.TextColor(colTextPrimary),
					style.NoWrap(true),
				)
				ui.Text(func() string {
					items := ctrl.ChartItems.Get()
					return fmt.Sprintf("%d 首", len(items))
				}).Style(style.FontSize(12), style.TextColor(colTextMuted))
			})
			ActionButton("播放全部", "play", true, func() {
				ctrl.PlayAllChart(ctrl.SelectedChartID.Peek())
			})
		})

		// Virtualized ranked track list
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
				return len(ctrl.ChartItems.Get()) == 0
			}, func() {
				ui.Dynamic(func() {
					if ctrl.ChartsLoading.Get() {
						EmptyState("chart", "正在加载榜单…", "同步各平台热门曲目", "", nil)
					} else {
						EmptyState("chart", "暂无榜单数据", "点击刷新重新抓取最新榜单", "刷新榜单", func() {
							ctrl.RefreshCharts()
						})
					}
				})
			}, func() {
				ui.List(ctrl.ChartItems, func(it domain.PlatformChartItem) string {
					return it.ID
				}, func(it domain.PlatformChartItem, lr ui.ListRow) {
					ui.Row().Style(
						style.Width(style.Fill),
						style.Height(56),
						style.Padding(0, 14),
						style.Gap(12),
						style.Align(style.Center),
						style.Cursor(style.CursorPointer),
						style.Hover(style.Background(colRowHover)),
					).OnClick(func() {
						ctrl.PlayChartItem(it.ID)
					}).Children(func() {
						rankColor := colTextMuted
						switch it.RankNo {
						case 1:
							rankColor = colRose
						case 2:
							rankColor = colAmber
						case 3:
							rankColor = colCyan
						}
						ui.Text(fmt.Sprintf("%02d", it.RankNo)).Style(
							style.Width(28),
							style.TextAlign(style.Center),
							style.FontSize(13),
							style.FontWeight(style.Bold),
							style.TextColor(rankColor),
							style.Shrink(0),
						)
						CoverArt(ctrl, it.CoverURL, 38, 7)
						ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
							ui.Text(it.Title).Style(
								style.FontSize(13.5),
								style.FontWeight(style.Medium),
								style.TextColor(colTextPrimary),
								style.NoWrap(true),
								style.Ellipsis("…"),
							)
							sub := it.Artist
							if it.Album != "" {
								sub += " · " + it.Album
							}
							ui.Text(sub).Style(
								style.FontSize(11.5),
								style.TextColor(colTextMuted),
								style.NoWrap(true),
								style.Ellipsis("…"),
							)
						})
						if it.MatchedTrackID != "" {
							ui.Box().Style(
								style.Padding(2, 6),
								style.Radius(4),
								style.Background(colEmeraldSoft),
								style.Shrink(0),
							).Children(func() {
								ui.Text("已收录").Style(style.FontSize(10), style.FontWeight(style.Semibold), style.TextColor(colEmerald))
							})
						}
						ui.Text(formatDuration(it.DurationMS)).Style(
							style.Width(44),
							style.TextAlign(style.End),
							style.FontSize(12),
							style.TextColor(colTextMuted),
							style.Shrink(0),
						)
					})
				}).RowHeight(56).Overscan(6).Style(
					style.Size(style.Fill, style.Fill),
				)
			})
		})
	})
}

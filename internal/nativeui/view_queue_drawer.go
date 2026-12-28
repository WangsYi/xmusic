package nativeui

import (
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"xmusic/internal/nativeapp"
)

// BuildQueueDrawer renders the slide-in right-hand playback queue overlay.
func BuildQueueDrawer(ctrl *nativeapp.Controller) {
	ui.Show(ctrl.QueueDrawerOpen, func() {
		ui.Box().Style(
			style.Position(style.Absolute),
			style.Insets(0),
			style.ZIndex(60),
		).Children(func() {
			// Dim backdrop click-to-close
			ui.Box().Style(
				style.Position(style.Absolute),
				style.Insets(0),
				style.Background(colOverlayDim),
				ui.Animate(trBackdrop),
				style.Enter(style.Opacity(0)),
				style.Exit(style.Opacity(0)),
			).OnClick(func() {
				ctrl.SetQueueDrawerOpen(false)
			})

			// Right glass drawer panel
			ui.Column().Style(
				style.Position(style.Absolute),
				style.Top(0),
				style.Right(0),
				style.Bottom(82),
				style.Width(348),
				style.Background(colGlassStrong),
				style.BorderWidth(0, 0, 0, 1),
				style.BorderColor(colBorderStrong),
				style.Shadow(style.BoxShadow{X: -12, Y: 0, Blur: 40, Color: style.RGBA(0, 0, 0, 0.55)}),
				ui.Animate(trDrawer),
				style.Enter(style.X(52), style.Opacity(0)),
				style.Exit(style.X(52), style.Opacity(0)),
			).Children(func() {
				// Header
				ui.Row().Style(
					style.Width(style.Fill),
					style.Padding(16, 18),
					style.Align(style.Center),
					style.Justify(style.SpaceBetween),
					style.BorderWidth(0, 0, 1, 0),
					style.BorderColor(colBorder),
					style.Shrink(0),
				).Children(func() {
					ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
						VectorIcon("queue", 16, colRose)
						ui.Text("播放队列").Style(style.FontSize(15), style.FontWeight(style.Bold), style.TextColor(colTextPrimary))
						ui.Text(func() string {
							return fmt.Sprintf("%d", len(ctrl.Queue.Get()))
						}).Style(
							style.Padding(1, 7),
							style.Radius(999),
							style.Background(style.RGBA(255, 255, 255, 0.08)),
							style.FontSize(11),
							style.TextColor(colTextSecondary),
						)
					})
					ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
						IconButton("trash", 28, 13, "清空队列", nil, func() {
							ctrl.ClearQueue()
						})
						IconButton("x", 28, 14, "关闭队列", nil, func() {
							ctrl.SetQueueDrawerOpen(false)
						})
					})
				})

				// Queue list
				ui.Box().Style(
					style.Grow(1),
					style.Width(style.Fill),
					style.MinHeight(0),
					style.Padding(6),
				).Children(func() {
					ui.Show(func() bool {
						return len(ctrl.Queue.Get()) == 0
					}, func() {
						EmptyState("queue", "队列为空", "从漫游、榜单或搜索中点击任意歌曲开始播放", "", nil)
					}, func() {
						ui.List(ctrl.Queue, func(tr nativeapp.TrackRef) string {
							return tr.ID
						}, func(tr nativeapp.TrackRef, lr ui.ListRow) {
							isCur := func() bool {
								return ctrl.QueueIndex.Get() == lr.Index()
							}
							isCurPlay := func() bool {
								return isCur() && ctrl.IsPlaying.Get()
							}
							ui.Row().Style(
								style.Width(style.Fill),
								style.Height(52),
								style.Padding(0, 10),
								style.Gap(10),
								style.Align(style.Center),
								style.Radius(10),
								style.Cursor(style.CursorPointer),
								style.Dynamic(func() style.Attr {
									if isCur() {
										return style.Background(colRowActive)
									}
									return style.Background(style.Transparent)
								}),
								style.Hover(style.Background(colRowHover)),
							).OnClick(func() {
								ctrl.PlayQueueIndex(lr.Index())
							}).ContextMenu(TrackContextMenu(ctrl, tr, func(m *ui.Menu) {
								m.Item("从队列移除").Danger().OnClick(func() {
									ctrl.RemoveFromQueue(lr.Index())
								})
							})).Children(func() {
								ui.Box().Style(
									style.Width(20),
									style.Align(style.Center),
									style.Justify(style.Center),
									style.Shrink(0),
								).Children(func() {
									ui.Show(isCur, func() {
										EqualizerBars(isCurPlay, colRose, 13)
									}, func() {
										ui.Text(func() string {
											return fmt.Sprintf("%d", lr.Index()+1)
										}).Style(style.FontSize(11), style.TextColor(colTextMuted))
									})
								})
								CoverArt(ctrl, tr.CoverURL, 34, 6)
								ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
									ui.Text(tr.Title).Style(
										style.FontSize(12.5),
										style.FontWeight(style.Medium),
										style.NoWrap(true),
										style.Ellipsis("…"),
										style.Dynamic(func() style.Attr {
											if isCur() {
												return style.TextColor(style.Hex("#FF6E82"))
											}
											return style.TextColor(colTextPrimary)
										}),
									)
									ui.Text(tr.Artist).Style(
										style.FontSize(11),
										style.TextColor(colTextMuted),
										style.NoWrap(true),
										style.Ellipsis("…"),
									)
								})
								IconButton("x", 24, 11, "移除", nil, func() {
									ctrl.RemoveFromQueue(lr.Index())
								})
							})
						}).RowHeight(52).Overscan(6).Style(style.Size(style.Fill, style.Fill))
					})
				})
			})
		})
	})
}

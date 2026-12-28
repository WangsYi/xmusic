package nativeui

import (
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"xmusic/internal/domain"
	"xmusic/internal/nativeapp"
)

// BuildPlaylistsView mirrors the compact heat-chart layout:
// top header with New/Import buttons -> category pills -> 92px cover shelf -> single-row header -> virtualized ui.List.
func BuildPlaylistsView(ctrl *nativeapp.Controller) {
	showCreate := ui.NewSignal(false)
	showImport := ui.NewSignal(false)
	newName := ui.NewSignal("")
	newDesc := ui.NewSignal("")
	importRaw := ui.NewSignal("")
	importName := ui.NewSignal("")

	categories := []struct {
		filter nativeapp.PlaylistFilter
		label  string
	}{
		{nativeapp.PlaylistAll, "全部"},
		{nativeapp.PlaylistMine, "我的"},
		{nativeapp.PlaylistImported, "导入"},
		{nativeapp.PlaylistSmart, "智能"},
		{nativeapp.PlaylistPublic, "公共"},
	}

	ui.Column().Style(
		style.Size(style.Fill, style.Fill),
		style.Padding(18, 28, 12, 28),
		style.Gap(12),
		ui.Animate(trPageEnter),
		style.Enter(style.Opacity(0), style.Y(10)),
	).Children(func() {
		// Top row: category pills + New / Import buttons
		ui.Row().Style(
			style.Width(style.Fill),
			style.Align(style.Center),
			style.Justify(style.SpaceBetween),
			style.Gap(12),
			style.Shrink(0),
		).Children(func() {
			ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
				for _, cat := range categories {
					c := cat
					PillButton(c.label, func() bool {
						cur := ctrl.PlaylistFilter.Get()
						if cur == "" {
							cur = nativeapp.PlaylistAll
						}
						return cur == c.filter
					}, func() {
						ctrl.SetPlaylistFilter(c.filter)
					})
				}
			})
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				ActionButton("导入歌单", "download", false, func() {
					showCreate.Set(false)
					showImport.Set(!showImport.Peek())
				})
				ActionButton("新建歌单", "plus", true, func() {
					showImport.Set(false)
					showCreate.Set(!showCreate.Peek())
				})
			})
		})

		// Inline Create Playlist panel
		ui.Show(showCreate, func() {
			ui.Row().Style(
				style.Width(style.Fill),
				style.Padding(12, 16),
				style.Gap(10),
				style.Radius(12),
				style.Background(colCard),
				style.BorderWidth(1),
				style.BorderColor(colRoseBorder),
				style.Align(style.Center),
				style.Shrink(0),
				ui.Animate(trSpring),
				style.Enter(style.Opacity(0), style.Y(-10), style.Scale(0.98)),
				style.Exit(style.Opacity(0), style.Y(-8)),
			).Children(func() {
				ui.TextInput(newName).
					Placeholder("歌单名称").
					OnSubmit(func() {
						if newName.Peek() != "" {
							ctrl.CreatePlaylist(newName.Peek(), newDesc.Peek())
							newName.Set("")
							newDesc.Set("")
							showCreate.Set(false)
						}
					}).
					Style(
						style.Width(200),
						style.Height(34),
						style.Padding(0, 10),
						style.Radius(8),
						style.Background(colInput),
						style.BorderWidth(1),
						style.BorderColor(colBorder),
						style.FontSize(12.5),
						style.TextColor(colTextPrimary),
					)
				ui.TextInput(newDesc).
					Placeholder("简介（可选）").
					Style(
						style.Grow(1),
						style.Height(34),
						style.Padding(0, 10),
						style.Radius(8),
						style.Background(colInput),
						style.BorderWidth(1),
						style.BorderColor(colBorder),
						style.FontSize(12.5),
						style.TextColor(colTextPrimary),
					)
				ActionButton("创建", "check", true, func() {
					if newName.Peek() != "" {
						ctrl.CreatePlaylist(newName.Peek(), newDesc.Peek())
						newName.Set("")
						newDesc.Set("")
						showCreate.Set(false)
					}
				})
				IconButton("x", 30, 14, "取消", nil, func() {
					showCreate.Set(false)
				})
			})
		})

		// Inline Import Playlist panel (NetEase / QQ link / Bilibili BV / text)
		ui.Show(showImport, func() {
			ui.Column().Style(
				style.Width(style.Fill),
				style.Padding(12, 16),
				style.Gap(10),
				style.Radius(12),
				style.Background(colCard),
				style.BorderWidth(1),
				style.BorderColor(colBorderStrong),
				style.Shrink(0),
				ui.Animate(trSpring),
				style.Enter(style.Opacity(0), style.Y(-10), style.Scale(0.98)),
				style.Exit(style.Opacity(0), style.Y(-8)),
			).Children(func() {
				ui.Text("支持网易云 / QQ音乐歌单链接、Bilibili BV 号/链接，或纯文本歌单").Style(
					style.FontSize(12),
					style.TextColor(colTextSecondary),
				)
				ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Center)).Children(func() {
					ui.TextInput(importRaw).
						Placeholder("粘贴链接、BV 号或歌单文本…").
						OnSubmit(func() {
							if importRaw.Peek() != "" {
								ctrl.ImportInput(importRaw.Peek(), importName.Peek())
								importRaw.Set("")
								importName.Set("")
								showImport.Set(false)
							}
						}).
						Style(
							style.Grow(1),
							style.Height(34),
							style.Padding(0, 10),
							style.Radius(8),
							style.Background(colInput),
							style.BorderWidth(1),
							style.BorderColor(colBorder),
							style.FontSize(12.5),
							style.TextColor(colTextPrimary),
						)
					ui.TextInput(importName).
						Placeholder("自定义名称（可选）").
						Style(
							style.Width(160),
							style.Height(34),
							style.Padding(0, 10),
							style.Radius(8),
							style.Background(colInput),
							style.BorderWidth(1),
							style.BorderColor(colBorder),
							style.FontSize(12.5),
							style.TextColor(colTextPrimary),
						)
					ActionButton("开始导入", "download", true, func() {
						if importRaw.Peek() != "" {
							ctrl.ImportInput(importRaw.Peek(), importName.Peek())
							importRaw.Set("")
							importName.Set("")
							showImport.Set(false)
						}
					})
					IconButton("x", 30, 14, "取消", nil, func() {
						showImport.Set(false)
					})
				})
			})
		})

		// Compact horizontal 92px playlist cover shelf
		ui.Dynamic(func() {
			pls := ctrl.Playlists.Get()
			if len(pls) == 0 {
				return
			}
			ui.ScrollView().Style(
				style.Width(style.Fill),
				style.Overflow(style.ScrollX),
				style.Shrink(0),
			).Children(func() {
				ui.Row().Style(style.Gap(12), style.Padding(3, 2, 6, 2)).Children(func() {
					for _, pl := range pls {
						pItem := pl
						isSel := func() bool {
							return ctrl.SelectedPlaylistID.Get() == pItem.ID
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
							ctrl.SelectPlaylist(pItem.ID)
						}).Children(func() {
							ui.Box().Style(
								style.Size(92, 92),
								style.Radius(14),
								style.Padding(2),
								style.BorderWidth(2),
								style.Dynamic(func() style.Attr {
									if isSel() {
										return style.Of(
											style.BorderColor(colRose),
											style.Shadow(style.BoxShadow{X: 0, Y: 6, Blur: 18, Color: style.RGBA(250, 45, 72, 0.35)}),
										)
									}
									return style.BorderColor(style.Transparent)
								}),
							).Children(func() {
								CoverArt(ctrl, pItem.CoverURL, 84, 11)
							})
							ui.Text(pItem.Name).Style(
								style.Width(94),
								style.FontSize(11.5),
								style.FontWeight(style.Medium),
								style.TextAlign(style.Center),
								style.NoWrap(true),
								style.Ellipsis("…"),
								style.Dynamic(func() style.Attr {
									if isSel() {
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

		// Compact single-row playlist header + actions
		ui.Dynamic(func() {
			selID := ctrl.SelectedPlaylistID.Get()
			var cur *domain.Playlist
			for _, p := range ctrl.Playlists.Get() {
				if p.ID == selID {
					cp := p
					cur = &cp
					break
				}
			}
			title := "我的歌单"
			if cur != nil {
				title = cur.Name
			}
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
					ui.Text(title).Style(
						style.FontSize(16),
						style.FontWeight(style.Bold),
						style.TextColor(colTextPrimary),
						style.NoWrap(true),
					)
					ui.Text(func() string {
						return fmt.Sprintf("%d 首", len(ctrl.PlaylistTracks.Get()))
					}).Style(style.FontSize(12), style.TextColor(colTextMuted))
				})
				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					ActionButton("播放全部", "play", true, func() {
						tracks := ctrl.PlaylistTracks.Peek()
						if len(tracks) > 0 {
							ctrl.PlayQueue(tracks, 0)
						}
					})
					if cur != nil {
						pid := cur.ID
						IconButton("plus", 32, 14, "克隆为我的歌单", nil, func() {
							ctrl.ClonePlaylist(pid)
						})
						if cur.Kind != "smart" {
							IconButton("trash", 32, 14, "删除歌单", nil, func() {
								ctrl.DeletePlaylist(pid)
							})
						}
					}
				})
			})
		})

		// Virtualized playlist track list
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
				return len(ctrl.PlaylistTracks.Get()) == 0
			}, func() {
				ui.Dynamic(func() {
					if ctrl.PlaylistsLoading.Get() {
						EmptyState("playlist", "正在加载歌单…", "请稍候", "", nil)
					} else {
						EmptyState("playlist", "歌单暂无曲目", "右键任意歌曲即可添加到歌单，或点击上方导入", "导入歌单", func() {
							showImport.Set(true)
						})
					}
				})
			}, func() {
				ui.List(ctrl.PlaylistTracks, func(tr nativeapp.TrackRef) string {
					return tr.ID
				}, func(tr nativeapp.TrackRef, lr ui.ListRow) {
					pid := ctrl.SelectedPlaylistID.Peek()
					TrackRowViewDynamic(ctrl, lr.Index, tr, true, func() {
						tracks := ctrl.PlaylistTracks.Peek()
						ctrl.PlayQueue(tracks, lr.Index())
					}, func(m *ui.Menu) {
						if pid != "" {
							m.Item("从此歌单移除").Danger().OnClick(func() {
								ctrl.RemoveTrackFromPlaylist(pid, tr.ID)
							})
						}
					})
				}).RowHeight(56).Overscan(6).Style(
					style.Size(style.Fill, style.Fill),
				)
			})
		})
	})
}

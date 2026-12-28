package nativeui

import (
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"xmusic/internal/domain"
	"xmusic/internal/nativeapp"
)

// BuildLibraryView renders the KTV-style library browser:
// tabs (全部/红心/已缓存) -> genre/mood/artist/language filter pills -> inline filter box -> virtualized ui.List.
func BuildLibraryView(ctrl *nativeapp.Controller) {
	queryDraft := ui.NewSignal(ctrl.LibraryFilter.Peek().Query)
	facetGroup := ui.NewSignal("genre") // genre | mood | artist | language

	scopes := []struct {
		scope nativeapp.LibraryScope
		label string
	}{
		{nativeapp.ScopeAll, "全部"},
		{nativeapp.ScopeStarred, "红心"},
		{nativeapp.ScopeCached, "已缓存"},
	}
	sorts := []struct {
		key, label string
	}{
		{"recent", "最新"},
		{"play_count", "热度"},
		{"title", "歌名"},
		{"artist", "歌手"},
	}

	applyQuery := func() {
		f := ctrl.LibraryFilter.Peek()
		f.Query = queryDraft.Peek()
		ctrl.SetLibraryFilter(f)
	}

	ui.Column().Style(
		style.Size(style.Fill, style.Fill),
		style.Padding(18, 28, 12, 28),
		style.Gap(12),
		ui.Animate(trPageEnter),
		style.Enter(style.Opacity(0), style.Y(10)),
	).Children(func() {
		// Top row: scope tabs + inline search box + Play All
		ui.Row().Style(
			style.Width(style.Fill),
			style.Align(style.Center),
			style.Justify(style.SpaceBetween),
			style.Gap(12),
			style.Shrink(0),
		).Children(func() {
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				for _, sc := range scopes {
					item := sc
					PillButton(item.label, func() bool {
						cur := ctrl.LibraryFilter.Get().Scope
						if cur == "" {
							cur = nativeapp.ScopeAll
						}
						return cur == item.scope
					}, func() {
						f := ctrl.LibraryFilter.Peek()
						f.Scope = item.scope
						ctrl.SetLibraryFilter(f)
					})
				}
				ui.Text(func() string {
					return fmt.Sprintf("%d 首", ctrl.LibraryTotal.Get())
				}).Style(style.FontSize(12), style.TextColor(colTextMuted), style.Padding(0, 0, 0, 4))
			})

			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Row().Style(
					style.Width(220),
					style.Height(34),
					style.Padding(0, 10),
					style.Gap(6),
					style.Align(style.Center),
					style.Radius(999),
					style.Background(colInput),
					style.BorderWidth(1),
					style.BorderColor(colBorder),
				).Children(func() {
					VectorIcon("search", 13, colTextMuted)
					ui.TextInput(queryDraft).
						Placeholder("筛选歌名或歌手…").
						OnSubmit(applyQuery).
						Style(
							style.Grow(1),
							style.Background(style.Transparent),
							style.BorderWidth(0),
							style.FontSize(12),
							style.TextColor(colTextPrimary),
						)
				})
				ActionButton("播放全部", "play", true, func() {
					list := ctrl.LibraryTracks.Peek()
					if len(list) > 0 {
						ctrl.PlayQueue(list, 0)
					}
				})
			})
		})

		// Facet switcher + sort row
		ui.Row().Style(
			style.Width(style.Fill),
			style.Align(style.Center),
			style.Justify(style.SpaceBetween),
			style.Gap(10),
			style.Shrink(0),
		).Children(func() {
			ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				for _, fg := range []struct{ key, label string }{
					{"genre", "流派"},
					{"mood", "情绪"},
					{"artist", "歌手"},
					{"language", "语种"},
				} {
					g := fg
					PillButton(g.label, func() bool {
						return facetGroup.Get() == g.key
					}, func() {
						facetGroup.Set(g.key)
					})
				}
				// Reset active facet button
				ui.Show(func() bool {
					f := ctrl.LibraryFilter.Get()
					return f.Genre != "" || f.Mood != "" || f.Artist != "" || f.Language != "" || f.Query != ""
				}, func() {
					PillButton("清除筛选", func() bool { return false }, func() {
						queryDraft.Set("")
						f := ctrl.LibraryFilter.Peek()
						f.Genre, f.Mood, f.Artist, f.Language, f.Scene, f.Era, f.Tag, f.Query = "", "", "", "", "", "", "", ""
						ctrl.SetLibraryFilter(f)
					})
				})
			})

			ui.Row().Style(style.Gap(4), style.Align(style.Center)).Children(func() {
				for _, srt := range sorts {
					so := srt
					ui.Box().Style(
						style.Padding(4, 8),
						style.Radius(6),
						style.Cursor(style.CursorPointer),
						style.Dynamic(func() style.Attr {
							cur := ctrl.LibraryFilter.Get().Sort
							if cur == "" {
								cur = "recent"
							}
							if cur == so.key {
								return style.Background(style.RGBA(255, 255, 255, 0.09))
							}
							return style.Background(style.Transparent)
						}),
						style.Hover(style.Background(colRowHover)),
					).OnClick(func() {
						f := ctrl.LibraryFilter.Peek()
						f.Sort = so.key
						ctrl.SetLibraryFilter(f)
					}).Children(func() {
						ui.Text(so.label).Style(
							style.FontSize(11.5),
							style.Dynamic(func() style.Attr {
								cur := ctrl.LibraryFilter.Get().Sort
								if cur == "" {
									cur = "recent"
								}
								if cur == so.key {
									return style.TextColor(colTextPrimary)
								}
								return style.TextColor(colTextMuted)
							}),
						)
					})
				}
			})
		})

		// Facet pills strip
		ui.Dynamic(func() {
			facets := ctrl.LibraryFacets.Get()
			if facets == nil {
				return
			}
			var items []domain.LibraryFacetItem
			grp := facetGroup.Get()
			switch grp {
			case "mood":
				items = facets.Moods
			case "artist":
				items = facets.Artists
			case "language":
				items = facets.Languages
			default:
				items = facets.Genres
			}
			if len(items) == 0 {
				return
			}
			if len(items) > 18 {
				items = items[:18]
			}
			ui.ScrollView().Style(
				style.Width(style.Fill),
				style.Overflow(style.ScrollX),
				style.Shrink(0),
			).Children(func() {
				ui.Row().Style(style.Gap(7), style.Padding(2, 0, 4, 0)).Children(func() {
					for _, it := range items {
						fi := it
						isOn := func() bool {
							f := ctrl.LibraryFilter.Get()
							switch grp {
							case "mood":
								return f.Mood == fi.Name
							case "artist":
								return f.Artist == fi.Name
							case "language":
								return f.Language == fi.Name
							default:
								return f.Genre == fi.Name
							}
						}
						PillButton(fmt.Sprintf("%s %d", fi.Name, fi.Count), isOn, func() {
							f := ctrl.LibraryFilter.Peek()
							val := fi.Name
							if isOn() {
								val = ""
							}
							switch grp {
							case "mood":
								f.Mood = val
							case "artist":
								f.Artist = val
							case "language":
								f.Language = val
							default:
								f.Genre = val
							}
							ctrl.SetLibraryFilter(f)
						})
					}
				})
			})
		})

		// Virtualized library track list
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
				return len(ctrl.LibraryTracks.Get()) == 0
			}, func() {
				ui.Dynamic(func() {
					if ctrl.LibraryLoading.Get() {
						EmptyState("library", "正在读取曲库…", "请稍候", "", nil)
					} else {
						EmptyState("library", "当前筛选下暂无曲目", "清除筛选或从顶部搜索导入 Bilibili / YouTube 音频", "清除筛选", func() {
							queryDraft.Set("")
							ctrl.SetLibraryFilter(nativeapp.LibraryFilterState{Scope: nativeapp.ScopeAll, Sort: "recent"})
						})
					}
				})
			}, func() {
				ui.List(ctrl.LibraryTracks, func(tr nativeapp.TrackRef) string {
					return tr.ID
				}, func(tr nativeapp.TrackRef, lr ui.ListRow) {
					TrackRowViewDynamic(ctrl, lr.Index, tr, true, func() {
						all := ctrl.LibraryTracks.Peek()
						ctrl.PlayQueue(all, lr.Index())
					}, nil)
				}).RowHeight(56).Overscan(6).Style(
					style.Size(style.Fill, style.Fill),
				)
			})
		})
	})
}

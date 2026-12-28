package nativeui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"xmusic/internal/nativeapp"
)

// BuildSettingsView renders local engine info, Bilibili account & Guard circuit controls,
// live desktop lyrics styling controls, and the global shortcuts reference table.
func BuildSettingsView(ctrl *nativeapp.Controller) {
	sessData := ui.NewSignal("")
	biliJCT := ui.NewSignal("")
	dedeUserID := ui.NewSignal("")
	biliMsg := ui.NewSignal("")

	opacityDraft := ui.NewSignal(ctrl.LyricsPrefs.Peek().Opacity)
	ui.Watch(func() float64 { return opacityDraft.Get() }, func(v, prev float64) {
		lp := ctrl.LyricsPrefs.Peek()
		if v > 0 && v != lp.Opacity {
			lp.Opacity = v
			ctrl.UpdateLyricsPrefs(lp)
		}
	})

	dataDir := ctrl.DisplayDataDir()
	if dataDir == "" {
		dataDir = "（默认本地目录）"
	}

	settingsCard := func(title, subtitle string, body func()) {
		ui.Column().Style(
			style.Width(style.Fill),
			style.Padding(18, 20),
			style.Gap(14),
			style.Radius(16),
			style.Background(colElevated),
			style.BorderWidth(1),
			style.BorderColor(colBorder),
		).Children(func() {
			ui.Column().Style(style.Gap(2)).Children(func() {
				ui.Text(title).Style(style.FontSize(15), style.FontWeight(style.Bold), style.TextColor(colTextPrimary))
				if subtitle != "" {
					ui.Text(subtitle).Style(style.FontSize(12), style.TextColor(colTextMuted))
				}
			})
			body()
		})
	}

	ui.ScrollView().Style(
		style.Size(style.Fill, style.Fill),
		style.Overflow(style.Scroll),
		ui.Animate(trPageEnter),
		style.Enter(style.Opacity(0), style.Y(10)),
	).Children(func() {
		ui.Column().Style(
			style.Width(style.Fill),
			style.MaxWidth(860),
			style.Padding(20, 28, 36, 28),
			style.Gap(16),
		).Children(func() {
			SectionHeading("设置中心", "纯 Go 原生 GPU 引擎 · 零 WebView")

			// --- 1. Local Engine & Audio ---
			settingsCard("本地引擎与数据", "音频解码、自动漫游与响度均衡", func() {
				ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center), style.Gap(12)).Children(func() {
					ui.Column().Style(style.Gap(2), style.Grow(1), style.MinWidth(0)).Children(func() {
						ui.Text("数据目录").Style(style.FontSize(13), style.TextColor(colTextSecondary))
						ui.Text(dataDir).Style(style.FontSize(12), style.TextColor(colTextMuted), style.NoWrap(true), style.Ellipsis("…"))
					})
					ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Shrink(0)).Children(func() {
						ActionButton("更改目录…", "library", false, func() {
							go func() {
								paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
									Parent:            ctrl.MainWindow(),
									Title:             "选择新的 XMusic 数据目录（重启后生效）",
									DefaultPath:       dataDir,
									Directory:         true,
									CreateDirectories: true,
								})
								if err != nil || len(paths) == 0 || strings.TrimSpace(paths[0]) == "" {
									return
								}
								_ = ctrl.ChangeDataDir(paths[0])
							}()
						})
						ui.Dynamic(func() {
							ok := ctrl.FFmpegAvailable.Get()
							bg := colEmeraldSoft
							fg := colEmerald
							txt := "FFmpeg 就绪"
							if !ok {
								bg = colAmberSoft
								fg = colAmber
								txt = "FFmpeg 未检测到"
							}
							ui.Row().Style(
								style.Gap(6),
								style.Padding(4, 10),
								style.Radius(999),
								style.Background(bg),
								style.Align(style.Center),
							).Children(func() {
								ui.Box().Style(style.Size(7, 7), style.Radius(3.5), style.Background(fg))
								ui.Text(txt).Style(style.FontSize(11.5), style.FontWeight(style.Semibold), style.TextColor(fg))
							})
						})
					})
				})

				ui.Row().Style(style.Gap(10), style.Wrap(true)).Children(func() {
					PillButton("自动续播漫游", func() bool {
						return ctrl.Autoplay.Get()
					}, func() {
						ctrl.SetAutoplay(!ctrl.Autoplay.Peek())
					})
					PillButton("ReplayGain 响度均衡", func() bool {
						return ctrl.ReplayGainEnabled.Get()
					}, func() {
						ctrl.SetReplayGainEnabled(!ctrl.ReplayGainEnabled.Peek())
					})
				})
			})

			// --- 2. Library Sync & Audio Cache Strategy ---
			settingsCard("曲库抓取与缓存策略", "发现曲库自动同步（网易云 27 类 + QQ 12 类）、20 个热门榜单与本地 L2 音频缓存", func() {
				ui.Dynamic(func() {
					st := ctrl.SyncStatus.Get()
					lastText := "尚未同步"
					if st.LastSyncAt > 0 {
						lastText = "上次同步：" + time.UnixMilli(st.LastSyncAt).Format("01-02 15:04")
						if st.LastAdded > 0 {
							lastText += fmt.Sprintf("（+%d 首）", st.LastAdded)
						}
					}
					statusText := fmt.Sprintf("发现曲库 %d 首 · 已关联 %d 首 · %s", st.TotalSongs, st.MaterializedSongs, lastText)
					if st.Running {
						statusText = "正在同步发现曲库中… · " + lastText
					} else if st.LastError != "" {
						statusText += " · 错误：" + st.LastError
					}
					ui.Row().Style(
						style.Width(style.Fill),
						style.Padding(10, 14),
						style.Radius(10),
						style.Background(style.RGBA(255, 255, 255, 0.03)),
						style.BorderWidth(1),
						style.BorderColor(colBorder),
						style.Justify(style.SpaceBetween),
						style.Align(style.Center),
						style.Gap(10),
					).Children(func() {
						ui.Text(statusText).Style(
							style.FontSize(12),
							style.TextColor(colTextSecondary),
							style.Grow(1),
							style.MinWidth(0),
							style.NoWrap(true),
							style.Ellipsis("…"),
						)
						ui.Row().Style(style.Gap(8), style.Shrink(0)).Children(func() {
							ActionButton("同步曲库", "refresh", false, func() {
								ctrl.TriggerCatalogSyncNow()
							})
							ActionButton("刷新榜单", "chart", false, func() {
								ctrl.TriggerChartsRefreshNow()
							})
						})
					})
				})

				// Auto-sync toggle + interval pills
				ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
					ui.Text("发现曲库同步").Style(style.FontSize(12.5), style.TextColor(colTextSecondary), style.Width(84))
					PillButton("自动同步", func() bool {
						return ctrl.SyncStatus.Get().SyncEnabled
					}, func() {
						ctrl.SetCatalogSyncEnabled(!ctrl.SyncStatus.Peek().SyncEnabled)
					})
					for _, h := range []int{1, 2, 6, 12, 24, 48} {
						hrs := h
						PillButton(fmt.Sprintf("%dh", hrs), func() bool {
							return ctrl.SyncStatus.Get().IntervalHours == hrs
						}, func() {
							ctrl.SetCatalogSyncInterval(hrs)
						})
					}
				})

				// Audio cache policy pills
				ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
					ui.Text("音频缓存策略").Style(style.FontSize(12.5), style.TextColor(colTextSecondary), style.Width(84))
					for _, p := range []struct{ key, label string }{
						{"cache_on_play", "边播边缓存"},
						{"cache_pinned_only", "仅置顶缓存"},
						{"direct_only", "仅直连不缓存"},
					} {
						opt := p
						PillButton(opt.label, func() bool {
							return ctrl.SyncStatus.Get().CachePolicy == opt.key
						}, func() {
							ctrl.SetCacheStrategy(opt.key, 0)
						})
					}
				})

				// Cache size cap pills
				ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
					ui.Text("缓存空间上限").Style(style.FontSize(12.5), style.TextColor(colTextSecondary), style.Width(84))
					for _, sz := range []struct {
						mb    int64
						label string
					}{
						{5120, "5 GB"},
						{10240, "10 GB"},
						{20480, "20 GB"},
						{51200, "50 GB"},
					} {
						opt := sz
						PillButton(opt.label, func() bool {
							return ctrl.SyncStatus.Get().CacheMaxL2MB == opt.mb
						}, func() {
							ctrl.SetCacheStrategy("", opt.mb)
						})
					}
				})
			})

			// --- 3. Bilibili Account & Guard ---
			settingsCard("Bilibili 账号与风控熔断", "配置登录 Cookie 以提升搜索稳定性与高音质解析", func() {
				ui.Dynamic(func() {
					st := ctrl.BiliStatus.Get()
					ui.Row().Style(
						style.Width(style.Fill),
						style.Padding(10, 14),
						style.Radius(10),
						style.Background(style.RGBA(255, 255, 255, 0.03)),
						style.BorderWidth(1),
						style.BorderColor(colBorder),
						style.Justify(style.SpaceBetween),
						style.Align(style.Center),
						style.Gap(10),
					).Children(func() {
						ui.Column().Style(style.Gap(2)).Children(func() {
							loginText := "未登录 Bilibili"
							if st.LoggedIn {
								loginText = fmt.Sprintf("已登录：%s (MID %d)", st.Username, st.MID)
								if st.VIPLabel != "" {
									loginText += " · " + st.VIPLabel
								}
							}
							ui.Text(loginText).Style(style.FontSize(13), style.FontWeight(style.Medium), style.TextColor(colTextPrimary))
							guardText := fmt.Sprintf("风控状态：正常 · 近1小时请求 %d 次", st.RequestsLastHour)
							if st.CircuitOpen {
								guardText = fmt.Sprintf("风控熔断中（剩余 %d 秒）· %s", st.RemainingSec, st.LastRiskMsg)
							}
							gCol := colTextMuted
							if st.CircuitOpen {
								gCol = colRose
							}
							ui.Text(guardText).Style(style.FontSize(11.5), style.TextColor(gCol))
						})
						ui.Row().Style(style.Gap(8)).Children(func() {
							ActionButton("重置熔断器", "refresh", false, func() {
								ctrl.ResetBiliGuard()
							})
							if st.LoggedIn {
								ActionButton("退出登录", "x", false, func() {
									ctrl.LogoutBili()
								})
							}
						})
					})
				})

				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					ui.TextInput(sessData).
						Placeholder("SESSDATA（必填）").
						Style(
							style.Grow(1),
							style.Height(34),
							style.Padding(0, 10),
							style.Radius(8),
							style.Background(colInput),
							style.BorderWidth(1),
							style.BorderColor(colBorder),
							style.FontSize(12),
							style.TextColor(colTextPrimary),
						)
					ui.TextInput(biliJCT).
						Placeholder("bili_jct").
						Style(
							style.Width(130),
							style.Height(34),
							style.Padding(0, 10),
							style.Radius(8),
							style.Background(colInput),
							style.BorderWidth(1),
							style.BorderColor(colBorder),
							style.FontSize(12),
							style.TextColor(colTextPrimary),
						)
					ui.TextInput(dedeUserID).
						Placeholder("DedeUserID").
						Style(
							style.Width(120),
							style.Height(34),
							style.Padding(0, 10),
							style.Radius(8),
							style.Background(colInput),
							style.BorderWidth(1),
							style.BorderColor(colBorder),
							style.FontSize(12),
							style.TextColor(colTextPrimary),
						)
					ActionButton("保存", "check", true, func() {
						if err := ctrl.SaveBiliCookie(sessData.Peek(), biliJCT.Peek(), dedeUserID.Peek()); err != nil {
							biliMsg.Set("保存失败：" + err.Error())
						} else {
							biliMsg.Set("已保存凭据")
							sessData.Set("")
						}
					})
				})
				ui.Show(func() bool { return biliMsg.Get() != "" }, func() {
					ui.Text(func() string { return biliMsg.Get() }).Style(style.FontSize(11.5), style.TextColor(colTextSecondary))
				})
			})

			// --- 3. Desktop Lyrics Live Controls ---
			settingsCard("桌面歌词实时设置", "修改后即时同步至悬浮桌面歌词窗口", func() {
				ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
					ActionButton("开关桌面歌词", "sparkles", true, func() {
						ctrl.ToggleDesktopLyrics()
					})
					PillButton("鼠标穿透锁定", func() bool {
						return ctrl.LyricsLocked.Get()
					}, func() {
						ctrl.ToggleLyricsLocked()
					})
					PillButton("双行显示", func() bool {
						return ctrl.LyricsPrefs.Get().DualLine
					}, func() {
						lp := ctrl.LyricsPrefs.Peek()
						lp.DualLine = !lp.DualLine
						ctrl.UpdateLyricsPrefs(lp)
					})
					PillButton("显示翻译", func() bool {
						return ctrl.LyricsPrefs.Get().ShowTranslation
					}, func() {
						lp := ctrl.LyricsPrefs.Peek()
						lp.ShowTranslation = !lp.ShowTranslation
						ctrl.UpdateLyricsPrefs(lp)
					})
					PillButton("毛玻璃底衬", func() bool {
						return ctrl.LyricsPrefs.Get().Backdrop
					}, func() {
						lp := ctrl.LyricsPrefs.Peek()
						lp.Backdrop = !lp.Backdrop
						ctrl.UpdateLyricsPrefs(lp)
					})
					PillButton("左对齐", func() bool {
						return ctrl.LyricsPrefs.Get().Align == "left"
					}, func() {
						lp := ctrl.LyricsPrefs.Peek()
						if lp.Align == "left" {
							lp.Align = "center"
						} else {
							lp.Align = "left"
						}
						ctrl.UpdateLyricsPrefs(lp)
					})
				})

				// Theme color swatches
				ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
					ui.Text("配色主题").Style(style.FontSize(12.5), style.TextColor(colTextSecondary), style.Width(68))
					for _, th := range []struct {
						id, label string
						col       style.Color
					}{
						{"rose", "绯红", colRose},
						{"amber", "琥珀", colAmber},
						{"cyan", "青岚", colCyan},
						{"snow", "雪白", colSnow},
						{"emerald", "翡翠", colEmerald},
					} {
						tOpt := th
						ui.Row().Style(
							style.Gap(6),
							style.Padding(5, 10),
							style.Radius(999),
							style.Align(style.Center),
							style.Cursor(style.CursorPointer),
							style.BorderWidth(1),
							style.Dynamic(func() style.Attr {
								if ctrl.LyricsPrefs.Get().Theme == tOpt.id {
									return style.Of(style.Background(colCardHover), style.BorderColor(tOpt.col))
								}
								return style.Of(style.Background(style.RGBA(255, 255, 255, 0.04)), style.BorderColor(colBorder))
							}),
						).OnClick(func() {
							lp := ctrl.LyricsPrefs.Peek()
							lp.Theme = tOpt.id
							ctrl.UpdateLyricsPrefs(lp)
						}).Children(func() {
							ui.Box().Style(style.Size(10, 10), style.Radius(5), style.Background(tOpt.col))
							ui.Text(tOpt.label).Style(style.FontSize(11.5), style.TextColor(colTextSecondary))
						})
					}
				})

				// Font size & opacity controls
				ui.Row().Style(style.Gap(18), style.Align(style.Center), style.Wrap(true)).Children(func() {
					ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
						ui.Text("字号").Style(style.FontSize(12.5), style.TextColor(colTextSecondary), style.Width(40))
						IconButton("minus", 28, 12, "缩小字号", nil, func() {
							lp := ctrl.LyricsPrefs.Peek()
							lp.FontSize -= 2
							ctrl.UpdateLyricsPrefs(lp)
						})
						ui.Text(func() string {
							return fmt.Sprintf("%d px", ctrl.LyricsPrefs.Get().FontSize)
						}).Style(style.Width(48), style.TextAlign(style.Center), style.FontSize(12.5), style.TextColor(colTextPrimary))
						IconButton("plus", 28, 12, "放大字号", nil, func() {
							lp := ctrl.LyricsPrefs.Peek()
							lp.FontSize += 2
							ctrl.UpdateLyricsPrefs(lp)
						})
					})

					ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
						ui.Text("透明度").Style(style.FontSize(12.5), style.TextColor(colTextSecondary))
						ui.Slider(opacityDraft, 0.3, 1.0).Style(style.Width(140))
						ui.Text(func() string {
							return fmt.Sprintf("%d%%", int(ctrl.LyricsPrefs.Get().Opacity*100+0.5))
						}).Style(style.Width(38), style.FontSize(12), style.TextColor(colTextMuted))
					})
				})
			})

			// --- 4. Global Shortcuts Table ---
			settingsCard("全局快捷键", "应用在后台时也可直接操控播放与悬浮窗", func() {
				shortcuts := [][2]string{
					{"Ctrl / Cmd + K", "打开全能搜索命令面板"},
					{"Ctrl / Cmd + Alt + Space", "播放 / 暂停"},
					{"Ctrl / Cmd + Alt + ← / →", "上一首 / 下一首"},
					{"Ctrl / Cmd + Alt + L", "显示 / 隐藏桌面歌词"},
					{"Ctrl / Cmd + Alt + K", "锁定 / 解锁桌面歌词（鼠标穿透）"},
					{"Ctrl / Cmd + Alt + M", "显示 / 隐藏迷你播放器"},
				}
				ui.Column().Style(style.Gap(2)).Children(func() {
					for i, sc := range shortcuts {
						bg := style.Transparent
						if i%2 == 0 {
							bg = style.RGBA(255, 255, 255, 0.025)
						}
						ui.Row().Style(
							style.Width(style.Fill),
							style.Padding(8, 12),
							style.Radius(8),
							style.Background(bg),
							style.Justify(style.SpaceBetween),
							style.Align(style.Center),
						).Children(func() {
							ui.Text(sc[1]).Style(style.FontSize(12.5), style.TextColor(colTextSecondary))
							ui.Box().Style(
								style.Padding(3, 8),
								style.Radius(6),
								style.Background(style.RGBA(255, 255, 255, 0.07)),
								style.BorderWidth(1),
								style.BorderColor(colBorder),
							).Children(func() {
								ui.Text(sc[0]).Style(style.FontSize(11), style.FontWeight(style.Medium), style.TextColor(colTextPrimary))
							})
						})
					}
				})
			})
		})
	})
}

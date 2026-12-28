package nativeui

import (
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"xmusic/internal/nativeapp"
)

// ShowDataDirPickerWindow displays a sleek pure-Go first-run setup window asking
// the user where XMusic should store its SQLite database, audio cache, covers, and config.
// onConfirm is invoked once with the validated directory; onCancel is invoked if the user
// closes the window without confirming.
func ShowDataDirPickerWindow(bootstrapDir, defaultDir string, onConfirm func(dir string), onCancel func()) *mygo.Window {
	selectedDir := ui.NewSignal(filepath.Clean(strings.TrimSpace(defaultDir)))
	errMsg := ui.NewSignal("")
	busy := ui.NewSignal(false)
	confirmed := false

	var win *mygo.Window

	content := func() {
		ctx := ui.Current()
		ApplyStudioTheme(ctx)

		ui.Column().Style(
			style.Size(style.Fill, style.Fill),
			style.Background(colBase),
			style.Padding(28, 32, 24, 32),
			style.Justify(style.SpaceBetween),
			style.Gap(18),
		).Children(func() {
			// Header: brand mark + welcome copy
			ui.Column().Style(style.Gap(10), style.Align(style.Center)).DragWindow().Children(func() {
				BrandMark(46)
				ui.Text("欢迎使用 XMusic").Style(
					style.FontSize(22),
					style.FontWeight(style.Bold),
					style.TextColor(colTextPrimary),
					style.LetterSpacing(-0.3),
				)
				ui.Text("首次启动，请选择本地曲库、音频缓存、封面与配置文件的存放目录").Style(
					style.FontSize(12.5),
					style.TextColor(colTextSecondary),
					style.TextAlign(style.Center),
				)
			})

			// Directory selector card
			ui.Column().Style(
				style.Width(style.Fill),
				style.Padding(16, 18),
				style.Gap(10),
				style.Radius(14),
				style.Background(colElevated),
				style.BorderWidth(1),
				style.BorderColor(colBorderStrong),
			).Children(func() {
				ui.Text("数据存放目录").Style(
					style.FontSize(12),
					style.FontWeight(style.Semibold),
					style.TextColor(colTextSecondary),
				)
				ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Center)).Children(func() {
					ui.TextInput(selectedDir).
						Placeholder("选择或输入本地目录路径…").
						Style(
							style.Grow(1),
							style.Height(36),
							style.Padding(0, 12),
							style.Radius(9),
							style.Background(colInput),
							style.BorderWidth(1),
							style.BorderColor(colBorder),
							style.FontSize(12.5),
							style.TextColor(colTextPrimary),
						)
					ActionButton("浏览…", "library", false, func() {
						if busy.Peek() {
							return
						}
						cur := selectedDir.Peek()
						go func() {
							paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
								Parent:            win,
								Title:             "选择 XMusic 数据目录",
								DefaultPath:       cur,
								Directory:         true,
								CreateDirectories: true,
							})
							ctx.Post(func() {
								if err != nil {
									errMsg.Set("打开目录选择器失败：" + err.Error())
									return
								}
								if len(paths) > 0 && strings.TrimSpace(paths[0]) != "" {
									selectedDir.Set(filepath.Clean(paths[0]))
									errMsg.Set("")
								}
							})
						}()
					})
				})

				ui.Text("建议选择空间充足的磁盘（如 D:\\XMusicData）；缓存、曲库和配置将集中存放在此目录内，之后也可在「设置中心」修改。").Style(
					style.FontSize(11.5),
					style.TextColor(colTextMuted),
					style.LineHeight(1.45),
				)

				ui.Show(func() bool { return errMsg.Get() != "" }, func() {
					ui.Row().Style(
						style.Gap(6),
						style.Padding(8, 10),
						style.Radius(8),
						style.Background(colDangerSoft),
						style.BorderWidth(1),
						style.BorderColor(colRoseBorder),
						style.Align(style.Center),
					).Children(func() {
						VectorIcon("alert", 13, colRose)
						ui.Text(func() string { return errMsg.Get() }).Style(
							style.FontSize(11.5),
							style.TextColor(style.Hex("#FFA4B1")),
						)
					})
				})
			})

			// Footer actions
			confirmDir := func(target string) {
				if busy.Peek() {
					return
				}
				target = strings.TrimSpace(target)
				if err := nativeapp.SaveDataDirConfig(bootstrapDir, target); err != nil {
					errMsg.Set(err.Error())
					return
				}
				busy.Set(true)
				errMsg.Set("")
				confirmed = true
				if onConfirm != nil {
					onConfirm(filepath.Clean(target))
				}
			}

			ui.Row().Style(
				style.Width(style.Fill),
				style.Align(style.Center),
				style.Justify(style.SpaceBetween),
				style.Gap(10),
			).Children(func() {
				ActionButton("使用默认目录", "", false, func() {
					selectedDir.Set(filepath.Clean(defaultDir))
					confirmDir(defaultDir)
				})
				ActionButton("开始使用", "check", true, func() {
					confirmDir(selectedDir.Peek())
				})
			})
		})
	}

	win = mygo.NewWindow(mygo.WindowOptions{
		Title:           "XMusic — 选择数据目录",
		Width:           580,
		Height:          372,
		MinWidth:        500,
		MinHeight:       340,
		DisableResize:   true,
		BackgroundColor: "#0c0c0f",
		Content:         ui.View(content),
	})
	win.Center()
	win.OnClose(func(_ *mygo.CloseEvent) {
		if !confirmed && onCancel != nil {
			onCancel()
		}
	})
	return win
}

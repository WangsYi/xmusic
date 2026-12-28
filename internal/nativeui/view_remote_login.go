package nativeui

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"xmusic/internal/remoteclient"
)

// ShowRemoteLoginWindow presents a sleek Obsidian server connection & login window
// for XMusic Remote (desktop & Android). It calls POST /api/v1/auth/login and persists
// the session to sessionDir/remote-session.json before invoking onSuccess.
func ShowRemoteLoginWindow(sessionDir, defaultServer string, onSuccess func(sess remoteclient.Session), onCancel func()) *mygo.Window {
	if strings.TrimSpace(defaultServer) == "" {
		defaultServer = "https://music.example.com"
	}
	serverURL := ui.NewSignal(defaultServer)
	username := ui.NewSignal("")
	password := ui.NewSignal("")
	errMsg := ui.NewSignal("")
	busy := ui.NewSignal(false)
	loggedIn := false

	content := func() {
		ctx := ui.Current()
		ApplyStudioTheme(ctx)

		submit := func() {
			if busy.Peek() {
				return
			}
			srv := strings.TrimSpace(serverURL.Peek())
			user := strings.TrimSpace(username.Peek())
			pass := password.Peek()
			if srv == "" || user == "" || pass == "" {
				errMsg.Set("请填写服务器地址、用户名和密码")
				return
			}
			busy.Set(true)
			errMsg.Set("")
			go func() {
				c := remoteclient.New(remoteclient.Session{})
				reqCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				sess, err := c.Login(reqCtx, srv, user, pass)
				if err != nil {
					ctx.Post(func() {
						busy.Set(false)
						errMsg.Set("连接或登录失败：" + err.Error())
					})
					return
				}
				_ = remoteclient.SaveSession(sessionDir, sess)
				ctx.Post(func() {
					busy.Set(false)
					loggedIn = true
					if onSuccess != nil {
						onSuccess(sess)
					}
				})
			}()
		}

		ui.Column().Style(
			style.Size(style.Fill, style.Fill),
			style.Background(colBase),
			style.Align(style.Center),
			style.Justify(style.Center),
			style.Padding(28, 30),
			style.Gap(18),
		).Children(func() {
			ui.Column().Style(style.Gap(8), style.Align(style.Center)).DragWindow().Children(func() {
				BrandMark(48)
				ui.Text("XMusic Remote").Style(
					style.FontSize(22),
					style.FontWeight(style.Bold),
					style.TextColor(colTextPrimary),
					style.LetterSpacing(-0.3),
				)
				ui.Text("连接远端 XMusic 服务器，共享云端曲库、缓存与播放记录").Style(
					style.FontSize(12.5),
					style.TextColor(colTextSecondary),
					style.TextAlign(style.Center),
				)
			})

			ui.Column().Style(
				style.Width(style.Fill),
				style.MaxWidth(420),
				style.Padding(20),
				style.Gap(12),
				style.Radius(16),
				style.Background(colElevated),
				style.BorderWidth(1),
				style.BorderColor(colBorderStrong),
			).Children(func() {
				ui.Column().Style(style.Gap(5)).Children(func() {
					ui.Text("服务器地址").Style(style.FontSize(12), style.FontWeight(style.Semibold), style.TextColor(colTextSecondary))
					ui.TextInput(serverURL).
						Placeholder("https://music.example.com").
						Style(
							style.Width(style.Fill),
							style.Height(38),
							style.Padding(0, 12),
							style.Radius(9),
							style.Background(colInput),
							style.BorderWidth(1),
							style.BorderColor(colBorder),
							style.FontSize(13),
							style.TextColor(colTextPrimary),
						)
				})

				ui.Column().Style(style.Gap(5)).Children(func() {
					ui.Text("用户名").Style(style.FontSize(12), style.FontWeight(style.Semibold), style.TextColor(colTextSecondary))
					ui.TextInput(username).
						Placeholder("输入服务器账号").
						Style(
							style.Width(style.Fill),
							style.Height(38),
							style.Padding(0, 12),
							style.Radius(9),
							style.Background(colInput),
							style.BorderWidth(1),
							style.BorderColor(colBorder),
							style.FontSize(13),
							style.TextColor(colTextPrimary),
						)
				})

				ui.Column().Style(style.Gap(5)).Children(func() {
					ui.Text("密码").Style(style.FontSize(12), style.FontWeight(style.Semibold), style.TextColor(colTextSecondary))
					ui.TextInput(password).
						Placeholder("输入密码").
						Password(true).
						OnSubmit(submit).
						Style(
							style.Width(style.Fill),
							style.Height(38),
							style.Padding(0, 12),
							style.Radius(9),
							style.Background(colInput),
							style.BorderWidth(1),
							style.BorderColor(colBorder),
							style.FontSize(13),
							style.TextColor(colTextPrimary),
						)
				})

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

				ui.Box().Style(style.Padding(4, 0, 0, 0), style.Width(style.Fill)).Children(func() {
					ui.Row().Style(
						style.Width(style.Fill),
						style.Height(40),
						style.Radius(999),
						style.Background(colRose),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Cursor(style.CursorPointer),
						ui.Animate(trSpring),
						style.Hover(style.Background(colRoseHover), style.Scale(1.02)),
						style.Pressed(style.Scale(0.97)),
					).OnClick(submit).Children(func() {
						ui.Text(func() string {
							if busy.Get() {
								return "正在连接服务器…"
							}
							return "连接并登录"
						}).Style(style.FontSize(13.5), style.FontWeight(style.Semibold), style.TextColor(colWhite))
					})
				})
			})
		})
	}

	win := mygo.NewWindow(mygo.WindowOptions{
		Title:           "XMusic Remote — 连接服务器",
		Width:           500,
		Height:          480,
		MinWidth:        360,
		MinHeight:       420,
		BackgroundColor: "#0c0c0f",
		Content:         ui.View(content),
	})
	win.Center()
	win.OnClose(func(_ *mygo.CloseEvent) {
		if !loggedIn && onCancel != nil {
			onCancel()
		}
	})
	return win
}

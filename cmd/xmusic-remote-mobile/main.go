//go:build xmusic_remote

package main

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"xmusic/internal/nativeapp"
	"xmusic/internal/nativeui"
	"xmusic/internal/remoteclient"
)

const mobileRemoteVersion = "0.4.0"

// xmusic-remote-mobile is the ultra-lightweight pure-Go + Media3 ExoPlayer Android client
// connecting to a remote XMusic server (zero WebView, zero SQLite, zero scrapers).
func main() {
	debug.SetGCPercent(50)
	debug.SetMemoryLimit(48 << 20)

	mygo.App.SetName("XMusic Remote")
	mygo.App.SetVersion(mobileRemoteVersion)

	userDataDir := ""
	if p, err := mygo.App.Path(mygo.PathUserData); err == nil && strings.TrimSpace(p) != "" {
		userDataDir = p
	} else if cfgDir, err := os.UserConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
		userDataDir = filepath.Join(cfgDir, "XMusicRemote")
	} else {
		userDataDir = filepath.Join(".", "xmusic-remote-data")
	}

	var ctrl *nativeapp.Controller

	launch := func(sess remoteclient.Session) {
		client := remoteclient.New(sess)
		ctrl = nativeapp.NewRemote(client, userDataDir, "")
		ctrl.SetBootstrapDir(userDataDir)
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:           "XMusic Remote",
			BackgroundColor: "#0c0c0f",
			Content:         ui.View(nativeui.BuildMainView(ctrl)),
		})
		ctrl.AttachMainWindow(win)
		ctrl.Bootstrap()
	}

	mygo.App.OnQuit(func() {
		if ctrl != nil {
			ctrl.Close()
		}
	})

	mygo.App.OnDidResignActive(func() {
		if ctrl != nil {
			ctrl.SetBackground(true)
		}
	})
	mygo.App.OnDidBecomeActive(func() {
		if ctrl != nil {
			ctrl.SetBackground(false)
		}
	})
	mygo.App.OnMemoryWarning(func() {
		if ctrl != nil && ctrl.Covers() != nil {
			ctrl.Covers().Trim(4)
		}
		debug.FreeOSMemory()
	})

	mygo.App.WhenReady(func() {
		if sess, err := remoteclient.LoadSession(userDataDir); err == nil && sess.ServerURL != "" && sess.Cookie != "" {
			client := remoteclient.New(sess)
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			_, meErr := client.Me(ctx)
			cancel()
			if meErr == nil {
				launch(sess)
				return
			}
		}

		defaultURL := "https://music.example.com"
		if prev, err := remoteclient.LoadSession(userDataDir); err == nil && prev.ServerURL != "" {
			defaultURL = prev.ServerURL
		}
		var loginWin *mygo.Window
		loginWin = nativeui.ShowRemoteLoginWindow(
			userDataDir,
			defaultURL,
			func(sess remoteclient.Session) {
				launch(sess)
				if loginWin != nil && !loginWin.IsDestroyed() {
					loginWin.Destroy()
				}
			},
			func() {
				mygo.App.Quit()
			},
		)
	})

	if err := mygo.App.Run(); err != nil {
		slog.Error("xmusic-remote-mobile exited with error", "err", err)
		os.Exit(1)
	}
}

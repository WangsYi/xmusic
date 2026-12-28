//go:build xmusic_remote

package main

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"xmusic/internal/nativeapp"
	"xmusic/internal/nativeui"
	"xmusic/internal/remoteclient"
)

const appVersion = "0.4.0"

func main() {
	debug.SetGCPercent(50)
	debug.SetMemoryLimit(48 << 20)

	mygo.App.SetName("XMusic Remote")
	mygo.App.SetVersion(appVersion)

	if !mygo.App.RequestSingleInstanceLock() {
		return
	}

	userDataDir := ""
	if p, err := mygo.App.Path(mygo.PathUserData); err == nil && strings.TrimSpace(p) != "" {
		userDataDir = p
	} else if cfgDir, err := os.UserConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
		userDataDir = filepath.Join(cfgDir, "XMusicRemote")
	} else {
		userDataDir = filepath.Join(".", "xmusic-remote-data")
	}

	var (
		ctrl *nativeapp.Controller
		wm   *nativeui.WindowManager
	)

	launch := func(sess remoteclient.Session) {
		ffmpegPath := ""
		if p, err := exec.LookPath("ffmpeg"); err == nil {
			ffmpegPath = p
		}
		client := remoteclient.New(sess)
		ctrl = nativeapp.NewRemote(client, userDataDir, ffmpegPath)
		ctrl.SetBootstrapDir(userDataDir)
		wm = nativeui.NewWindowManager(ctrl)
		wm.InitMain()
		if err := ctrl.InitTray(); err != nil {
			slog.Warn("system tray unavailable", "err", err)
		}
		ctrl.InitMediaAndShortcuts()
	}

	mygo.App.OnSecondInstance(func(_ []string, _ string) {
		if wm != nil {
			wm.ShowMain()
		}
	})

	mygo.App.OnQuit(func() {
		if wm != nil {
			wm.Cleanup()
		}
		if ctrl != nil {
			ctrl.Close()
		}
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
			slog.Warn("saved remote session invalid, prompting login", "err", meErr)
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
		slog.Error("xmusic-remote exited with error", "err", err)
		os.Exit(1)
	}
}

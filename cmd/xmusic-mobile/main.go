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

	"xmusic/internal/app"
	"xmusic/internal/nativeapp"
	"xmusic/internal/nativeui"
)

const mobileAppVersion = "0.4.0"

// xmusic-mobile is the fully local, standalone mobile prototype entrypoint.
// It runs the embedded XMusic runtime (SQLite, discovery catalog, charts, Bilibili HTTP)
// inside the mobile app sandbox and renders the pure-Go GPU native UI via mygo.
//
// Build on a host with Android SDK/NDK installed:
//   mygo build -platform android
// Or iOS on macOS with Xcode:
//   mygo build -platform ios
func main() {
	debug.SetGCPercent(50)
	debug.SetMemoryLimit(96 << 20)

	mygo.App.SetName("XMusic")
	mygo.App.SetVersion(mobileAppVersion)

	userDataDir := ""
	if p, err := mygo.App.Path(mygo.PathUserData); err == nil && strings.TrimSpace(p) != "" {
		userDataDir = p
	} else if cfgDir, err := os.UserConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
		userDataDir = filepath.Join(cfgDir, "XMusic")
	} else {
		userDataDir = filepath.Join(".", "xmusic-mobile-data")
	}

	var (
		rt   *app.Runtime
		ctrl *nativeapp.Controller
	)

	mygo.App.OnQuit(func() {
		if ctrl != nil {
			ctrl.Close()
		}
		if rt != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = rt.Shutdown(ctx)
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
		startedRT, err := app.Start(context.Background(), app.Options{
			DesktopMode:    true,
			MobileMode:     true,
			UserDataDir:    userDataDir,
			ListenAddr:     "127.0.0.1:0",
			AutoLocalAdmin: true,
		})
		if err != nil {
			slog.Error("start embedded XMusic mobile runtime failed", "err", err)
			mygo.App.Quit()
			return
		}
		rt = startedRT
		ctrl = nativeapp.New(rt, "")
		ctrl.SetBootstrapDir(userDataDir)

		win := mygo.NewWindow(mygo.WindowOptions{
			Title:           "XMusic",
			BackgroundColor: "#0c0c0f",
			Content:         ui.View(nativeui.BuildMainView(ctrl)),
		})
		ctrl.AttachMainWindow(win)
		ctrl.Bootstrap()
	})

	if err := mygo.App.Run(); err != nil {
		slog.Error("xmusic-mobile exited with error", "err", err)
		os.Exit(1)
	}
}

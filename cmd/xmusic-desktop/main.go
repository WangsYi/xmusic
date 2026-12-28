package main

import (
	"context"
	"flag"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"xmusic/internal/app"
	"xmusic/internal/nativeapp"
	"xmusic/internal/nativeui"
)

const appVersion = "0.4.0"

func main() {
	// Keep Go heap compact for a lean native desktop memory footprint.
	debug.SetGCPercent(50)
	debug.SetMemoryLimit(80 << 20)

	mygo.App.SetName("XMusic")
	mygo.App.SetVersion(appVersion)

	if !mygo.App.RequestSingleInstanceLock() {
		return
	}

	// Parse optional CLI flags tolerantly (ignore platform-injected args like macOS -psn_*).
	fs := flag.NewFlagSet("xmusic-desktop", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	cfgPath := fs.String("config", "", "optional path to YAML config file")
	listenAddr := fs.String("addr", "127.0.0.1:0", "local HTTP bind address")
	dataDirFlag := fs.String("data-dir", "", "override desktop user data directory")
	ffmpegFlag := fs.String("ffmpeg", "", "optional path to ffmpeg binary")
	_ = fs.Parse(os.Args[1:])

	defaultDataDir := ""
	if p, err := mygo.App.Path(mygo.PathUserData); err == nil && strings.TrimSpace(p) != "" {
		defaultDataDir = p
	} else if cfgDir, err := os.UserConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
		defaultDataDir = filepath.Join(cfgDir, "XMusic")
	} else {
		defaultDataDir = filepath.Join(".", "xmusic-desktop-data")
	}

	resolvedDir, needsPrompt := nativeapp.ResolveStartupDataDir(
		defaultDataDir,
		strings.TrimSpace(*dataDirFlag),
		strings.TrimSpace(os.Getenv("XMUSIC_DESKTOP_DATA_DIR")),
	)

	var (
		rt   *app.Runtime
		ctrl *nativeapp.Controller
		wm   *nativeui.WindowManager
	)

	launchRuntime := func(userDataDir string) error {
		startedRT, err := app.Start(context.Background(), app.Options{
			ConfigPath:     strings.TrimSpace(*cfgPath),
			DesktopMode:    true,
			UserDataDir:    userDataDir,
			ListenAddr:     strings.TrimSpace(*listenAddr),
			AutoLocalAdmin: true,
		})
		if err != nil {
			return err
		}

		ffmpegPath := strings.TrimSpace(*ffmpegFlag)
		if ffmpegPath == "" && startedRT.Config != nil {
			ffmpegPath = strings.TrimSpace(startedRT.Config.Cache.FFmpegPath)
		}
		if ffmpegPath == "" || ffmpegPath == "ffmpeg" {
			if p, err := exec.LookPath("ffmpeg"); err == nil {
				ffmpegPath = p
			}
		}

		rt = startedRT
		ctrl = nativeapp.New(rt, ffmpegPath)
		ctrl.SetBootstrapDir(defaultDataDir)
		wm = nativeui.NewWindowManager(ctrl)

		wm.InitMain()
		if err := ctrl.InitTray(); err != nil {
			slog.Warn("system tray unavailable", "err", err)
		}
		ctrl.InitMediaAndShortcuts()
		return nil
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
		if rt != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = rt.Shutdown(ctx)
		}
	})

	mygo.App.WhenReady(func() {
		if !needsPrompt {
			if err := launchRuntime(resolvedDir); err != nil {
				slog.Error("start embedded XMusic runtime failed", "err", err)
				mygo.App.Quit()
			}
			return
		}
		var setupWin *mygo.Window
		setupWin = nativeui.ShowDataDirPickerWindow(
			defaultDataDir,
			resolvedDir,
			func(chosenDir string) {
				if err := launchRuntime(chosenDir); err != nil {
					slog.Error("start embedded XMusic runtime failed", "err", err)
					mygo.App.Quit()
					return
				}
				if setupWin != nil && !setupWin.IsDestroyed() {
					setupWin.Destroy()
				}
			},
			func() {
				mygo.App.Quit()
			},
		)
	})

	if err := mygo.App.Run(); err != nil {
		slog.Error("native desktop app exited with error", "err", err)
		os.Exit(1)
	}
}

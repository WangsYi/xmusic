package desktop

import (
	"fmt"
	"log/slog"
	"runtime"
	"strings"

	"github.com/egoist/mygo"
)

const (
	trayItemToggleMain = "toggle-main"
	trayItemNowPlaying = "now-playing"
	trayItemPlayPause  = "play-pause"
	trayItemPrev       = "prev"
	trayItemNext       = "next"
	trayItemLyrics     = "lyrics"
	trayItemLyricsLock = "lyrics-lock"
	trayItemMini       = "mini"
	trayItemQuit       = "quit"
)

// InitTray creates the native system tray icon and context menu using the verified
// Linux vs Windows/macOS left-click/right-click pattern.
func (s *Shell) InitTray() error {
	iconPNG, isTemplate := TrayIconPNG()
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:             "xmusic-tray",
		Icon:           iconPNG,
		IconIsTemplate: isTemplate,
		ToolTip:        "XMusic",
	})
	if err != nil {
		slog.Warn("init system tray failed", "err", err)
		return err
	}

	menu := s.buildTrayMenu()

	s.mu.Lock()
	s.tray = tray
	s.trayMenu = menu
	s.mu.Unlock()

	s.refreshTrayMenu()

	offWillOpen := tray.OnMenuWillOpen(func() {
		s.refreshTrayMenu()
	})
	s.addCleanupHook(offWillOpen)

	if runtime.GOOS == "linux" {
		// On Linux SNI/dbusmenu, SetMenu binds the context menu to right-click
		// while OnClick fires on tray activation (left-click).
		tray.SetMenu(menu)
		offClick := tray.OnClick(func() {
			s.ToggleMainVisibility()
		})
		s.addCleanupHook(offClick)
	} else {
		// On Windows & macOS, leaving TrayOptions.Menu nil allows OnClick to fire
		// on left-click while OnRightClick pops up the live menu on demand.
		offClick := tray.OnClick(func() {
			s.ToggleMainVisibility()
		})
		offRight := tray.OnRightClick(func() {
			s.refreshTrayMenu()
			tray.SetMenu(menu)
			defer tray.SetMenu(nil)
			tray.PopUpMenu()
		})
		s.addCleanupHook(offClick)
		s.addCleanupHook(offRight)
	}

	return nil
}

func (s *Shell) buildTrayMenu() *mygo.Menu {
	s.mu.RLock()
	ov := s.overlay
	st := s.state
	s.mu.RUnlock()

	mainLabel := "显示主窗口"
	if ov.MainVisible {
		mainLabel = "隐藏主窗口"
	}
	playLabel := "播放"
	if st.IsPlaying {
		playLabel = "暂停"
	}

	return mygo.NewMenu([]*mygo.MenuItem{
		{
			ID:    trayItemToggleMain,
			Label: mainLabel,
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				s.ToggleMainVisibility()
			},
		},
		mygo.Separator(),
		{
			ID:       trayItemNowPlaying,
			Label:    formatTrayTrackLabel(st),
			Disabled: true,
		},
		{
			ID:    trayItemPlayPause,
			Label: playLabel,
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				s.SendCommand(DesktopCommand{Action: "toggle"})
			},
		},
		{
			ID:    trayItemPrev,
			Label: "上一首",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				s.SendCommand(DesktopCommand{Action: "prev"})
			},
		},
		{
			ID:    trayItemNext,
			Label: "下一首",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				s.SendCommand(DesktopCommand{Action: "next"})
			},
		},
		mygo.Separator(),
		{
			ID:      trayItemLyrics,
			Label:   "桌面歌词",
			Type:    mygo.MenuItemCheckbox,
			Checked: ov.LyricsVisible,
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				s.ToggleDesktopLyrics()
			},
		},
		{
			ID:      trayItemLyricsLock,
			Label:   "锁定桌面歌词",
			Type:    mygo.MenuItemCheckbox,
			Checked: ov.LyricsLocked,
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				s.ToggleLyricsLocked()
			},
		},
		{
			ID:      trayItemMini,
			Label:   "迷你播放器",
			Type:    mygo.MenuItemCheckbox,
			Checked: ov.MiniVisible,
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				s.ToggleMiniPlayer()
			},
		},
		mygo.Separator(),
		{
			ID:    trayItemQuit,
			Label: "退出 XMusic",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				s.QuitApp()
			},
		},
	})
}

func formatTrayTrackLabel(st DesktopPlaybackState) string {
	title := strings.TrimSpace(st.Title)
	artist := strings.TrimSpace(st.Artist)
	if title == "" {
		return "未在播放"
	}
	label := title
	if artist != "" {
		label = fmt.Sprintf("%s — %s", title, artist)
	}
	runes := []rune(label)
	if len(runes) > 36 {
		label = string(runes[:35]) + "…"
	}
	return label
}

func (s *Shell) refreshTrayMenu() {
	s.mu.RLock()
	menu := s.trayMenu
	tray := s.tray
	ov := s.overlay
	st := s.state
	mainWin := s.mainWin
	s.mu.RUnlock()

	if menu == nil {
		return
	}

	mainVisible := ov.MainVisible
	if mainWin != nil && !mainWin.IsDestroyed() {
		mainVisible = mainWin.IsVisible()
	}

	if item := menu.ItemByID(trayItemToggleMain); item != nil {
		if mainVisible {
			item.SetLabel("隐藏主窗口")
		} else {
			item.SetLabel("显示主窗口")
		}
	}

	trackLabel := formatTrayTrackLabel(st)
	if item := menu.ItemByID(trayItemNowPlaying); item != nil {
		item.SetLabel(trackLabel)
	}
	if item := menu.ItemByID(trayItemPlayPause); item != nil {
		if st.IsPlaying {
			item.SetLabel("暂停")
		} else {
			item.SetLabel("播放")
		}
	}
	if item := menu.ItemByID(trayItemLyrics); item != nil {
		item.SetChecked(ov.LyricsVisible)
	}
	if item := menu.ItemByID(trayItemLyricsLock); item != nil {
		item.SetChecked(ov.LyricsLocked)
	}
	if item := menu.ItemByID(trayItemMini); item != nil {
		item.SetChecked(ov.MiniVisible)
	}

	if tray != nil {
		tip := "XMusic"
		if strings.TrimSpace(st.Title) != "" {
			tip = "XMusic — " + trackLabel
		}
		tray.SetToolTip(tip)
	}
}

func (s *Shell) syncTrayPlayback(st DesktopPlaybackState) {
	label := formatTrayTrackLabel(st)
	s.trayMu.Lock()
	changed := !s.lastTrayInit || s.lastTrayLabel != label || s.lastTrayPlay != st.IsPlaying
	if changed {
		s.lastTrayInit = true
		s.lastTrayLabel = label
		s.lastTrayPlay = st.IsPlaying
	}
	s.trayMu.Unlock()

	if changed {
		s.refreshTrayMenu()
	}
}

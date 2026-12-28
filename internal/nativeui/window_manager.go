package nativeui

import (
	"runtime"
	"runtime/debug"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"xmusic/internal/nativeapp"
)

// WindowManager owns the Main Window and lazy-created / destroy-on-close
// Desktop Lyrics and Mini Player overlay windows so idle RAM stays ultra low.
type WindowManager struct {
	ctrl *nativeapp.Controller

	mu        sync.Mutex
	mainWin   *mygo.Window
	lyricsWin *mygo.Window
	miniWin   *mygo.Window
	stripWin  *mygo.Window
	quitting  bool
}

// NewWindowManager creates a WindowManager bound to ctrl and wires ctrl.SetOverlayHooks.
func NewWindowManager(ctrl *nativeapp.Controller) *WindowManager {
	wm := &WindowManager{ctrl: ctrl}
	ctrl.SetOverlayHooks(nativeapp.OverlayHooks{
		ShowMain:           wm.ShowMain,
		HideMain:           wm.HideMain,
		IsMainVisible:      wm.IsMainVisible,
		ShowLyrics:         wm.ShowLyrics,
		HideLyrics:         wm.HideLyrics,
		SetLyricsLocked:    wm.SetLyricsLocked,
		ApplyLyricsPrefs:   wm.ApplyLyricsPrefs,
		ShowMini:           wm.ShowMini,
		HideMini:           wm.HideMini,
		ShowStrip:          wm.ShowStrip,
		HideStrip:          wm.HideStrip,
		SetMiniExpanded:    wm.SetMiniExpanded,
		SetMiniAlwaysOnTop: wm.SetMiniAlwaysOnTop,
		Quit:               wm.Quit,
	})
	return wm
}

// InitMain creates ONLY the Main Window at startup. Desktop Lyrics and Mini Player
// are created lazily on demand and destroyed immediately when closed to free GPU memory.
func (wm *WindowManager) InitMain() {
	wm.mu.Lock()
	if wm.mainWin != nil && !wm.mainWin.IsDestroyed() {
		win := wm.mainWin
		wm.mu.Unlock()
		win.Show()
		win.Focus()
		return
	}
	wm.mu.Unlock()

	opts := mygo.WindowOptions{
		Title:           "XMusic",
		Width:           1180,
		Height:          760,
		MinWidth:        900,
		MinHeight:       600,
		TitleBarStyle:   mygo.TitleBarHidden,
		BackgroundColor: "#0c0c0f",
		StateKey:        "xmusic-native-main",
		Content:         ui.View(BuildMainView(wm.ctrl)),
	}
	if runtime.GOOS == "darwin" {
		opts.TitleBarStyle = mygo.TitleBarHiddenInset
		opts.TitleBarHeight = 46
	} else {
		opts.HideWindowButtons = true
		opts.TitleBarHeight = 46
	}

	win := mygo.NewWindow(opts)
	win.OnClose(func(e *mygo.CloseEvent) {
		wm.mu.Lock()
		quitting := wm.quitting
		wm.mu.Unlock()
		if quitting {
			return
		}
		// Keep playback alive in the system tray when closing the main window.
		e.PreventDefault()
		win.Hide()
		wm.trimMemory()
	})

	wm.mu.Lock()
	wm.mainWin = win
	wm.mu.Unlock()

	wm.ctrl.AttachMainWindow(win)
	wm.ctrl.Bootstrap()
}

// MainWindow returns the active Main Window or nil.
func (wm *WindowManager) MainWindow() *mygo.Window {
	wm.mu.Lock()
	defer wm.mu.Unlock()
	return wm.mainWin
}

// ShowMain shows and focuses the Main Window.
func (wm *WindowManager) ShowMain() {
	wm.mu.Lock()
	win := wm.mainWin
	wm.mu.Unlock()
	if win == nil || win.IsDestroyed() {
		wm.InitMain()
		return
	}
	win.Restore()
	win.Show()
	win.Focus()
}

// HideMain hides the Main Window without destroying playback state, and trims
// unused cover caches / returns idle heap memory to the OS.
func (wm *WindowManager) HideMain() {
	wm.mu.Lock()
	win := wm.mainWin
	wm.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.Hide()
	}
	wm.trimMemory()
}

func (wm *WindowManager) trimMemory() {
	if wm.ctrl != nil && wm.ctrl.Covers() != nil {
		wm.ctrl.Covers().Trim(4)
		wm.ctrl.Covers().ReleaseLocalPixels()
	}
	go func() {
		runtime.GC()
		debug.FreeOSMemory()
	}()
}

// IsMainVisible reports whether the Main Window exists and is currently visible.
func (wm *WindowManager) IsMainVisible() bool {
	wm.mu.Lock()
	win := wm.mainWin
	wm.mu.Unlock()
	return win != nil && !win.IsDestroyed() && win.IsVisible()
}

// ShowLyrics lazily creates the transparent Desktop Lyrics window using ShowInactive().
func (wm *WindowManager) ShowLyrics() {
	wm.mu.Lock()
	if wm.lyricsWin != nil && !wm.lyricsWin.IsDestroyed() {
		win := wm.lyricsWin
		wm.mu.Unlock()
		win.SetIgnoreMouseEvents(wm.ctrl.LyricsLocked.Peek())
		win.ShowInactive()
		return
	}
	wm.mu.Unlock()

	prefs := wm.ctrl.PrefsSnapshot()
	opts := mygo.WindowOptions{
		Title:             "XMusic 桌面歌词",
		Width:             OverlayLyricsWidth,
		Height:            OverlayLyricsHeight,
		Frameless:         true,
		Transparent:       true,
		AlwaysOnTop:       true,
		SkipTaskbar:       true,
		DisableFocus:      true,
		DisableShadow:     true,
		DisableResize:     true,
		IgnoreMouseEvents: wm.ctrl.LyricsLocked.Peek(),
		Hidden:            true,
		Content:           ui.View(BuildDesktopLyricsView(wm.ctrl)),
	}
	if prefs.LyricsPos.Set {
		opts.Position = &mygo.Point{X: prefs.LyricsPos.X, Y: prefs.LyricsPos.Y}
	}

	win := mygo.NewWindow(opts)
	win.OnMove(func() {
		if win.IsDestroyed() {
			return
		}
		x, y := win.Position()
		wm.ctrl.SaveLyricsPos(x, y)
	})
	win.OnClosed(func() {
		wm.mu.Lock()
		if wm.lyricsWin == win {
			wm.lyricsWin = nil
		}
		wm.mu.Unlock()
	})

	wm.mu.Lock()
	wm.lyricsWin = win
	wm.mu.Unlock()

	win.ShowInactive()
}

// HideLyrics saves the current screen position and immediately destroys the Desktop Lyrics
// window to release GPU surfaces and RAM.
func (wm *WindowManager) HideLyrics() {
	wm.mu.Lock()
	win := wm.lyricsWin
	wm.lyricsWin = nil
	wm.mu.Unlock()
	if win == nil || win.IsDestroyed() {
		return
	}
	x, y := win.Position()
	wm.ctrl.SaveLyricsPos(x, y)
	win.Destroy()
}

// SetLyricsLocked toggles click-through mouse transparency on the Desktop Lyrics window.
func (wm *WindowManager) SetLyricsLocked(locked bool) {
	wm.mu.Lock()
	win := wm.lyricsWin
	wm.mu.Unlock()
	if win != nil && !win.IsDestroyed() {
		win.SetIgnoreMouseEvents(locked)
	}
}

// ApplyLyricsPrefs is a hook invoked when lyrics appearance changes; reactive signals
// update the native GPU view automatically without recreating the window.
func (wm *WindowManager) ApplyLyricsPrefs(_ nativeapp.LyricsPrefs) {}

// ShowMini lazily creates the floating rounded Mini Player window.
func (wm *WindowManager) ShowMini() {
	wm.mu.Lock()
	if wm.miniWin != nil && !wm.miniWin.IsDestroyed() {
		win := wm.miniWin
		wm.mu.Unlock()
		win.SetAlwaysOnTop(wm.ctrl.MiniAlwaysOnTop.Peek())
		win.Show()
		win.Focus()
		return
	}
	wm.mu.Unlock()

	prefs := wm.ctrl.PrefsSnapshot()
	h := OverlayMiniCompactHeight
	if wm.ctrl.MiniExpanded.Peek() {
		h = OverlayMiniExpandedHeight
	}
	opts := mygo.WindowOptions{
		Title:         "XMusic 迷你播放器",
		Width:         OverlayMiniWidth,
		Height:        h,
		Frameless:     true,
		Transparent:   true,
		CornerRadius:  16,
		AlwaysOnTop:   wm.ctrl.MiniAlwaysOnTop.Peek(),
		SkipTaskbar:   true,
		DisableResize: true,
		DisableShadow: true,
		Hidden:        true,
		Content:       ui.View(BuildMiniPlayerView(wm.ctrl)),
	}
	if prefs.MiniPos.Set {
		opts.Position = &mygo.Point{X: prefs.MiniPos.X, Y: prefs.MiniPos.Y}
	}

	win := mygo.NewWindow(opts)
	win.OnMove(func() {
		if win.IsDestroyed() {
			return
		}
		x, y := win.Position()
		wm.ctrl.SaveMiniPos(x, y)
	})
	win.OnClosed(func() {
		wm.mu.Lock()
		if wm.miniWin == win {
			wm.miniWin = nil
		}
		wm.mu.Unlock()
	})

	wm.mu.Lock()
	wm.miniWin = win
	wm.mu.Unlock()

	win.Show()
}

// HideMini saves the current screen position and immediately destroys the Mini Player window
// to release GPU surfaces and RAM.
func (wm *WindowManager) HideMini() {
	wm.mu.Lock()
	win := wm.miniWin
	wm.miniWin = nil
	wm.mu.Unlock()
	if win == nil || win.IsDestroyed() {
		return
	}
	x, y := win.Position()
	wm.ctrl.SaveMiniPos(x, y)
	win.Destroy()
}

// SetMiniExpanded resizes the Mini Player smoothly between 360x112 compact and 360x360 expanded.
func (wm *WindowManager) SetMiniExpanded(expanded bool) {
	wm.mu.Lock()
	win := wm.miniWin
	wm.mu.Unlock()
	if win == nil || win.IsDestroyed() {
		return
	}
	h := OverlayMiniCompactHeight
	if expanded {
		h = OverlayMiniExpandedHeight
	}
	win.SetContentSize(OverlayMiniWidth, h)
}

// ShowStrip lazily creates the ultra-compact Minimal Lyric Strip window.
func (wm *WindowManager) ShowStrip() {
	wm.mu.Lock()
	if wm.stripWin != nil && !wm.stripWin.IsDestroyed() {
		win := wm.stripWin
		wm.mu.Unlock()
		win.SetAlwaysOnTop(wm.ctrl.MiniAlwaysOnTop.Peek())
		win.ShowInactive()
		return
	}
	wm.mu.Unlock()

	prefs := wm.ctrl.PrefsSnapshot()
	opts := mygo.WindowOptions{
		Title:         "XMusic 极简歌词条",
		Width:         OverlayStripWidth,
		Height:        OverlayStripHeight,
		Frameless:     true,
		Transparent:   true,
		CornerRadius:  24,
		AlwaysOnTop:   true,
		SkipTaskbar:   true,
		DisableResize: true,
		DisableShadow: true,
		DisableFocus:  true,
		Hidden:        true,
		Content:       ui.View(BuildMinimalStripView(wm.ctrl)),
	}
	if prefs.StripPos.Set {
		opts.Position = &mygo.Point{X: prefs.StripPos.X, Y: prefs.StripPos.Y}
	}

	win := mygo.NewWindow(opts)
	win.OnMove(func() {
		if win.IsDestroyed() {
			return
		}
		x, y := win.Position()
		wm.ctrl.SaveStripPos(x, y)
	})
	win.OnClosed(func() {
		wm.mu.Lock()
		if wm.stripWin == win {
			wm.stripWin = nil
		}
		wm.mu.Unlock()
	})

	wm.mu.Lock()
	wm.stripWin = win
	wm.mu.Unlock()

	win.ShowInactive()
}

// HideStrip saves position and destroys the Minimal Lyric Strip window to free GPU memory.
func (wm *WindowManager) HideStrip() {
	wm.mu.Lock()
	win := wm.stripWin
	wm.stripWin = nil
	wm.mu.Unlock()
	if win == nil || win.IsDestroyed() {
		return
	}
	x, y := win.Position()
	wm.ctrl.SaveStripPos(x, y)
	win.Destroy()
}

// SetMiniAlwaysOnTop updates the Mini Player (and Strip if active) always-on-top flag.
func (wm *WindowManager) SetMiniAlwaysOnTop(on bool) {
	wm.mu.Lock()
	mini := wm.miniWin
	strip := wm.stripWin
	wm.mu.Unlock()
	if mini != nil && !mini.IsDestroyed() {
		mini.SetAlwaysOnTop(on)
	}
	if strip != nil && !strip.IsDestroyed() {
		strip.SetAlwaysOnTop(on)
	}
}

// Cleanup destroys overlay windows and saves positions during app shutdown.
func (wm *WindowManager) Cleanup() {
	wm.mu.Lock()
	wm.quitting = true
	lyrics := wm.lyricsWin
	wm.lyricsWin = nil
	mini := wm.miniWin
	wm.miniWin = nil
	strip := wm.stripWin
	wm.stripWin = nil
	wm.mu.Unlock()

	if lyrics != nil && !lyrics.IsDestroyed() {
		x, y := lyrics.Position()
		wm.ctrl.SaveLyricsPos(x, y)
		lyrics.Destroy()
	}
	if mini != nil && !mini.IsDestroyed() {
		x, y := mini.Position()
		wm.ctrl.SaveMiniPos(x, y)
		mini.Destroy()
	}
	if strip != nil && !strip.IsDestroyed() {
		x, y := strip.Position()
		wm.ctrl.SaveStripPos(x, y)
		strip.Destroy()
	}
}

// Quit marks shutdown in progress, cleans up overlays, and exits the application.
func (wm *WindowManager) Quit() {
	wm.Cleanup()
	mygo.App.Quit()
}

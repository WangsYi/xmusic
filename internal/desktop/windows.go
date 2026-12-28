package desktop

import (
	"errors"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
)

const (
	mainDefaultWidth  = 1280
	mainDefaultHeight = 820
	mainMinWidth      = 940
	mainMinHeight     = 620

	defaultLyricsWidth  = 780
	defaultLyricsHeight = 160
	lyricsBottomMargin  = 48

	miniWidth          = 360
	miniCompactHeight  = 112
	miniExpandedHeight = 360
	miniScreenMargin   = 28
)

// ShellOptions configures the native MyGo desktop shell.
type ShellOptions struct {
	Version      string
	DataDir      string
	UserDataDir  string
	ServerOrigin string
	OnQuit       func()
}

// Shell coordinates the Main Window, Desktop Lyrics overlay, Mini Player,
// system tray, OS media controls, global shortcuts, and IPC state synchronization.
type Shell struct {
	opts   ShellOptions
	bridge *Bridge

	mu      sync.RWMutex
	overlay DesktopOverlayState
	state   DesktopPlaybackState

	mainWin   *mygo.Window
	lyricsWin *mygo.Window
	miniWin   *mygo.Window

	tray     *mygo.Tray
	trayMenu *mygo.Menu

	quitting    atomic.Bool
	cleanupOnce sync.Once
	unregHooks  []func()

	// OS media integration & change-tracking state (protected by mediaMu).
	mediaMu          sync.Mutex
	lastNPTrackKey   string
	lastNPPlaying    bool
	lastNPPosMS      int64
	lastNPTime       time.Time
	lastNPActive     bool
	lastThumbPlaying bool
	thumbReady       bool
	artCacheURL      string
	artCacheBytes    []byte
	httpClient       *http.Client

	// Tray change-tracking state.
	trayMu         sync.Mutex
	lastTrayLabel  string
	lastTrayPlay   bool
	lastTrayInit   bool
	commandHook    func(DesktopCommand)
	stateBroadcast func(DesktopPlaybackState)
	prefsBroadcast func(DesktopOverlayState)
}

// NewShell constructs a Shell, loading persisted desktop preferences from UserDataDir.
func NewShell(opts ShellOptions) *Shell {
	if strings.TrimSpace(opts.Version) == "" {
		opts.Version = "0.3.0"
	}
	if strings.TrimSpace(opts.DataDir) == "" {
		opts.DataDir = opts.UserDataDir
	}
	s := &Shell{
		opts: opts,
		overlay: DesktopOverlayState{
			MainVisible:     false,
			MiniVisible:     false,
			MiniExpanded:    false,
			MiniAlwaysOnTop: true,
			LyricsVisible:   false,
			LyricsLocked:    false,
			LyricsPrefs:     DefaultLyricsPrefs(),
		},
		state:      defaultPlaybackState(),
		httpClient: &http.Client{Timeout: 4 * time.Second},
	}
	s.bridge = &Bridge{shell: s}
	s.loadPrefsFromDisk()
	return s
}

// Bridge returns the IPC service struct to bind via mygo.BindAs("Desktop", shell.Bridge()).
func (s *Shell) Bridge() *Bridge {
	return s.bridge
}

// BindIPC registers the Desktop service and extended MyGo window controls.
func (s *Shell) BindIPC() {
	mygo.BindAs("Desktop", s.bridge)
	mygo.BindWindowControls()
}

// MainWindow returns the primary application window.
func (s *Shell) MainWindow() *mygo.Window {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.mainWin
}

// LyricsWindow returns the floating desktop lyrics window.
func (s *Shell) LyricsWindow() *mygo.Window {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lyricsWin
}

// MiniWindow returns the floating mini player window.
func (s *Shell) MiniWindow() *mygo.Window {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.miniWin
}

// InitWindows creates the Main, Desktop Lyrics, and Mini Player windows in strict order.
// Main Window MUST be created first so Windows WebView2 flags lock cleanly.
func (s *Shell) InitWindows() {
	origin := strings.TrimRight(strings.TrimSpace(s.opts.ServerOrigin), "/")
	if origin == "" {
		origin = "http://127.0.0.1:8080"
	}

	s.mu.RLock()
	lyricsLocked := s.overlay.LyricsLocked
	miniAlwaysOnTop := s.overlay.MiniAlwaysOnTop
	s.mu.RUnlock()

	// 1. Main Window FIRST so WebView2 ThrottlingOff & AutoplayAllow lock for the process.
	mainWin := mygo.NewWindow(mygo.WindowOptions{
		Title:           "XMusic",
		URL:             origin + "/",
		Width:           mainDefaultWidth,
		Height:          mainDefaultHeight,
		MinWidth:        mainMinWidth,
		MinHeight:       mainMinHeight,
		StateKey:        "main",
		Frameless:       true,
		Hidden:          true,
		BackgroundColor: "#0e1015",
		Page: mygo.PageOptions{
			TrustedOrigins:       []string{origin},
			BackgroundThrottling: mygo.ThrottlingOff,
			Autoplay:             mygo.AutoplayAllow,
		},
	})
	if err := mainWin.SetIcon(AppIconPNG()); err != nil && !errors.Is(err, errors.ErrUnsupported) {
		slog.Debug("set main window icon skipped", "err", err)
	}

	// 2. Desktop Lyrics Window (transparent, frameless, click-through when locked, no focus steal).
	lyricsOpts := mygo.WindowOptions{
		Title:             "XMusic 桌面歌词",
		URL:               origin + "/desktop-lyrics",
		Width:             defaultLyricsWidth,
		Height:            defaultLyricsHeight,
		MinWidth:          520,
		MinHeight:         defaultLyricsHeight,
		StateKey:          "lyrics",
		Hidden:            true,
		Frameless:         true,
		Transparent:       true,
		AlwaysOnTop:       true,
		SkipTaskbar:       true,
		DisableShadow:     true,
		DisableFocus:      true,
		IgnoreMouseEvents: lyricsLocked,
		Page: mygo.PageOptions{
			TrustedOrigins: []string{origin},
		},
	}
	if lx, ly, ok := defaultLyricsPosition(); ok {
		lyricsOpts.Position = &mygo.Point{X: lx, Y: ly}
	}
	lyricsWin := mygo.NewWindow(lyricsOpts)
	if lw, lh := lyricsWin.Size(); (lw > 0 && lw < 520) || (lh > 0 && lh < defaultLyricsHeight) {
		if lw < defaultLyricsWidth {
			lw = defaultLyricsWidth
		}
		if lh < defaultLyricsHeight {
			lh = defaultLyricsHeight
		}
		lyricsWin.SetSize(lw, lh)
	}

	// 3. Mini Player Window (floating compact rounded card, resizable programmatically between 360x112 and 360x360).
	miniOpts := mygo.WindowOptions{
		Title:         "XMusic 迷你播放器",
		URL:           origin + "/mini-player",
		Width:         miniWidth,
		Height:        miniCompactHeight,
		StateKey:      "mini",
		Hidden:        true,
		Frameless:     true,
		Transparent:   true,
		AlwaysOnTop:   miniAlwaysOnTop,
		SkipTaskbar:   true,
		DisableResize: true,
		CornerRadius:  16,
		Page: mygo.PageOptions{
			TrustedOrigins: []string{origin},
		},
	}
	if mx, my, ok := defaultMiniPosition(); ok {
		miniOpts.Position = &mygo.Point{X: mx, Y: my}
	}
	miniWin := mygo.NewWindow(miniOpts)

	s.mu.Lock()
	s.mainWin = mainWin
	s.lyricsWin = lyricsWin
	s.miniWin = miniWin
	s.mu.Unlock()

	// Main window lifecycle hooks.
	mainWin.OnReadyToShow(func() {
		s.ShowMain()
	})
	mainWin.OnClose(func(e *mygo.CloseEvent) {
		if !e.Quitting && !s.quitting.Load() {
			e.PreventDefault()
			s.HideMain()
		}
	})
	mainWin.OnShow(func() {
		s.syncMainVisible(true)
	})
	mainWin.OnHide(func() {
		s.syncMainVisible(false)
	})

	// Secondary overlays hide instead of destroying on close unless quitting.
	lyricsWin.OnClose(func(e *mygo.CloseEvent) {
		if !e.Quitting && !s.quitting.Load() {
			e.PreventDefault()
			s.HideDesktopLyrics()
		}
	})
	miniWin.OnClose(func(e *mygo.CloseEvent) {
		if !e.Quitting && !s.quitting.Load() {
			e.PreventDefault()
			s.HideMiniPlayer()
		}
	})

	// Keep app alive in tray when all windows are hidden; restore on macOS Dock activate.
	offAllClosed := mygo.App.OnWindowAllClosed(func() {})
	offActivate := mygo.App.OnActivate(func(hasVisibleWindows bool) {
		if !hasVisibleWindows {
			s.ShowMain()
		}
	})
	offBeforeQuit := mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
		s.quitting.Store(true)
	})
	s.addCleanupHook(offAllClosed)
	s.addCleanupHook(offActivate)
	s.addCleanupHook(offBeforeQuit)
}

func defaultLyricsPosition() (int, int, bool) {
	disp := mygo.Screen.PrimaryDisplay()
	wa := disp.WorkArea
	if wa.Width <= 0 || wa.Height <= 0 {
		wa = disp.Bounds
	}
	if wa.Width <= 0 || wa.Height <= 0 {
		return 0, 0, false
	}
	x := wa.X + (wa.Width-defaultLyricsWidth)/2
	y := wa.Y + wa.Height - defaultLyricsHeight - lyricsBottomMargin
	if x < wa.X {
		x = wa.X
	}
	if y < wa.Y {
		y = wa.Y
	}
	return x, y, true
}

func defaultMiniPosition() (int, int, bool) {
	disp := mygo.Screen.PrimaryDisplay()
	wa := disp.WorkArea
	if wa.Width <= 0 || wa.Height <= 0 {
		wa = disp.Bounds
	}
	if wa.Width <= 0 || wa.Height <= 0 {
		return 0, 0, false
	}
	x := wa.X + wa.Width - miniWidth - miniScreenMargin
	y := wa.Y + wa.Height - miniCompactHeight - miniScreenMargin
	if x < wa.X {
		x = wa.X
	}
	if y < wa.Y {
		y = wa.Y
	}
	return x, y, true
}

func (s *Shell) addCleanupHook(fn func()) {
	if fn == nil {
		return
	}
	s.mu.Lock()
	s.unregHooks = append(s.unregHooks, fn)
	s.mu.Unlock()
}

// GetInfo returns desktop environment metadata and the current overlay state.
func (s *Shell) GetInfo() DesktopInfo {
	s.mu.RLock()
	ov := s.overlay
	mainWin := s.mainWin
	lyricsWin := s.lyricsWin
	miniWin := s.miniWin
	s.mu.RUnlock()

	if mainWin != nil && !mainWin.IsDestroyed() {
		ov.MainVisible = mainWin.IsVisible()
	}
	if lyricsWin != nil && !lyricsWin.IsDestroyed() {
		ov.LyricsVisible = lyricsWin.IsVisible()
	}
	if miniWin != nil && !miniWin.IsDestroyed() {
		ov.MiniVisible = miniWin.IsVisible()
	}

	return DesktopInfo{
		IsDesktop:           true,
		Platform:            desktopPlatformName(),
		Version:             s.opts.Version,
		DataDir:             s.opts.DataDir,
		ServerOrigin:        s.opts.ServerOrigin,
		DesktopOverlayState: ov,
	}
}

// GetState returns the most recent playback snapshot.
func (s *Shell) GetState() DesktopPlaybackState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state
}

// PublishState stores a new playback snapshot and pushes it to overlays, tray, NowPlaying, and ThumbBar.
func (s *Shell) PublishState(state DesktopPlaybackState) {
	state = normalizePlaybackState(state)

	s.mu.Lock()
	s.state = state
	lyricsWin := s.lyricsWin
	miniWin := s.miniWin
	hook := s.stateBroadcast
	s.mu.Unlock()

	// Emit to overlay windows directly (and avoid echoing back to the publishing Main Window).
	if lyricsWin != nil && !lyricsWin.IsDestroyed() {
		_ = EventState.Emit(lyricsWin, state)
	}
	if miniWin != nil && !miniWin.IsDestroyed() {
		_ = EventState.Emit(miniWin, state)
	}
	if hook != nil {
		hook(state)
	}

	s.syncNowPlaying(state)
	s.syncThumbBar(state.IsPlaying)
	s.syncTrayPlayback(state)
}

// SendCommand routes a playback/navigation command to the Main Window.
func (s *Shell) SendCommand(cmd DesktopCommand) {
	cmd.Action = strings.TrimSpace(cmd.Action)
	if cmd.Action == "" {
		return
	}
	if cmd.Action == "open_lyrics" || cmd.Action == "open_search" {
		s.ShowMain()
	}

	s.mu.RLock()
	mainWin := s.mainWin
	hook := s.commandHook
	s.mu.RUnlock()

	if mainWin != nil && !mainWin.IsDestroyed() {
		_ = EventCommand.Emit(mainWin, cmd)
	} else {
		_ = EventCommand.Broadcast(cmd)
	}
	if hook != nil {
		hook(cmd)
	}
}

func (s *Shell) broadcastOverlayState(ov DesktopOverlayState) {
	_ = EventDesktopPrefs.Broadcast(ov)
	s.mu.RLock()
	hook := s.prefsBroadcast
	s.mu.RUnlock()
	if hook != nil {
		hook(ov)
	}
	s.refreshTrayMenu()
}

func (s *Shell) syncMainVisible(visible bool) {
	s.mu.Lock()
	if s.overlay.MainVisible == visible {
		s.mu.Unlock()
		return
	}
	s.overlay.MainVisible = visible
	ov := s.overlay
	s.mu.Unlock()

	s.broadcastOverlayState(ov)
}

// ShowMain restores, shows, and focuses the Main Window.
func (s *Shell) ShowMain() {
	s.mu.Lock()
	mainWin := s.mainWin
	s.overlay.MainVisible = true
	ov := s.overlay
	s.mu.Unlock()

	if mainWin != nil && !mainWin.IsDestroyed() {
		if mainWin.IsMinimized() {
			mainWin.Restore()
		}
		mainWin.Show()
		mainWin.Focus()
	}
	s.broadcastOverlayState(ov)
}

// HideMain hides the Main Window to the system tray.
func (s *Shell) HideMain() {
	s.mu.Lock()
	mainWin := s.mainWin
	s.overlay.MainVisible = false
	ov := s.overlay
	s.mu.Unlock()

	if mainWin != nil && !mainWin.IsDestroyed() {
		mainWin.Hide()
	}
	s.broadcastOverlayState(ov)
}

// ToggleMainVisibility shows/focuses the Main Window when hidden/minimized/unfocused, or hides it when active.
func (s *Shell) ToggleMainVisibility() {
	s.mu.RLock()
	mainWin := s.mainWin
	visible := s.overlay.MainVisible
	s.mu.RUnlock()

	if mainWin != nil && !mainWin.IsDestroyed() {
		if !mainWin.IsVisible() || mainWin.IsMinimized() {
			s.ShowMain()
			return
		}
		s.HideMain()
		return
	}
	if visible {
		s.HideMain()
	} else {
		s.ShowMain()
	}
}

// ToggleMiniPlayer toggles the Mini Player window visibility and returns the new state.
func (s *Shell) ToggleMiniPlayer() bool {
	s.mu.RLock()
	visible := s.overlay.MiniVisible
	s.mu.RUnlock()

	if visible {
		s.HideMiniPlayer()
		return false
	}
	s.ShowMiniPlayer()
	return true
}

// ShowMiniPlayer shows the floating Mini Player window and pushes latest state to it.
func (s *Shell) ShowMiniPlayer() {
	s.mu.Lock()
	miniWin := s.miniWin
	s.overlay.MiniVisible = true
	ov := s.overlay
	st := s.state
	s.mu.Unlock()

	if miniWin != nil && !miniWin.IsDestroyed() {
		miniWin.SetAlwaysOnTop(ov.MiniAlwaysOnTop)
		miniWin.Show()
		_ = EventState.Emit(miniWin, st)
	}
	s.broadcastOverlayState(ov)
}

// HideMiniPlayer hides the floating Mini Player window.
func (s *Shell) HideMiniPlayer() {
	s.mu.Lock()
	miniWin := s.miniWin
	s.overlay.MiniVisible = false
	ov := s.overlay
	s.mu.Unlock()

	if miniWin != nil && !miniWin.IsDestroyed() {
		miniWin.Hide()
	}
	s.broadcastOverlayState(ov)
}

// SetMiniExpanded resizes the Mini Player cleanly between compact (360x112) and expanded (360x360).
func (s *Shell) SetMiniExpanded(expanded bool) {
	s.mu.Lock()
	miniWin := s.miniWin
	s.overlay.MiniExpanded = expanded
	ov := s.overlay
	s.mu.Unlock()

	if miniWin != nil && !miniWin.IsDestroyed() {
		targetH := miniCompactHeight
		if expanded {
			targetH = miniExpandedHeight
		}
		bounds := miniWin.Bounds()
		disp := mygo.Screen.DisplayMatching(bounds)
		wa := disp.WorkArea
		if wa.Height <= 0 {
			wa = mygo.Screen.PrimaryDisplay().WorkArea
		}
		newY := bounds.Y
		if wa.Height > 0 && newY+targetH > wa.Y+wa.Height {
			newY = wa.Y + wa.Height - targetH - 12
			if newY < wa.Y {
				newY = wa.Y
			}
		}
		if bounds.Width > 0 && newY != bounds.Y {
			miniWin.SetBounds(mygo.Rectangle{
				X:      bounds.X,
				Y:      newY,
				Width:  miniWidth,
				Height: targetH,
			})
		} else {
			miniWin.SetSize(miniWidth, targetH)
		}
	}
	s.broadcastOverlayState(ov)
}

// SetMiniAlwaysOnTop toggles the Mini Player's always-on-top window flag and persists it.
func (s *Shell) SetMiniAlwaysOnTop(on bool) {
	s.mu.Lock()
	miniWin := s.miniWin
	s.overlay.MiniAlwaysOnTop = on
	ov := s.overlay
	s.mu.Unlock()

	if miniWin != nil && !miniWin.IsDestroyed() {
		miniWin.SetAlwaysOnTop(on)
	}
	s.savePrefsToDisk()
	s.broadcastOverlayState(ov)
}

// ToggleDesktopLyrics toggles the Desktop Lyrics window visibility and returns the new state.
func (s *Shell) ToggleDesktopLyrics() bool {
	s.mu.RLock()
	visible := s.overlay.LyricsVisible
	s.mu.RUnlock()

	if visible {
		s.HideDesktopLyrics()
		return false
	}
	s.ShowDesktopLyrics()
	return true
}

// ShowDesktopLyrics displays the Desktop Lyrics overlay via ShowInactive (never stealing focus).
func (s *Shell) ShowDesktopLyrics() {
	s.mu.Lock()
	lyricsWin := s.lyricsWin
	s.overlay.LyricsVisible = true
	ov := s.overlay
	st := s.state
	s.mu.Unlock()

	if lyricsWin != nil && !lyricsWin.IsDestroyed() {
		lyricsWin.SetIgnoreMouseEvents(ov.LyricsLocked)
		lyricsWin.ShowInactive()
		_ = EventState.Emit(lyricsWin, st)
	}
	s.broadcastOverlayState(ov)
}

// HideDesktopLyrics hides the Desktop Lyrics overlay window.
func (s *Shell) HideDesktopLyrics() {
	s.mu.Lock()
	lyricsWin := s.lyricsWin
	s.overlay.LyricsVisible = false
	ov := s.overlay
	s.mu.Unlock()

	if lyricsWin != nil && !lyricsWin.IsDestroyed() {
		lyricsWin.Hide()
	}
	s.broadcastOverlayState(ov)
}

// SetLyricsLocked enables or disables native mouse click-through on the Desktop Lyrics window.
func (s *Shell) SetLyricsLocked(locked bool) {
	s.mu.Lock()
	lyricsWin := s.lyricsWin
	s.overlay.LyricsLocked = locked
	ov := s.overlay
	s.mu.Unlock()

	if lyricsWin != nil && !lyricsWin.IsDestroyed() {
		lyricsWin.SetIgnoreMouseEvents(locked)
	}
	s.savePrefsToDisk()
	s.broadcastOverlayState(ov)
}

// ToggleLyricsLocked flips the desktop lyrics click-through lock state.
func (s *Shell) ToggleLyricsLocked() bool {
	s.mu.RLock()
	next := !s.overlay.LyricsLocked
	s.mu.RUnlock()
	s.SetLyricsLocked(next)
	return next
}

// UpdateLyricsPrefs normalizes, saves, and broadcasts updated desktop lyrics preferences.
func (s *Shell) UpdateLyricsPrefs(prefs DesktopLyricsPrefs) DesktopOverlayState {
	norm := NormalizeLyricsPrefs(prefs)
	s.mu.Lock()
	s.overlay.LyricsPrefs = norm
	ov := s.overlay
	s.mu.Unlock()

	s.savePrefsToDisk()
	s.broadcastOverlayState(ov)
	return ov
}

// OpenDataDir opens the local XMusic data folder in the native file explorer.
func (s *Shell) OpenDataDir() error {
	dir := strings.TrimSpace(s.opts.DataDir)
	if dir == "" {
		dir = strings.TrimSpace(s.opts.UserDataDir)
	}
	if dir == "" {
		return errors.New("data directory not configured")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return mygo.Shell.OpenPath(dir)
}

// QuitApp marks the shell as quitting, cleans up OS hooks, and terminates the MyGo app loop.
func (s *Shell) QuitApp() {
	s.quitting.Store(true)
	if s.opts.OnQuit != nil {
		s.opts.OnQuit()
	}
	s.Cleanup()
	mygo.App.Quit()
}

// Cleanup releases tray, shortcuts, NowPlaying, and app event listeners cleanly.
func (s *Shell) Cleanup() {
	s.cleanupOnce.Do(func() {
		s.mu.Lock()
		hooks := s.unregHooks
		s.unregHooks = nil
		tray := s.tray
		s.tray = nil
		s.mu.Unlock()

		for _, off := range hooks {
			if off != nil {
				off()
			}
		}
		mygo.GlobalShortcut.UnregisterAll()
		mygo.NowPlaying.Clear()
		if tray != nil {
			tray.Destroy()
		}
	})
}

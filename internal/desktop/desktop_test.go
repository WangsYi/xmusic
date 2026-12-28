package desktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/apptest"
)

func TestMain(m *testing.M) {
	tmpDir, err := os.MkdirTemp("", "xmusic-desktop-test-*")
	if err == nil {
		mygo.App.SetPath(mygo.PathUserData, tmpDir)
		defer os.RemoveAll(tmpDir)
	}
	os.Exit(apptest.Run(m))
}

var bindIPCOnce sync.Once

func newTestShell(t *testing.T, userDataDir string) *Shell {
	t.Helper()
	apptest.Reset()
	_ = mygo.App.ClearWindowStates()
	if userDataDir == "" {
		userDataDir = t.TempDir()
	}
	s := NewShell(ShellOptions{
		Version:      "0.3.0-test",
		DataDir:      filepath.Join(userDataDir, "data"),
		UserDataDir:  userDataDir,
		ServerOrigin: "http://127.0.0.1:18080",
	})
	bindIPCOnce.Do(func() {
		// Verify MyGo's reflection binder accepts every exported method on Bridge without panicking.
		s.BindIPC()
	})
	s.InitWindows()
	if err := s.InitTray(); err != nil {
		t.Fatalf("InitTray failed: %v", err)
	}
	s.InitMediaAndShortcuts()
	t.Cleanup(func() {
		s.Cleanup()
		for _, w := range []*mygo.Window{s.MiniWindow(), s.LyricsWindow(), s.MainWindow()} {
			if w != nil && !w.IsDestroyed() {
				w.Destroy()
			}
		}
	})
	return s
}

func TestDesktop_IPCStateSyncAndContractJSON(t *testing.T) {
	s := newTestShell(t, "")
	b := s.Bridge()

	// Verify initial GetInfo JSON shape matches exact frontend contract.
	info := b.GetInfo()
	rawInfo, err := json.Marshal(info)
	if err != nil {
		t.Fatalf("marshal DesktopInfo: %v", err)
	}
	var infoMap map[string]any
	if err := json.Unmarshal(rawInfo, &infoMap); err != nil {
		t.Fatalf("unmarshal DesktopInfo: %v", err)
	}
	for _, key := range []string{
		"is_desktop", "platform", "version", "data_dir", "server_origin",
		"main_visible", "mini_visible", "mini_expanded", "mini_always_on_top",
		"lyrics_visible", "lyrics_locked", "lyrics_prefs",
	} {
		if _, ok := infoMap[key]; !ok {
			t.Fatalf("DesktopInfo JSON missing required field %q: %s", key, string(rawInfo))
		}
	}
	if !info.IsDesktop || info.ServerOrigin != "http://127.0.0.1:18080" {
		t.Fatalf("unexpected DesktopInfo: %+v", info)
	}

	// Verify PublishState stores state, emits to overlays, and updates NowPlaying.
	var synced DesktopPlaybackState
	var syncCount int
	s.stateBroadcast = func(st DesktopPlaybackState) {
		synced = st
		syncCount++
	}

	input := DesktopPlaybackState{
		TrackID:         "trk-001",
		Title:           "晴天",
		Artist:          "周杰伦",
		Album:           "叶惠美",
		CoverURL:        "/api/v1/proxy/image?url=test",
		IsPlaying:       true,
		CurrentMS:       45000,
		DurationMS:      269000,
		Volume:          0.8,
		PlayMode:        "sequence",
		IsStarred:       true,
		CurrentLine:     "故事的小黄花",
		CurrentTrans:    "Little yellow flower of the story",
		NextLine:        "从出生那年就飘着",
		LineProgress:    0.42,
		ActiveLineIndex: 2,
		Lyrics: []DesktopLyricLine{
			{TimeMS: 42000, Text: "故事的小黄花", Trans: "Little yellow flower of the story"},
		},
		Queue: []DesktopQueueItem{
			{ID: "trk-001", Title: "晴天", Artist: "周杰伦", DurationMS: 269000},
		},
		QueueIndex: 0,
	}
	b.PublishState(input)

	got := b.GetState()
	if got.TrackID != "trk-001" || got.Title != "晴天" || !got.IsPlaying || got.ActiveLineIndex != 2 {
		t.Fatalf("unexpected GetState after PublishState: %+v", got)
	}
	if got.UpdatedAt == 0 {
		t.Fatalf("expected UpdatedAt to be auto-populated")
	}
	if syncCount != 1 || synced.CurrentLine != "故事的小黄花" {
		t.Fatalf("expected state sync broadcast, count=%d line=%q", syncCount, synced.CurrentLine)
	}

	// Verify NowPlaying received metadata.
	npInfo, ok := mygo.NowPlaying.Info()
	if !ok || npInfo.Title != "晴天" || npInfo.Artist != "周杰伦" || npInfo.State != mygo.PlaybackPlaying {
		t.Fatalf("expected NowPlaying metadata synced, ok=%v info=%+v", ok, npInfo)
	}

	// Verify tray menu reflects live track label and pause action.
	if item := s.trayMenu.ItemByID(trayItemNowPlaying); item == nil || item.Label != "晴天 — 周杰伦" {
		t.Fatalf("expected tray track label updated, got %+v", item)
	}
	if item := s.trayMenu.ItemByID(trayItemPlayPause); item == nil || item.Label != "暂停" {
		t.Fatalf("expected tray play/pause label='暂停', got %+v", item)
	}
}

func TestDesktop_CommandRouting(t *testing.T) {
	s := newTestShell(t, "")
	b := s.Bridge()

	var cmds []DesktopCommand
	s.commandHook = func(c DesktopCommand) {
		cmds = append(cmds, c)
	}

	b.SendCommand(DesktopCommand{Action: "toggle"})
	b.SendCommand(DesktopCommand{Action: "seek", Value: 12345})
	b.SendCommand(DesktopCommand{Action: "play_index", Value: 3, TrackID: "trk-3"})
	b.SendCommand(DesktopCommand{Action: "open_search"})

	if len(cmds) != 4 {
		t.Fatalf("expected 4 routed commands, got %d: %+v", len(cmds), cmds)
	}
	if cmds[0].Action != "toggle" || cmds[1].Action != "seek" || cmds[1].Value != 12345 {
		t.Fatalf("unexpected routed commands: %+v", cmds)
	}
	if cmds[2].Action != "play_index" || cmds[2].Value != 3 || cmds[2].TrackID != "trk-3" {
		t.Fatalf("unexpected play_index command: %+v", cmds[2])
	}
	if !s.MainWindow().IsVisible() {
		t.Fatalf("expected open_search command to show MainWindow")
	}
}

func TestDesktop_LyricsLockUnlockAndPrefsPersistence(t *testing.T) {
	dir := t.TempDir()
	s := newTestShell(t, dir)
	b := s.Bridge()

	// Verify default Desktop Lyrics window dimensions (780x160).
	if lw, lh := s.LyricsWindow().Size(); lw != defaultLyricsWidth || lh != defaultLyricsHeight {
		t.Fatalf("expected lyrics default size %dx%d, got %dx%d", defaultLyricsWidth, defaultLyricsHeight, lw, lh)
	}

	// Toggle desktop lyrics visible.
	if vis := b.ToggleDesktopLyrics(); !vis {
		t.Fatalf("expected ToggleDesktopLyrics to return true")
	}
	if !s.LyricsWindow().IsVisible() {
		t.Fatalf("expected LyricsWindow visible after ShowDesktopLyrics")
	}

	// Lock desktop lyrics -> native click-through enabled.
	b.SetLyricsLocked(true)
	if !s.LyricsWindow().IgnoresMouseEvents() {
		t.Fatalf("expected LyricsWindow.IgnoresMouseEvents() == true when locked")
	}
	if !b.GetInfo().LyricsLocked {
		t.Fatalf("expected DesktopInfo.LyricsLocked == true")
	}
	if item := s.trayMenu.ItemByID(trayItemLyricsLock); item == nil || !item.IsChecked() {
		t.Fatalf("expected tray lock checkbox checked")
	}

	// Update lyrics preferences (including out-of-range clamping check).
	updated := b.UpdateLyricsPrefs(DesktopLyricsPrefs{
		FontSize:        60, // clamped to 48
		DualLine:        false,
		ShowTranslation: false,
		Theme:           "cyan",
		Opacity:         0.85,
		Align:           "left",
		Backdrop:        true,
	})
	if updated.LyricsPrefs.FontSize != 48 || updated.LyricsPrefs.Theme != "cyan" ||
		updated.LyricsPrefs.Align != "left" || !updated.LyricsPrefs.Backdrop || updated.LyricsPrefs.DualLine {
		t.Fatalf("unexpected updated lyrics prefs: %+v", updated.LyricsPrefs)
	}

	// Unlock lyrics and verify click-through turns off.
	b.SetLyricsLocked(false)
	if s.LyricsWindow().IgnoresMouseEvents() {
		t.Fatalf("expected LyricsWindow.IgnoresMouseEvents() == false when unlocked")
	}

	// Re-lock and re-create a fresh Shell against the SAME UserDataDir to prove disk persistence!
	b.SetLyricsLocked(true)
	b.SetMiniAlwaysOnTop(false)

	s2 := NewShell(ShellOptions{
		Version:      "0.3.0-test",
		UserDataDir:  dir,
		ServerOrigin: "http://127.0.0.1:18080",
	})
	s2.InitWindows()
	t.Cleanup(func() {
		s2.Cleanup()
		for _, w := range []*mygo.Window{s2.MiniWindow(), s2.LyricsWindow(), s2.MainWindow()} {
			if w != nil && !w.IsDestroyed() {
				w.Destroy()
			}
		}
	})

	info2 := s2.GetInfo()
	if !info2.LyricsLocked || info2.MiniAlwaysOnTop {
		t.Fatalf("expected persisted lock/pin states, got locked=%v miniTop=%v", info2.LyricsLocked, info2.MiniAlwaysOnTop)
	}
	if info2.LyricsPrefs.Theme != "cyan" || info2.LyricsPrefs.FontSize != 48 || info2.LyricsPrefs.Align != "left" || !info2.LyricsPrefs.Backdrop {
		t.Fatalf("expected persisted lyrics prefs, got %+v", info2.LyricsPrefs)
	}
	if !s2.LyricsWindow().IgnoresMouseEvents() {
		t.Fatalf("expected restored LyricsWindow to start with IgnoreMouseEvents=true")
	}
}

func TestDesktop_MiniExpandAndAlwaysOnTop(t *testing.T) {
	s := newTestShell(t, "")
	b := s.Bridge()

	if vis := b.ToggleMiniPlayer(); !vis {
		t.Fatalf("expected ToggleMiniPlayer to return true")
	}
	if !s.MiniWindow().IsVisible() {
		t.Fatalf("expected MiniWindow visible")
	}

	// Default compact size 360x112.
	w, h := s.MiniWindow().Size()
	if w != miniWidth || h != miniCompactHeight {
		t.Fatalf("expected compact mini size %dx%d, got %dx%d", miniWidth, miniCompactHeight, w, h)
	}

	// Expand to 360x360.
	b.SetMiniExpanded(true)
	w, h = s.MiniWindow().Size()
	if w != miniWidth || h != miniExpandedHeight {
		t.Fatalf("expected expanded mini size %dx%d, got %dx%d", miniWidth, miniExpandedHeight, w, h)
	}
	if !b.GetInfo().MiniExpanded {
		t.Fatalf("expected MiniExpanded=true")
	}

	// Collapse back to 360x112.
	b.SetMiniExpanded(false)
	w, h = s.MiniWindow().Size()
	if w != miniWidth || h != miniCompactHeight {
		t.Fatalf("expected collapsed mini size %dx%d, got %dx%d", miniWidth, miniCompactHeight, w, h)
	}
	if b.GetInfo().MiniExpanded {
		t.Fatalf("expected MiniExpanded=false")
	}

	// Toggle AlwaysOnTop.
	b.SetMiniAlwaysOnTop(false)
	if s.MiniWindow().IsAlwaysOnTop() || b.GetInfo().MiniAlwaysOnTop {
		t.Fatalf("expected MiniAlwaysOnTop=false")
	}
	b.SetMiniAlwaysOnTop(true)
	if !s.MiniWindow().IsAlwaysOnTop() || !b.GetInfo().MiniAlwaysOnTop {
		t.Fatalf("expected MiniAlwaysOnTop=true")
	}

	// Hide Mini Player.
	if vis := b.ToggleMiniPlayer(); vis {
		t.Fatalf("expected second ToggleMiniPlayer to return false")
	}
	if s.MiniWindow().IsVisible() {
		t.Fatalf("expected MiniWindow hidden")
	}
}

func TestDesktop_IconsGeneratedAsValidPNGs(t *testing.T) {
	pngSig := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	trayPNG, _ := TrayIconPNG()
	cases := map[string][]byte{
		"app":        AppIconPNG(),
		"tray":       trayPNG,
		"thumbPrev":  ThumbPrevIconPNG(),
		"thumbPlay":  ThumbPlayIconPNG(),
		"thumbPause": ThumbPauseIconPNG(),
		"thumbNext":  ThumbNextIconPNG(),
	}
	for name, b := range cases {
		if len(b) < 64 {
			t.Fatalf("icon %s unexpectedly small: %d bytes", name, len(b))
		}
		for i := range pngSig {
			if b[i] != pngSig[i] {
				t.Fatalf("icon %s is not a valid PNG header", name)
			}
		}
	}
}

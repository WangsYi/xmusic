package desktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
)

// Typed MyGo IPC events shared across Main Window, Desktop Lyrics, and Mini Player.
var (
	EventState        = mygo.NewEvent[DesktopPlaybackState]("xmusic:state")
	EventCommand      = mygo.NewEvent[DesktopCommand]("xmusic:command")
	EventDesktopPrefs = mygo.NewEvent[DesktopOverlayState]("xmusic:desktop-prefs")
)

// DesktopLyricsPrefs controls typography, color theme, and layout of the desktop lyrics window.
type DesktopLyricsPrefs struct {
	FontSize        int     `json:"font_size"`
	DualLine        bool    `json:"dual_line"`
	ShowTranslation bool    `json:"show_translation"`
	Theme           string  `json:"theme"`
	Opacity         float64 `json:"opacity"`
	Align           string  `json:"align"`
	Backdrop        bool    `json:"backdrop"`
}

// DesktopOverlayState reflects live window visibility and overlay preferences across all windows.
type DesktopOverlayState struct {
	MainVisible     bool               `json:"main_visible"`
	MiniVisible     bool               `json:"mini_visible"`
	MiniExpanded    bool               `json:"mini_expanded"`
	MiniAlwaysOnTop bool               `json:"mini_always_on_top"`
	LyricsVisible   bool               `json:"lyrics_visible"`
	LyricsLocked    bool               `json:"lyrics_locked"`
	LyricsPrefs     DesktopLyricsPrefs `json:"lyrics_prefs"`
}

// DesktopInfo reports host desktop runtime metadata alongside the current overlay state.
type DesktopInfo struct {
	IsDesktop    bool   `json:"is_desktop"`
	Platform     string `json:"platform"`
	Version      string `json:"version"`
	DataDir      string `json:"data_dir"`
	ServerOrigin string `json:"server_origin"`
	DesktopOverlayState
}

// DesktopQueueItem is a lightweight queue entry mirrored to the Mini Player drawer.
type DesktopQueueItem struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Artist     string `json:"artist"`
	CoverURL   string `json:"cover_url"`
	DurationMS int64  `json:"duration_ms"`
}

// DesktopLyricLine is a single timestamped lyric line (plus optional translation).
type DesktopLyricLine struct {
	TimeMS int64  `json:"time_ms"`
	Text   string `json:"text"`
	Trans  string `json:"trans"`
}

// DesktopPlaybackState is the live player snapshot pushed from the Main Window audio engine.
type DesktopPlaybackState struct {
	TrackID         string             `json:"track_id"`
	Title           string             `json:"title"`
	Artist          string             `json:"artist"`
	Album           string             `json:"album"`
	CoverURL        string             `json:"cover_url"`
	IsPlaying       bool               `json:"is_playing"`
	CurrentMS       int64              `json:"current_ms"`
	DurationMS      int64              `json:"duration_ms"`
	Volume          float64            `json:"volume"`
	PlayMode        string             `json:"play_mode"`
	IsStarred       bool               `json:"is_starred"`
	CurrentLine     string             `json:"current_line"`
	CurrentTrans    string             `json:"current_trans"`
	NextLine        string             `json:"next_line"`
	LineProgress    float64            `json:"line_progress"`
	ActiveLineIndex int                `json:"active_line_index"`
	Lyrics          []DesktopLyricLine `json:"lyrics"`
	Queue           []DesktopQueueItem `json:"queue"`
	QueueIndex      int                `json:"queue_index"`
	UpdatedAt       int64              `json:"updated_at"`
}

// DesktopCommand is a playback or navigation command routed to the Main Window.
type DesktopCommand struct {
	Action  string  `json:"action"`
	Value   float64 `json:"value,omitempty"`
	TrackID string  `json:"track_id,omitempty"`
}

// DefaultLyricsPrefs returns the commercial default desktop lyrics configuration.
func DefaultLyricsPrefs() DesktopLyricsPrefs {
	return DesktopLyricsPrefs{
		FontSize:        28,
		DualLine:        true,
		ShowTranslation: true,
		Theme:           "rose",
		Opacity:         0.96,
		Align:           "center",
		Backdrop:        false,
	}
}

// NormalizeLyricsPrefs clamps numeric values and ensures valid theme/alignment enums.
func NormalizeLyricsPrefs(p DesktopLyricsPrefs) DesktopLyricsPrefs {
	if p.FontSize == 0 {
		p.FontSize = 28
	}
	if p.FontSize < 18 {
		p.FontSize = 18
	}
	if p.FontSize > 48 {
		p.FontSize = 48
	}
	switch strings.ToLower(strings.TrimSpace(p.Theme)) {
	case "rose", "amber", "cyan", "snow", "emerald":
		p.Theme = strings.ToLower(strings.TrimSpace(p.Theme))
	default:
		p.Theme = "rose"
	}
	if p.Opacity <= 0 {
		p.Opacity = 0.96
	}
	if p.Opacity < 0.3 {
		p.Opacity = 0.3
	}
	if p.Opacity > 1.0 {
		p.Opacity = 1.0
	}
	switch strings.ToLower(strings.TrimSpace(p.Align)) {
	case "center", "left":
		p.Align = strings.ToLower(strings.TrimSpace(p.Align))
	default:
		p.Align = "center"
	}
	return p
}

func defaultPlaybackState() DesktopPlaybackState {
	return DesktopPlaybackState{
		Volume:          1.0,
		PlayMode:        "sequence",
		ActiveLineIndex: -1,
		Lyrics:          []DesktopLyricLine{},
		Queue:           []DesktopQueueItem{},
		QueueIndex:      -1,
	}
}

func normalizePlaybackState(st DesktopPlaybackState) DesktopPlaybackState {
	if st.Lyrics == nil {
		st.Lyrics = []DesktopLyricLine{}
	}
	if st.Queue == nil {
		st.Queue = []DesktopQueueItem{}
	}
	if st.UpdatedAt == 0 {
		st.UpdatedAt = time.Now().UnixMilli()
	}
	return st
}

type persistedDesktopPrefs struct {
	MiniAlwaysOnTop *bool               `json:"mini_always_on_top,omitempty"`
	LyricsLocked    *bool               `json:"lyrics_locked,omitempty"`
	LyricsPrefs     *DesktopLyricsPrefs `json:"lyrics_prefs,omitempty"`
}

func (s *Shell) prefsPath() string {
	dir := strings.TrimSpace(s.opts.UserDataDir)
	if dir == "" {
		dir = strings.TrimSpace(s.opts.DataDir)
	}
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "desktop-prefs.json")
}

func (s *Shell) loadPrefsFromDisk() {
	path := s.prefsPath()
	if path == "" {
		return
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var saved persistedDesktopPrefs
	if err := json.Unmarshal(b, &saved); err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if saved.MiniAlwaysOnTop != nil {
		s.overlay.MiniAlwaysOnTop = *saved.MiniAlwaysOnTop
	}
	if saved.LyricsLocked != nil {
		s.overlay.LyricsLocked = *saved.LyricsLocked
	}
	if saved.LyricsPrefs != nil {
		s.overlay.LyricsPrefs = NormalizeLyricsPrefs(*saved.LyricsPrefs)
	}
}

func (s *Shell) savePrefsToDisk() {
	path := s.prefsPath()
	if path == "" {
		return
	}
	s.mu.RLock()
	miniTop := s.overlay.MiniAlwaysOnTop
	locked := s.overlay.LyricsLocked
	lp := s.overlay.LyricsPrefs
	s.mu.RUnlock()

	payload := persistedDesktopPrefs{
		MiniAlwaysOnTop: &miniTop,
		LyricsLocked:    &locked,
		LyricsPrefs:     &lp,
	}
	b, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err == nil {
		if err := os.Rename(tmp, path); err == nil {
			return
		}
		_ = os.Remove(tmp)
	}
	_ = os.WriteFile(path, b, 0o600)
}

// Bridge exposes the exact MyGo IPC surface bound under service name "Desktop".
// Only JSON-compatible IPC methods are exported on Bridge.
type Bridge struct {
	shell *Shell
}

// GetInfo returns desktop environment metadata and the current overlay state.
func (b *Bridge) GetInfo() DesktopInfo {
	return b.shell.GetInfo()
}

// GetState returns the most recently published playback snapshot.
func (b *Bridge) GetState() DesktopPlaybackState {
	return b.shell.GetState()
}

// PublishState stores a new playback snapshot from the Main Window and relays it to overlays & OS media APIs.
func (b *Bridge) PublishState(state DesktopPlaybackState) {
	b.shell.PublishState(state)
}

// SendCommand forwards a playback or navigation command to the Main Window.
func (b *Bridge) SendCommand(cmd DesktopCommand) {
	b.shell.SendCommand(cmd)
}

// ShowMain restores and focuses the Main Window.
func (b *Bridge) ShowMain() {
	b.shell.ShowMain()
}

// HideMain hides the Main Window to the system tray.
func (b *Bridge) HideMain() {
	b.shell.HideMain()
}

// ToggleMiniPlayer toggles visibility of the floating Mini Player window and returns its new visible state.
func (b *Bridge) ToggleMiniPlayer() bool {
	return b.shell.ToggleMiniPlayer()
}

// ShowMiniPlayer shows the floating Mini Player window.
func (b *Bridge) ShowMiniPlayer() {
	b.shell.ShowMiniPlayer()
}

// HideMiniPlayer hides the floating Mini Player window.
func (b *Bridge) HideMiniPlayer() {
	b.shell.HideMiniPlayer()
}

// SetMiniExpanded resizes the Mini Player cleanly between compact (360x112) and expanded (360x360).
func (b *Bridge) SetMiniExpanded(expanded bool) {
	b.shell.SetMiniExpanded(expanded)
}

// SetMiniAlwaysOnTop toggles the Mini Player always-on-top pin state.
func (b *Bridge) SetMiniAlwaysOnTop(on bool) {
	b.shell.SetMiniAlwaysOnTop(on)
}

// ToggleDesktopLyrics toggles visibility of the floating Desktop Lyrics window and returns its new visible state.
func (b *Bridge) ToggleDesktopLyrics() bool {
	return b.shell.ToggleDesktopLyrics()
}

// ShowDesktopLyrics shows the floating Desktop Lyrics window without stealing focus.
func (b *Bridge) ShowDesktopLyrics() {
	b.shell.ShowDesktopLyrics()
}

// HideDesktopLyrics hides the floating Desktop Lyrics window.
func (b *Bridge) HideDesktopLyrics() {
	b.shell.HideDesktopLyrics()
}

// SetLyricsLocked toggles native click-through lock on the Desktop Lyrics window.
func (b *Bridge) SetLyricsLocked(locked bool) {
	b.shell.SetLyricsLocked(locked)
}

// UpdateLyricsPrefs validates, persists, and broadcasts updated desktop lyrics preferences.
func (b *Bridge) UpdateLyricsPrefs(prefs DesktopLyricsPrefs) DesktopOverlayState {
	return b.shell.UpdateLyricsPrefs(prefs)
}

// OpenDataDir opens the local XMusic user data directory in the OS file manager.
func (b *Bridge) OpenDataDir() error {
	return b.shell.OpenDataDir()
}

// QuitApp exits the desktop application cleanly (bypassing close-to-tray).
func (b *Bridge) QuitApp() {
	b.shell.QuitApp()
}

func desktopPlatformName() string {
	return runtime.GOOS
}

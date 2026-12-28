package desktop

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/egoist/mygo"
)

const (
	nowPlayingCommands = mygo.MediaPlay | mygo.MediaPause | mygo.MediaStop |
		mygo.MediaNext | mygo.MediaPrevious | mygo.MediaSeek
	maxArtworkBytes = 2 << 20
)

// InitMediaAndShortcuts wires OS NowPlaying (SMTC/Control Center/MPRIS),
// Windows taskbar thumbnail buttons, and system-wide global shortcuts.
func (s *Shell) InitMediaAndShortcuts() {
	offNP := mygo.NowPlaying.OnCommand(func(cmd mygo.MediaCommand, pos time.Duration) {
		switch cmd {
		case mygo.MediaPlay:
			s.SendCommand(DesktopCommand{Action: "play"})
		case mygo.MediaPause, mygo.MediaStop:
			s.SendCommand(DesktopCommand{Action: "pause"})
		case mygo.MediaNext:
			s.SendCommand(DesktopCommand{Action: "next"})
		case mygo.MediaPrevious:
			s.SendCommand(DesktopCommand{Action: "prev"})
		case mygo.MediaSeek:
			ms := pos.Milliseconds()
			if ms < 0 {
				ms = 0
			}
			s.SendCommand(DesktopCommand{Action: "seek", Value: float64(ms)})
		}
	})
	s.addCleanupHook(offNP)

	s.initThumbBar()
	s.registerGlobalShortcuts()
}

func (s *Shell) registerGlobalShortcuts() {
	bindings := []struct {
		acc  string
		opts mygo.GlobalShortcutOptions
		fn   func()
	}{
		{
			acc: "CmdOrCtrl+Alt+Space",
			opts: mygo.GlobalShortcutOptions{
				ID:          "xmusic-toggle-play",
				Description: "播放 / 暂停 XMusic",
			},
			fn: func() { s.SendCommand(DesktopCommand{Action: "toggle"}) },
		},
		{
			acc: "CmdOrCtrl+Alt+Left",
			opts: mygo.GlobalShortcutOptions{
				ID:          "xmusic-prev-track",
				Description: "XMusic 上一首",
			},
			fn: func() { s.SendCommand(DesktopCommand{Action: "prev"}) },
		},
		{
			acc: "CmdOrCtrl+Alt+Right",
			opts: mygo.GlobalShortcutOptions{
				ID:          "xmusic-next-track",
				Description: "XMusic 下一首",
			},
			fn: func() { s.SendCommand(DesktopCommand{Action: "next"}) },
		},
		{
			acc: "CmdOrCtrl+Alt+L",
			opts: mygo.GlobalShortcutOptions{
				ID:          "xmusic-toggle-lyrics",
				Description: "显示 / 隐藏桌面歌词",
			},
			fn: func() { s.ToggleDesktopLyrics() },
		},
		{
			acc: "CmdOrCtrl+Alt+M",
			opts: mygo.GlobalShortcutOptions{
				ID:          "xmusic-toggle-mini",
				Description: "显示 / 隐藏迷你播放器",
			},
			fn: func() { s.ToggleMiniPlayer() },
		},
		{
			acc: "CmdOrCtrl+Alt+K",
			opts: mygo.GlobalShortcutOptions{
				ID:          "xmusic-toggle-lyrics-lock",
				Description: "锁定 / 解锁桌面歌词",
			},
			fn: func() { s.ToggleLyricsLocked() },
		},
	}

	for _, b := range bindings {
		if err := mygo.GlobalShortcut.RegisterWith(b.acc, b.opts, b.fn); err != nil {
			slog.Warn("global shortcut registration skipped", "accelerator", b.acc, "id", b.opts.ID, "err", err)
		}
	}
}

func (s *Shell) initThumbBar() {
	s.mu.RLock()
	mainWin := s.mainWin
	playing := s.state.IsPlaying
	s.mu.RUnlock()

	if mainWin == nil || mainWin.IsDestroyed() {
		return
	}

	err := mainWin.SetThumbBar(s.thumbButtons(playing))
	if err != nil {
		if !errors.Is(err, errors.ErrUnsupported) {
			slog.Debug("init thumbbar skipped", "err", err)
		}
		return
	}

	s.mediaMu.Lock()
	s.thumbReady = true
	s.lastThumbPlaying = playing
	s.mediaMu.Unlock()
}

func (s *Shell) thumbButtons(isPlaying bool) []mygo.ThumbButton {
	playIcon := ThumbPlayIconPNG()
	playTip := "播放"
	if isPlaying {
		playIcon = ThumbPauseIconPNG()
		playTip = "暂停"
	}
	return []mygo.ThumbButton{
		{
			Icon:    ThumbPrevIconPNG(),
			ToolTip: "上一首",
			Click: func(_ *mygo.ThumbButton, _ *mygo.Window) {
				s.SendCommand(DesktopCommand{Action: "prev"})
			},
		},
		{
			Icon:    playIcon,
			ToolTip: playTip,
			Click: func(_ *mygo.ThumbButton, _ *mygo.Window) {
				s.SendCommand(DesktopCommand{Action: "toggle"})
			},
		},
		{
			Icon:    ThumbNextIconPNG(),
			ToolTip: "下一首",
			Click: func(_ *mygo.ThumbButton, _ *mygo.Window) {
				s.SendCommand(DesktopCommand{Action: "next"})
			},
		},
	}
}

func (s *Shell) syncThumbBar(isPlaying bool) {
	s.mediaMu.Lock()
	if !s.thumbReady || s.lastThumbPlaying == isPlaying {
		s.mediaMu.Unlock()
		return
	}
	s.lastThumbPlaying = isPlaying
	s.mediaMu.Unlock()

	s.mu.RLock()
	mainWin := s.mainWin
	s.mu.RUnlock()
	if mainWin == nil || mainWin.IsDestroyed() {
		return
	}
	if err := mainWin.SetThumbBar(s.thumbButtons(isPlaying)); err != nil && !errors.Is(err, errors.ErrUnsupported) {
		slog.Debug("update thumbbar skipped", "err", err)
	}
}

func (s *Shell) syncNowPlaying(state DesktopPlaybackState) {
	now := time.Now()
	if strings.TrimSpace(state.TrackID) == "" && strings.TrimSpace(state.Title) == "" {
		s.mediaMu.Lock()
		wasActive := s.lastNPActive
		s.lastNPActive = false
		s.lastNPTrackKey = ""
		s.mediaMu.Unlock()
		if wasActive {
			mygo.NowPlaying.Clear()
		}
		return
	}

	pbState := mygo.PlaybackPaused
	if state.IsPlaying {
		pbState = mygo.PlaybackPlaying
	}

	trackKey := state.TrackID + "|" + state.Title + "|" + state.Artist + "|" + state.Album + "|" + state.CoverURL
	pos := time.Duration(state.CurrentMS) * time.Millisecond
	dur := time.Duration(state.DurationMS) * time.Millisecond
	if pos < 0 {
		pos = 0
	}
	if dur < 0 {
		dur = 0
	}

	s.mediaMu.Lock()
	trackChanged := !s.lastNPActive || s.lastNPTrackKey != trackKey
	playChanged := s.lastNPPlaying != state.IsPlaying
	expectedPos := s.lastNPPosMS
	if s.lastNPPlaying && !s.lastNPTime.IsZero() {
		expectedPos += now.Sub(s.lastNPTime).Milliseconds()
	}
	drift := state.CurrentMS - expectedPos
	if drift < 0 {
		drift = -drift
	}
	seekJumped := !trackChanged && drift > 2500

	var cachedArt []byte
	if state.CoverURL != "" && s.artCacheURL == state.CoverURL {
		cachedArt = s.artCacheBytes
	}

	if trackChanged || playChanged || seekJumped {
		s.lastNPActive = true
		s.lastNPTrackKey = trackKey
		s.lastNPPlaying = state.IsPlaying
		s.lastNPPosMS = state.CurrentMS
		s.lastNPTime = now
	}
	s.mediaMu.Unlock()

	if trackChanged {
		mygo.NowPlaying.Set(mygo.NowPlayingInfo{
			Title:    state.Title,
			Artist:   state.Artist,
			Album:    state.Album,
			Artwork:  cachedArt,
			Duration: dur,
			Position: pos,
			Rate:     1.0,
			State:    pbState,
			Commands: nowPlayingCommands,
		})
		if len(cachedArt) == 0 && strings.TrimSpace(state.CoverURL) != "" {
			go s.fetchAndApplyArtwork(trackKey, state)
		}
		return
	}

	if playChanged || seekJumped {
		mygo.NowPlaying.SetPlayback(pbState, pos)
	}
}

func (s *Shell) fetchAndApplyArtwork(trackKey string, state DesktopPlaybackState) {
	rawURL := strings.TrimSpace(state.CoverURL)
	if rawURL == "" {
		return
	}
	targetURL := rawURL
	if strings.HasPrefix(rawURL, "/") {
		origin := strings.TrimRight(strings.TrimSpace(s.opts.ServerOrigin), "/")
		if origin == "" {
			return
		}
		targetURL = origin + rawURL
	}
	if !strings.HasPrefix(targetURL, "http://127.0.0.1:") && !strings.HasPrefix(targetURL, "http://[::1]:") {
		// Only fetch artwork from our local loopback server (e.g. /api/v1/proxy/image)
		// to keep cover fetching fast, cached, and respecting SSRF / proxy rules.
		return
	}

	resp, err := s.httpClient.Get(targetURL)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if !strings.Contains(ct, "image/jpeg") && !strings.Contains(ct, "image/png") {
		return
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxArtworkBytes))
	if err != nil || len(data) == 0 {
		return
	}

	s.mediaMu.Lock()
	s.artCacheURL = state.CoverURL
	s.artCacheBytes = data
	stillCurrent := s.lastNPActive && s.lastNPTrackKey == trackKey
	s.mediaMu.Unlock()

	if !stillCurrent {
		return
	}

	latest := s.GetState()
	pbState := mygo.PlaybackPaused
	if latest.IsPlaying {
		pbState = mygo.PlaybackPlaying
	}
	mygo.NowPlaying.Set(mygo.NowPlayingInfo{
		Title:    latest.Title,
		Artist:   latest.Artist,
		Album:    latest.Album,
		Artwork:  data,
		Duration: time.Duration(latest.DurationMS) * time.Millisecond,
		Position: time.Duration(latest.CurrentMS) * time.Millisecond,
		Rate:     1.0,
		State:    pbState,
		Commands: nowPlayingCommands,
	})
}

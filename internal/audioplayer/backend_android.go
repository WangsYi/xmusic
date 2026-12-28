//go:build android

package audioplayer

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
)

const exoPluginID = "exoplayer"

// NewDefault returns the Android Media3 ExoPlayer audio backend wired through mygo's native plugin bridge.
func NewDefault(ffmpegPath string, cb Callbacks) Backend {
	_ = ffmpegPath
	return newAndroidExoBackend(cb)
}

type androidExoBackend struct {
	cb     Callbacks
	plugin *mygo.NativePlugin
	offs   []func()

	playing atomic.Bool
	paused  atomic.Bool

	mu          sync.Mutex
	trackID     string
	posMS       int64
	posAnchorAt time.Time
	volume      float64
	muted       bool
	rgEnabled   bool
	closed      bool
}

func newAndroidExoBackend(cb Callbacks) *androidExoBackend {
	p := mygo.Native(exoPluginID)
	b := &androidExoBackend{
		cb:        cb,
		plugin:    p,
		volume:    1.0,
		rgEnabled: true,
	}

	b.offs = append(b.offs,
		p.On("state", func(data []byte) {
			var ev struct {
				TrackID    string `json:"track_id"`
				Playing    bool   `json:"playing"`
				Buffering  bool   `json:"buffering"`
				PositionMS int64  `json:"position_ms"`
			}
			if err := json.Unmarshal(data, &ev); err != nil {
				return
			}
			b.mu.Lock()
			if ev.TrackID == b.trackID || b.trackID == "" {
				b.posMS = ev.PositionMS
				b.posAnchorAt = time.Now()
			}
			b.mu.Unlock()
			b.playing.Store(ev.Playing)
			if ev.Playing {
				b.paused.Store(false)
			}
		}),
		p.On("buffering", func(data []byte) {
			var ev struct {
				TrackID   string `json:"track_id"`
				Buffering bool   `json:"buffering"`
			}
			if err := json.Unmarshal(data, &ev); err != nil {
				return
			}
			if b.cb.OnBuffering != nil {
				go b.cb.OnBuffering(ev.TrackID, ev.Buffering)
			}
		}),
		p.On("ended", func(data []byte) {
			var ev struct {
				TrackID string `json:"track_id"`
			}
			_ = json.Unmarshal(data, &ev)
			b.playing.Store(false)
			b.paused.Store(false)
			if b.cb.OnEnded != nil {
				go b.cb.OnEnded(ev.TrackID)
			}
		}),
		p.On("error", func(data []byte) {
			var ev struct {
				TrackID string `json:"track_id"`
				Message string `json:"message"`
			}
			_ = json.Unmarshal(data, &ev)
			b.playing.Store(false)
			b.paused.Store(false)
			if b.cb.OnError != nil {
				msg := ev.Message
				if msg == "" {
					msg = "ExoPlayer playback error"
				}
				go b.cb.OnError(ev.TrackID, errors.New(msg))
			}
		}),
	)

	return b
}

func (b *androidExoBackend) call(method string, args any) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return b.plugin.Call(ctx, method, args, nil)
}

func (b *androidExoBackend) FFmpegAvailable() bool { return true } // native MediaCodec/ExoPlayer available
func (b *androidExoBackend) IsPlaying() bool       { return b.playing.Load() }
func (b *androidExoBackend) IsPaused() bool        { return b.paused.Load() }
func (b *androidExoBackend) Levels() Levels        { return Levels{} }

func (b *androidExoBackend) CurrentTrackID() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.trackID
}

func (b *androidExoBackend) PositionMS() int64 {
	b.mu.Lock()
	pos := b.posMS
	anchor := b.posAnchorAt
	b.mu.Unlock()
	if b.playing.Load() && !anchor.IsZero() {
		delta := time.Since(anchor).Milliseconds()
		if delta > 0 && delta < 1500 {
			pos += delta
		}
	}
	return pos
}

func (b *androidExoBackend) Play(src PlaySource) error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return errors.New("audio backend closed")
	}
	b.trackID = src.TrackID
	b.posMS = src.SeekMS
	b.posAnchorAt = time.Now()
	vol := b.volume
	muted := b.muted
	b.mu.Unlock()

	args := map[string]any{
		"track_id":   src.TrackID,
		"file_path":  src.FilePath,
		"stream_url": src.StreamURL,
		"headers":    src.Headers,
		"start_ms":   src.StartMS,
		"end_ms":     src.EndMS,
		"seek_ms":    src.SeekMS,
	}
	if err := b.call("play", args); err != nil {
		return err
	}
	b.playing.Store(true)
	b.paused.Store(false)
	_ = b.call("set_volume", map[string]any{"volume": vol})
	_ = b.call("set_muted", map[string]any{"muted": muted})
	return nil
}

func (b *androidExoBackend) Pause() {
	b.playing.Store(false)
	b.paused.Store(true)
	go func() { _ = b.call("pause", nil) }()
}

func (b *androidExoBackend) Resume() {
	b.playing.Store(true)
	b.paused.Store(false)
	b.mu.Lock()
	b.posAnchorAt = time.Now()
	b.mu.Unlock()
	go func() { _ = b.call("resume", nil) }()
}

func (b *androidExoBackend) Stop() {
	b.playing.Store(false)
	b.paused.Store(false)
	b.mu.Lock()
	b.trackID = ""
	b.posMS = 0
	b.posAnchorAt = time.Time{}
	b.mu.Unlock()
	go func() { _ = b.call("stop", nil) }()
}

func (b *androidExoBackend) Seek(posMS int64) error {
	if posMS < 0 {
		posMS = 0
	}
	b.mu.Lock()
	b.posMS = posMS
	b.posAnchorAt = time.Now()
	b.mu.Unlock()
	return b.call("seek", map[string]any{"pos_ms": posMS})
}

func (b *androidExoBackend) SetVolume(vol float64) {
	if vol < 0 {
		vol = 0
	} else if vol > 1 {
		vol = 1
	}
	b.mu.Lock()
	b.volume = vol
	b.mu.Unlock()
	go func() { _ = b.call("set_volume", map[string]any{"volume": vol}) }()
}

func (b *androidExoBackend) SetMuted(muted bool) {
	b.mu.Lock()
	b.muted = muted
	b.mu.Unlock()
	go func() { _ = b.call("set_muted", map[string]any{"muted": muted}) }()
}

func (b *androidExoBackend) SetReplayGainEnabled(enabled bool) {
	b.mu.Lock()
	b.rgEnabled = enabled
	b.mu.Unlock()
}

// SetBackground pauses the 250ms progress event timer while the app is backgrounded or screen-off.
func (b *androidExoBackend) SetBackground(bg bool) {
	go func() { _ = b.call("set_background", map[string]any{"background": bg}) }()
}

func (b *androidExoBackend) Close() {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	offs := b.offs
	b.offs = nil
	b.mu.Unlock()

	for _, off := range offs {
		off()
	}
	_ = b.call("close", nil)
}

//go:build ios

package audioplayer

import (
	"errors"
	"sync"
)

// ErrNoMobileDriver is returned when Play is called on Android/iOS before a native
// ExoPlayer / AVPlayer driver has been registered via RegisterMobileDriver.
var ErrNoMobileDriver = errors.New("audioplayer: no native mobile driver registered")

var (
	mobileDriverMu sync.RWMutex
	mobileDriverFn func(cb Callbacks) Backend
)

// RegisterMobileDriver registers the platform-native playback driver factory
// (e.g. Android Media3/ExoPlayer or iOS AVPlayer) used by NewDefault on mobile builds.
func RegisterMobileDriver(fn func(cb Callbacks) Backend) {
	mobileDriverMu.Lock()
	mobileDriverFn = fn
	mobileDriverMu.Unlock()
}

// NewDefault returns the registered native mobile driver if available, otherwise a
// safe no-op MobileBackend so mobile UI builds can boot cleanly before native audio wiring.
func NewDefault(ffmpegPath string, cb Callbacks) Backend {
	_ = ffmpegPath
	mobileDriverMu.RLock()
	fn := mobileDriverFn
	mobileDriverMu.RUnlock()
	if fn != nil {
		if b := fn(cb); b != nil {
			return b
		}
	}
	return &noopMobileBackend{cb: cb}
}

type noopMobileBackend struct {
	cb      Callbacks
	mu      sync.Mutex
	volume  float64
	muted   bool
	rgOn    bool
	trackID string
}

func (m *noopMobileBackend) FFmpegAvailable() bool   { return false }
func (m *noopMobileBackend) IsPlaying() bool         { return false }
func (m *noopMobileBackend) IsPaused() bool          { return false }
func (m *noopMobileBackend) CurrentTrackID() string  { m.mu.Lock(); defer m.mu.Unlock(); return m.trackID }
func (m *noopMobileBackend) Levels() Levels          { return Levels{} }
func (m *noopMobileBackend) PositionMS() int64       { return 0 }
func (m *noopMobileBackend) Pause()                  {}
func (m *noopMobileBackend) Resume()                 {}
func (m *noopMobileBackend) Stop()                   { m.mu.Lock(); m.trackID = ""; m.mu.Unlock() }
func (m *noopMobileBackend) Seek(int64) error        { return ErrNoMobileDriver }
func (m *noopMobileBackend) SetVolume(vol float64)   { m.mu.Lock(); m.volume = vol; m.mu.Unlock() }
func (m *noopMobileBackend) SetMuted(muted bool)     { m.mu.Lock(); m.muted = muted; m.mu.Unlock() }
func (m *noopMobileBackend) SetReplayGainEnabled(b bool) { m.mu.Lock(); m.rgOn = b; m.mu.Unlock() }
func (m *noopMobileBackend) Close()                  {}
func (m *noopMobileBackend) Play(src PlaySource) error {
	m.mu.Lock()
	m.trackID = src.TrackID
	m.mu.Unlock()
	return ErrNoMobileDriver
}

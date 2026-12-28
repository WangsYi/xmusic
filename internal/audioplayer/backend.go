package audioplayer

import "time"

const (
	SampleRate      = 48000
	Channels        = 2
	BytesPerSample  = 2 // FormatSignedInt16LE
	BytesPerFrame   = Channels * BytesPerSample
	BytesPerMS      = int64(SampleRate * BytesPerFrame / 1000) // 192 bytes/ms exact
	AudioBufferSize = 80 * time.Millisecond
	MaxInterpMS     = 80
)

// PlaySource describes a single audio playback request.
// Exactly one of FilePath or StreamURL should be non-empty.
type PlaySource struct {
	TrackID      string
	FilePath     string
	StreamURL    string
	Headers      map[string]string
	StartMS      int64
	EndMS        int64
	SeekMS       int64
	ReplayGainDB float64
	TruePeakDB   *float64
}

// Callbacks receives lifecycle notifications from a playback Backend.
// Callbacks are always invoked without holding internal backend mutexes.
type Callbacks struct {
	OnEnded     func(trackID string)
	OnError     func(trackID string, err error)
	OnBuffering func(trackID string, buffering bool)
}

// Backend abstracts platform audio playback so desktop builds use ffmpeg + oto/v3
// while mobile (Android/iOS) builds can plug in native ExoPlayer / AVPlayer drivers.
type Backend interface {
	FFmpegAvailable() bool
	IsPlaying() bool
	IsPaused() bool
	CurrentTrackID() string
	Levels() Levels
	PositionMS() int64
	Play(src PlaySource) error
	Pause()
	Resume()
	Stop()
	Seek(posMS int64) error
	SetVolume(vol float64)
	SetMuted(muted bool)
	SetReplayGainEnabled(enabled bool)
	Close()
}

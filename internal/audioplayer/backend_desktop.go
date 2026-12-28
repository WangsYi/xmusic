//go:build !android && !ios

package audioplayer

var _ Backend = (*Engine)(nil)

// NewDefault returns the desktop ffmpeg + oto/v3 audio backend.
func NewDefault(ffmpegPath string, cb Callbacks) Backend {
	return New(ffmpegPath, cb)
}

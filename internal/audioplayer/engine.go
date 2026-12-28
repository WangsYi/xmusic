//go:build !android && !ios

package audioplayer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ebitengine/oto/v3"

	"xmusic/internal/pkg"
)

// Process-global singleton oto.Context (oto/v3 allows only one context per process).
var (
	otoOnce sync.Once
	otoCtx  *oto.Context
	otoErr  error
)

func getSharedOtoContext() (*oto.Context, error) {
	otoOnce.Do(func() {
		op := &oto.NewContextOptions{
			SampleRate:   SampleRate,
			ChannelCount: Channels,
			Format:       oto.FormatSignedInt16LE,
			BufferSize:   AudioBufferSize,
		}
		ctx, ready, err := oto.NewContext(op)
		if err != nil {
			otoErr = fmt.Errorf("oto.NewContext: %w", err)
			return
		}
		<-ready
		if err := ctx.Err(); err != nil {
			otoErr = fmt.Errorf("oto context error: %w", err)
			return
		}
		otoCtx = ctx
	})
	return otoCtx, otoErr
}

type session struct {
	gen         uint64
	src         PlaySource
	seekBaseMS  int64
	durMS       int64
	ctx         context.Context
	cancel      context.CancelFunc
	cmd         *exec.Cmd
	stdout      io.ReadCloser
	stderr      *syncBuffer
	meter       *meteringReader
	player      *oto.Player
	stopped     atomic.Bool
	paused      atomic.Bool
	pausedPosMS atomic.Int64
	waitDone    chan error
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.buf.Len() > 8192 {
		// Cap retained stderr diagnostics per session.
		return len(p), nil
	}
	return s.buf.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.TrimSpace(s.buf.String())
}

// Engine decodes local files or HTTP streams via ffmpeg into 48 kHz stereo s16le PCM
// and plays them through a process-wide oto/v3 context with zero CGO.
type Engine struct {
	cb          Callbacks
	ffmpegPath  string
	ffmpegAvail bool

	gen         atomic.Uint64
	playing     atomic.Bool
	paused      atomic.Bool
	activeMeter atomic.Pointer[meteringReader]

	mu        sync.Mutex
	volume    float64
	muted     bool
	rgEnabled bool
	sess      *session
	lastSrc   *PlaySource
	closed    bool

	reapWG sync.WaitGroup
}

// New constructs an Engine without eagerly creating the audio output device context.
// The singleton oto.Context is initialized lazily on the first Play call.
func New(ffmpegPath string, cb Callbacks) *Engine {
	if strings.TrimSpace(ffmpegPath) == "" {
		ffmpegPath = "ffmpeg"
	}
	resolved, err := exec.LookPath(ffmpegPath)
	avail := err == nil
	if !avail {
		resolved = ffmpegPath
	}
	return &Engine{
		cb:          cb,
		ffmpegPath:  resolved,
		ffmpegAvail: avail,
		volume:      1.0,
		rgEnabled:   true,
	}
}

func (e *Engine) FFmpegAvailable() bool {
	return e.ffmpegAvail
}

func (e *Engine) FFmpegPath() string {
	return e.ffmpegPath
}

func (e *Engine) IsPlaying() bool {
	return e.playing.Load()
}

func (e *Engine) IsPaused() bool {
	return e.paused.Load()
}

func (e *Engine) CurrentTrackID() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.sess != nil {
		return e.sess.src.TrackID
	}
	if e.lastSrc != nil {
		return e.lastSrc.TrackID
	}
	return ""
}

func (e *Engine) Levels() Levels {
	if !e.playing.Load() {
		return Levels{}
	}
	m := e.activeMeter.Load()
	if m == nil {
		return Levels{}
	}
	return m.Levels()
}

func (e *Engine) PositionMS() int64 {
	e.mu.Lock()
	sess := e.sess
	e.mu.Unlock()
	if sess == nil {
		return 0
	}
	if sess.paused.Load() {
		return sess.pausedPosMS.Load()
	}
	return e.sessionPositionMS(sess, time.Now())
}

func (e *Engine) sessionPositionMS(sess *session, now time.Time) int64 {
	var readBytes int64
	var lastPull time.Time
	if sess.meter != nil {
		readBytes = sess.meter.bytesRead.Load()
		if ns := sess.meter.lastPullNano.Load(); ns > 0 {
			lastPull = time.Unix(0, ns)
		}
	}
	var buffered int64
	if sess.player != nil {
		buffered = int64(sess.player.BufferedSize())
	}
	return PositionCalc(sess.seekBaseMS, readBytes, buffered, sess.durMS, lastPull, e.playing.Load() && !sess.paused.Load(), now)
}

func clonePlaySource(src PlaySource) PlaySource {
	cp := src
	if src.Headers != nil {
		cp.Headers = make(map[string]string, len(src.Headers))
		for k, v := range src.Headers {
			cp.Headers[k] = v
		}
	}
	if src.TruePeakDB != nil {
		tp := *src.TruePeakDB
		cp.TruePeakDB = &tp
	}
	return cp
}

// Play starts playback of src, cleanly cancelling and tearing down any previous session.
func (e *Engine) Play(src PlaySource) error {
	if src.FilePath == "" && src.StreamURL == "" {
		return errors.New("audioplayer: PlaySource requires FilePath or StreamURL")
	}
	if !e.ffmpegAvail {
		return fmt.Errorf("audioplayer: ffmpeg not found (%s)", e.ffmpegPath)
	}

	// Atomically claim a new generation and detach any prior session first.
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return errors.New("audioplayer: engine is closed")
	}
	myGen := e.gen.Add(1)
	old := e.sess
	e.sess = nil
	e.activeMeter.Store(nil)
	e.playing.Store(false)
	e.paused.Store(false)
	srcCopy := clonePlaySource(src)
	e.lastSrc = &srcCopy
	vol := e.volume
	muted := e.muted
	rgEnabled := e.rgEnabled
	e.mu.Unlock()

	if old != nil {
		e.teardownSession(old)
	}

	// Ensure singleton oto.Context is initialized lazily.
	actx, err := getSharedOtoContext()
	if err != nil {
		return err
	}

	// Bail out if another Play/Stop/Close superseded us while initializing oto.
	if e.gen.Load() != myGen {
		return nil
	}

	seekBase := srcCopy.SeekMS
	if seekBase < 0 {
		seekBase = 0
	}
	var durMS int64
	if srcCopy.EndMS > srcCopy.StartMS && srcCopy.EndMS > 0 {
		durMS = srcCopy.EndMS - srcCopy.StartMS
		if seekBase > durMS {
			seekBase = durMS
		}
	}

	sctx, cancel := context.WithCancel(context.Background())
	args := BuildFFmpegArgs(srcCopy)
	cmd := exec.CommandContext(sctx, e.ffmpegPath, args...)
	pkg.HideConsoleWindow(cmd)

	stderr := &syncBuffer{}
	cmd.Stderr = stderr

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return fmt.Errorf("audioplayer: ffmpeg stdout pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		_ = stdout.Close()
		cancel()
		return fmt.Errorf("audioplayer: start ffmpeg: %w", err)
	}

	if e.cb.OnBuffering != nil {
		e.cb.OnBuffering(srcCopy.TrackID, true)
	}

	var sess *session
	meter := newMeteringReader(stdout, func() {
		if sess != nil && !sess.stopped.Load() && e.gen.Load() == myGen && e.cb.OnBuffering != nil {
			e.cb.OnBuffering(srcCopy.TrackID, false)
		}
	})

	player := actx.NewPlayer(meter)
	player.SetVolume(ComputeEffectiveGain(vol, muted, rgEnabled, srcCopy.ReplayGainDB, srcCopy.TruePeakDB))

	sess = &session{
		gen:        myGen,
		src:        srcCopy,
		seekBaseMS: seekBase,
		durMS:      durMS,
		ctx:        sctx,
		cancel:     cancel,
		cmd:        cmd,
		stdout:     stdout,
		stderr:     stderr,
		meter:      meter,
		player:     player,
		waitDone:   make(chan error, 1),
	}

	// Reap ffmpeg asynchronously as soon as it exits.
	e.reapWG.Add(1)
	go func() {
		defer e.reapWG.Done()
		err := cmd.Wait()
		sess.waitDone <- err
		close(sess.waitDone)
	}()

	// Install session only if we are still the latest generation.
	e.mu.Lock()
	if e.closed || e.gen.Load() != myGen {
		e.mu.Unlock()
		e.teardownSession(sess)
		return nil
	}
	e.sess = sess
	e.activeMeter.Store(meter)
	e.playing.Store(true)
	e.paused.Store(false)
	e.mu.Unlock()

	meter.lastPullNano.Store(time.Now().UnixNano())
	player.Play()

	go e.monitorSession(sess)
	return nil
}

func (e *Engine) monitorSession(sess *session) {
	var cmdErr error
	cmdFinished := false

	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-sess.ctx.Done():
			return
		case err, ok := <-sess.waitDone:
			if ok {
				cmdErr = err
			}
			cmdFinished = true
		case <-ticker.C:
		}

		if sess.stopped.Load() || e.gen.Load() != sess.gen {
			return
		}
		if sess.paused.Load() {
			continue
		}

		eof := sess.meter.sawEOF.Load()
		if !eof && !cmdFinished {
			continue
		}

		// Wait until oto finishes draining any buffered samples.
		if sess.player != nil && sess.player.IsPlaying() {
			continue
		}

		// Session ended naturally or ffmpeg exited with error.
		if sess.stopped.Load() || e.gen.Load() != sess.gen {
			return
		}

		e.mu.Lock()
		if e.sess == sess && e.gen.Load() == sess.gen {
			e.sess = nil
			e.activeMeter.Store(nil)
			e.playing.Store(false)
			e.paused.Store(false)
		}
		e.mu.Unlock()

		sess.stopped.Store(true)
		sess.cancel()
		if sess.player != nil {
			_ = sess.player.Close()
		}
		if sess.stdout != nil {
			_ = sess.stdout.Close()
		}

		trackID := sess.src.TrackID
		if !cmdFinished {
			select {
			case err, ok := <-sess.waitDone:
				if ok {
					cmdErr = err
				}
			case <-time.After(2 * time.Second):
			}
		}

		if e.gen.Load() != sess.gen {
			return
		}
		if cmdErr != nil && !errors.Is(sess.ctx.Err(), context.Canceled) {
			msg := sess.stderr.String()
			var err error
			if msg != "" {
				err = fmt.Errorf("ffmpeg: %s: %w", msg, cmdErr)
			} else {
				err = fmt.Errorf("ffmpeg: %w", cmdErr)
			}
			if e.cb.OnError != nil {
				e.cb.OnError(trackID, err)
			}
			return
		}
		if e.cb.OnEnded != nil {
			e.cb.OnEnded(trackID)
		}
		return
	}
}

// teardownSession safely halts oto reading before killing ffmpeg, then waits asynchronously.
func (e *Engine) teardownSession(sess *session) {
	if sess == nil || !sess.stopped.CompareAndSwap(false, true) {
		return
	}
	sess.cancel()
	if sess.player != nil {
		sess.player.PauseAndStopReading()
		_ = sess.player.Close()
	}
	if sess.cmd != nil && sess.cmd.Process != nil {
		_ = sess.cmd.Process.Kill()
	}
	if sess.stdout != nil {
		_ = sess.stdout.Close()
	}
	if sess.waitDone == nil && sess.cmd != nil {
		e.reapWG.Add(1)
		go func() {
			defer e.reapWG.Done()
			_ = sess.cmd.Wait()
		}()
	}
}

func (e *Engine) Pause() {
	e.mu.Lock()
	sess := e.sess
	if sess == nil || sess.paused.Load() {
		e.mu.Unlock()
		return
	}
	pos := e.sessionPositionMS(sess, time.Now())
	sess.pausedPosMS.Store(pos)
	sess.paused.Store(true)
	e.paused.Store(true)
	e.playing.Store(false)
	player := sess.player
	e.mu.Unlock()

	if player != nil {
		player.Pause()
	}
}

func (e *Engine) Resume() {
	e.mu.Lock()
	sess := e.sess
	if sess == nil || !sess.paused.Load() {
		e.mu.Unlock()
		return
	}
	if sess.meter != nil {
		sess.meter.lastPullNano.Store(time.Now().UnixNano())
	}
	sess.paused.Store(false)
	e.paused.Store(false)
	e.playing.Store(true)
	player := sess.player
	e.mu.Unlock()

	if player != nil {
		player.Play()
	}
}

func (e *Engine) Stop() {
	e.mu.Lock()
	e.gen.Add(1)
	old := e.sess
	e.sess = nil
	e.activeMeter.Store(nil)
	e.playing.Store(false)
	e.paused.Store(false)
	e.mu.Unlock()

	if old != nil {
		e.teardownSession(old)
	}
}

func (e *Engine) Seek(posMS int64) error {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return errors.New("audioplayer: engine is closed")
	}
	var base *PlaySource
	if e.sess != nil {
		cp := clonePlaySource(e.sess.src)
		base = &cp
	} else if e.lastSrc != nil {
		cp := clonePlaySource(*e.lastSrc)
		base = &cp
	}
	e.mu.Unlock()

	if base == nil {
		return errors.New("audioplayer: no active track to seek")
	}
	if posMS < 0 {
		posMS = 0
	}
	if base.EndMS > base.StartMS && base.EndMS > 0 {
		dur := base.EndMS - base.StartMS
		if posMS > dur {
			posMS = dur
		}
	}
	base.SeekMS = posMS
	return e.Play(*base)
}

func (e *Engine) SetVolume(vol float64) {
	if vol < 0 {
		vol = 0
	}
	if vol > 1 {
		vol = 1
	}
	e.mu.Lock()
	e.volume = vol
	player, gain := e.currentPlayerAndGainLocked()
	e.mu.Unlock()

	if player != nil {
		player.SetVolume(gain)
	}
}

func (e *Engine) SetMuted(muted bool) {
	e.mu.Lock()
	e.muted = muted
	player, gain := e.currentPlayerAndGainLocked()
	e.mu.Unlock()

	if player != nil {
		player.SetVolume(gain)
	}
}

func (e *Engine) SetReplayGainEnabled(enabled bool) {
	e.mu.Lock()
	e.rgEnabled = enabled
	player, gain := e.currentPlayerAndGainLocked()
	e.mu.Unlock()

	if player != nil {
		player.SetVolume(gain)
	}
}

func (e *Engine) currentPlayerAndGainLocked() (*oto.Player, float64) {
	if e.sess == nil || e.sess.player == nil {
		return nil, 0
	}
	gain := ComputeEffectiveGain(e.volume, e.muted, e.rgEnabled, e.sess.src.ReplayGainDB, e.sess.src.TruePeakDB)
	return e.sess.player, gain
}

// Close stops playback, terminates any running ffmpeg process, and waits for process reaping.
func (e *Engine) Close() {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.closed = true
	e.gen.Add(1)
	old := e.sess
	e.sess = nil
	e.activeMeter.Store(nil)
	e.playing.Store(false)
	e.paused.Store(false)
	e.mu.Unlock()

	if old != nil {
		e.teardownSession(old)
	}
	e.reapWG.Wait()
}

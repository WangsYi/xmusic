//go:build !android && !ios

package audioplayer

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"xmusic/internal/pkg"
)

func synthSinePCM(freqHz, amp float64, durationMS int) []byte {
	totalFrames := SampleRate * durationMS / 1000
	buf := make([]byte, totalFrames*BytesPerFrame)
	for i := 0; i < totalFrames; i++ {
		t := float64(i) / float64(SampleRate)
		s := int16(math.Max(-32767, math.Min(32767, amp*32767.0*math.Sin(2*math.Pi*freqHz*t))))
		u := uint16(s)
		binary.LittleEndian.PutUint16(buf[i*4:i*4+2], u)
		binary.LittleEndian.PutUint16(buf[i*4+2:i*4+4], u)
	}
	return buf
}

func TestMeteringReaderRMSAndBands(t *testing.T) {
	// Bass tone (100 Hz) should dominate bass band.
	bassPCM := synthSinePCM(100, 0.5, 250)
	var firstCalled atomic.Int32
	mBass := newMeteringReader(bytes.NewReader(bassPCM), func() { firstCalled.Add(1) })
	out := make([]byte, 4096)
	for {
		_, err := mBass.Read(out)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("read bass pcm: %v", err)
		}
	}
	if firstCalled.Load() != 1 {
		t.Fatalf("expected onFirstData once, got %d", firstCalled.Load())
	}
	if mBass.bytesRead.Load() != int64(len(bassPCM)) {
		t.Fatalf("bytesRead mismatch: got %d want %d", mBass.bytesRead.Load(), len(bassPCM))
	}
	lvBass := mBass.Levels()
	if lvBass.RMS < 0.25 || lvBass.Peak < 0.45 {
		t.Fatalf("unexpected bass levels: %+v", lvBass)
	}
	if lvBass.Bass <= lvBass.High {
		t.Fatalf("expected bass > high for 100Hz tone, got %+v", lvBass)
	}

	// Mid tone (1000 Hz) should dominate mid band.
	midPCM := synthSinePCM(1000, 0.5, 250)
	mMid := newMeteringReader(bytes.NewReader(midPCM), nil)
	if _, err := io.ReadAll(mMid); err != nil {
		t.Fatalf("read mid pcm: %v", err)
	}
	lvMid := mMid.Levels()
	if lvMid.Mid <= lvMid.Bass || lvMid.Mid <= lvMid.High {
		t.Fatalf("expected mid dominant for 1kHz tone, got %+v", lvMid)
	}

	// High tone (8000 Hz) should dominate high band, and test odd-byte chunk reads!
	highPCM := synthSinePCM(8000, 0.5, 250)
	mHigh := newMeteringReader(bytes.NewReader(highPCM), nil)
	odd := make([]byte, 1023)
	for {
		_, err := mHigh.Read(odd)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("odd read high pcm: %v", err)
		}
	}
	lvHigh := mHigh.Levels()
	if lvHigh.High <= lvHigh.Bass || lvHigh.High <= lvHigh.Mid {
		t.Fatalf("expected high dominant for 8kHz tone, got %+v", lvHigh)
	}
	if !mHigh.sawEOF.Load() {
		t.Fatalf("expected sawEOF=true")
	}
}

func TestPositionBytesPerMS192(t *testing.T) {
	if BytesPerMS != 192 {
		t.Fatalf("expected BytesPerMS=192, got %d", BytesPerMS)
	}
	now := time.Now()
	// 1 second played = 192,000 bytes; buffered = 19,200 bytes (100ms) -> 900ms heard.
	pos := PositionCalc(5000, 192000, 19200, 10000, now, false, now)
	if pos != 5900 {
		t.Fatalf("expected 5900ms, got %d", pos)
	}
	// Smooth interpolation capped at 80ms while playing.
	posInterp := PositionCalc(0, 192000, 0, 10000, now.Add(-200*time.Millisecond), true, now)
	if posInterp != 1080 {
		t.Fatalf("expected capped interp 1080ms, got %d", posInterp)
	}
	// Clamped to duration.
	posClamp := PositionCalc(9500, 192000, 0, 10000, now, true, now)
	if posClamp != 10000 {
		t.Fatalf("expected clamped 10000ms, got %d", posClamp)
	}
	// Negative heardBytes clamped to 0.
	posZero := PositionCalc(1000, 1000, 5000, 10000, now, false, now)
	if posZero != 1000 {
		t.Fatalf("expected 1000ms when buffered > readBytes, got %d", posZero)
	}
}

func TestReplayGainAndTruePeakClamping(t *testing.T) {
	f64 := func(v float64) *float64 { return &v }

	if g := ComputeEffectiveGain(0.8, true, true, 0, nil); g != 0 {
		t.Fatalf("muted should be 0, got %f", g)
	}
	if g := ComputeEffectiveGain(0.5, false, false, 6, f64(-1.0)); math.Abs(g-0.5) > 1e-6 {
		t.Fatalf("rg disabled should return user vol 0.5, got %f", g)
	}
	// +6 dB RG with TruePeak -2.0 dBFS -> ceiling is +1.9 dB.
	want := math.Pow(10, 1.9/20.0)
	got := ComputeEffectiveGain(1.0, false, true, 6.0, f64(-2.0))
	if math.Abs(got-want) > 1e-5 {
		t.Fatalf("true-peak ceiling mismatch: got %f want %f", got, want)
	}
	// -6 dB RG with TruePeak -1.0 dBFS -> ceiling is +0.9 dB, so -6 dB stands.
	wantLow := 0.5 * math.Pow(10, -6.0/20.0)
	gotLow := ComputeEffectiveGain(0.5, false, true, -6.0, f64(-1.0))
	if math.Abs(gotLow-wantLow) > 1e-5 {
		t.Fatalf("negative rg mismatch: got %f want %f", gotLow, wantLow)
	}
}

func TestFormatFFmpegHeadersAndBuildArgs(t *testing.T) {
	merged := FormatFFmpegHeaders(map[string]string{
		"User-Agent": "XMusic/1.0\r\nInjected: bad",
		"Referer":    "https://origin.example.com/",
		"Empty":      "   ",
	})
	if strings.Count(merged, "\r\n") != 2 {
		t.Fatalf("expected 2 CRLF header lines, got %q", merged)
	}
	if !strings.HasPrefix(merged, "Referer: https://origin.example.com/\r\nUser-Agent: ") {
		t.Fatalf("unexpected header order/content: %q", merged)
	}

	args := BuildFFmpegArgs(PlaySource{
		StreamURL: "https://example.com/audio.m4s",
		Headers: map[string]string{
			"User-Agent": "UA",
			"Referer":    "https://origin.example.com/",
		},
		StartMS: 10000,
		EndMS:   40000,
		SeekMS:  5000,
	})
	headerFlags := 0
	for i, a := range args {
		if a == "-headers" {
			headerFlags++
			if i+1 >= len(args) || !strings.Contains(args[i+1], "Referer: ") || !strings.Contains(args[i+1], "User-Agent: ") {
				t.Fatalf("merged -headers missing keys: %v", args)
			}
		}
	}
	if headerFlags != 1 {
		t.Fatalf("expected exactly 1 -headers flag, got %d in %v", headerFlags, args)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"-nostdin", "-reconnect 1", "-reconnect_streamed 1", "-reconnect_delay_max 2", "-ss 15.000", "-to 40.000", "-f s16le -ac 2 -ar 48000 pipe:1"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in args: %s", want, joined)
		}
	}
}

func TestFFmpegPipeDecodeAndRapidGenerationCancel(t *testing.T) {
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not available on PATH")
	}

	// Generate a 2-second 440Hz WAV file in temp dir.
	wavPath := filepath.Join(t.TempDir(), "tone.wav")
	genCtx, genCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer genCancel()
	genCmd := exec.CommandContext(genCtx, ffmpegPath,
		"-y", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=2",
		"-ar", "48000", "-ac", "2", wavPath,
	)
	pkg.HideConsoleWindow(genCmd)
	if out, err := genCmd.CombinedOutput(); err != nil {
		t.Fatalf("generate test wav failed: %v: %s", err, string(out))
	}

	// 1. Direct decode pipe check for a 500ms virtual slice [500ms..1000ms].
	sliceArgs := BuildFFmpegArgs(PlaySource{
		FilePath: wavPath,
		StartMS:  500,
		EndMS:    1000,
	})
	decCmd := exec.CommandContext(genCtx, ffmpegPath, sliceArgs...)
	pkg.HideConsoleWindow(decCmd)
	raw, err := decCmd.Output()
	if err != nil {
		t.Fatalf("ffmpeg slice decode failed: %v", err)
	}
	wantBytes := int(500 * BytesPerMS) // 96,000 bytes
	if math.Abs(float64(len(raw)-wantBytes)) > float64(4*BytesPerMS) {
		t.Fatalf("slice PCM byte count mismatch: got %d want ~%d", len(raw), wantBytes)
	}
	meter := newMeteringReader(bytes.NewReader(raw), nil)
	if _, err := io.ReadAll(meter); err != nil {
		t.Fatalf("meter read slice pcm: %v", err)
	}
	lv := meter.Levels()
	if lv.RMS < 0.05 || lv.Peak < 0.08 {
		t.Fatalf("expected non-silent decoded sine levels, got %+v", lv)
	}

	// 2. Engine rapid Play / Seek / Stop generation cancellation + clean Close (zero leaked procs).
	var endedCount atomic.Int32
	eng := New(ffmpegPath, Callbacks{
		OnEnded: func(trackID string) { endedCount.Add(1) },
	})
	eng.SetMuted(true)
	if !eng.FFmpegAvailable() {
		t.Fatalf("expected FFmpegAvailable=true")
	}
	if _, err := os.Stat(eng.FFmpegPath()); err != nil {
		t.Fatalf("expected valid FFmpegPath, got %q: %v", eng.FFmpegPath(), err)
	}

	for i := 0; i < 6; i++ {
		if err := eng.Play(PlaySource{
			TrackID:  "track-" + string(rune('a'+i)),
			FilePath: wavPath,
			StartMS:  0,
			EndMS:    1500,
			SeekMS:   int64(i * 100),
		}); err != nil {
			t.Fatalf("Play iteration %d failed: %v", i, err)
		}
		time.Sleep(25 * time.Millisecond)
	}
	eng.Pause()
	if !eng.IsPaused() || eng.IsPlaying() {
		t.Fatalf("expected paused state after Pause()")
	}
	eng.Resume()
	if eng.IsPaused() || !eng.IsPlaying() {
		t.Fatalf("expected playing state after Resume()")
	}
	if err := eng.Seek(400); err != nil {
		t.Fatalf("Seek failed: %v", err)
	}
	time.Sleep(40 * time.Millisecond)
	if got := eng.CurrentTrackID(); got != "track-f" {
		t.Fatalf("expected CurrentTrackID=track-f, got %q", got)
	}
	if pos := eng.PositionMS(); pos < 400 {
		t.Fatalf("expected PositionMS >= 400 after Seek(400), got %d", pos)
	}
	eng.Stop()
	if eng.IsPlaying() || eng.IsPaused() {
		t.Fatalf("expected stopped state after Stop()")
	}
	eng.Close()
	if endedCount.Load() != 0 {
		t.Fatalf("expected 0 stale OnEnded callbacks after rapid cancel, got %d", endedCount.Load())
	}
}

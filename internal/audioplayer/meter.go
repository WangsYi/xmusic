package audioplayer

import (
	"encoding/binary"
	"io"
	"math"
	"sync/atomic"
	"time"
)

// Levels holds normalized [0..1] amplitude and 3-band energy measurements
// extracted lock-free from decoded 48 kHz stereo s16le PCM.
type Levels struct {
	RMS  float32
	Peak float32
	Bass float32
	Mid  float32
	High float32
}

// 1-pole low-pass filter coefficients for 48 kHz sample rate:
//   alpha = 1 - exp(-2 * pi * fc / fs)
const (
	// fc = 200 Hz
	alphaBass = 0.0258405
	// fc = 2000 Hz
	alphaMid = 0.2301839

	invInt16 = 1.0 / 32768.0
	// Decay factor applied per Read callback when signal falls below previous level.
	// At ~20-40ms callbacks, 0.82 gives smooth visual falloff without lagging peaks.
	envDecay = 0.82
)

// meteringReader wraps an s16le 48kHz stereo PCM stream and computes RMS, Peak,
// and 3-band (bass/mid/high) crossover energy inline with zero allocations.
// It also tracks exact byte count and pull timestamps for drift-free lyric sync.
type meteringReader struct {
	r io.Reader

	// Frame leftover buffer handles arbitrary odd-byte Read slice lengths.
	leftover [BytesPerFrame]byte
	rem      int

	// 1-pole LP state (only mutated by the single audio pull goroutine).
	lpBass float64
	lpMid  float64

	// Atomic outputs safe for lock-free 60fps UI polling.
	rmsBits  atomic.Uint32
	peakBits atomic.Uint32
	bassBits atomic.Uint32
	midBits  atomic.Uint32
	highBits atomic.Uint32

	bytesRead    atomic.Int64
	lastPullNano atomic.Int64
	sawData      atomic.Bool
	sawEOF       atomic.Bool

	onFirstData func()
}

func newMeteringReader(r io.Reader, onFirstData func()) *meteringReader {
	return &meteringReader{
		r:           r,
		onFirstData: onFirstData,
	}
}

func (m *meteringReader) Read(p []byte) (int, error) {
	n, err := m.r.Read(p)
	if n > 0 {
		m.bytesRead.Add(int64(n))
		m.lastPullNano.Store(time.Now().UnixNano())
		if m.sawData.CompareAndSwap(false, true) && m.onFirstData != nil {
			m.onFirstData()
		}
		m.processPCM(p[:n])
	}
	if err == io.EOF {
		m.sawEOF.Store(true)
	}
	return n, err
}

func (m *meteringReader) processPCM(data []byte) {
	var (
		sumSq     float64
		sumBassSq float64
		sumMidSq  float64
		sumHighSq float64
		peak      float64
		frames    int
	)

	lpBass := m.lpBass
	lpMid := m.lpMid

	accumulateFrame := func(frame []byte) {
		l := float64(int16(binary.LittleEndian.Uint16(frame[0:2]))) * invInt16
		r := float64(int16(binary.LittleEndian.Uint16(frame[2:4]))) * invInt16
		if al := math.Abs(l); al > peak {
			peak = al
		}
		if ar := math.Abs(r); ar > peak {
			peak = ar
		}
		mono := 0.5 * (l + r)
		sumSq += mono * mono

		lpBass += alphaBass * (mono - lpBass)
		lpMid += alphaMid * (mono - lpMid)

		bass := lpBass
		mid := lpMid - lpBass
		high := mono - lpMid

		sumBassSq += bass * bass
		sumMidSq += mid * mid
		sumHighSq += high * high
		frames++
	}

	idx := 0
	if m.rem > 0 {
		need := BytesPerFrame - m.rem
		if len(data) < need {
			copy(m.leftover[m.rem:], data)
			m.rem += len(data)
			return
		}
		copy(m.leftover[m.rem:], data[:need])
		accumulateFrame(m.leftover[:])
		m.rem = 0
		idx = need
	}

	for idx+BytesPerFrame <= len(data) {
		accumulateFrame(data[idx : idx+BytesPerFrame])
		idx += BytesPerFrame
	}

	if idx < len(data) {
		copy(m.leftover[:], data[idx:])
		m.rem = len(data) - idx
	}

	m.lpBass = lpBass
	m.lpMid = lpMid

	if frames == 0 {
		return
	}

	invN := 1.0 / float64(frames)
	rms := math.Sqrt(sumSq * invN)
	bass := math.Sqrt(sumBassSq * invN)
	mid := math.Sqrt(sumMidSq * invN)
	high := math.Sqrt(sumHighSq * invN)

	updateEnv(&m.rmsBits, clamp01f32(rms))
	updateEnv(&m.peakBits, clamp01f32(peak))
	updateEnv(&m.bassBits, clamp01f32(bass))
	updateEnv(&m.midBits, clamp01f32(mid))
	updateEnv(&m.highBits, clamp01f32(high))
}

func updateEnv(dst *atomic.Uint32, val float32) {
	prev := math.Float32frombits(dst.Load())
	if val >= prev {
		dst.Store(math.Float32bits(val))
		return
	}
	next := prev * envDecay
	if val > next {
		next = val
	}
	if next < 1e-4 {
		next = 0
	}
	dst.Store(math.Float32bits(next))
}

func clamp01f32(v float64) float32 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 1
	}
	return float32(v)
}

func (m *meteringReader) Levels() Levels {
	if m == nil {
		return Levels{}
	}
	return Levels{
		RMS:  math.Float32frombits(m.rmsBits.Load()),
		Peak: math.Float32frombits(m.peakBits.Load()),
		Bass: math.Float32frombits(m.bassBits.Load()),
		Mid:  math.Float32frombits(m.midBits.Load()),
		High: math.Float32frombits(m.highBits.Load()),
	}
}

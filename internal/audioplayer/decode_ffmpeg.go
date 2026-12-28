//go:build !android && !ios

package audioplayer

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// FormatFFmpegHeaders merges HTTP headers into a single CRLF-delimited string
// suitable for ffmpeg's -headers option. Passing multiple -headers flags causes
// ffmpeg to silently ignore all but the last one.
func FormatFFmpegHeaders(headers map[string]string) string {
	if len(headers) == 0 {
		return ""
	}
	keys := make([]string, 0, len(headers))
	for k := range headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		kk := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(k, "\r", ""), "\n", ""))
		vv := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(headers[k], "\r", ""), "\n", ""))
		if kk == "" || vv == "" {
			continue
		}
		b.WriteString(kk)
		b.WriteString(": ")
		b.WriteString(vv)
		b.WriteString("\r\n")
	}
	return b.String()
}

// BuildFFmpegArgs constructs the ffmpeg command line to decode a PlaySource
// directly to 48 kHz stereo s16le PCM on stdout.
func BuildFFmpegArgs(src PlaySource) []string {
	args := []string{"-nostdin", "-hide_banner", "-loglevel", "error"}

	input := src.FilePath
	isRemote := false
	if input == "" {
		input = src.StreamURL
		lower := strings.ToLower(input)
		isRemote = strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
	}

	if isRemote {
		args = append(args,
			"-reconnect", "1",
			"-reconnect_streamed", "1",
			"-reconnect_delay_max", "2",
		)
		if merged := FormatFFmpegHeaders(src.Headers); merged != "" {
			args = append(args, "-headers", merged)
		}
	}

	seekMS := src.SeekMS
	if seekMS < 0 {
		seekMS = 0
	}

	if src.EndMS > src.StartMS && src.EndMS > 0 {
		absStart := src.StartMS + seekMS
		if absStart > src.EndMS {
			absStart = src.EndMS
		}
		if absStart > 0 {
			args = append(args, "-ss", formatSeconds(absStart))
		}
		args = append(args, "-to", formatSeconds(src.EndMS))
	} else {
		absStart := src.StartMS + seekMS
		if absStart > 0 {
			args = append(args, "-ss", formatSeconds(absStart))
		}
		if src.EndMS > 0 {
			args = append(args, "-to", formatSeconds(src.EndMS))
		}
	}

	args = append(args,
		"-i", input,
		"-vn",
		"-f", "s16le",
		"-ac", "2",
		"-ar", "48000",
		"pipe:1",
	)
	return args
}

func formatSeconds(ms int64) string {
	return fmt.Sprintf("%.3f", float64(ms)/1000.0)
}

// ComputeEffectiveGain combines user volume, mute state, and ReplayGain with an
// optional TruePeak ceiling (-0.1 dBFS headroom) to prevent digital clipping.
func ComputeEffectiveGain(userVol float64, muted bool, rgEnabled bool, rgDB float64, truePeakDB *float64) float64 {
	if muted || userVol <= 0 {
		return 0
	}
	if userVol > 1 {
		userVol = 1
	}
	if !rgEnabled {
		return userVol
	}
	effDB := rgDB
	if truePeakDB != nil {
		ceiling := -*truePeakDB - 0.1
		if effDB > ceiling {
			effDB = ceiling
		}
	}
	gain := userVol * math.Pow(10, effDB/20.0)
	if gain < 0 || math.IsNaN(gain) || math.IsInf(gain, 0) {
		return 0
	}
	return gain
}

// PositionCalc computes the exact playback position in milliseconds using
// integer bytesPerMS=192 arithmetic plus bounded smooth interpolation.
func PositionCalc(seekBaseMS, readBytes, bufferedBytes, durMS int64, lastPull time.Time, playing bool, now time.Time) int64 {
	heardBytes := readBytes - bufferedBytes
	if heardBytes < 0 {
		heardBytes = 0
	}
	posMS := seekBaseMS + heardBytes/BytesPerMS
	if playing && !lastPull.IsZero() {
		delta := now.Sub(lastPull).Milliseconds()
		if delta > 0 {
			if delta > MaxInterpMS {
				delta = MaxInterpMS
			}
			posMS += delta
		}
	}
	if posMS < 0 {
		posMS = 0
	}
	if durMS > 0 && posMS > durMS {
		posMS = durMS
	}
	return posMS
}

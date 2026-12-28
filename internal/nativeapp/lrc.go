package nativeapp

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var (
	lrcTimeTagRe = regexp.MustCompile(`\[(\d{1,3}):(\d{1,2})(?:[.:](\d{1,3}))?\]`)
	lrcOffsetRe  = regexp.MustCompile(`(?i)\[offset:\s*([+-]?\d+)\s*\]`)
	lrcMetaRe    = regexp.MustCompile(`(?i)^\[(ti|ar|al|by|re|ve|length|id|hash|sign|qq|total):`)
)

// ParseLRC parses LRC content plus optional translation and romaji LRC strings.
// It supports multi-timestamp lines (e.g. "[00:12.34][01:23.45]Chorus"),
// "[offset:+/-ms]", CRLF/LF newlines, and plain text fallback when no timestamps exist.
func ParseLRC(content, translation, romaji string) (lines []LyricLine, offsetMS int) {
	mainLines, mainOffset := parseSingleLRC(content)
	if len(mainLines) == 0 {
		return nil, mainOffset
	}
	if strings.TrimSpace(translation) != "" {
		transLines, _ := parseSingleLRC(translation)
		if len(transLines) > 0 {
			mergeLyricOverlay(mainLines, transLines, func(dst *LyricLine, text string) {
				dst.Trans = text
			})
		}
	}
	if strings.TrimSpace(romaji) != "" {
		romLines, _ := parseSingleLRC(romaji)
		if len(romLines) > 0 {
			mergeLyricOverlay(mainLines, romLines, func(dst *LyricLine, text string) {
				dst.Romaji = text
			})
		}
	}
	return mainLines, mainOffset
}

func parseSingleLRC(raw string) ([]LyricLine, int) {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.ReplaceAll(raw, "\r", "\n")
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, 0
	}

	offsetMS := 0
	var out []LyricLine
	rawLines := strings.Split(raw, "\n")

	for _, line := range rawLines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if m := lrcOffsetRe.FindStringSubmatch(trimmed); m != nil {
			if v, err := strconv.Atoi(m[1]); err == nil {
				offsetMS = v
			}
			continue
		}
		if lrcMetaRe.MatchString(trimmed) {
			continue
		}
		matches := lrcTimeTagRe.FindAllStringSubmatchIndex(trimmed, -1)
		if len(matches) == 0 {
			continue
		}
		// Extract lyric text after the last timestamp tag.
		lastEnd := matches[len(matches)-1][1]
		text := strings.TrimSpace(trimmed[lastEnd:])
		// Skip completely empty spacer lines unless they are trailing interludes?
		// Actually drop pure blanks only when text is empty and no prior lines exist.
		if text == "" {
			continue
		}
		for _, idx := range matches {
			minStr := trimmed[idx[2]:idx[3]]
			secStr := trimmed[idx[4]:idx[5]]
			minVal, err1 := strconv.Atoi(minStr)
			secVal, err2 := strconv.Atoi(secStr)
			if err1 != nil || err2 != nil {
				continue
			}
			fracMS := 0
			if idx[6] >= 0 && idx[7] >= 0 {
				fracStr := trimmed[idx[6]:idx[7]]
				switch len(fracStr) {
				case 1:
					if v, err := strconv.Atoi(fracStr); err == nil {
						fracMS = v * 100
					}
				case 2:
					if v, err := strconv.Atoi(fracStr); err == nil {
						fracMS = v * 10
					}
				default:
					if v, err := strconv.Atoi(fracStr[:3]); err == nil {
						fracMS = v
					}
				}
			}
			ts := int64(minVal)*60000 + int64(secVal)*1000 + int64(fracMS)
			out = append(out, LyricLine{
				TimeMS: ts,
				Text:   text,
			})
		}
	}

	sort.SliceStable(out, func(i, j int) bool {
		return out[i].TimeMS < out[j].TimeMS
	})
	return out, offsetMS
}

// mergeLyricOverlay aligns translation/romaji lines to main lines by nearest timestamp within 600ms.
func mergeLyricOverlay(mainLines, overlay []LyricLine, assign func(*LyricLine, string)) {
	const toleranceMS = int64(600)
	j := 0
	for i := range mainLines {
		t := mainLines[i].TimeMS
		for j < len(overlay) && overlay[j].TimeMS < t-toleranceMS {
			j++
		}
		best := -1
		bestDiff := toleranceMS + 1
		for k := j; k < len(overlay) && overlay[k].TimeMS <= t+toleranceMS; k++ {
			diff := overlay[k].TimeMS - t
			if diff < 0 {
				diff = -diff
			}
			if diff < bestDiff {
				bestDiff = diff
				best = k
			}
		}
		if best >= 0 && overlay[best].Text != "" && overlay[best].Text != "//" {
			assign(&mainLines[i], overlay[best].Text)
		}
	}
}

// FindActiveLyric uses binary search to return the active line index and smooth
// normalized progress [0, 1] through that line, accounting for offsetMS (positive
// offsetMS advances lyrics earlier; negative delays them).
func FindActiveLyric(lines []LyricLine, posMS int64, offsetMS int, durationMS int64) (idx int, progress float64) {
	if len(lines) == 0 {
		return -1, 0
	}
	eff := posMS + int64(offsetMS)
	if eff < lines[0].TimeMS {
		return -1, 0
	}

	// Find first line with TimeMS > eff, then step back by 1.
	n := sort.Search(len(lines), func(i int) bool {
		return lines[i].TimeMS > eff
	})
	idx = n - 1
	if idx < 0 {
		return -1, 0
	}

	start := lines[idx].TimeMS
	var end int64
	if idx+1 < len(lines) {
		end = lines[idx+1].TimeMS
	} else if durationMS > start {
		end = durationMS
	} else {
		end = start + 5000
	}
	span := end - start
	if span <= 0 {
		return idx, 1
	}
	p := float64(eff-start) / float64(span)
	if p < 0 {
		p = 0
	} else if p > 1 {
		p = 1
	}
	return idx, p
}

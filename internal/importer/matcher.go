package importer

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"unicode/utf8"

	"xmusic/internal/source"
)

var (
	stripParensRe = regexp.MustCompile(`[\(（【\[].*?[\)）】\]]`)
	stripPunctRe  = regexp.MustCompile(`[^\p{L}\p{N}]+`)

	positiveKeywords = []string{"官方", "official", "mv", "原版", "hi-res", "hires", "无损", "flac", "母带", "纯享", "正版"}
	negativeKeywords = []string{"鬼畜", "伴奏", "消音", "8d", "慢放", "倍速", "翻唱", "remix", "教学", "教程", "reaction", "10小时", "循环", "dj版", "dj "}
)

// ScoreCandidate implements the 5-factor matching score (0–100):
// Title similarity (35%) + Artist match (20%) + Duration closeness (20%) +
// Version preference (15%) + Popularity/quality (10%).
func ScoreCandidate(raw ParsedTrack, cand source.SearchItem) (float64, string) {
	sTitle := titleSimilarity(raw.Title, cand.Title)
	sArtist := artistMatch(raw.Artist, cand.Title, cand.Author)
	sDur := durationCloseness(raw.DurationMS, cand.DurationMS)
	sVer := versionPreference(raw.Title, cand.Title)
	sPop := popularityScore(cand.PlayCount)

	total := 35.0*sTitle + 20.0*sArtist + 20.0*sDur + 15.0*sVer + 10.0*sPop
	total = math.Round(total*10) / 10
	detail := fmt.Sprintf("标题%.0f/歌手%.0f/时长%.0f/版本%.0f/热度%.0f",
		35*sTitle, 20*sArtist, 20*sDur, 15*sVer, 10*sPop)
	return total, detail
}

func ClassifyScore(score float64) string {
	switch {
	case score >= 80:
		return "auto_matched"
	case score >= 55:
		return "review"
	default:
		return "unmatched"
	}
}

func normalizeText(s string) string {
	s = strings.ToLower(s)
	s = stripParensRe.ReplaceAllString(s, " ")
	s = stripPunctRe.ReplaceAllString(s, " ")
	return strings.TrimSpace(strings.Join(strings.Fields(s), " "))
}

func titleSimilarity(rawTitle, candTitle string) float64 {
	a := normalizeText(rawTitle)
	b := normalizeText(candTitle)
	if a == "" || b == "" {
		return 0
	}
	if a == b {
		return 1.0
	}
	// Strong boost when normalized title is contained verbatim inside candidate title
	// (common on Bilibili: "周杰伦 - 晴天 官方MV 4K修复").
	if strings.Contains(b, a) {
		lenRatio := float64(utf8.RuneCountInString(a)) / float64(utf8.RuneCountInString(b))
		return 0.85 + 0.15*lenRatio
	}
	return 1.0 - float64(levenshtein([]rune(a), []rune(b)))/float64(maxInt(utf8.RuneCountInString(a), utf8.RuneCountInString(b)))
}

func artistMatch(rawArtist, candTitle, candAuthor string) float64 {
	if strings.TrimSpace(rawArtist) == "" {
		return 0.7 // neutral when importer lacks artist info
	}
	hay := strings.ToLower(candTitle + " " + candAuthor)
	parts := strings.FieldsFunc(rawArtist, func(r rune) bool {
		return r == '/' || r == ',' || r == ';' || r == '&'
	})
	if len(parts) == 0 {
		return 0.5
	}
	hits := 0
	for _, p := range parts {
		p = strings.ToLower(strings.TrimSpace(p))
		if p != "" && strings.Contains(hay, p) {
			hits++
		}
	}
	if hits == 0 {
		return 0
	}
	return float64(hits) / float64(len(parts))
}

func durationCloseness(rawMS, candMS int64) float64 {
	if rawMS <= 0 || candMS <= 0 {
		return 0.65 // neutral when duration unknown
	}
	diffSec := math.Abs(float64(rawMS-candMS)) / 1000.0
	switch {
	case diffSec <= 3:
		return 1.0
	case diffSec <= 10:
		return 0.7
	case diffSec <= 30:
		return 0.3
	default:
		return 0.0
	}
}

func versionPreference(rawTitle, candTitle string) float64 {
	rLow := strings.ToLower(rawTitle)
	cLow := strings.ToLower(candTitle)
	score := 0.5
	for _, kw := range positiveKeywords {
		if strings.Contains(cLow, kw) {
			score += 0.25
			break
		}
	}
	for _, kw := range negativeKeywords {
		if strings.Contains(cLow, kw) && !strings.Contains(rLow, kw) {
			score -= 0.5
			break
		}
	}
	if score < 0 {
		return 0
	}
	if score > 1 {
		return 1
	}
	return score
}

func popularityScore(plays int64) float64 {
	if plays <= 0 {
		return 0.5
	}
	v := math.Log10(float64(plays)) / 6.5 // 3M+ plays -> ~1.0
	if v > 1 {
		return 1
	}
	if v < 0.2 {
		return 0.2
	}
	return v
}

func levenshtein(a, b []rune) int {
	if len(a) == 0 {
		return len(b)
	}
	if len(b) == 0 {
		return len(a)
	}
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = minInt(cur[j-1]+1, minInt(prev[j]+1, prev[j-1]+cost))
		}
		prev = cur
	}
	return prev[len(b)]
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

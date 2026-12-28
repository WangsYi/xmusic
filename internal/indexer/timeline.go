package indexer

import (
	"regexp"
	"sort"
	"strconv"
	"strings"

	"xmusic/internal/domain"
	"xmusic/internal/source"
)

var (
	// Matches range like 00:00-03:45 or 01:02:03 ~ 01:05:30 at start of line.
	rangeLineRe = regexp.MustCompile(`^\s*(?:\d+[.、)\]]\s*|P\d+\s*)?[\[\(【（]?(\d{1,2}:\d{2}(?::\d{2})?)[\]\)】）]?\s*[-–—~至到]+\s*[\[\(【（]?(\d{1,2}:\d{2}(?::\d{2})?)[\]\)】）]?\s*[:\-–—|.]?\s*(.+?)\s*$`)
	// Matches timestamp at start of line: 01:23 Title or 01. [01:23] Artist - Title.
	leadingTsRe = regexp.MustCompile(`^\s*(?:\d+[.、)\]]\s*|P\d+\s*)?[\[\(【（]?(\d{1,2}:\d{2}(?::\d{2})?)[\]\)】）]?\s*[:\-–—|.\s]\s*(.+?)\s*$`)
	// Matches timestamp at end of line: 01. Title - Artist 04:29.
	trailingTsRe = regexp.MustCompile(`^\s*(.+?)\s*[\[\(【（]?(\d{1,2}:\d{2}(?::\d{2})?)[\]\)】）]?\s*$`)

	noiseBracketRe     = regexp.MustCompile(`(?i)[【\[(（](?:hi-?res|flac|无损|4k|8k|1080p|60fps|official\s*mv|mv|lyrics?|歌词|高音质|纯享|合集|杜比|dolby|母带)[】\])）]`)
	trailingMVSuffixRe = regexp.MustCompile(`(?i)\s*[-–—|]\s*(?:official\s*(?:music\s*)?video|official\s*audio|official\s*visualizer|lyrics?(?:\s*video)?|music\s*video|m/v|mv)\s*$`)
	leadingNumRe       = regexp.MustCompile(`^\s*(?:P\d+|\d{1,3})\s*[.、:：)\]]\s*`)
	bookTitleRe    = regexp.MustCompile(`《([^》]+)》`)
	nonSongRe      = regexp.MustCompile(`(?i)^(片头|片尾|开头|结尾|结语|intro|outro|广告|求三连|一键三连|下期预告|前言|致辞|鸣谢)$`)

	titleSignalRe  = regexp.MustCompile(`(?i)(?:《[^》]+》|[\(（\[【][^\)）\]】]*(?:深情版|dj版?|remix|live|现场|伴奏|cover|翻唱|完整版|原唱|女声版|男声版|合唱版|主题曲|片尾曲|片头曲|插曲|official|mv|纯享|无损|歌词|版)[^\)）\]】]*[\)）\]】]|\b(?:official|live|remix|cover|mv)\b|深情版|完整版|伴奏|原唱|女声版|男声版|合唱版|主题曲|dj版)`)
	artistSignalRe = regexp.MustCompile(`(?i)(?:\b(?:feat\.?|ft\.?|featuring)\b|[&、])`)
)

const commonCNSurnames = "赵钱孙李周吴郑王冯陈褚卫蒋沈韩杨朱秦尤许何吕施张孔曹严华金魏陶姜戚谢邹喻柏水窦章云苏潘葛奚范彭郎鲁韦昌马苗凤花方俞任袁柳酆鲍史唐费廉岑薛雷贺倪汤滕殷罗毕郝邬安常乐于时傅皮卞齐康伍余元卜顾孟平黄和穆萧尹姚邵湛汪祁毛禹狄米贝明臧计伏成戴谈宋茅庞熊纪舒屈项祝董梁杜阮蓝闵席季麻强贾路娄危江童颜郭梅盛林刁钟徐邱骆高夏蔡田樊胡凌霍虞万支柯昝管卢莫经房裘缪干解应宗丁宣邓郁单杭洪包诸左石崔吉钮龚程嵇邢滑裴陆荣翁荀羊於惠甄曲家封芮羿储靳汲邴糜松井段富巫乌焦巴弓牧隗山谷车侯宓蓬全郗班仰秋仲伊宫宁仇栾暴甘钭厉戎祖武符刘景詹束龙叶幸司韶郜黎蓟薄印宿白怀蒲邰从鄂索咸籍赖卓蔺屠蒙池乔阴郁胥能苍双闻莘党翟谭贡劳逄姬申扶堵冉宰郦雍郤璩桑桂濮牛寿通边扈燕冀郏浦尚农温别庄晏柴瞿阎充慕连茹习宦艾鱼容向古易慎戈廖庾终暨居衡步都耿满弘匡国文寇广禄阙东欧殳沃利蔚越夔隆师巩厍聂晁勾敖融冷訾辛阚那简饶空曾毋沙乜养鞠须丰巢关蒯相查后荆红游竺权逯盖益桓公)"

// ParseTimeline executes the 3-stage compilation timeline extraction pipeline:
// Level 1: official view_points chapters (confidence 0.98)
// Level 2: video description regex (confidence 0.85)
// Level 3: pinned/hot comments mining (confidence 0.78)
func ParseTimeline(ev *source.TimelineEvidence, totalDurationMS int64) (string, float64, []domain.TimelineSegment) {
	if ev == nil {
		return "single", 1.0, nil
	}

	// Stage 1: Official chapters (view_points)
	if len(ev.ViewPoints) >= 2 {
		segs := make([]domain.TimelineSegment, 0, len(ev.ViewPoints))
		for _, vp := range ev.ViewPoints {
			title, artist := cleanAndSplitTitleArtist(vp.Title)
			if title == "" || nonSongRe.MatchString(title) {
				continue
			}
			start := vp.StartMS
			end := vp.EndMS
			if end <= start && totalDurationMS > start {
				end = totalDurationMS
			}
			segs = append(segs, domain.TimelineSegment{
				TrackNo: len(segs) + 1,
				Title:   title,
				Artist:  artist,
				StartMS: start,
				EndMS:   end,
			})
		}
		if validateSegments(segs, totalDurationMS, 2) {
			return "view_points", 0.98, segs
		}
	}

	// Stage 2: Video description regex parsing
	if ev.Description != "" {
		segs := parseTextTracklist(ev.Description, totalDurationMS)
		if validateSegments(segs, totalDurationMS, 2) {
			return "desc", 0.85, segs
		}
	}

	// Stage 3: Pinned + top comments mining
	type candidate struct {
		segs  []domain.TimelineSegment
		score float64
	}
	var best *candidate
	for _, c := range ev.Comments {
		segs := parseTextTracklist(c.Content, totalDurationMS)
		if !validateSegments(segs, totalDurationMS, 3) {
			continue
		}
		score := float64(len(segs)) * 10
		if c.IsPinned {
			score += 50
		}
		if c.Likes > 0 {
			score += float64(minInt64(c.Likes, 5000)) / 200.0
		}
		if best == nil || score > best.score {
			best = &candidate{segs: segs, score: score}
		}
	}
	if best != nil {
		return "comment", 0.78, best.segs
	}

	return "single", 1.0, nil
}

func minInt64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func parseTextTracklist(text string, totalDurationMS int64) []domain.TimelineSegment {
	type rawEntry struct {
		startMS int64
		endMS   int64
		rawText string
	}
	entries := make([]rawEntry, 0)

	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		// Try range format first: "00:00 - 03:45 晴天 - 周杰伦"
		if m := rangeLineRe.FindStringSubmatch(line); m != nil {
			s, ok1 := parseTimestampMS(m[1])
			e, ok2 := parseTimestampMS(m[2])
			label := strings.TrimSpace(m[3])
			if ok1 && ok2 && e > s && label != "" {
				entries = append(entries, rawEntry{startMS: s, endMS: e, rawText: label})
				continue
			}
		}

		// Try leading timestamp: "01. 00:00 晴天 - 周杰伦" or "00:00 晴天"
		if m := leadingTsRe.FindStringSubmatch(line); m != nil {
			s, ok := parseTimestampMS(m[1])
			label := strings.TrimSpace(m[2])
			if ok && label != "" && !isLikelyJustNumbers(label) {
				entries = append(entries, rawEntry{startMS: s, rawText: label})
				continue
			}
		}

		// Try trailing timestamp: "01. 晴天 - 周杰伦 04:29"
		if m := trailingTsRe.FindStringSubmatch(line); m != nil {
			label := strings.TrimSpace(m[1])
			s, ok := parseTimestampMS(m[2])
			if ok && label != "" && !strings.HasSuffix(label, ":") {
				entries = append(entries, rawEntry{startMS: s, rawText: label})
				continue
			}
		}
	}

	if len(entries) < 2 {
		return nil
	}

	// Ensure monotonic non-decreasing start times (strictly increasing for distinct songs).
	for i := 1; i < len(entries); i++ {
		if entries[i].startMS <= entries[i-1].startMS {
			return nil
		}
	}

	segs := make([]domain.TimelineSegment, 0, len(entries))
	for i, e := range entries {
		title, artist := cleanAndSplitTitleArtist(e.rawText)
		if title == "" || nonSongRe.MatchString(title) {
			continue
		}
		endMS := e.endMS
		if endMS <= e.startMS {
			if i+1 < len(entries) {
				endMS = entries[i+1].startMS
			} else if totalDurationMS > e.startMS {
				endMS = totalDurationMS
			} else {
				endMS = e.startMS + 240000
			}
		}
		if totalDurationMS > 0 && endMS > totalDurationMS {
			endMS = totalDurationMS
		}
		if endMS <= e.startMS {
			continue
		}
		segs = append(segs, domain.TimelineSegment{
			TrackNo: len(segs) + 1,
			Title:   title,
			Artist:  artist,
			StartMS: e.startMS,
			EndMS:   endMS,
		})
	}
	return segs
}

func validateSegments(segs []domain.TimelineSegment, totalDurationMS int64, minCount int) bool {
	if len(segs) < minCount {
		return false
	}
	maxAllowed := int64(0)
	if totalDurationMS > 0 {
		maxAllowed = int64(float64(totalDurationMS) * 1.05)
	}
	for i, s := range segs {
		if s.StartMS < 0 || s.EndMS <= s.StartMS {
			return false
		}
		if maxAllowed > 0 && s.StartMS > maxAllowed {
			return false
		}
		if i > 0 && s.StartMS < segs[i-1].StartMS {
			return false
		}
	}
	return sort.SliceIsSorted(segs, func(i, j int) bool { return segs[i].StartMS < segs[j].StartMS })
}

func parseTimestampMS(raw string) (int64, bool) {
	parts := strings.Split(strings.TrimSpace(raw), ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, false
	}
	var vals []int64
	for _, p := range parts {
		n, err := strconv.ParseInt(p, 10, 64)
		if err != nil || n < 0 {
			return 0, false
		}
		vals = append(vals, n)
	}
	if len(vals) == 2 {
		if vals[1] >= 60 {
			return 0, false
		}
		return (vals[0]*60 + vals[1]) * 1000, true
	}
	if vals[1] >= 60 || vals[2] >= 60 {
		return 0, false
	}
	return (vals[0]*3600 + vals[1]*60 + vals[2]) * 1000, true
}

func isLikelyJustNumbers(s string) bool {
	cleaned := strings.Trim(s, " .-:：")
	if cleaned == "" {
		return true
	}
	for _, r := range cleaned {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func cleanAndSplitTitleArtist(raw string) (title, artist string) {
	s := strings.TrimSpace(raw)
	s = leadingNumRe.ReplaceAllString(s, "")
	s = noiseBracketRe.ReplaceAllString(s, "")
	for {
		next := strings.TrimSpace(trailingMVSuffixRe.ReplaceAllString(s, ""))
		if next == s {
			break
		}
		s = next
	}
	s = strings.TrimSpace(strings.Trim(s, "-–—|/:："))

	// If formatted with Chinese book quotes 《Title》, extract it cleanly.
	if m := bookTitleRe.FindStringSubmatch(s); m != nil {
		title = strings.TrimSpace(m[1])
		rest := strings.TrimSpace(strings.Replace(s, m[0], "", 1))
		rest = strings.Trim(rest, " -–—|/:：·")
		if rest != "" {
			artist = rest
		}
		return title, artist
	}

	// Split by common separators: intelligently decide (title, artist) order.
	for _, sep := range []string{" - ", " – ", " — ", " | ", " / "} {
		if idx := strings.Index(s, sep); idx > 0 {
			left := strings.TrimSpace(s[:idx])
			right := strings.TrimSpace(s[idx+len(sep):])
			if left != "" && right != "" {
				return chooseTitleAndArtist(left, right)
			}
		}
	}
	// Fallback tight hyphen split if exactly one hyphen separates words.
	if strings.Count(s, "-") == 1 {
		parts := strings.SplitN(s, "-", 2)
		left := strings.TrimSpace(parts[0])
		right := strings.TrimSpace(parts[1])
		if left != "" && right != "" {
			return chooseTitleAndArtist(left, right)
		}
	}

	return s, ""
}

func chooseTitleAndArtist(left, right string) (title, artist string) {
	leftHasTitle := titleSignalRe.MatchString(left)
	rightHasTitle := titleSignalRe.MatchString(right)
	if leftHasTitle && !rightHasTitle {
		return left, right
	}
	if rightHasTitle && !leftHasTitle {
		return right, left
	}

	leftHasArtist := artistSignalRe.MatchString(left)
	rightHasArtist := artistSignalRe.MatchString(right)
	if leftHasArtist && !rightHasArtist {
		return right, left
	}
	if rightHasArtist && !leftHasArtist {
		return left, right
	}

	// Length asymmetry: short 2-4 CJK name paired with long >=6 CJK phrase.
	lc := cjkRuneCount(left)
	rc := cjkRuneCount(right)
	if lc >= 6 && rc >= 2 && rc <= 4 {
		return left, right
	}
	if rc >= 6 && lc >= 2 && lc <= 4 {
		return right, left
	}

	// Disambiguate short Chinese artist name (2-3 CJK chars starting with a common surname)
	// paired with a non-name song title (e.g. "孤独患者 - 陈奕迅" vs "周杰伦 - 晴天").
	leftIsName := isLikelyCNArtistName(left)
	rightIsName := isLikelyCNArtistName(right)
	if rightIsName && !leftIsName {
		return left, right
	}
	if leftIsName && !rightIsName {
		return right, left
	}

	// Default convention: "Artist - Title".
	return right, left
}

func cjkRuneCount(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x4E00 && r <= 0x9FFF {
			n++
		}
	}
	return n
}

func isLikelyCNArtistName(s string) bool {
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if len(runes) < 2 || len(runes) > 3 {
		return false
	}
	for _, r := range runes {
		if r < 0x4E00 || r > 0x9FFF {
			return false
		}
	}
	return strings.ContainsRune(commonCNSurnames, runes[0])
}

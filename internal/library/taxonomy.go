package library

import (
	"strings"
	"unicode"
)

// InferBasicTaxonomy performs zero-LLM heuristic tagging from title, artist, and collection title.
func InferBasicTaxonomy(title, artist, collectionTitle string) (genre, mood, scene, language string) {
	combined := strings.ToLower(title + " " + artist + " " + collectionTitle)

	// Language detection by Unicode script
	hasKana := false
	hasHangul := false
	hasCJK := false
	for _, r := range title + " " + artist {
		switch {
		case unicode.In(r, unicode.Hiragana, unicode.Katakana):
			hasKana = true
		case unicode.In(r, unicode.Hangul):
			hasHangul = true
		case unicode.In(r, unicode.Han):
			hasCJK = true
		}
	}
	switch {
	case hasKana || strings.Contains(combined, "日系") || strings.Contains(combined, "日语") || strings.Contains(combined, "j-pop"):
		language = "日语"
	case hasHangul || strings.Contains(combined, "韩语") || strings.Contains(combined, "k-pop"):
		language = "韩语"
	case hasCJK:
		language = "华语"
	case strings.TrimSpace(title) != "":
		language = "英语"
	}

	// Genre heuristics
	switch {
	case containsAny(combined, "citypop", "city pop", "城市流行"):
		genre = "City Pop"
	case containsAny(combined, "爵士", "jazz", "bossa", "蓝调", "blues"):
		genre = "爵士"
	case containsAny(combined, "lo-fi", "lofi", "纯音乐", "instrumental", "钢琴", "piano", "轻音乐", "bgm"):
		genre = "纯音乐"
	case containsAny(combined, "摇滚", "rock", "punk", "metal", "乐队", "band"):
		genre = "摇滚"
	case containsAny(combined, "民谣", "folk", "吉他", "acoustic"):
		genre = "民谣"
	case containsAny(combined, "电子", "edm", "house", "techno", "synthwave", "电音"):
		genre = "电子"
	case containsAny(combined, "acg", "动漫", "ost", "op", "ed", "vocaloid", "初音"):
		genre = "ACG"
	case containsAny(combined, "说唱", "rap", "hip-hop", "hiphop"):
		genre = "说唱"
	case containsAny(combined, "古风", "国风", "戏腔"):
		genre = "国风"
	case containsAny(combined, "r&b", "soul"):
		genre = "R&B"
	default:
		genre = "流行"
	}

	// Mood heuristics
	switch {
	case containsAny(combined, "治愈", "温柔", "安静", "抒情", "舒缓"):
		mood = "治愈"
	case containsAny(combined, "怀旧", "经典", "老歌", "复古", "回忆"):
		mood = "怀旧"
	case containsAny(combined, "燃", "热血", "高燃", "炸裂", "激情"):
		mood = "燃向"
	case containsAny(combined, "伤感", "emo", "难过", "泪", "遗憾", "失恋"):
		mood = "伤感"
	case containsAny(combined, "轻快", "快乐", "元气", "甜", "阳光"):
		mood = "轻快"
	}

	// Scene heuristics
	switch {
	case containsAny(combined, "深夜", "夜", "凌晨", "晚安", "失眠", "助眠", "sleep", "night"):
		scene = "深夜"
	case containsAny(combined, "专注", "学习", "工作", "编程", "写代码", "study", "focus", "coding"):
		scene = "专注"
	case containsAny(combined, "运动", "跑步", "健身", "燃脂", "workout", "gym", "run"):
		scene = "运动"
	case containsAny(combined, "通勤", "开车", "兜风", "公路", "drive", "chill"):
		scene = "通勤"
	case containsAny(combined, "咖啡", "下午茶", "雨天", "rain", "cafe"):
		scene = "休闲"
	}

	return genre, mood, scene, language
}

func containsAny(s string, keywords ...string) bool {
	for _, kw := range keywords {
		if strings.Contains(s, kw) {
			return true
		}
	}
	return false
}

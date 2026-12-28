package library

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"sort"
	"strconv"
	"strings"

	"xmusic/internal/domain"
)

// EvaluateSmartPlaylist filters and sorts tracks using a declarative SmartPlaylistRules JSON spec.
func EvaluateSmartPlaylist(tracks []domain.TrackView, rulesJSON string) []domain.TrackView {
	if strings.TrimSpace(rulesJSON) == "" {
		return tracks
	}
	var spec domain.SmartPlaylistRules
	if err := json.Unmarshal([]byte(rulesJSON), &spec); err != nil {
		return tracks
	}
	matchMode := strings.ToLower(spec.Match)
	if matchMode != "any" {
		matchMode = "all"
	}

	matched := make([]domain.TrackView, 0)
	for _, tr := range tracks {
		if len(spec.Rules) == 0 {
			matched = append(matched, tr)
			continue
		}
		if matchMode == "any" {
			ok := false
			for _, r := range spec.Rules {
				if evalRule(tr, r) {
					ok = true
					break
				}
			}
			if ok {
				matched = append(matched, tr)
			}
		} else {
			ok := true
			for _, r := range spec.Rules {
				if !evalRule(tr, r) {
					ok = false
					break
				}
			}
			if ok {
				matched = append(matched, tr)
			}
		}
	}

	switch spec.Sort {
	case "play_count_desc":
		sort.SliceStable(matched, func(i, j int) bool { return matched[i].PlayCount > matched[j].PlayCount })
	case "recent_desc":
		sort.SliceStable(matched, func(i, j int) bool { return matched[i].LastPlayedAt > matched[j].LastPlayedAt })
	case "random":
		rand.Shuffle(len(matched), func(i, j int) { matched[i], matched[j] = matched[j], matched[i] })
	default:
		sort.SliceStable(matched, func(i, j int) bool { return matched[i].AffinityScore > matched[j].AffinityScore })
	}

	if spec.Limit > 0 && len(matched) > spec.Limit {
		matched = matched[:spec.Limit]
	}
	return matched
}

func evalRule(tr domain.TrackView, r domain.SmartRule) bool {
	op := strings.ToLower(strings.TrimSpace(r.Op))
	switch strings.ToLower(strings.TrimSpace(r.Field)) {
	case "genre":
		return evalString(tr.Genre, op, r.Value)
	case "mood":
		return evalString(tr.Mood, op, r.Value)
	case "scene":
		return evalString(tr.Scene, op, r.Value)
	case "language":
		return evalString(tr.Language, op, r.Value)
	case "era":
		return evalString(tr.Era, op, r.Value)
	case "artist":
		return evalString(tr.Artist, op, r.Value)
	case "title":
		return evalString(tr.Title, op, r.Value)
	case "tag":
		return evalTag(tr.Tags, op, r.Value)
	case "is_starred":
		return evalBool(tr.IsStarred, op, r.Value)
	case "is_disliked":
		return evalBool(tr.IsDisliked, op, r.Value)
	case "cached":
		return evalBool(tr.Cached, op, r.Value)
	case "play_count":
		return evalFloat(float64(tr.PlayCount), op, r.Value)
	case "skip_count":
		return evalFloat(float64(tr.SkipCount), op, r.Value)
	case "affinity_score":
		return evalFloat(tr.AffinityScore, op, r.Value)
	case "duration_ms":
		return evalFloat(float64(tr.DurationMS), op, r.Value)
	default:
		return false
	}
}

func evalString(actual, op string, target any) bool {
	a := strings.ToLower(strings.TrimSpace(actual))
	switch op {
	case "eq":
		return a == strings.ToLower(strings.TrimSpace(fmt.Sprint(target)))
	case "neq":
		return a != strings.ToLower(strings.TrimSpace(fmt.Sprint(target)))
	case "contains":
		return strings.Contains(a, strings.ToLower(strings.TrimSpace(fmt.Sprint(target))))
	case "in":
		for _, v := range toStringSlice(target) {
			if a == strings.ToLower(strings.TrimSpace(v)) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func evalTag(tags []domain.Tag, op string, target any) bool {
	targets := toStringSlice(target)
	if len(targets) == 0 {
		return false
	}
	hasMatch := false
	for _, tg := range tags {
		name := strings.ToLower(strings.TrimSpace(tg.Name))
		for _, want := range targets {
			w := strings.ToLower(strings.TrimSpace(want))
			if op == "contains" && strings.Contains(name, w) {
				hasMatch = true
			} else if name == w {
				hasMatch = true
			}
		}
	}
	if op == "neq" {
		return !hasMatch
	}
	return hasMatch
}

func evalBool(actual bool, op string, target any) bool {
	want := false
	switch v := target.(type) {
	case bool:
		want = v
	case string:
		want = strings.EqualFold(v, "true") || v == "1"
	case float64:
		want = v != 0
	}
	if op == "neq" {
		return actual != want
	}
	return actual == want
}

func evalFloat(actual float64, op string, target any) bool {
	var want float64
	switch v := target.(type) {
	case float64:
		want = v
	case int:
		want = float64(v)
	case string:
		want, _ = strconv.ParseFloat(v, 64)
	}
	switch op {
	case "eq":
		return actual == want
	case "neq":
		return actual != want
	case "gte":
		return actual >= want
	case "lte":
		return actual <= want
	default:
		return false
	}
}

func toStringSlice(v any) []string {
	switch val := v.(type) {
	case []string:
		return val
	case []any:
		out := make([]string, 0, len(val))
		for _, x := range val {
			out = append(out, fmt.Sprint(x))
		}
		return out
	case string:
		parts := strings.Split(val, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			if t := strings.TrimSpace(p); t != "" {
				out = append(out, t)
			}
		}
		return out
	default:
		return []string{fmt.Sprint(v)}
	}
}

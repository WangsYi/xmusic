package library

import (
	"testing"

	"xmusic/internal/domain"
)

func TestInferBasicTaxonomy(t *testing.T) {
	g, m, s, l := InferBasicTaxonomy("夜に駆ける", "YOASOBI", "深夜日系 CityPop 精选")
	if l != "日语" || g != "City Pop" || s != "深夜" {
		t.Fatalf("unexpected taxonomy: genre=%q mood=%q scene=%q lang=%q", g, m, s, l)
	}
	g, m, s, l = InferBasicTaxonomy("晴天", "周杰伦", "华语怀旧经典")
	if l != "华语" || m != "怀旧" {
		t.Fatalf("unexpected taxonomy: genre=%q mood=%q scene=%q lang=%q", g, m, s, l)
	}
}

func TestEvaluateSmartPlaylist(t *testing.T) {
	tracks := []domain.TrackView{
		{
			Track:         domain.Track{ID: "1", Title: "A", Genre: "爵士", Language: "日语"},
			IsStarred:     true,
			PlayCount:     10,
			AffinityScore: 5.0,
			Tags:          []domain.Tag{{Name: "雨天"}},
		},
		{
			Track:         domain.Track{ID: "2", Title: "B", Genre: "摇滚", Language: "英语"},
			IsStarred:     false,
			PlayCount:     2,
			AffinityScore: 1.0,
		},
		{
			Track:         domain.Track{ID: "3", Title: "C", Genre: "爵士", Language: "华语"},
			IsStarred:     true,
			PlayCount:     4,
			AffinityScore: 8.0,
			Tags:          []domain.Tag{{Name: "深夜"}},
		},
	}

	rules := `{"match":"all","rules":[{"field":"is_starred","op":"eq","value":true},{"field":"genre","op":"eq","value":"爵士"}],"sort":"affinity_desc","limit":10}`
	out := EvaluateSmartPlaylist(tracks, rules)
	if len(out) != 2 || out[0].ID != "3" || out[1].ID != "1" {
		t.Fatalf("expected [3, 1], got %+v", out)
	}

	tagRules := `{"match":"all","rules":[{"field":"tag","op":"in","value":["雨天"]}]}`
	outTag := EvaluateSmartPlaylist(tracks, tagRules)
	if len(outTag) != 1 || outTag[0].ID != "1" {
		t.Fatalf("expected [1], got %+v", outTag)
	}
}

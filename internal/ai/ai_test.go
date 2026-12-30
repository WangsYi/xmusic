package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"xmusic/internal/domain"
	"xmusic/internal/ext"
	"xmusic/internal/repo/sqlite"
)

func TestClient_OmitsDeprecatedParamsAndNormalizesEmbeddings(t *testing.T) {
	var sawTemp, sawTopP, sawTopK bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"gemini-3.5-flash-lite"},{"id":"gemini-embedding-001"}]}`))
		case "/v1/chat/completions":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			_, sawTemp = body["temperature"]
			_, sawTopP = body["top_p"]
			_, sawTopK = body["top_k"]
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"` + "```json\\n{\\\"ok\\\":true}\\n```" + `"}}]}`))
		case "/v1/embeddings":
			_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[3,4,0]}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := NewClient(Config{
		BaseURL:        srv.URL + "/v1",
		APIKey:         "test-key",
		ChatModel:      "gemini-3.5-flash-lite",
		EmbeddingModel: "gemini-embedding-001",
	})

	models, err := c.ListModels(context.Background())
	if err != nil || len(models) != 2 {
		t.Fatalf("ListModels failed: %v %v", models, err)
	}

	var out struct{ OK bool `json:"ok"` }
	if err := c.ChatJSON(context.Background(), "sys", "usr", &out); err != nil || !out.OK {
		t.Fatalf("ChatJSON failed: %v %+v", err, out)
	}
	if sawTemp || sawTopP || sawTopK {
		t.Fatalf("deprecated sampling params must not be sent: temp=%v top_p=%v top_k=%v", sawTemp, sawTopP, sawTopK)
	}

	vecs, err := c.Embed(context.Background(), []string{"hello"}, 3)
	if err != nil || len(vecs) != 1 || len(vecs[0]) != 3 {
		t.Fatalf("Embed failed: %v %v", vecs, err)
	}
	if math.Abs(float64(vecs[0][0])-0.6) > 1e-4 || math.Abs(float64(vecs[0][1])-0.8) > 1e-4 {
		t.Fatalf("expected L2-normalized [0.6, 0.8, 0], got %v", vecs[0])
	}
}

func TestService_ConfigCleanSemanticAndDJ(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = store.Close() }()

	col := &domain.Collection{SourceID: "bilibili", ExternalID: "BV1TEST", Kind: "single", Title: "合集"}
	_ = store.UpsertCollection(ctx, col)
	asset := &domain.MediaAsset{CollectionID: col.ID, SourceID: "bilibili", ExternalID: "BV1TEST", Title: "合集"}
	_ = store.UpsertMediaAsset(ctx, asset)

	t1 := &domain.Track{ID: "trk_cantonese", AssetID: asset.ID, CollectionID: col.ID, TrackNo: 1, Title: "【Hi-Res】陈奕迅 葡萄成熟时 4K", Artist: "搬运君", DurationMS: 280000}
	t2 := &domain.Track{ID: "trk_locked", AssetID: asset.ID, CollectionID: col.ID, TrackNo: 2, Title: "手动锁定歌名", Artist: "原歌手", IsManualLocked: true, DurationMS: 200000}
	_ = store.UpsertTrack(ctx, t1)
	_ = store.UpsertTrack(ctx, t2)

	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/chat/completions":
			var body struct {
				Messages []struct {
					Content string `json:"content"`
				} `json:"messages"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			joined := ""
			for _, m := range body.Messages {
				joined += m.Content
			}
			if strings.Contains(joined, "曲库候选列表") {
				_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"name\":\"深夜粤语\",\"description\":\"安静伤感\",\"tracks\":[{\"id\":\"trk_cantonese\",\"reason\":\"深夜微醺必听\"}],\"external_suggestions\":[{\"query\":\"富士山下 陈奕迅\",\"reason\":\"同风格\"}]}"}}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"clean_title\":\"葡萄成熟时\",\"clean_artist\":\"陈奕迅\",\"clean_album\":\"U87\",\"version_tag\":\"\",\"genre\":\"粤语流行\",\"mood\":\"伤感\",\"scene\":\"深夜\",\"language\":\"粤语\",\"era\":\"2000s\",\"tags\":[\"粤语\",\"深夜\",\"治愈\"],\"summary\":\"陈奕迅经典粤语慢歌，适合深夜独处与开车\"}"}}]}`))
		case "/v1/embeddings":
			var body struct {
				Input []string `json:"input"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			data := make([]map[string]any, 0, len(body.Input))
			for i, txt := range body.Input {
				vec := []float32{0.1, 0.9, 0.0}
				if strings.Contains(txt, "粤语") || strings.Contains(txt, "葡萄") {
					vec = []float32{0.95, 0.05, 0.0}
				}
				data = append(data, map[string]any{"index": i, "embedding": vec})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
		}
	}))
	defer mockLLM.Close()

	key := []byte("0123456789abcdef0123456789abcdef")
	svc := NewService(store, key)
	svc.Start(ctx)

	pub, err := svc.UpdateConfig(ctx, Config{
		Enabled:          true,
		BaseURL:          mockLLM.URL + "/v1",
		APIKey:           "secret-token",
		ChatModel:        "gemini-3.5-flash-lite",
		EmbeddingModel:   "gemini-embedding-001",
		EmbeddingDim:     3,
		AutoCleanOnIndex: true,
		AutoTagOnIndex:   true,
		AutoEmbedOnIndex: true,
	}, false)
	if err != nil || !pub.HasAPIKey {
		t.Fatalf("UpdateConfig failed: %v %+v", err, pub)
	}

	diff1, err := svc.CleanAndTagTrack(ctx, "trk_cantonese", false)
	if err != nil || !diff1.Changed || diff1.NewTitle != "葡萄成熟时" || diff1.NewArtist != "陈奕迅" {
		t.Fatalf("CleanAndTagTrack failed: %v %+v", err, diff1)
	}

	// Locked track must NOT overwrite title/artist
	diff2, err := svc.CleanAndTagTrack(ctx, "trk_locked", false)
	if err != nil || diff2.Changed || diff2.NewTitle != "手动锁定歌名" {
		t.Fatalf("expected locked track preserved, got %v %+v", err, diff2)
	}

	// Semantic search should rank trk_cantonese #1
	hits, err := svc.SemanticSearch(ctx, "default", "深夜听的粤语歌", 5)
	if err != nil || len(hits) == 0 || hits[0].Track.ID != "trk_cantonese" {
		t.Fatalf("SemanticSearch unexpected: err=%v hits=%+v", err, hits)
	}

	// DJ playlist generation should return curated track & external suggestion
	dj, err := svc.GenerateDJPlaylist(ctx, "default", "深夜开车粤语", 5)
	if err != nil || len(dj.Tracks) != 1 || dj.Tracks[0].Track.ID != "trk_cantonese" || len(dj.ExternalSuggestions) != 1 {
		t.Fatalf("GenerateDJPlaylist unexpected: err=%v dj=%+v", err, dj)
	}
}

func TestVectorIndex_SearchWithStats(t *testing.T) {
	idx := NewVectorIndex("test-model", 2)
	// Create 20 normalized vectors along angles from 0 to 1.
	for i := 0; i < 20; i++ {
		x := float32(0.5 + float64(i)*0.025)
		y := float32(math.Sqrt(math.Max(0, 1.0-float64(x)*float64(x))))
		idx.Upsert("t_"+string(rune('a'+i)), "h", "doc", []float32{x, y})
	}
	hits, stats := idx.SearchWithStats([]float32{1, 0}, 5, 0.80)
	if stats.Count != 20 {
		t.Fatalf("expected stats.Count=20, got %d", stats.Count)
	}
	if len(hits) != 5 {
		t.Fatalf("expected topK=5 hits, got %d", len(hits))
	}
	if stats.Max < stats.P50 || stats.P50 <= 0 || stats.Mean <= 0 || stats.StdDev <= 0 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
}

func TestService_SemanticSearch_FiltersNoiseAndRespectsFacets(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "semantic_strict.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = store.Close() }()

	col := &domain.Collection{SourceID: "bilibili", ExternalID: "BVNOISE", Kind: "single", Title: "合集"}
	_ = store.UpsertCollection(ctx, col)
	asset := &domain.MediaAsset{CollectionID: col.ID, SourceID: "bilibili", ExternalID: "BVNOISE", Title: "合集"}
	_ = store.UpsertMediaAsset(ctx, asset)

	// Helper to produce a 4D normalized vector with exact cosine against [1, 0, 0, 0].
	makeVec := func(cos float32, sign float32) []float32 {
		rem := float32(math.Sqrt(math.Max(0, 1.0-float64(cos)*float64(cos))))
		return []float32{cos, rem * sign, 0, 0}
	}

	tracks := []struct {
		id     string
		title  string
		artist string
		lang   string
		scene  string
		mood   string
		genre  string
		cos    float32
	}{
		{"t_canto_sad", "富士山下", "陈奕迅", "粤语", "深夜", "伤感", "粤语流行", 0.61},
		{"t_canto_classic", "海阔天空", "BEYOND", "粤语", "深夜", "怀旧", "粤语流行", 0.60},
		{"t_mandarin_sad", "偏爱", "张芸京", "国语", "深夜", "伤感", "流行", 0.62},
		{"t_jay_sad", "我不配", "周杰伦", "国语", "深夜", "伤感", "流行", 0.60},
		{"t_jay_happy", "稻香", "周杰伦", "国语", "通勤", "治愈", "流行", 0.59},
	}

	vecByID := make(map[string][]float32)
	for i, tc := range tracks {
		tr := &domain.Track{
			ID:           tc.id,
			AssetID:      asset.ID,
			CollectionID: col.ID,
			TrackNo:      i + 1,
			Title:        tc.title,
			Artist:       tc.artist,
			Language:     tc.lang,
			Scene:        tc.scene,
			Mood:         tc.mood,
			Genre:        tc.genre,
			DurationMS:   240000,
		}
		_ = store.UpsertTrack(ctx, tr)
		vecByID[tc.id] = makeVec(tc.cos, 1)
	}
	// Pad corpus to 20 tracks so corpus stats (mean/stddev/p50) engage.
	for i := 0; i < 15; i++ {
		id := "t_pad_" + string(rune('a'+i))
		tr := &domain.Track{
			ID:           id,
			AssetID:      asset.ID,
			CollectionID: col.ID,
			TrackNo:      10 + i,
			Title:        "普通歌曲" + string(rune('A'+i)),
			Artist:       "歌手" + string(rune('A'+i)),
			Language:     "国语",
			Scene:        "通勤",
			Mood:         "欢快",
			Genre:        "流行",
			DurationMS:   210000,
		}
		_ = store.UpsertTrack(ctx, tr)
		vecByID[id] = makeVec(0.575+float32(i)*0.001, -1)
	}

	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/embeddings" {
			var body struct {
				Input []string `json:"input"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			data := make([]map[string]any, 0, len(body.Input))
			for i := range body.Input {
				data = append(data, map[string]any{"index": i, "embedding": []float32{1, 0, 0, 0}})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
			return
		}
		http.NotFound(w, r)
	}))
	defer mockLLM.Close()

	key := []byte("0123456789abcdef0123456789abcdef")
	svc := NewService(store, key)
	svc.Start(ctx)
	_, err = svc.UpdateConfig(ctx, Config{
		Enabled:        true,
		BaseURL:        mockLLM.URL + "/v1",
		APIKey:         "test-key",
		ChatModel:      "gemini-3.5-flash-lite",
		EmbeddingModel: "gemini-embedding-001",
		EmbeddingDim:   4,
	}, false)
	if err != nil {
		t.Fatalf("UpdateConfig: %v", err)
	}
	svc.vecIndex.Reset("gemini-embedding-001", 4)
	for id, v := range vecByID {
		svc.vecIndex.Upsert(id, "h-"+id, id, v)
	}

	// 1. Unrelated query clustering near cosine 0.58 must return 0 hits.
	noiseHits, err := svc.SemanticSearch(ctx, "default", "音乐缘", 10)
	if err != nil {
		t.Fatalf("SemanticSearch noise err: %v", err)
	}
	if len(noiseHits) != 0 {
		t.Fatalf("expected 0 hits for unrelated query '音乐缘', got %d: %+v", len(noiseHits), noiseHits)
	}

	// 2. '粤语经典' must return only Cantonese tracks and hard-reject Mandarin track even with higher raw cosine (0.62 vs 0.61).
	cantoHits, err := svc.SemanticSearch(ctx, "default", "粤语经典", 10)
	if err != nil || len(cantoHits) != 2 {
		t.Fatalf("expected 2 Cantonese hits for '粤语经典', got err=%v n=%d hits=%+v", err, len(cantoHits), cantoHits)
	}
	for _, h := range cantoHits {
		if h.Track.Language != "粤语" {
			t.Fatalf("expected only Cantonese tracks, got %s (%s)", h.Track.Title, h.Track.Language)
		}
	}
	if cantoHits[0].Track.ID != "t_canto_classic" {
		t.Fatalf("expected 海阔天空 (怀旧+粤语) ranked #1, got %s", cantoHits[0].Track.ID)
	}

	// 3. '深夜听的伤感粤语歌' must return only Cantonese tracks matching 深夜/伤感.
	cantoSadHits, err := svc.SemanticSearch(ctx, "default", "深夜听的伤感粤语歌", 10)
	if err != nil || len(cantoSadHits) == 0 {
		t.Fatalf("expected hits for '深夜听的伤感粤语歌', got err=%v hits=%+v", err, cantoSadHits)
	}
	if cantoSadHits[0].Track.ID != "t_canto_sad" {
		t.Fatalf("expected 富士山下 #1, got %s", cantoSadHits[0].Track.ID)
	}
	for _, h := range cantoSadHits {
		if h.Track.Language != "粤语" {
			t.Fatalf("Mandarin conflict leaked into Cantonese search: %s (%s)", h.Track.Title, h.Track.Language)
		}
	}

	// 4. '周杰伦的伤感情歌' must rank Jay Chou sad song #1.
	jayHits, err := svc.SemanticSearch(ctx, "default", "周杰伦的伤感情歌", 10)
	if err != nil || len(jayHits) == 0 {
		t.Fatalf("expected hits for '周杰伦的伤感情歌', got err=%v hits=%+v", err, jayHits)
	}
	if jayHits[0].Track.ID != "t_jay_sad" {
		t.Fatalf("expected 我不配 #1, got %s", jayHits[0].Track.ID)
	}
}

func TestService_CatalogBatchEnrichWithLyricsAndRAG(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "catalog_ai.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	catID := "cat_test_rain"
	if _, _, err := store.UpsertCatalogSongs(ctx, []domain.CatalogSong{
		{
			ID:             catID,
			SourcePlatform: "netease",
			ExternalID:     "999001",
			Title:          "雨夜来信",
			Artist:         "林岚",
			Album:          "深夜电台",
			Genre:          "流行",
			Language:       "粤语",
			Popularity:     88,
		},
	}); err != nil {
		t.Fatal(err)
	}

	mockNE := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/song/lyric" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"lrc": map[string]any{
					"lyric": "[00:01.00]窗外下着大雨 思念湿透城市\n[00:05.00]深夜孤单的我听着旧唱片",
				},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer mockNE.Close()

	var sawLyricsInPrompt bool
	var sawLyricsInEmbed bool
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/chat/completions":
			var body struct {
				Messages []struct {
					Content string `json:"content"`
				} `json:"messages"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			for _, m := range body.Messages {
				if strings.Contains(m.Content, "窗外下着大雨") {
					sawLyricsInPrompt = true
				}
			}
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"items\":[{\"id\":\"cat_test_rain\",\"genre\":\"粤语流行\",\"mood\":\"伤感\",\"scene\":\"雨天\",\"language\":\"粤语\",\"era\":\"2020s\",\"tags\":[\"雨夜\",\"粤语\",\"思念\"],\"summary\":\"雨夜独处时的温柔粤语慢歌，歌词饱含思念\"}]}"}}]}`))
		case "/v1/embeddings":
			var body struct {
				Input []string `json:"input"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			data := make([]map[string]any, 0, len(body.Input))
			for i, txt := range body.Input {
				if strings.Contains(txt, "窗外下着大雨") {
					sawLyricsInEmbed = true
				}
				vec := []float32{0.9, 0.1, 0.0}
				data = append(data, map[string]any{"index": i, "embedding": vec})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockLLM.Close()

	svc := NewService(store, []byte("0123456789abcdef0123456789abcdef"))
	prevHooks := ext.CurrentHooks()
	ext.SetHooks(ext.Hooks{
		FetchLyricsSnippet: func(_ context.Context, externalID string) string {
			resp, err := http.Get(mockNE.URL + "/api/song/lyric?id=" + externalID + "&lv=1")
			if err != nil {
				return ""
			}
			defer resp.Body.Close()
			var out struct {
				LRC struct {
					Lyric string `json:"lyric"`
				} `json:"lrc"`
			}
			if json.NewDecoder(resp.Body).Decode(&out) == nil {
				return out.LRC.Lyric
			}
			return ""
		},
	})
	defer ext.SetHooks(prevHooks)
	svc.Start(ctx)
	if _, err := svc.UpdateConfig(ctx, Config{
		Enabled:        true,
		BaseURL:        mockLLM.URL + "/v1",
		APIKey:         "test-key",
		ChatModel:      "gemini-3.5-flash-lite",
		EmbeddingModel: "gemini-embedding-001",
		EmbeddingDim:   3,
	}, false); err != nil {
		t.Fatal(err)
	}

	svc.runCatalogEnrichJob(ctx, false, true)

	if !sawLyricsInPrompt {
		t.Fatalf("expected lyrics snippet sent into batch LLM tagging prompt")
	}
	if !sawLyricsInEmbed {
		t.Fatalf("expected lyrics snippet included inside catalog RAG embedding document")
	}
	cs, err := store.GetCatalogSong(ctx, catID)
	if err != nil {
		t.Fatal(err)
	}
	if cs.AITaggedAt == 0 || cs.Genre != "粤语流行" || cs.Mood != "伤感" || cs.Scene != "雨天" || !strings.Contains(cs.LyricsSnippet, "窗外下着大雨") {
		t.Fatalf("unexpected enriched catalog song: %+v", cs)
	}
	st, err := store.GetCatalogStats(ctx)
	if err != nil || st.LyricsCount != 1 || st.AITaggedSongs != 1 || st.IndexedSongs != 1 {
		t.Fatalf("unexpected catalog stats: err=%v stats=%+v", err, st)
	}

	hits, err := svc.SemanticSearch(ctx, "default", "雨天听的伤感粤语歌", 5)
	if err != nil || len(hits) == 0 || hits[0].Track.ID != catID || !strings.Contains(hits[0].Reason, "云端发现") {
		t.Fatalf("expected un-downloaded catalog song found via RAG semantic search, err=%v hits=%+v", err, hits)
	}
}

func TestVectorIndex_SQ8AccuracyAndUpsert(t *testing.T) {
	const dim = 768
	const count = 100
	rng := rand.New(rand.NewSource(42))

	randNormVec := func() []float32 {
		v := make([]float32, dim)
		for i := 0; i < dim; i++ {
			v[i] = float32(rng.NormFloat64())
		}
		return NormalizeL2(v)
	}

	idx := NewVectorIndex("gemini-embedding-001", dim)
	query := randNormVec()
	exactVecs := make(map[string][]float32, count)
	for i := 0; i < count; i++ {
		id := fmt.Sprintf("t_%03d", i)
		v := randNormVec()
		// Plant 5 clearly separated top matches so top-5 ordering is not a 1e-5 random tie.
		if i < 5 {
			alpha := float32(0.90 - float64(i)*0.08)
			beta := float32(math.Sqrt(1.0 - float64(alpha*alpha)))
			for k := 0; k < dim; k++ {
				v[k] = alpha*query[k] + beta*v[k]
			}
			v = NormalizeL2(v)
		}
		exactVecs[id] = v
		idx.Upsert(id, fmt.Sprintf("h_%03d", i), "ignored doc text", v)
	}
	if idx.Count() != count {
		t.Fatalf("expected count=%d, got %d", count, idx.Count())
	}

	// Re-upsert existing key should update in place without growing count.
	updatedVec := randNormVec()
	exactVecs["t_017"] = updatedVec
	idx.Upsert("t_017", "h_017_v2", "new doc text", updatedVec)
	if idx.Count() != count {
		t.Fatalf("expected count=%d after in-place upsert, got %d", count, idx.Count())
	}
	if !idx.HasHash("t_017", "h_017_v2") || idx.HasHash("t_017", "h_017") {
		t.Fatalf("expected updated hash for t_017")
	}

	type pair struct {
		id    string
		score float32
	}
	exact := make([]pair, 0, count)
	for id, v := range exactVecs {
		exact = append(exact, pair{id: id, score: Dot(query, v)})
	}
	sort.Slice(exact, func(i, j int) bool { return exact[i].score > exact[j].score })

	hits, stats := idx.SearchWithStats(query, count, -2)
	if stats.Count != count || len(hits) != count {
		t.Fatalf("expected %d hits, got stats.Count=%d len=%d", count, stats.Count, len(hits))
	}

	sq8Score := make(map[string]float32, count)
	for _, h := range hits {
		sq8Score[h.TrackID] = h.Score
		if h.DocText != "" {
			t.Fatalf("expected DocText not retained in memory, got %q", h.DocText)
		}
	}
	var maxErr float64
	for id, v := range exactVecs {
		diff := math.Abs(float64(sq8Score[id] - Dot(query, v)))
		if diff > maxErr {
			maxErr = diff
		}
	}
	if maxErr >= 0.003 {
		t.Fatalf("SQ8 max cosine error too high: %.6f (want < 0.003)", maxErr)
	}
	for i := 0; i < 5; i++ {
		if hits[i].TrackID != exact[i].id {
			t.Fatalf("top-%d mismatch: got %s (%.6f), want %s (%.6f)", i+1, hits[i].TrackID, hits[i].Score, exact[i].id, exact[i].score)
		}
	}
}

func TestVectorIndex_StreamingLoadFromStoreAndCatalog(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "streaming_vec.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = store.Close() }()

	col := &domain.Collection{SourceID: "bilibili", ExternalID: "BVSTREAM", Kind: "single", Title: "合集"}
	_ = store.UpsertCollection(ctx, col)
	asset := &domain.MediaAsset{CollectionID: col.ID, SourceID: "bilibili", ExternalID: "BVSTREAM", Title: "合集"}
	_ = store.UpsertMediaAsset(ctx, asset)
	_ = store.UpsertTrack(ctx, &domain.Track{ID: "t1", AssetID: asset.ID, CollectionID: col.ID, TrackNo: 1, Title: "晴天"})
	_ = store.UpsertTrack(ctx, &domain.Track{ID: "t2", AssetID: asset.ID, CollectionID: col.ID, TrackNo: 2, Title: "夜曲"})

	const model = "gemini-embedding-001"
	const dim = 4
	_ = store.UpsertTrackEmbedding(ctx, &domain.TrackEmbedding{
		TrackID:    "t1",
		Model:      model,
		Dim:        dim,
		DocHash:    "hash_t1",
		DocText:    "晴天 doc",
		VectorBlob: EncodeFloat32s([]float32{1, 0, 0, 0}),
	})
	_ = store.UpsertTrackEmbedding(ctx, &domain.TrackEmbedding{
		TrackID:    "t2",
		Model:      model,
		Dim:        dim,
		DocHash:    "hash_t2",
		DocText:    "夜曲 doc",
		VectorBlob: EncodeFloat32s([]float32{0, 1, 0, 0}),
	})

	catIDs, err := store.UpsertCatalogSongsReturningIDs(ctx, []domain.CatalogSong{
		{SourcePlatform: "netease", ExternalID: "c1", Title: "Cat One", Artist: "A"},
		{SourcePlatform: "netease", ExternalID: "c2", Title: "Cat Two", Artist: "B"},
	})
	if err != nil || len(catIDs) != 2 {
		t.Fatalf("UpsertCatalogSongsReturningIDs failed: err=%v ids=%v", err, catIDs)
	}
	_ = store.UpsertCatalogEmbedding(ctx, &domain.CatalogEmbedding{
		CatalogID:  catIDs[0],
		Model:      model,
		Dim:        dim,
		DocHash:    "hash_c1",
		DocText:    "cat1 doc",
		VectorBlob: EncodeFloat32s([]float32{0.95, 0.3, 0, 0}),
	})
	_ = store.UpsertCatalogEmbedding(ctx, &domain.CatalogEmbedding{
		CatalogID:  catIDs[1],
		Model:      model,
		Dim:        dim,
		DocHash:    "hash_c2",
		DocText:    "cat2 doc",
		VectorBlob: EncodeFloat32s([]float32{0, 0.2, 0.98, 0}),
	})

	idx := NewVectorIndex(model, dim)
	tn, err := idx.LoadFromStore(ctx, store, model, dim)
	if err != nil || tn != 2 {
		t.Fatalf("LoadFromStore: n=%d err=%v", tn, err)
	}
	cn, err := idx.LoadCatalogFromStore(ctx, store, model, dim)
	if err != nil || cn != 2 {
		t.Fatalf("LoadCatalogFromStore: n=%d err=%v", cn, err)
	}
	if idx.Count() != 4 {
		t.Fatalf("expected total count=4, got %d", idx.Count())
	}
	if !idx.HasHash("t1", "hash_t1") || !idx.HasHash(catIDs[0], "hash_c1") {
		t.Fatalf("expected hashes preserved across streaming track + catalog loads")
	}

	hits, stats := idx.SearchWithStats([]float32{1, 0, 0, 0}, 2, 0.5)
	if stats.Count != 4 || len(hits) != 2 || hits[0].TrackID != "t1" || hits[1].TrackID != catIDs[0] {
		t.Fatalf("unexpected SearchWithStats: stats=%+v hits=%+v", stats, hits)
	}

	ids, scores, bestSeeds := idx.RecommendByTaste(map[string]float64{"t1": 2.0}, map[string]float64{"t2": 1.0}, 1)
	if len(ids) != 3 || len(scores) != 3 || len(bestSeeds) != 3 {
		t.Fatalf("expected 2 library tracks + 1 catalog hit, got ids=%v scores=%v", ids, scores)
	}
	if ids[len(ids)-1] != catIDs[0] {
		t.Fatalf("expected top catalog recommendation %s, got %s", catIDs[0], ids[len(ids)-1])
	}
}

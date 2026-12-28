package ai

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"math"
	"regexp"
	"sort"
	"strings"
	"sync"

	"xmusic/internal/domain"
	"xmusic/internal/repo"
)

var lrcTagRe = regexp.MustCompile(`\[[^\]]{1,24}\]`)

type VectorHit struct {
	TrackID string
	Score   float32
	DocText string
}

type VectorSearchStats struct {
	Count  int
	Mean   float32
	StdDev float32
	P50    float32
	Max    float32
}

type indexEntry struct {
	vec     []float32
	docHash string
	docText string
}

// VectorIndex is a pure-Go, zero-CGO thread-safe in-memory cosine similarity index.
type VectorIndex struct {
	mu      sync.RWMutex
	model   string
	dim     int
	entries map[string]indexEntry
}

func NewVectorIndex(model string, dim int) *VectorIndex {
	return &VectorIndex{
		model:   model,
		dim:     dim,
		entries: make(map[string]indexEntry),
	}
}

func (idx *VectorIndex) Reset(model string, dim int) {
	idx.mu.Lock()
	idx.model = model
	idx.dim = dim
	idx.entries = make(map[string]indexEntry)
	idx.mu.Unlock()
}

func (idx *VectorIndex) ModelAndDim() (string, int) {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	return idx.model, idx.dim
}

func (idx *VectorIndex) Count() int {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	return len(idx.entries)
}

func (idx *VectorIndex) HasHash(trackID, docHash string) bool {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	e, ok := idx.entries[trackID]
	return ok && e.docHash == docHash
}

func (idx *VectorIndex) Upsert(trackID, docHash, docText string, vec []float32) {
	if len(vec) == 0 {
		return
	}
	norm := NormalizeL2(vec)
	idx.mu.Lock()
	if idx.dim > 0 && len(norm) != idx.dim {
		idx.mu.Unlock()
		return
	}
	idx.entries[trackID] = indexEntry{
		vec:     norm,
		docHash: docHash,
		docText: docText,
	}
	idx.mu.Unlock()
}

func (idx *VectorIndex) LoadFromStore(ctx context.Context, store repo.Store, model string, dim int) (int, error) {
	rows, err := store.ListTrackEmbeddings(ctx, model, dim)
	if err != nil {
		return 0, err
	}
	next := make(map[string]indexEntry, len(rows))
	for _, r := range rows {
		vec := DecodeFloat32s(r.VectorBlob)
		if dim > 0 && len(vec) != dim {
			continue
		}
		next[r.TrackID] = indexEntry{
			vec:     NormalizeL2(vec),
			docHash: r.DocHash,
			docText: r.DocText,
		}
	}
	idx.mu.Lock()
	idx.model = model
	idx.dim = dim
	idx.entries = next
	idx.mu.Unlock()
	return len(next), nil
}

// LoadCatalogFromStore merges catalog_embeddings into the existing index (keys start with "cat_").
func (idx *VectorIndex) LoadCatalogFromStore(ctx context.Context, store repo.Store, model string, dim int) (int, error) {
	rows, err := store.ListCatalogEmbeddings(ctx, model, dim)
	if err != nil {
		return 0, err
	}
	idx.mu.Lock()
	if idx.model == "" {
		idx.model = model
	}
	if idx.dim == 0 {
		idx.dim = dim
	}
	loaded := 0
	for _, r := range rows {
		vec := DecodeFloat32s(r.VectorBlob)
		if dim > 0 && len(vec) != dim {
			continue
		}
		idx.entries[r.CatalogID] = indexEntry{
			vec:     NormalizeL2(vec),
			docHash: r.DocHash,
			docText: r.DocText,
		}
		loaded++
	}
	idx.mu.Unlock()
	return loaded, nil
}

func (idx *VectorIndex) Search(queryVec []float32, topK int, minScore float32) []VectorHit {
	hits, _ := idx.SearchWithStats(queryVec, topK, minScore)
	return hits
}

func (idx *VectorIndex) SearchWithStats(queryVec []float32, topK int, minScore float32) ([]VectorHit, VectorSearchStats) {
	var stats VectorSearchStats
	if len(queryVec) == 0 || topK <= 0 {
		return nil, stats
	}
	q := NormalizeL2(queryVec)
	idx.mu.RLock()
	if idx.dim > 0 && len(q) != idx.dim {
		idx.mu.RUnlock()
		return nil, stats
	}
	allScores := make([]float32, 0, len(idx.entries))
	hits := make([]VectorHit, 0, len(idx.entries))
	var sum float64
	var maxScore float32 = -2
	for id, e := range idx.entries {
		if len(e.vec) != len(q) {
			continue
		}
		score := Dot(q, e.vec)
		allScores = append(allScores, score)
		sum += float64(score)
		if score > maxScore {
			maxScore = score
		}
		if score >= minScore {
			hits = append(hits, VectorHit{
				TrackID: id,
				Score:   score,
				DocText: e.docText,
			})
		}
	}
	idx.mu.RUnlock()

	if n := len(allScores); n > 0 {
		mean := sum / float64(n)
		var variance float64
		for _, s := range allScores {
			d := float64(s) - mean
			variance += d * d
		}
		sort.Slice(allScores, func(i, j int) bool {
			return allScores[i] < allScores[j]
		})
		stats = VectorSearchStats{
			Count:  n,
			Mean:   float32(mean),
			StdDev: float32(math.Sqrt(variance / float64(n))),
			P50:    allScores[n/2],
			Max:    maxScore,
		}
	}

	sort.Slice(hits, func(i, j int) bool {
		return hits[i].Score > hits[j].Score
	})
	if len(hits) > topK {
		hits = hits[:topK]
	}
	return hits, stats
}

// RecommendByTaste scores the entire in-memory embedding index against a user's
// multi-interest positive taste clusters (global centroid + up to 4 diverse seed clusters)
// minus a gentle negative vector (dislikes / repeated early skips).
// Returned scores are z-score normalized across all scanned items (clamped to [-2.5, 4.0]).
// All non-"cat_" library tracks are included in the output alongside the topK catalog hits.
func (s *Service) RecommendByTaste(positiveWeights, negativeWeights map[string]float64, topK int) (ids []string, scores []float32, bestSeeds []string) {
	if s == nil || s.vecIndex == nil || len(positiveWeights) == 0 || topK <= 0 {
		return nil, nil, nil
	}
	return s.vecIndex.RecommendByTaste(positiveWeights, negativeWeights, topK)
}

func (idx *VectorIndex) RecommendByTaste(positiveWeights, negativeWeights map[string]float64, topK int) (ids []string, scores []float32, bestSeeds []string) {
	type seedVec struct {
		id     string
		weight float64
		vec    []float32
	}

	idx.mu.RLock()
	dim := idx.dim
	if dim <= 0 || len(idx.entries) == 0 {
		idx.mu.RUnlock()
		return nil, nil, nil
	}

	posSeeds := make([]seedVec, 0, min(len(positiveWeights), 40))
	for id, w := range positiveWeights {
		if w <= 0 {
			continue
		}
		e, ok := idx.entries[id]
		if !ok || len(e.vec) != dim {
			continue
		}
		posSeeds = append(posSeeds, seedVec{id: id, weight: w, vec: e.vec})
	}
	if len(posSeeds) == 0 {
		idx.mu.RUnlock()
		return nil, nil, nil
	}

	sort.Slice(posSeeds, func(i, j int) bool {
		return posSeeds[i].weight > posSeeds[j].weight
	})
	if len(posSeeds) > 36 {
		posSeeds = posSeeds[:36]
	}

	// Build weighted global positive centroid.
	globalSum := make([]float32, dim)
	for _, sd := range posSeeds {
		wf := float32(sd.weight)
		for k := 0; k < dim; k++ {
			globalSum[k] += wf * sd.vec[k]
		}
	}
	globalCentroid := NormalizeL2(globalSum)

	// Greedily pick up to 4 diverse cluster seeds to preserve multi-interest tastes
	// (e.g. folk + Mandopop + rock + ancient style) instead of blurring them into one average.
	const maxClusters = 4
	clusters := make([]seedVec, 0, maxClusters)
	for _, cand := range posSeeds {
		if len(clusters) >= maxClusters {
			break
		}
		diverse := true
		for _, cl := range clusters {
			if Dot(cand.vec, cl.vec) > 0.84 {
				diverse = false
				break
			}
		}
		if diverse {
			clusters = append(clusters, cand)
		}
	}

	// Build gentle negative vector from dislikes / repeated early skips.
	var negCentroid []float32
	negSum := make([]float32, dim)
	negCount := 0
	for id, nw := range negativeWeights {
		if nw <= 0 {
			continue
		}
		e, ok := idx.entries[id]
		if !ok || len(e.vec) != dim {
			continue
		}
		wf := float32(nw)
		for k := 0; k < dim; k++ {
			negSum[k] += wf * e.vec[k]
		}
		negCount++
	}
	if negCount > 0 {
		negCentroid = NormalizeL2(negSum)
	}

	type rawHit struct {
		id       string
		raw      float32
		bestSeed string
		isCat    bool
	}
	allHits := make([]rawHit, 0, len(idx.entries))
	var sum float64
	for id, e := range idx.entries {
		if len(e.vec) != dim {
			continue
		}
		gSim := Dot(globalCentroid, e.vec)
		bestSim := gSim
		bestSeed := clusters[0].id
		for i, cl := range clusters {
			sim := Dot(cl.vec, e.vec)
			if i == 0 || sim > bestSim {
				bestSim = sim
				bestSeed = cl.id
			}
		}
		raw := 0.62*bestSim + 0.38*gSim
		if negCentroid != nil {
			ns := Dot(negCentroid, e.vec)
			if ns > 0 {
				raw -= 0.18 * ns
			}
		}
		allHits = append(allHits, rawHit{
			id:       id,
			raw:      raw,
			bestSeed: bestSeed,
			isCat:    strings.HasPrefix(id, "cat_"),
		})
		sum += float64(raw)
	}
	idx.mu.RUnlock()

	n := len(allHits)
	if n == 0 {
		return nil, nil, nil
	}
	mean := sum / float64(n)
	var variance float64
	for _, h := range allHits {
		d := float64(h.raw) - mean
		variance += d * d
	}
	stdDev := float32(math.Sqrt(variance / float64(n)))
	if stdDev < 1e-4 {
		stdDev = 1.0
	}

	// Keep ALL library tracks (small) + topK catalog songs (sorted descending).
	catHits := make([]rawHit, 0, min(n, 2048))
	ids = make([]string, 0, topK+600)
	scores = make([]float32, 0, topK+600)
	bestSeeds = make([]string, 0, topK+600)

	normZ := func(raw float32) float32 {
		z := (raw - float32(mean)) / stdDev
		if z < -2.5 {
			return -2.5
		}
		if z > 4.0 {
			return 4.0
		}
		return z
	}

	for _, h := range allHits {
		if h.isCat {
			catHits = append(catHits, h)
		} else {
			ids = append(ids, h.id)
			scores = append(scores, normZ(h.raw))
			bestSeeds = append(bestSeeds, h.bestSeed)
		}
	}

	sort.Slice(catHits, func(i, j int) bool {
		return catHits[i].raw > catHits[j].raw
	})
	if len(catHits) > topK {
		catHits = catHits[:topK]
	}
	for _, h := range catHits {
		ids = append(ids, h.id)
		scores = append(scores, normZ(h.raw))
		bestSeeds = append(bestSeeds, h.bestSeed)
	}
	return ids, scores, bestSeeds
}

func NormalizeL2(v []float32) []float32 {
	out := make([]float32, len(v))
	var sum float64
	for _, x := range v {
		sum += float64(x) * float64(x)
	}
	if sum == 0 {
		copy(out, v)
		return out
	}
	inv := float32(1.0 / math.Sqrt(sum))
	for i, x := range v {
		out[i] = x * inv
	}
	return out
}

func Dot(a, b []float32) float32 {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	var s float32
	for i := 0; i < n; i++ {
		s += a[i] * b[i]
	}
	return s
}

func EncodeFloat32s(v []float32) []byte {
	buf := make([]byte, len(v)*4)
	for i, x := range v {
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(x))
	}
	return buf
}

func DecodeFloat32s(b []byte) []float32 {
	if len(b)%4 != 0 {
		return nil
	}
	n := len(b) / 4
	out := make([]float32, n)
	for i := 0; i < n; i++ {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return out
}

func StripLyricsTimestamps(raw string, maxRunes int) string {
	if raw == "" {
		return ""
	}
	cleaned := lrcTagRe.ReplaceAllString(raw, " ")
	var parts []string
	for _, line := range strings.Split(cleaned, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.Contains(line, "作词") || strings.Contains(line, "作曲") || strings.Contains(line, "编曲") || strings.Contains(line, "制作人") || strings.Contains(line, "版权") {
			continue
		}
		parts = append(parts, line)
	}
	joined := strings.Join(parts, " / ")
	runes := []rune(joined)
	if maxRunes > 0 && len(runes) > maxRunes {
		return string(runes[:maxRunes])
	}
	return joined
}

// BuildTrackDocument constructs a rich semantic representation for RAG embedding & hashing.
func BuildTrackDocument(tv *domain.TrackView, lyricsText string) (string, string) {
	if tv == nil {
		return "", ""
	}
	var b strings.Builder
	b.WriteString("歌曲: ")
	b.WriteString(strings.TrimSpace(tv.Title))
	if strings.TrimSpace(tv.Artist) != "" {
		b.WriteString(" | 歌手: ")
		b.WriteString(strings.TrimSpace(tv.Artist))
	}
	if strings.TrimSpace(tv.Album) != "" {
		b.WriteString(" | 专辑: ")
		b.WriteString(strings.TrimSpace(tv.Album))
	}
	if strings.TrimSpace(tv.AIVersionTag) != "" {
		b.WriteString(" | 版本: ")
		b.WriteString(strings.TrimSpace(tv.AIVersionTag))
	}
	if strings.TrimSpace(tv.Genre) != "" {
		b.WriteString(" | 流派: ")
		b.WriteString(strings.TrimSpace(tv.Genre))
	}
	if strings.TrimSpace(tv.Mood) != "" {
		b.WriteString(" | 情绪: ")
		b.WriteString(strings.TrimSpace(tv.Mood))
	}
	if strings.TrimSpace(tv.Scene) != "" {
		b.WriteString(" | 场景: ")
		b.WriteString(strings.TrimSpace(tv.Scene))
	}
	if strings.TrimSpace(tv.Language) != "" {
		b.WriteString(" | 语种: ")
		b.WriteString(strings.TrimSpace(tv.Language))
	}
	if strings.TrimSpace(tv.Era) != "" {
		b.WriteString(" | 年代: ")
		b.WriteString(strings.TrimSpace(tv.Era))
	}
	if len(tv.Tags) > 0 {
		names := make([]string, 0, len(tv.Tags))
		for _, tg := range tv.Tags {
			if strings.TrimSpace(tg.Name) != "" {
				names = append(names, strings.TrimSpace(tg.Name))
			}
		}
		if len(names) > 0 {
			b.WriteString(" | 标签: ")
			b.WriteString(strings.Join(names, ", "))
		}
	}
	if strings.TrimSpace(tv.AISummary) != "" {
		b.WriteString(" | 听感描述: ")
		b.WriteString(strings.TrimSpace(tv.AISummary))
	}
	if snippet := StripLyricsTimestamps(lyricsText, 220); snippet != "" {
		b.WriteString(" | 歌词意境: ")
		b.WriteString(snippet)
	}
	doc := b.String()
	sum := sha256.Sum256([]byte(doc))
	return doc, hex.EncodeToString(sum[:16])
}

// BuildCatalogDocument builds a rich semantic document for an un-downloaded catalog song
// incorporating metadata, genre/mood/scene/language taxonomy, AI summary, and lyrics snippet.
func BuildCatalogDocument(cs *domain.CatalogSong) (string, string) {
	if cs == nil {
		return "", ""
	}
	var b strings.Builder
	b.WriteString("歌曲: ")
	b.WriteString(strings.TrimSpace(cs.Title))
	if strings.TrimSpace(cs.Artist) != "" {
		b.WriteString(" | 歌手: ")
		b.WriteString(strings.TrimSpace(cs.Artist))
	}
	if strings.TrimSpace(cs.Album) != "" {
		b.WriteString(" | 专辑: ")
		b.WriteString(strings.TrimSpace(cs.Album))
	}
	if strings.TrimSpace(cs.Genre) != "" {
		b.WriteString(" | 流派: ")
		b.WriteString(strings.TrimSpace(cs.Genre))
	}
	if strings.TrimSpace(cs.Mood) != "" {
		b.WriteString(" | 情绪: ")
		b.WriteString(strings.TrimSpace(cs.Mood))
	}
	if strings.TrimSpace(cs.Scene) != "" {
		b.WriteString(" | 场景: ")
		b.WriteString(strings.TrimSpace(cs.Scene))
	}
	if strings.TrimSpace(cs.Language) != "" {
		b.WriteString(" | 语种: ")
		b.WriteString(strings.TrimSpace(cs.Language))
	}
	if strings.TrimSpace(cs.Era) != "" {
		b.WriteString(" | 年代: ")
		b.WriteString(strings.TrimSpace(cs.Era))
	}
	if len(cs.Tags) > 0 {
		names := make([]string, 0, len(cs.Tags))
		for _, tg := range cs.Tags {
			if t := strings.TrimSpace(tg); t != "" {
				names = append(names, t)
			}
		}
		if len(names) > 0 {
			b.WriteString(" | 标签: ")
			b.WriteString(strings.Join(names, ", "))
		}
	}
	if strings.TrimSpace(cs.AISummary) != "" {
		b.WriteString(" | 听感描述: ")
		b.WriteString(strings.TrimSpace(cs.AISummary))
	}
	if snippet := StripLyricsTimestamps(cs.LyricsSnippet, 240); snippet != "" {
		b.WriteString(" | 歌词意境: ")
		b.WriteString(snippet)
	}
	doc := b.String()
	sum := sha256.Sum256([]byte(doc))
	return doc, hex.EncodeToString(sum[:16])
}

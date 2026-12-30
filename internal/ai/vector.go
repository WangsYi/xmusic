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

// VectorIndex is a pure-Go, zero-CGO thread-safe in-memory cosine similarity index
// backed by a flat SQ8 (int8) contiguous slab to minimize RAM and GC overhead.
type VectorIndex struct {
	mu       sync.RWMutex
	model    string
	dim      int
	ids      []string
	hashes   []string
	scales   []float32 // per-vector maxAbs / 127.0
	data     []int8    // flat contiguous slab of len(ids) * dim (pointer-free noscan)
	idToSlot map[string]int
}

func NewVectorIndex(model string, dim int) *VectorIndex {
	return &VectorIndex{
		model:    model,
		dim:      dim,
		idToSlot: make(map[string]int),
	}
}

func (idx *VectorIndex) Reset(model string, dim int) {
	idx.mu.Lock()
	idx.model = model
	idx.dim = dim
	idx.ids = nil
	idx.hashes = nil
	idx.scales = nil
	idx.data = nil
	idx.idToSlot = make(map[string]int)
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
	return len(idx.ids)
}

func (idx *VectorIndex) HasHash(trackID, docHash string) bool {
	idx.mu.RLock()
	slot, ok := idx.idToSlot[trackID]
	matched := ok && idx.hashes[slot] == docHash
	idx.mu.RUnlock()
	return matched
}

func (idx *VectorIndex) Upsert(trackID, docHash, _ string, vec []float32) {
	if len(vec) == 0 {
		return
	}
	norm := NormalizeL2(vec)
	idx.mu.Lock()
	if idx.dim == 0 {
		idx.dim = len(norm)
	}
	if len(norm) != idx.dim {
		idx.mu.Unlock()
		return
	}
	if idx.idToSlot == nil {
		idx.idToSlot = make(map[string]int)
	}
	if slot, ok := idx.idToSlot[trackID]; ok {
		idx.hashes[slot] = docHash
		start := slot * idx.dim
		idx.scales[slot] = quantizeNormalizedInto(norm, idx.data[start:start+idx.dim])
		idx.mu.Unlock()
		return
	}
	slot := len(idx.ids)
	start := len(idx.data)
	idx.ids = append(idx.ids, trackID)
	idx.hashes = append(idx.hashes, docHash)
	idx.data = extendInt8(idx.data, idx.dim)
	scale := quantizeNormalizedInto(norm, idx.data[start:start+idx.dim])
	idx.scales = append(idx.scales, scale)
	idx.idToSlot[trackID] = slot
	idx.mu.Unlock()
}

func (idx *VectorIndex) LoadFromStore(ctx context.Context, store repo.Store, model string, dim int) (int, error) {
	if dim <= 0 {
		return 0, nil
	}
	hint := 0
	if st, err := store.GetAIStats(ctx, model, dim); err == nil && st != nil && st.IndexedTracks > 0 {
		hint = st.IndexedTracks
	}
	ids := make([]string, 0, hint)
	hashes := make([]string, 0, hint)
	scales := make([]float32, 0, hint)
	data := make([]int8, 0, hint*dim)
	idToSlot := make(map[string]int, hint)
	tmp := make([]float32, dim)

	err := store.ForEachTrackEmbedding(ctx, model, dim, func(trackID, docHash string, vectorBlob []byte) error {
		if !decodeFloat32sInto(vectorBlob, tmp) {
			return nil
		}
		normalizeL2InPlace(tmp)
		if slot, ok := idToSlot[trackID]; ok {
			hashes[slot] = docHash
			start := slot * dim
			scales[slot] = quantizeNormalizedInto(tmp, data[start:start+dim])
			return nil
		}
		slot := len(ids)
		start := len(data)
		ids = append(ids, trackID)
		hashes = append(hashes, docHash)
		data = extendInt8(data, dim)
		scales = append(scales, quantizeNormalizedInto(tmp, data[start:start+dim]))
		idToSlot[trackID] = slot
		return nil
	})
	if err != nil {
		return 0, err
	}

	idx.mu.Lock()
	idx.model = model
	idx.dim = dim
	idx.ids = ids
	idx.hashes = hashes
	idx.scales = scales
	idx.data = data
	idx.idToSlot = idToSlot
	idx.mu.Unlock()
	return len(ids), nil
}

// LoadCatalogFromStore merges catalog_embeddings into the existing index (keys start with "cat_").
func (idx *VectorIndex) LoadCatalogFromStore(ctx context.Context, store repo.Store, model string, dim int) (int, error) {
	if dim <= 0 {
		return 0, nil
	}
	catHint := 0
	if st, err := store.GetCatalogStats(ctx); err == nil && st != nil && st.IndexedSongs > 0 {
		catHint = st.IndexedSongs
	}

	idx.mu.RLock()
	existing := 0
	if idx.dim == 0 || idx.dim == dim {
		existing = len(idx.ids)
	}
	totalHint := existing + catHint
	ids := make([]string, existing, totalHint)
	hashes := make([]string, existing, totalHint)
	scales := make([]float32, existing, totalHint)
	data := make([]int8, existing*dim, totalHint*dim)
	idToSlot := make(map[string]int, totalHint)
	if existing > 0 {
		copy(ids, idx.ids)
		copy(hashes, idx.hashes)
		copy(scales, idx.scales)
		copy(data, idx.data)
		for k, v := range idx.idToSlot {
			idToSlot[k] = v
		}
	}
	idx.mu.RUnlock()

	tmp := make([]float32, dim)
	loaded := 0
	err := store.ForEachCatalogEmbedding(ctx, model, dim, func(catalogID, docHash string, vectorBlob []byte) error {
		if !decodeFloat32sInto(vectorBlob, tmp) {
			return nil
		}
		normalizeL2InPlace(tmp)
		if slot, ok := idToSlot[catalogID]; ok {
			hashes[slot] = docHash
			start := slot * dim
			scales[slot] = quantizeNormalizedInto(tmp, data[start:start+dim])
		} else {
			slot := len(ids)
			start := len(data)
			ids = append(ids, catalogID)
			hashes = append(hashes, docHash)
			data = extendInt8(data, dim)
			scales = append(scales, quantizeNormalizedInto(tmp, data[start:start+dim]))
			idToSlot[catalogID] = slot
		}
		loaded++
		return nil
	})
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
	idx.ids = ids
	idx.hashes = hashes
	idx.scales = scales
	idx.data = data
	idx.idToSlot = idToSlot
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
	dim := idx.dim
	n := len(idx.ids)
	if (dim > 0 && len(q) != dim) || n == 0 || dim <= 0 {
		idx.mu.RUnlock()
		return nil, stats
	}
	allScores := make([]float32, n)
	hits := make([]VectorHit, 0, min(n, max(topK*2, 64)))
	var sum float64
	var maxScore float32 = -2
	for i := 0; i < n; i++ {
		start := i * dim
		score := dotQuantized(q, idx.data[start:start+dim], idx.scales[i])
		allScores[i] = score
		sum += float64(score)
		if score > maxScore {
			maxScore = score
		}
		if score >= minScore {
			hits = append(hits, VectorHit{
				TrackID: idx.ids[i],
				Score:   score,
			})
		}
	}
	idx.mu.RUnlock()

	if n > 0 {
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
	type seedSlot struct {
		id     string
		weight float64
		slot   int
	}
	type clusterSeed struct {
		id  string
		vec []float32
	}

	idx.mu.RLock()
	dim := idx.dim
	total := len(idx.ids)
	if dim <= 0 || total == 0 {
		idx.mu.RUnlock()
		return nil, nil, nil
	}

	posSeeds := make([]seedSlot, 0, min(len(positiveWeights), 40))
	for id, w := range positiveWeights {
		if w <= 0 {
			continue
		}
		slot, ok := idx.idToSlot[id]
		if !ok {
			continue
		}
		posSeeds = append(posSeeds, seedSlot{id: id, weight: w, slot: slot})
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

	seedBuf := make([]float32, dim)

	// Build weighted global positive centroid.
	globalSum := make([]float32, dim)
	for _, sd := range posSeeds {
		start := sd.slot * dim
		dequantizeInto(idx.data[start:start+dim], idx.scales[sd.slot], seedBuf)
		wf := float32(sd.weight)
		for k := 0; k < dim; k++ {
			globalSum[k] += wf * seedBuf[k]
		}
	}
	globalCentroid := NormalizeL2(globalSum)

	// Greedily pick up to 4 diverse cluster seeds to preserve multi-interest tastes
	// (e.g. folk + Mandopop + rock + ancient style) instead of blurring them into one average.
	const maxClusters = 4
	clusters := make([]clusterSeed, 0, maxClusters)
	for _, cand := range posSeeds {
		if len(clusters) >= maxClusters {
			break
		}
		start := cand.slot * dim
		dequantizeInto(idx.data[start:start+dim], idx.scales[cand.slot], seedBuf)
		diverse := true
		for _, cl := range clusters {
			if Dot(seedBuf, cl.vec) > 0.84 {
				diverse = false
				break
			}
		}
		if diverse {
			clVec := make([]float32, dim)
			copy(clVec, seedBuf)
			clusters = append(clusters, clusterSeed{id: cand.id, vec: clVec})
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
		slot, ok := idx.idToSlot[id]
		if !ok {
			continue
		}
		start := slot * dim
		dequantizeInto(idx.data[start:start+dim], idx.scales[slot], seedBuf)
		wf := float32(nw)
		for k := 0; k < dim; k++ {
			negSum[k] += wf * seedBuf[k]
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
	allHits := make([]rawHit, total)
	var sum float64
	for i := 0; i < total; i++ {
		start := i * dim
		qv := idx.data[start : start+dim]
		sc := idx.scales[i]
		gSim := dotQuantized(globalCentroid, qv, sc)
		bestSim := gSim
		bestSeed := clusters[0].id
		for ci, cl := range clusters {
			sim := dotQuantized(cl.vec, qv, sc)
			if ci == 0 || sim > bestSim {
				bestSim = sim
				bestSeed = cl.id
			}
		}
		raw := 0.62*bestSim + 0.38*gSim
		if negCentroid != nil {
			ns := dotQuantized(negCentroid, qv, sc)
			if ns > 0 {
				raw -= 0.18 * ns
			}
		}
		id := idx.ids[i]
		allHits[i] = rawHit{
			id:       id,
			raw:      raw,
			bestSeed: bestSeed,
			isCat:    strings.HasPrefix(id, "cat_"),
		}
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

func extendInt8(dst []int8, n int) []int8 {
	start := len(dst)
	if cap(dst)-start >= n {
		return dst[:start+n]
	}
	newCap := cap(dst) * 2
	if newCap < start+n {
		newCap = start + n
	}
	grown := make([]int8, start+n, newCap)
	copy(grown, dst)
	return grown
}

func normalizeL2InPlace(v []float32) bool {
	var sum float64
	for _, x := range v {
		sum += float64(x) * float64(x)
	}
	if sum == 0 {
		return false
	}
	inv := float32(1.0 / math.Sqrt(sum))
	for i, x := range v {
		v[i] = x * inv
	}
	return true
}

func decodeFloat32sInto(b []byte, dst []float32) bool {
	if len(b) != len(dst)*4 {
		return false
	}
	for i := range dst {
		dst[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return true
}

func quantizeNormalizedInto(src []float32, dst []int8) float32 {
	var maxAbs float32
	for _, x := range src {
		if x < 0 {
			x = -x
		}
		if x > maxAbs {
			maxAbs = x
		}
	}
	if maxAbs == 0 {
		for i := range dst {
			dst[i] = 0
		}
		return 0
	}
	scale := maxAbs / 127.0
	inv := 1.0 / scale
	for i, x := range src {
		q := math.Round(float64(x * inv))
		if q > 127 {
			q = 127
		} else if q < -127 {
			q = -127
		}
		dst[i] = int8(q)
	}
	return scale
}

func dotQuantized(q []float32, qv []int8, scale float32) float32 {
	if scale == 0 {
		return 0
	}
	var sum float32
	for i := 0; i < len(q); i++ {
		sum += q[i] * float32(qv[i])
	}
	return sum * scale
}

func dequantizeInto(qv []int8, scale float32, dst []float32) {
	for i, x := range qv {
		dst[i] = float32(x) * scale
	}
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

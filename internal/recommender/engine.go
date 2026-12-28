package recommender

import (
	"context"
	"fmt"
	"hash/fnv"
	"math"
	"math/rand"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"xmusic/internal/domain"
	"xmusic/internal/repo"
)

// VectorRecommender is optionally implemented by *ai.Service to supply
// zero-latency multi-interest semantic recommendations from the in-memory
// 768-dim embedding index.
type VectorRecommender interface {
	RecommendByTaste(positiveWeights, negativeWeights map[string]float64, topK int) (ids []string, scores []float32, bestSeeds []string)
}

// CatalogPoolProvider is optionally implemented by *sqlite.Store to bypass the
// popularity=100 tie starvation and fetch vector-matched + stratified catalog pools.
type CatalogPoolProvider interface {
	ListCatalogSongsByIDs(ctx context.Context, userID string, ids []string) ([]domain.CatalogSong, error)
	ListCatalogCandidatesDiverse(ctx context.Context, userID string, langs []string, genres []string, matchedLimit, exploreLimit int, deterministicSeed int64) ([]domain.CatalogSong, error)
}

type Engine struct {
	store  repo.Store
	vecRec VectorRecommender
}

func NewEngine(store repo.Store) *Engine {
	return &Engine{store: store}
}

func (e *Engine) SetVectorRecommender(vr VectorRecommender) {
	e.vecRec = vr
}

const (
	radioMinDurationMS = 60 * 1000  // never recommend < 60s short clips
	radioMaxDurationMS = 600 * 1000 // never recommend > 10m unsplit tracks in radio
	eventHalfLifeDays  = 30.0
	maxLibraryLoad     = 2000
	vectorTopKCatalog  = 450
)

func isRadioPlayableDuration(durMS int64) bool {
	if durMS <= 0 {
		return true
	}
	return durMS >= radioMinDurationMS && durMS <= radioMaxDurationMS
}

type scoredItem struct {
	track    domain.TrackView
	score    float64
	reason   string
	langKey  string
	artists  []string
	isVector bool
}

type tasteProfile struct {
	genreAff      map[string]float64
	artistAff     map[string]float64
	tagAff        map[string]float64
	moodAff       map[string]float64
	langAff       map[string]float64
	eraAff        map[string]float64
	negLangSkips  map[string]int
	negGenreSkips map[string]int
	negLangPos    map[string]float64
	negGenrePos   map[string]float64
	posVecWeights map[string]float64
	negVecWeights map[string]float64
	seedTitles    map[string]string
	eventBoost    map[string]float64
	recentPenalty map[string]float64
	dislikedCat   map[string]bool
	preferredLang string
	langShare     float64
}

func newTasteProfile() *tasteProfile {
	return &tasteProfile{
		genreAff:      map[string]float64{},
		artistAff:     map[string]float64{},
		tagAff:        map[string]float64{},
		moodAff:       map[string]float64{},
		langAff:       map[string]float64{},
		eraAff:        map[string]float64{},
		negLangSkips:  map[string]int{},
		negGenreSkips: map[string]int{},
		negLangPos:    map[string]float64{},
		negGenrePos:   map[string]float64{},
		posVecWeights: map[string]float64{},
		negVecWeights: map[string]float64{},
		seedTitles:    map[string]string{},
		eventBoost:    map[string]float64{},
		recentPenalty: map[string]float64{},
		dislikedCat:   map[string]bool{},
	}
}

func (tp *tasteProfile) addPositive(id, title, artist, genre, mood, lang, era string, tags []string, w float64) {
	if w <= 0 {
		return
	}
	if id != "" {
		tp.posVecWeights[id] += w
		if title != "" {
			tp.seedTitles[id] = title
		}
	}
	if g := cleanTax(genre); g != "" {
		tp.genreAff[g] += w
		tp.negGenrePos[g] += w
	}
	if m := cleanTax(mood); m != "" {
		tp.moodAff[m] += w
	}
	if l := canonicalLanguage(lang); l != "" {
		tp.langAff[l] += w
		tp.negLangPos[l] += w
	}
	if er := cleanTax(era); er != "" {
		tp.eraAff[er] += w
	}
	for _, a := range splitArtists(artist) {
		tp.artistAff[strings.ToLower(a)] += w
	}
	for _, tg := range tags {
		if k := strings.ToLower(strings.TrimSpace(tg)); k != "" && utf8.RuneCountInString(k) <= 10 {
			tp.tagAff[k] += w
		}
	}
}

func (tp *tasteProfile) addNegative(id, artist, genre, lang string, w float64, isHardDislike bool) {
	if w <= 0 {
		return
	}
	if id != "" {
		tp.negVecWeights[id] += w
	}
	if g := cleanTax(genre); g != "" {
		tp.negGenreSkips[g]++
	}
	if l := canonicalLanguage(lang); l != "" {
		tp.negLangSkips[l]++
	}
	if isHardDislike {
		for _, a := range splitArtists(artist) {
			tp.artistAff[strings.ToLower(a)] -= w * 0.8
		}
	}
}

func (tp *tasteProfile) finalize() {
	total := 0.0
	bestLang := ""
	bestVal := 0.0
	for l, v := range tp.langAff {
		if v <= 0 {
			continue
		}
		total += v
		if v > bestVal {
			bestVal = v
			bestLang = l
		}
	}
	if total > 0 && bestLang != "" {
		tp.preferredLang = bestLang
		tp.langShare = bestVal / total
	}
}

func (tp *tasteProfile) topLanguages(maxN int) []string {
	type kv struct {
		k string
		v float64
	}
	list := make([]kv, 0, len(tp.langAff))
	for k, v := range tp.langAff {
		if v > 0 {
			list = append(list, kv{k, v})
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].v > list[j].v })
	if len(list) > maxN {
		list = list[:maxN]
	}
	out := make([]string, len(list))
	for i, it := range list {
		out[i] = it.k
	}
	return out
}

func (tp *tasteProfile) topGenres(maxN int) []string {
	type kv struct {
		k string
		v float64
	}
	list := make([]kv, 0, len(tp.genreAff))
	for k, v := range tp.genreAff {
		if v > 0 {
			list = append(list, kv{k, v})
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].v > list[j].v })
	if len(list) > maxN {
		list = list[:maxN]
	}
	out := make([]string, len(list))
	for i, it := range list {
		out[i] = it.k
	}
	return out
}

func (tp *tasteProfile) languageAversion(lang string) float64 {
	l := canonicalLanguage(lang)
	if l == "" {
		return 0
	}
	// 1) Explicit skip-vs-positive ratio (gentle, only kicks in with >= 2 early skips).
	skips := tp.negLangSkips[l]
	pos := tp.negLangPos[l]
	pen := 0.0
	if skips >= 2 && float64(skips) > pos*0.5 {
		pen += minFloat(float64(skips)*0.22, 1.1)
	}
	// 2) Dominant-language preference: if user history is strongly Mandarin (e.g. >70%),
	// softly nudge completely un-preferred languages down so random English/K-pop doesn't flood roam.
	if tp.preferredLang != "" && tp.langShare >= 0.70 && l != tp.preferredLang && pos < 1.5 {
		pen += 0.85
	}
	return pen
}

func (tp *tasteProfile) genreAversion(genre string) float64 {
	g := cleanTax(genre)
	if g == "" {
		return 0
	}
	skips := tp.negGenreSkips[g]
	pos := tp.negGenrePos[g]
	if skips >= 3 && float64(skips) > pos {
		return minFloat(float64(skips-2)*0.2, 0.9)
	}
	return 0
}

func (e *Engine) loadAllLibraryTracks(ctx context.Context, userID string) ([]domain.TrackView, error) {
	const pageSize = 500
	var out []domain.TrackView
	for offset := 0; offset < maxLibraryLoad; offset += pageSize {
		page, err := e.store.ListTracks(ctx, repo.ListTracksFilter{
			UserID: userID,
			Limit:  pageSize,
			Offset: offset,
		})
		if err != nil {
			if len(out) > 0 {
				return out, nil
			}
			return nil, err
		}
		out = append(out, page...)
		if len(page) < pageSize {
			break
		}
	}
	return out, nil
}

func (e *Engine) Recommend(ctx context.Context, req domain.RecommendRequest) (*domain.RecommendResult, error) {
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		mode = "default"
	}
	limit := req.Limit
	if limit <= 0 || limit > 100 {
		if mode == "daily" {
			limit = 20
		} else {
			limit = 25
		}
	}
	userID := req.UserID
	if userID == "" {
		userID = repo.DefaultUserID
	}

	all, err := e.loadAllLibraryTracks(ctx, userID)
	if err != nil {
		return nil, err
	}
	trackByID := make(map[string]*domain.TrackView, len(all))
	localDedup := make(map[string]bool, len(all))
	var seedTrack *domain.TrackView
	for i := range all {
		tr := &all[i]
		trackByID[tr.ID] = tr
		if k := normalizeDedup(tr.Title, tr.Artist); k != "" {
			localDedup[k] = true
		}
		if req.SeedTrackID != "" && tr.ID == req.SeedTrackID {
			seedTrack = tr
		}
	}

	now := time.Now()
	nowMS := now.UnixMilli()
	tp := newTasteProfile()

	// 1. Time-decayed play events (up to 300 events instead of only last 40).
	recentEvents, _ := e.store.ListRecentPlayEvents(ctx, userID, 300)
	for i, ev := range recentEvents {
		if i < 35 {
			// Short-term repeat avoidance (only for tracks actually played or skipped recently).
			if ev.EndReason != "error_skip" && ev.EndReason != "stream" {
				decay := float64(35-i) / 35.0
				if p := 3.6 * decay; p > tp.recentPenalty[ev.TrackID] {
					tp.recentPenalty[ev.TrackID] = p
				}
			}
		}
		tr := trackByID[ev.TrackID]
		if tr == nil || tr.IsDisliked {
			continue
		}
		ageDays := 0.0
		if ev.StartedAt > 0 && nowMS > ev.StartedAt {
			ageDays = float64(nowMS-ev.StartedAt) / (86400 * 1000)
		}
		timeDecay := math.Exp(-ageDays * math.Ln2 / eventHalfLifeDays)

		switch ev.EndReason {
		case "repeat":
			tp.eventBoost[ev.TrackID] += 2.6 * timeDecay
		case "completed":
			tp.eventBoost[ev.TrackID] += 1.6 * timeDecay
		case "mid_skip":
			// Listening past 55% or 2+ minutes before hitting Next is a STRONG positive signal!
			if ev.CompletionRatio >= 0.85 || ev.PlayedMS >= 180000 {
				tp.eventBoost[ev.TrackID] += 1.5 * timeDecay
			} else if ev.CompletionRatio >= 0.55 || ev.PlayedMS >= 120000 {
				tp.eventBoost[ev.TrackID] += 0.8 * timeDecay
			} else if ev.CompletionRatio < 0.25 && ev.PlayedMS < 45000 {
				tp.eventBoost[ev.TrackID] -= 0.35 * timeDecay
			}
		case "early_skip":
			if ev.PlayedMS < 30000 && !tr.IsStarred {
				tp.addNegative(tr.ID, tr.Artist, tr.Genre, tr.Language, 0.45*timeDecay, false)
			}
		case "error_skip", "stream", "started":
			// Never penalize network/source errors or stream starts.
		default:
			if ev.CompletionRatio >= 0.70 || ev.PlayedMS >= 150000 {
				tp.eventBoost[ev.TrackID] += 1.0 * timeDecay
			}
		}
	}

	// 2. Library track explicit + implicit taste signals (stars, affinity, completion-aware events).
	for i := range all {
		tr := &all[i]
		if tr.IsDisliked {
			tp.addNegative(tr.ID, tr.Artist, tr.Genre, tr.Language, 2.5, true)
			continue
		}
		w := maxFloat(0, tr.AffinityScore) + maxFloat(0, tp.eventBoost[tr.ID])
		if tr.IsStarred {
			w += 4.0
		}
		if w > 0 {
			tagNames := make([]string, 0, len(tr.Tags))
			for _, tg := range tr.Tags {
				tagNames = append(tagNames, tg.Name)
			}
			tp.addPositive(tr.ID, tr.Title, tr.Artist, tr.Genre, tr.Mood, tr.Language, tr.Era, tagNames, w)
		}
	}

	// 3. Curated user playlists (personal hand-created playlists + imported lists get equal weight;
	// bulk-downloaded collection:* bundles get dampened so they don't dilute personal taste).
	// Skip system:favorites (already accounted for via IsStarred +4.0 weight).
	if pls, perr := e.store.ListPlaylists(ctx, userID); perr == nil && len(pls) > 0 {
		for _, pl := range pls {
			if pl.Kind == "smart" || pl.SourceOrigin == repo.FavoritesPlaylistOrigin {
				continue
			}
			// Only read the user's own playlists (not public browse lists owned by others).
			if pl.UserID != "" && pl.UserID != userID {
				continue
			}
			items, terr := e.store.ListPlaylistTracksForUser(ctx, userID, pl.ID)
			if terr != nil || len(items) == 0 {
				continue
			}
			baseW := playlistTasteWeight(pl, len(items))
			if baseW <= 0 {
				continue
			}
			for _, it := range items {
				if it.IsDisliked || it.IsStarred {
					continue
				}
				tagNames := make([]string, 0, len(it.Tags))
				for _, tg := range it.Tags {
					tagNames = append(tagNames, tg.Name)
				}
				tp.addPositive(it.ID, it.Title, it.Artist, it.Genre, it.Mood, it.Language, it.Era, tagNames, baseW)
			}
		}
	}
	tp.finalize()

	// 4. Multi-interest semantic retrieval over in-memory 768-dim vector index (zero API cost).
	vecScores := map[string]float32{}
	vecBestSeed := map[string]string{}
	var vecCatIDs []string
	if e.vecRec != nil {
		var qPos map[string]float64
		if mode == "similar" && seedTrack != nil {
			qPos = map[string]float64{seedTrack.ID: 1.0}
		} else if len(tp.posVecWeights) > 0 {
			qPos = tp.posVecWeights
		}
		if len(qPos) > 0 {
			ids, scores, bestSeeds := e.vecRec.RecommendByTaste(qPos, tp.negVecWeights, vectorTopKCatalog)
			vecCatIDs = make([]string, 0, minInt(len(ids), vectorTopKCatalog))
			for i, id := range ids {
				vecScores[id] = scores[i]
				if i < len(bestSeeds) {
					vecBestSeed[id] = bestSeeds[i]
				}
				if repo.IsCatalogID(id) {
					vecCatIDs = append(vecCatIDs, id)
				}
			}
		}
	}

	hour := now.Hour()
	isLateNight := hour >= 22 || hour < 6
	seed := now.UnixNano()
	if mode == "daily" && !req.Refresh {
		h := fnv.New64a()
		_, _ = h.Write([]byte(userID + ":" + now.Format("2006-01-02")))
		seed = int64(h.Sum64())
	}
	rng := rand.New(rand.NewSource(seed))

	excludeSet := make(map[string]bool, len(req.ExcludeIDs))
	for _, rawID := range req.ExcludeIDs {
		if id := strings.TrimSpace(rawID); id != "" {
			excludeSet[id] = true
		}
	}

	// 5. Score library tracks.
	localPrimary := make([]scoredItem, 0, len(all))
	fallback := make([]scoredItem, 0)
	for _, tr := range all {
		if tr.IsDisliked || !isRadioPlayableDuration(tr.DurationMS) {
			continue
		}
		if mode == "similar" && seedTrack != nil && tr.ID == seedTrack.ID {
			continue
		}
		vs, hasVec := vecScores[tr.ID]
		seedID := vecBestSeed[tr.ID]
		seedTitle := ""
		if seedID != "" && seedID != tr.ID {
			seedTitle = tp.seedTitles[seedID]
		}
		sc, reason := scoreTrack(tr, mode, req.Vibe, seedTrack, tp, float64(vs), hasVec, seedTitle, isLateNight, rng)
		item := scoredItem{
			track:    tr,
			score:    sc,
			reason:   reason,
			langKey:  canonicalLanguage(tr.Language),
			artists:  splitArtists(tr.Artist),
			isVector: hasVec && vs > 0.6,
		}
		if excludeSet[tr.ID] {
			item.score += rng.Float64() * 1.4
			fallback = append(fallback, item)
		} else {
			localPrimary = append(localPrimary, item)
		}
	}

	// 6. Score stratified + vector-retrieved catalog candidates across the ENTIRE 81k catalog.
	includeCatalog := mode != "familiar" && mode != "recent_loved"
	catalogPrimary := make([]scoredItem, 0)
	if includeCatalog {
		detSeed := int64(-1)
		if mode == "daily" && !req.Refresh {
			detSeed = seed
		}
		catSongs := e.loadCatalogPool(ctx, userID, vecCatIDs, tp, mode, detSeed)
		seenCat := make(map[string]bool, len(catSongs))
		for _, cs := range catSongs {
			if seenCat[cs.ID] || !isRadioPlayableDuration(cs.DurationMS) {
				continue
			}
			seenCat[cs.ID] = true
			if k := normalizeDedup(cs.Title, cs.Artist); k != "" && localDedup[k] {
				continue
			}
			tags := make([]domain.Tag, 0, len(cs.Tags))
			for _, tn := range cs.Tags {
				if tn != "" {
					tags = append(tags, domain.Tag{Name: tn, Category: "catalog"})
				}
			}
			tv := domain.TrackView{
				Track: domain.Track{
					ID:         cs.ID,
					Title:      cs.Title,
					Artist:     cs.Artist,
					Album:      cs.Album,
					DurationMS: cs.DurationMS,
					CoverURL:   cs.CoverURL,
					Genre:      cs.Genre,
					Mood:       cs.Mood,
					Scene:      cs.Scene,
					Language:   cs.Language,
					Era:        cs.Era,
				},
				PrimarySourceID: "catalog",
				CollectionTitle: "发现曲库",
				Tags:            tags,
			}
			vs, hasVec := vecScores[tv.ID]
			seedID := vecBestSeed[tv.ID]
			seedTitle := ""
			if seedID != "" && seedID != tv.ID {
				seedTitle = tp.seedTitles[seedID]
			}
			sc, reason := scoreCatalogTrack(tv, cs.Popularity, mode, req.Vibe, seedTrack, tp, float64(vs), hasVec, seedTitle, isLateNight, rng)
			item := scoredItem{
				track:    tv,
				score:    sc,
				reason:   reason,
				langKey:  canonicalLanguage(tv.Language),
				artists:  splitArtists(tv.Artist),
				isVector: hasVec && vs > 0.6,
			}
			if excludeSet[tv.ID] {
				item.score += rng.Float64() * 1.2
				fallback = append(fallback, item)
			} else {
				catalogPrimary = append(catalogPrimary, item)
			}
		}
	}

	sort.SliceStable(localPrimary, func(i, j int) bool {
		return localPrimary[i].score > localPrimary[j].score
	})
	sort.SliceStable(catalogPrimary, func(i, j int) bool {
		return catalogPrimary[i].score > catalogPrimary[j].score
	})

	var picked []scoredItem
	catRatio := 0.0
	switch mode {
	case "default":
		catRatio = 0.55
	case "daily":
		catRatio = 0.60
	case "discovery":
		catRatio = 0.85
	}

	if catRatio > 0 && len(catalogPrimary) > 0 && len(localPrimary) > 0 {
		targetCat := int(float64(limit)*catRatio + 0.5)
		targetLocal := limit - targetCat
		// Merge using a shared artist-count & recency window so favorite singers don't
		// appear 2x in catalog + 2x in local (total 4x) in the final batch.
		picked = interleavedDiversityMerge(catalogPrimary, localPrimary, targetCat, targetLocal, limit, tp)
	} else {
		combined := make([]scoredItem, 0, len(localPrimary)+len(catalogPrimary))
		combined = append(combined, localPrimary...)
		combined = append(combined, catalogPrimary...)
		sort.SliceStable(combined, func(i, j int) bool {
			return combined[i].score > combined[j].score
		})
		picked = diversityRerank(combined, limit, tp)
	}

	if len(picked) < limit && len(fallback) > 0 {
		sort.SliceStable(fallback, func(i, j int) bool {
			return fallback[i].score > fallback[j].score
		})
		picked = append(picked, diversityRerank(fallback, limit-len(picked), tp)...)
	}

	out := make([]domain.RecommendedTrack, 0, len(picked))
	for _, it := range picked {
		out = append(out, domain.RecommendedTrack{
			TrackView: it.track,
			Score:     it.score,
			Reason:    it.reason,
		})
	}
	return &domain.RecommendResult{
		Mode:   mode,
		Vibe:   req.Vibe,
		Tracks: out,
	}, nil
}

func (e *Engine) loadCatalogPool(ctx context.Context, userID string, vecCatIDs []string, tp *tasteProfile, mode string, detSeed int64) []domain.CatalogSong {
	provider, ok := e.store.(CatalogPoolProvider)
	if !ok {
		catSongs, _ := e.store.ListCatalogCandidates(ctx, userID, 1200)
		return catSongs
	}

	seen := make(map[string]bool, len(vecCatIDs)+500)
	out := make([]domain.CatalogSong, 0, len(vecCatIDs)+500)

	// Bucket 1: Top-K semantic vector matches across ALL 45k+ embedded catalog songs.
	if len(vecCatIDs) > 0 {
		if vecRows, err := provider.ListCatalogSongsByIDs(ctx, userID, vecCatIDs); err == nil {
			for _, cs := range vecRows {
				if !seen[cs.ID] {
					seen[cs.ID] = true
					out = append(out, cs)
				}
			}
		}
	}

	// Bucket 2: Stratified language/genre-matched + exploratory pool (breaks popularity=100 tie!).
	matchedLimit, exploreLimit := 380, 140
	if mode == "discovery" {
		matchedLimit, exploreLimit = 320, 260
	}
	expandedLangs := expandLanguages(tp.topLanguages(2))
	topGenres := tp.topGenres(3)
	if mode == "scene" {
		topGenres = nil
	}
	if divRows, err := provider.ListCatalogCandidatesDiverse(ctx, userID, expandedLangs, topGenres, matchedLimit, exploreLimit, detSeed); err == nil {
		for _, cs := range divRows {
			if !seen[cs.ID] {
				seen[cs.ID] = true
				out = append(out, cs)
			}
		}
	}
	// Safety fallback if pool is unexpectedly empty (e.g. brand-new small test DB).
	if len(out) < 20 {
		if raw, err := e.store.ListCatalogCandidates(ctx, userID, 600); err == nil {
			for _, cs := range raw {
				if !seen[cs.ID] {
					seen[cs.ID] = true
					out = append(out, cs)
				}
			}
		}
	}
	return out
}

func playlistTasteWeight(pl domain.Playlist, trackCount int) float64 {
	if pl.Kind == "smart" || pl.SourceOrigin == repo.FavoritesPlaylistOrigin || trackCount <= 0 {
		return 0
	}
	var baseW float64
	if strings.HasPrefix(pl.SourceOrigin, "collection:") {
		// Downloaded Bilibili/YouTube collections carry weaker personal signal than curated lists.
		baseW = 0.85
	} else {
		// Hand-created personal playlists and imported playlists are treated equally.
		baseW = 2.0
		if strings.Contains(pl.Name, "喜欢") || strings.Contains(pl.Name, "年度") {
			baseW = 2.6
		}
	}
	// Gently scale down large lists/compilations so a 100-track bundle doesn't overwhelm core taste.
	if trackCount > 18 {
		baseW *= math.Sqrt(18.0 / float64(trackCount))
	}
	return baseW
}

func computeTasteScore(tr domain.TrackView, tp *tasteProfile) (score float64, matchedArtist string, matchedTag string) {
	if g := cleanTax(tr.Genre); g != "" && tp.genreAff[g] > 0 {
		score += minFloat(math.Log1p(tp.genreAff[g])*0.55, 1.35)
	}
	if m := cleanTax(tr.Mood); m != "" && tp.moodAff[m] > 0 {
		score += minFloat(math.Log1p(tp.moodAff[m])*0.50, 1.15)
	}
	if l := canonicalLanguage(tr.Language); l != "" && tp.langAff[l] > 0 {
		score += minFloat(math.Log1p(tp.langAff[l])*0.52, 1.25)
	}
	if er := cleanTax(tr.Era); er != "" && tp.eraAff[er] > 0 {
		score += minFloat(math.Log1p(tp.eraAff[er])*0.22, 0.45)
	}

	bestArt := 0.0
	for _, a := range splitArtists(tr.Artist) {
		if v := tp.artistAff[strings.ToLower(a)]; v > bestArt {
			bestArt = v
			matchedArtist = a
		}
	}
	if bestArt > 0 {
		score += minFloat(math.Log1p(bestArt)*0.72, 1.55)
	} else {
		matchedArtist = ""
	}

	tagSum := 0.0
	for _, tg := range tr.Tags {
		k := strings.ToLower(strings.TrimSpace(tg.Name))
		if v := tp.tagAff[k]; v > 0 {
			tagSum += minFloat(math.Log1p(v)*0.22, 0.45)
			if matchedTag == "" {
				matchedTag = tg.Name
			}
		}
	}
	score += minFloat(tagSum, 1.25)
	return score, matchedArtist, matchedTag
}

func vectorBonus(zScore float64, hasVec bool) float64 {
	if !hasVec {
		return 0
	}
	// Map z-score [-2.5, +4.0] smoothly into [-1.0, +5.2] so top semantic matches clearly stand out.
	if zScore <= 0 {
		return maxFloat(-1.0, zScore*0.45)
	}
	return minFloat(zScore*1.45, 5.2)
}

func scoreCatalogTrack(
	tr domain.TrackView,
	popularity float64,
	mode, vibe string,
	seed *domain.TrackView,
	tp *tasteProfile,
	vecZ float64,
	hasVec bool,
	seedTitle string,
	isLateNight bool,
	rng *rand.Rand,
) (float64, string) {
	taste, artHit, tagHit := computeTasteScore(tr, tp)
	vb := vectorBonus(vecZ, hasVec)
	aversion := tp.languageAversion(tr.Language) + tp.genreAversion(tr.Genre)
	// Gentle tie-breaker only (old pop=100 gave identical 1.8 to all 1,200 songs!).
	popPrior := minFloat(popularity/100.0*0.65, 0.65)

	buildReason := func(fallback string) string {
		if artHit != "" {
			return "喜欢的歌手 · " + artHit
		}
		if hasVec && vecZ >= 1.3 && seedTitle != "" {
			return fmt.Sprintf("风格相似 · 接近《%s》", trimRunes(seedTitle, 12))
		}
		if hasVec && vecZ >= 1.0 {
			return "语义高度契合 · " + canonicalLanguage(tr.Language)
		}
		if taste >= 1.8 {
			parts := make([]string, 0, 2)
			if l := canonicalLanguage(tr.Language); l != "" {
				parts = append(parts, l)
			}
			if g := cleanTax(tr.Genre); g != "" {
				parts = append(parts, g)
			} else if tagHit != "" {
				parts = append(parts, tagHit)
			}
			if len(parts) > 0 {
				return "口味匹配 · " + strings.Join(parts, " / ")
			}
		}
		return fallback
	}

	switch mode {
	case "daily":
		sc := vb*1.05 + taste*0.95 - aversion + popPrior + rng.Float64()*1.1
		return sc, buildReason("今日发现 · 热门精选")
	case "discovery":
		sc := 0.8 + vb*0.95 + taste*0.80 - aversion*0.75 + popPrior*0.6 + rng.Float64()*2.2
		return sc, buildReason("探索新曲 · 扩展视野")
	case "scene":
		v := strings.ToLower(strings.TrimSpace(vibe))
		match := sceneMatchScore(tr, v)
		sc := match*8.0 + vb*0.65 + taste*0.45 - aversion*0.5 + popPrior*0.4 + rng.Float64()*1.4
		if match > 0 {
			return sc, vibe + " · 曲库发现"
		}
		return sc, "曲库发现"
	case "similar":
		if seed == nil {
			return vb + taste + popPrior + rng.Float64()*1.0, buildReason("曲库相似发现")
		}
		sim := pairSimilarityScore(seed, tr)
		sc := sim + vb*1.3 + popPrior*0.3 + rng.Float64()*0.9
		if hasVec && vecZ >= 1.0 {
			return sc, fmt.Sprintf("曲库发现 · 与《%s》高度相似", trimRunes(seed.Title, 12))
		}
		return sc, "曲库相似发现"
	default: // private roam
		sc := vb*1.0 + taste*0.95 - aversion + popPrior + rng.Float64()*1.8
		if isLateNight && (tr.Scene == "深夜" || tr.Mood == "治愈" || tr.Genre == "轻音乐" || tr.Genre == "爵士") {
			return sc + 1.0, buildReason("深夜氛围 · 曲库发现")
		}
		return sc, buildReason("曲库发现")
	}
}

func scoreTrack(
	tr domain.TrackView,
	mode, vibe string,
	seed *domain.TrackView,
	tp *tasteProfile,
	vecZ float64,
	hasVec bool,
	seedTitle string,
	isLateNight bool,
	rng *rand.Rand,
) (float64, string) {
	taste, artHit, _ := computeTasteScore(tr, tp)
	vb := vectorBonus(vecZ, hasVec)
	aversion := tp.languageAversion(tr.Language) + tp.genreAversion(tr.Genre)
	evBoost := tp.eventBoost[tr.ID]
	effAff := tr.AffinityScore + evBoost*0.65
	recPen := tp.recentPenalty[tr.ID]

	switch mode {
	case "daily":
		sc := vb*0.9 + taste*0.85 + clampFloat(effAff*0.75, -1.5, 2.8) - aversion - recPen*0.4 + rng.Float64()*1.1
		if tr.IsStarred {
			sc += 1.6
		}
		if tr.PlayCount == 0 && evBoost <= 0 {
			sc += 0.6
		}
		if tr.IsStarred {
			return sc, "今日精选 · 红心偏爱"
		}
		if artHit != "" {
			return sc, "今日精选 · 喜欢的歌手 " + artHit
		}
		if hasVec && vecZ >= 1.2 && seedTitle != "" {
			return sc, fmt.Sprintf("今日精选 · 接近《%s》", trimRunes(seedTitle, 12))
		}
		return sc, "今日精选 · 口味匹配"

	case "familiar":
		sc := maxFloat(0, tr.AffinityScore)*2.0 + maxFloat(0, evBoost)*1.5 + float64(tr.PlayCount)*1.2 - float64(tr.SkipCount)*1.0 + rng.Float64()*1.5
		if tr.IsStarred {
			sc += 6.0
		}
		if tr.PlayCount == 0 && evBoost <= 0 && !tr.IsStarred {
			sc -= 4.0
		}
		if tr.IsStarred {
			return sc, "红心收藏 · 熟悉偏爱"
		}
		return sc, "常听熟悉"

	case "discovery":
		novelty := 3.5
		if tr.PlayCount > 0 || evBoost > 0.5 {
			novelty = maxFloat(0, 1.8-float64(tr.PlayCount)*1.0)
		}
		if tr.IsStarred {
			novelty -= 1.8
		}
		sc := novelty + vb*0.95 + taste*0.85 - aversion*0.75 - recPen + rng.Float64()*2.2
		if hasVec && vecZ >= 1.1 && seedTitle != "" {
			return sc, fmt.Sprintf("探索新曲 · 接近《%s》", trimRunes(seedTitle, 12))
		}
		if taste > 1.5 {
			return sc, "探索新曲 · 匹配你的口味"
		}
		return sc, "探索发现 · 还未常听"

	case "scene":
		v := strings.ToLower(strings.TrimSpace(vibe))
		match := sceneMatchScore(tr, v)
		sc := match*8.0 + vb*0.55 + clampFloat(effAff*0.5, -1.0, 2.0) + taste*0.4 - recPen*0.4 + rng.Float64()*1.5
		if tr.IsStarred {
			sc += 1.2
		}
		if match > 0 {
			return sc, vibe + "场景匹配"
		}
		return sc, "推荐精选"

	case "similar":
		if seed == nil {
			return vb + taste + effAff + rng.Float64()*1.0, "相似推荐"
		}
		sim := pairSimilarityScore(seed, tr)
		sc := sim + vb*1.3 + clampFloat(effAff*0.3, -0.5, 1.2) - recPen*0.35 + rng.Float64()*0.9
		if hasVec && vecZ >= 1.0 {
			return sc, fmt.Sprintf("与《%s》风格高度相似", trimRunes(seed.Title, 12))
		}
		return sc, "相似漫游"

	case "recent_loved":
		sc := clampFloat(effAff*1.6, -1.5, 5.0) + float64(tr.PlayCount)*0.5 + taste*0.6 + vb*0.5 + rng.Float64()*1.6
		if tr.IsStarred {
			sc += 5.0
		}
		if tr.LastPlayedAt > 0 {
			ageHours := float64(time.Now().UnixMilli()-tr.LastPlayedAt) / (3600 * 1000)
			if ageHours < 72 {
				sc += 3.5 * (1.0 - ageHours/72.0)
			}
		}
		return sc, "近期心动"

	default: // private roam — balance taste match with fresh variety (avoid self-star echo chamber)
		// Dampen self-artist echo when evaluating a track that already contributed to its own artist score.
		roamTaste := taste
		if tr.IsStarred && artHit != "" {
			roamTaste = maxFloat(0, taste-1.3)
		}
		sc := vb*0.95 + roamTaste*0.90 + clampFloat(effAff*0.65, -1.6, 2.8) - aversion - recPen + rng.Float64()*2.6
		if tr.IsStarred {
			sc += 0.7
		}
		if tr.PlayCount == 0 && evBoost <= 0 {
			sc += 0.5
		}
		if isLateNight && (tr.Scene == "深夜" || tr.Mood == "治愈" || tr.Genre == "轻音乐" || tr.Genre == "爵士") {
			return sc + 1.0, "深夜私人漫游"
		}
		if tr.IsStarred {
			return sc, "私人漫游 · 红心回流"
		}
		if artHit != "" {
			return sc, "私人漫游 · 喜欢的歌手 " + artHit
		}
		if hasVec && vecZ >= 1.1 && seedTitle != "" {
			return sc, fmt.Sprintf("私人漫游 · 接近《%s》", trimRunes(seedTitle, 12))
		}
		if tr.PlayCount == 0 {
			return sc, "私人漫游 · 新曲探索"
		}
		return sc, "私人漫游"
	}
}

func pairSimilarityScore(seed *domain.TrackView, tr domain.TrackView) float64 {
	sim := 0.0
	seedArtists := make(map[string]bool)
	for _, a := range splitArtists(seed.Artist) {
		seedArtists[strings.ToLower(a)] = true
	}
	for _, a := range splitArtists(tr.Artist) {
		if seedArtists[strings.ToLower(a)] {
			sim += 5.0
			break
		}
	}
	if g := cleanTax(seed.Genre); g != "" && g == cleanTax(tr.Genre) {
		sim += 3.0
	}
	if m := cleanTax(seed.Mood); m != "" && m == cleanTax(tr.Mood) {
		sim += 2.2
	}
	if l := canonicalLanguage(seed.Language); l != "" && l == canonicalLanguage(tr.Language) {
		sim += 1.0
	}
	if seed.CollectionID != "" && seed.CollectionID == tr.CollectionID {
		sim += 1.2
	}
	seedTags := map[string]bool{}
	for _, tg := range seed.Tags {
		seedTags[strings.ToLower(tg.Name)] = true
	}
	shared := 0
	for _, tg := range tr.Tags {
		if seedTags[strings.ToLower(tg.Name)] {
			shared++
		}
	}
	if shared > 0 {
		sim += minFloat(float64(shared)*1.8, 4.0)
	}
	return sim
}

func sceneMatchScore(tr domain.TrackView, vibe string) float64 {
	if vibe == "" {
		return 0
	}
	score := 0.0
	if strings.Contains(strings.ToLower(tr.Scene), vibe) {
		score += 1.0
	}
	if strings.Contains(strings.ToLower(tr.Mood), vibe) {
		score += 0.9
	}
	if strings.Contains(strings.ToLower(tr.Genre), vibe) {
		score += 0.8
	}
	if strings.Contains(strings.ToLower(tr.Title+" "+tr.CollectionTitle), vibe) {
		score += 0.6
	}
	for _, tg := range tr.Tags {
		if strings.Contains(strings.ToLower(tg.Name), vibe) {
			score += 1.0
			break
		}
	}
	return score
}

func interleavedDiversityMerge(catPool, locPool []scoredItem, targetCat, targetLocal, limit int, tp *tasteProfile) []scoredItem {
	catRem := append([]scoredItem(nil), catPool...)
	locRem := append([]scoredItem(nil), locPool...)
	picked := make([]scoredItem, 0, minInt(limit, len(catRem)+len(locRem)))
	artistCount := make(map[string]int)
	catPicked, locPicked := 0, 0
	catRatio := float64(targetCat) / float64(maxInt(1, targetCat+targetLocal))

	pickBest := func(rem []scoredItem) (int, []scoredItem) {
		bestIdx := 0
		bestAdj := -1e9
		for i, cand := range rem {
			adj := cand.score - diversityPenalty(cand, picked, artistCount, tp)
			if adj > bestAdj {
				bestAdj = adj
				bestIdx = i
			}
		}
		chosen := rem[bestIdx]
		picked = append(picked, chosen)
		for _, a := range chosen.artists {
			artistCount[strings.ToLower(a)]++
		}
		return bestIdx, append(rem[:bestIdx], rem[bestIdx+1:]...)
	}

	for len(picked) < limit && (len(catRem) > 0 || len(locRem) > 0) {
		wantCat := float64(catPicked) <= float64(len(picked)+1)*catRatio
		if wantCat && len(catRem) > 0 {
			_, catRem = pickBest(catRem)
			catPicked++
		} else if len(locRem) > 0 {
			_, locRem = pickBest(locRem)
			locPicked++
		} else if len(catRem) > 0 {
			_, catRem = pickBest(catRem)
			catPicked++
		}
	}
	return picked
}

func diversityPenalty(cand scoredItem, picked []scoredItem, artistCount map[string]int, tp *tasteProfile) float64 {
	pen := 0.0
	// Multi-artist aware repetition penalty across last 3 picks + gentle repeat drag + hard-like cap at 2.
	for _, a := range cand.artists {
		al := strings.ToLower(a)
		switch cnt := artistCount[al]; {
		case cnt >= 2:
			pen += 12.0
		case cnt == 1:
			pen += 1.6
		}
		for k := maxInt(0, len(picked)-3); k < len(picked); k++ {
			for _, pa := range picked[k].artists {
				if al == strings.ToLower(pa) {
					pen += 4.2
					break
				}
			}
		}
	}
	// Avoid consecutive same album/collection.
	if len(picked) > 0 && cand.track.CollectionID != "" && picked[len(picked)-1].track.CollectionID == cand.track.CollectionID {
		pen += 1.5
	}
	// Avoid clumping consecutive non-preferred-language songs together.
	if tp != nil && tp.preferredLang != "" && tp.langShare >= 0.65 && cand.langKey != "" && cand.langKey != tp.preferredLang {
		if len(picked) > 0 && picked[len(picked)-1].langKey == cand.langKey {
			pen += 1.4
		}
	}
	return pen
}

func diversityRerank(candidates []scoredItem, limit int, tp *tasteProfile) []scoredItem {
	remaining := append([]scoredItem(nil), candidates...)
	picked := make([]scoredItem, 0, minInt(limit, len(remaining)))
	artistCount := make(map[string]int)

	for len(picked) < limit && len(remaining) > 0 {
		bestIdx := 0
		bestAdjusted := -1e9
		for i, cand := range remaining {
			adj := cand.score - diversityPenalty(cand, picked, artistCount, tp)
			if adj > bestAdjusted {
				bestAdjusted = adj
				bestIdx = i
			}
		}
		chosen := remaining[bestIdx]
		picked = append(picked, chosen)
		for _, a := range chosen.artists {
			artistCount[strings.ToLower(a)]++
		}
		remaining = append(remaining[:bestIdx], remaining[bestIdx+1:]...)
	}
	return picked
}

func canonicalLanguage(raw string) string {
	l := strings.TrimSpace(raw)
	if l == "" || l == "语种" || utf8.RuneCountInString(l) > 6 {
		return ""
	}
	switch l {
	case "华语", "国语", "中文", "普通话", "Mandarin", "mandarin", "Chinese":
		return "国语"
	case "粤语", "Cantonese":
		return "粤语"
	case "英语", "英文", "English":
		return "英语"
	case "日语", "日文", "Japanese":
		return "日语"
	case "韩语", "韩文", "Korean":
		return "韩语"
	case "纯音乐", "轻音乐", "器乐":
		return "纯音乐"
	default:
		return l
	}
}

func expandLanguages(canonical []string) []string {
	seen := make(map[string]bool)
	var out []string
	add := func(s string) {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, l := range canonical {
		switch l {
		case "国语":
			add("国语")
			add("华语")
			add("中文")
		default:
			add(l)
		}
	}
	return out
}

func cleanTax(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || s == "流派" || s == "情绪" || s == "场景" || s == "年代" || utf8.RuneCountInString(s) > 6 {
		return ""
	}
	return s
}

func splitArtists(raw string) []string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	repl := strings.NewReplacer(
		" / ", "\x00",
		"/", "\x00",
		"、", "\x00",
		"，", "\x00",
		",", "\x00",
		"；", "\x00",
		";", "\x00",
		" & ", "\x00",
		" feat. ", "\x00",
		" feat ", "\x00",
		" ft. ", "\x00",
		" FT. ", "\x00",
	)
	parts := strings.Split(repl.Replace(s), "\x00")
	seen := make(map[string]bool, len(parts))
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		name := strings.ToLower(strings.TrimSpace(p))
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, strings.TrimSpace(p))
	}
	return out
}

func normalizeDedup(title, artist string) string {
	t := strings.ToLower(strings.TrimSpace(title))
	if t == "" {
		return ""
	}
	artists := splitArtists(artist)
	a := ""
	if len(artists) > 0 {
		a = strings.ToLower(artists[0])
	}
	return t + "|" + a
}

func trimRunes(s string, maxR int) string {
	r := []rune(s)
	if len(r) <= maxR {
		return s
	}
	return string(r[:maxR]) + "…"
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func minFloat(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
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

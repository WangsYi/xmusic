package sqlite

import (
	"context"
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"

	"xmusic/internal/domain"
	"xmusic/internal/repo"
)

var artistSplitRe = regexp.MustCompile(`(?i)\s+(?:feat\.|ft\.)\s+|\s+/\s+|\s+&\s+|[/、;；,，]`)

var gb2312PinyinBounds = []struct {
	code   uint16
	letter string
}{
	{0xB0A1, "A"},
	{0xB0C5, "B"},
	{0xB2C1, "C"},
	{0xB4EE, "D"},
	{0xB6EA, "E"},
	{0xB7A2, "F"},
	{0xB8C1, "G"},
	{0xB9FE, "H"},
	{0xBBF7, "J"},
	{0xBFA6, "K"},
	{0xC0AC, "L"},
	{0xC2E8, "M"},
	{0xC4C3, "N"},
	{0xC5B6, "O"},
	{0xC5BE, "P"},
	{0xC6DA, "Q"},
	{0xC8BB, "R"},
	{0xC8F6, "S"},
	{0xCBFA, "T"},
	{0xCDDA, "W"},
	{0xCEF4, "X"},
	{0xD1B9, "Y"},
	{0xD4D1, "Z"},
}

func splitArtists(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	parts := artistSplitRe.Split(raw, -1)
	out := make([]string, 0, len(parts))
	seen := make(map[string]bool, len(parts))
	for _, p := range parts {
		name := strings.TrimSpace(p)
		if name == "" {
			continue
		}
		low := strings.ToLower(name)
		if name == "未知歌手" || name == "群星" || low == "various artists" {
			continue
		}
		if seen[low] {
			continue
		}
		seen[low] = true
		out = append(out, name)
	}
	return out
}

func artistInitial(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "#"
	}
	r, _ := utf8.DecodeRuneInString(name)
	if r >= 'a' && r <= 'z' {
		return string(r - 'a' + 'A')
	}
	if r >= 'A' && r <= 'Z' {
		return string(r)
	}
	b, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte(string(r)))
	if err == nil && len(b) == 2 {
		code := uint16(b[0])<<8 | uint16(b[1])
		if code >= 0xB0A1 && code <= 0xD7F9 {
			for i := len(gb2312PinyinBounds) - 1; i >= 0; i-- {
				if code >= gb2312PinyinBounds[i].code {
					return gb2312PinyinBounds[i].letter
				}
			}
		}
	}
	return "#"
}

type facetBucket struct {
	count     int
	spellings map[string]int
	coverURL  string
}

type facetCounter struct {
	buckets map[string]*facetBucket
}

func newFacetCounter() *facetCounter {
	return &facetCounter{buckets: make(map[string]*facetBucket)}
}

func (fc *facetCounter) add(rawName, coverURL string) {
	fc.addN(rawName, 1, coverURL)
}

func (fc *facetCounter) addN(rawName string, n int, coverURL string) {
	name := strings.TrimSpace(rawName)
	if name == "" || n <= 0 {
		return
	}
	key := strings.ToLower(name)
	b, ok := fc.buckets[key]
	if !ok {
		b = &facetBucket{spellings: make(map[string]int, 2)}
		fc.buckets[key] = b
	}
	b.count += n
	b.spellings[name] += n
	if b.coverURL == "" {
		if cu := strings.TrimSpace(coverURL); cu != "" {
			b.coverURL = cu
		}
	}
}

func (fc *facetCounter) top(limit int, withInitial bool) []domain.LibraryFacetItem {
	items := make([]domain.LibraryFacetItem, 0, len(fc.buckets))
	for _, b := range fc.buckets {
		bestName := ""
		bestCnt := -1
		for sp, cnt := range b.spellings {
			if cnt > bestCnt || (cnt == bestCnt && sp < bestName) {
				bestName = sp
				bestCnt = cnt
			}
		}
		item := domain.LibraryFacetItem{
			Name:     bestName,
			Count:    b.count,
			CoverURL: b.coverURL,
		}
		if withInitial {
			item.Initial = artistInitial(bestName)
		}
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Count != items[j].Count {
			return items[i].Count > items[j].Count
		}
		return items[i].Name < items[j].Name
	})
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	return items
}

func (s *Store) GetLibraryFacets(ctx context.Context, userID, scope string) (*domain.LibraryFacets, error) {
	if userID == "" {
		userID = repo.DefaultUserID
	}
	scope = strings.ToLower(strings.TrimSpace(scope))
	if scope != "local" && scope != "catalog" {
		scope = "all"
	}

	var totals domain.LibraryTotals
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM tracks`).Scan(&totals.Local); err != nil {
		return nil, err
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM catalog_songs WHERE matched_track_id = ''`).Scan(&totals.Catalog); err != nil {
		return nil, err
	}
	totals.All = totals.Local + totals.Catalog
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM user_track_states WHERE user_id = ? AND is_starred = 1`, userID).Scan(&totals.Starred); err != nil {
		return nil, err
	}
	if err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(1)
		FROM tracks t
		LEFT JOIN media_assets a ON a.id = t.asset_id
		WHERE t.slice_cache_tier != 'none' OR (t.is_virtual_slice = 0 AND COALESCE(a.cache_tier, 'none') != 'none')
	`).Scan(&totals.Cached); err != nil {
		return nil, err
	}

	artists := newFacetCounter()
	languages := newFacetCounter()
	genres := newFacetCounter()
	moods := newFacetCounter()
	scenes := newFacetCounter()
	eras := newFacetCounter()
	tags := newFacetCounter()
	collections := make([]domain.LibraryFacetItem, 0)

	if scope != "catalog" {
		rows, err := s.db.QueryContext(ctx, `SELECT artist, cover_url, language, genre, mood, scene, era FROM tracks`)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var artist, coverURL, lang, genre, mood, scene, era string
			if err := rows.Scan(&artist, &coverURL, &lang, &genre, &mood, &scene, &era); err != nil {
				_ = rows.Close()
				return nil, err
			}
			for _, a := range splitArtists(artist) {
				artists.add(a, coverURL)
			}
			languages.add(lang, "")
			genres.add(genre, "")
			moods.add(mood, "")
			scenes.add(scene, "")
			eras.add(era, "")
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}

		tRows, err := s.db.QueryContext(ctx, `
			SELECT tg.name, COUNT(DISTINCT tt.track_id)
			FROM track_tags tt
			INNER JOIN tags tg ON tg.id = tt.tag_id
			GROUP BY tg.id
		`)
		if err != nil {
			return nil, err
		}
		for tRows.Next() {
			var name string
			var cnt int
			if err := tRows.Scan(&name, &cnt); err != nil {
				_ = tRows.Close()
				return nil, err
			}
			tags.addN(name, cnt, "")
		}
		if err := tRows.Close(); err != nil {
			return nil, err
		}

		cRows, err := s.db.QueryContext(ctx, `
			SELECT c.id, c.title, c.cover_url, c.source_id, COUNT(t.id) AS cnt
			FROM collections c
			INNER JOIN tracks t ON t.collection_id = c.id
			GROUP BY c.id
			HAVING cnt > 0
			ORDER BY cnt DESC, c.created_at DESC
			LIMIT 80
		`)
		if err != nil {
			return nil, err
		}
		for cRows.Next() {
			var item domain.LibraryFacetItem
			if err := cRows.Scan(&item.ID, &item.Name, &item.CoverURL, &item.Source, &item.Count); err != nil {
				_ = cRows.Close()
				return nil, err
			}
			collections = append(collections, item)
		}
		if err := cRows.Close(); err != nil {
			return nil, err
		}
	}

	if scope != "local" {
		rows, err := s.db.QueryContext(ctx, `
			SELECT artist, cover_url, language, genre, mood, scene, era, tags_json
			FROM catalog_songs
			WHERE matched_track_id = ''
		`)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var artist, coverURL, lang, genre, mood, scene, era, tagsJSON string
			if err := rows.Scan(&artist, &coverURL, &lang, &genre, &mood, &scene, &era, &tagsJSON); err != nil {
				_ = rows.Close()
				return nil, err
			}
			for _, a := range splitArtists(artist) {
				artists.add(a, coverURL)
			}
			languages.add(lang, "")
			genres.add(genre, "")
			moods.add(mood, "")
			scenes.add(scene, "")
			eras.add(era, "")

			if tagsJSON != "" && tagsJSON != "[]" {
				var rawTags []string
				if json.Unmarshal([]byte(tagsJSON), &rawTags) == nil {
					seen := make(map[string]bool, len(rawTags))
					for _, tg := range rawTags {
						tg = strings.TrimSpace(tg)
						if tg == "" {
							continue
						}
						low := strings.ToLower(tg)
						if seen[low] {
							continue
						}
						seen[low] = true
						tags.add(tg, "")
					}
				}
			}
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}

	return &domain.LibraryFacets{
		Scope:       scope,
		Totals:      totals,
		Artists:     artists.top(300, true),
		Languages:   languages.top(30, false),
		Genres:      genres.top(30, false),
		Moods:       moods.top(30, false),
		Scenes:      scenes.top(30, false),
		Eras:        eras.top(30, false),
		Tags:        tags.top(60, false),
		Collections: collections,
	}, nil
}

func (s *Store) BrowseLibrary(ctx context.Context, filter repo.LibraryBrowseFilter) ([]domain.TrackView, int, error) {
	userID := filter.UserID
	if userID == "" {
		userID = repo.DefaultUserID
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 60
	}
	if limit > 200 {
		limit = 200
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}

	scope := strings.ToLower(strings.TrimSpace(filter.Scope))
	if scope != "local" && scope != "catalog" {
		scope = "all"
	}
	filterKind := strings.ToLower(strings.TrimSpace(filter.Filter))
	collectionID := strings.TrimSpace(filter.CollectionID)
	if filterKind == "starred" || filterKind == "cached" || collectionID != "" {
		scope = "local"
	}

	artistFilter := strings.TrimSpace(filter.Artist)
	artistPrefix := strings.ToUpper(strings.TrimSpace(filter.ArtistPrefix))
	langFilter := strings.TrimSpace(filter.Language)
	genreFilter := strings.TrimSpace(filter.Genre)
	moodFilter := strings.TrimSpace(filter.Mood)
	sceneFilter := strings.TrimSpace(filter.Scene)
	eraFilter := strings.TrimSpace(filter.Era)
	tagFilter := strings.TrimSpace(filter.Tag)
	qLow := strings.ToLower(strings.TrimSpace(filter.Query))
	sortBy := strings.ToLower(strings.TrimSpace(filter.Sort))

	matchesCommon := func(title, artistRaw, album string) bool {
		if artistFilter != "" {
			matched := false
			for _, a := range splitArtists(artistRaw) {
				if strings.EqualFold(a, artistFilter) {
					matched = true
					break
				}
			}
			if !matched {
				return false
			}
		}
		if artistPrefix != "" {
			matched := false
			for _, a := range splitArtists(artistRaw) {
				if artistInitial(a) == artistPrefix {
					matched = true
					break
				}
			}
			if !matched {
				return false
			}
		}
		if qLow != "" {
			if !strings.Contains(strings.ToLower(title), qLow) &&
				!strings.Contains(strings.ToLower(artistRaw), qLow) &&
				!strings.Contains(strings.ToLower(album), qLow) {
				return false
			}
		}
		return true
	}

	type scoredBrowseItem struct {
		tv    domain.TrackView
		score float64
	}
	items := make([]scoredBrowseItem, 0)

	if scope != "catalog" {
		where := make([]string, 0)
		args := []any{userID}
		if filterKind == "starred" {
			where = append(where, `COALESCE(u.is_starred, 0) = 1`)
		}
		if filterKind == "cached" {
			where = append(where, `(t.slice_cache_tier != 'none' OR (t.is_virtual_slice = 0 AND COALESCE(a.cache_tier, 'none') != 'none'))`)
		}
		if collectionID != "" {
			where = append(where, `t.collection_id = ?`)
			args = append(args, collectionID)
		}
		if langFilter != "" {
			where = append(where, `LOWER(TRIM(t.language)) = LOWER(?)`)
			args = append(args, langFilter)
		}
		if genreFilter != "" {
			where = append(where, `LOWER(TRIM(t.genre)) = LOWER(?)`)
			args = append(args, genreFilter)
		}
		if moodFilter != "" {
			where = append(where, `LOWER(TRIM(t.mood)) = LOWER(?)`)
			args = append(args, moodFilter)
		}
		if sceneFilter != "" {
			where = append(where, `LOWER(TRIM(t.scene)) = LOWER(?)`)
			args = append(args, sceneFilter)
		}
		if eraFilter != "" {
			where = append(where, `LOWER(TRIM(t.era)) = LOWER(?)`)
			args = append(args, eraFilter)
		}
		if tagFilter != "" {
			where = append(where, `EXISTS (
				SELECT 1 FROM track_tags tt
				INNER JOIN tags tg ON tg.id = tt.tag_id
				WHERE tt.track_id = t.id AND LOWER(TRIM(tg.name)) = LOWER(?)
			)`)
			args = append(args, tagFilter)
		}

		q := trackViewSelectForUser
		if len(where) > 0 {
			q += ` WHERE ` + strings.Join(where, " AND ")
		}

		rows, err := s.db.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, 0, err
		}
		for rows.Next() {
			tv, err := scanTrackView(rows)
			if err != nil {
				_ = rows.Close()
				return nil, 0, err
			}
			if !matchesCommon(tv.Title, tv.Artist, tv.Album) {
				continue
			}
			sc := 80.0 + float64(tv.PlayCount)*3.0
			if tv.Cached {
				sc += 10.0
			}
			if tv.IsStarred {
				sc += 15.0
			}
			items = append(items, scoredBrowseItem{tv: *tv, score: sc})
		}
		if err := rows.Close(); err != nil {
			return nil, 0, err
		}
	}

	if scope != "local" {
		where := []string{
			`cs.matched_track_id = ''`,
			`NOT EXISTS (SELECT 1 FROM user_catalog_dislikes d WHERE d.user_id = ? AND d.catalog_id = cs.id)`,
		}
		args := []any{userID}
		if langFilter != "" {
			where = append(where, `LOWER(TRIM(cs.language)) = LOWER(?)`)
			args = append(args, langFilter)
		}
		if genreFilter != "" {
			where = append(where, `LOWER(TRIM(cs.genre)) = LOWER(?)`)
			args = append(args, genreFilter)
		}
		if moodFilter != "" {
			where = append(where, `LOWER(TRIM(cs.mood)) = LOWER(?)`)
			args = append(args, moodFilter)
		}
		if sceneFilter != "" {
			where = append(where, `LOWER(TRIM(cs.scene)) = LOWER(?)`)
			args = append(args, sceneFilter)
		}
		if eraFilter != "" {
			where = append(where, `LOWER(TRIM(cs.era)) = LOWER(?)`)
			args = append(args, eraFilter)
		}

		q := `SELECT ` + catalogSelectCols + ` FROM catalog_songs cs WHERE ` + strings.Join(where, " AND ")
		rows, err := s.db.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, 0, err
		}
		for rows.Next() {
			cs, err := scanCatalogSong(rows)
			if err != nil {
				_ = rows.Close()
				return nil, 0, err
			}
			if tagFilter != "" {
				hasTag := false
				for _, tg := range cs.Tags {
					if strings.EqualFold(strings.TrimSpace(tg), tagFilter) {
						hasTag = true
						break
					}
				}
				if !hasTag {
					continue
				}
			}
			if !matchesCommon(cs.Title, cs.Artist, cs.Album) {
				continue
			}

			tags := make([]domain.Tag, 0, len(cs.Tags))
			for _, tg := range cs.Tags {
				tg = strings.TrimSpace(tg)
				if tg != "" {
					tags = append(tags, domain.Tag{
						Name:     tg,
						Category: "catalog",
						Source:   "catalog",
					})
				}
			}
			catID := cs.ID
			if !repo.IsCatalogID(catID) {
				catID = repo.CatalogIDPrefix + catID
			}
			tv := domain.TrackView{
				Track: domain.Track{
					ID:         catID,
					Title:      cs.Title,
					Artist:     cs.Artist,
					Album:      cs.Album,
					DurationMS: cs.DurationMS,
					Genre:      cs.Genre,
					Mood:       cs.Mood,
					Scene:      cs.Scene,
					Language:   cs.Language,
					Era:        cs.Era,
					CoverURL:   cs.CoverURL,
					AISummary:  cs.AISummary,
					AITaggedAt: cs.AITaggedAt,
					CreatedAt:  cs.DiscoveredAt,
					UpdatedAt:  cs.UpdatedAt,
				},
				PrimarySourceID: "catalog",
				CollectionTitle: "云端发现",
				ExternalID:      cs.ExternalID,
				Cached:          false,
				Tags:            tags,
			}
			items = append(items, scoredBrowseItem{tv: tv, score: cs.Popularity})
		}
		if err := rows.Close(); err != nil {
			return nil, 0, err
		}
	}

	sort.Slice(items, func(i, j int) bool {
		a, b := items[i], items[j]
		switch sortBy {
		case "recent":
			if a.tv.CreatedAt != b.tv.CreatedAt {
				return a.tv.CreatedAt > b.tv.CreatedAt
			}
			if a.tv.UpdatedAt != b.tv.UpdatedAt {
				return a.tv.UpdatedAt > b.tv.UpdatedAt
			}
			return a.tv.ID < b.tv.ID
		case "title":
			ta, tb := strings.ToLower(a.tv.Title), strings.ToLower(b.tv.Title)
			if ta != tb {
				return ta < tb
			}
			return a.tv.ID < b.tv.ID
		default:
			if a.score != b.score {
				return a.score > b.score
			}
			if a.tv.UpdatedAt != b.tv.UpdatedAt {
				return a.tv.UpdatedAt > b.tv.UpdatedAt
			}
			return a.tv.ID < b.tv.ID
		}
	})

	total := len(items)
	if offset >= total {
		return make([]domain.TrackView, 0), total, nil
	}
	end := offset + limit
	if end > total {
		end = total
	}

	page := make([]domain.TrackView, end-offset)
	localIndices := make([]int, 0, len(page))
	for i := range page {
		page[i] = items[offset+i].tv
		if !repo.IsCatalogID(page[i].ID) {
			localIndices = append(localIndices, i)
		}
	}
	if len(localIndices) > 0 {
		localSlice := make([]domain.TrackView, len(localIndices))
		for k, idx := range localIndices {
			localSlice[k] = page[idx]
		}
		s.hydrateTrackTags(ctx, localSlice)
		for k, idx := range localIndices {
			page[idx].Tags = localSlice[k].Tags
		}
	}

	return page, total, nil
}

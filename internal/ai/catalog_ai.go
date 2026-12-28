package ai

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"xmusic/internal/domain"
	"xmusic/internal/ext"
	"xmusic/internal/pkg"
)

const (
	catalogCatchupInitial  = 2 * time.Minute
	catalogCatchupInterval = 30 * time.Minute
	catalogCatchupBatch    = 2000
	catalogMaxBatchLimit   = 50000
)

type CatalogScheduleInfo struct {
	AutoEnabled     bool  `json:"auto_enabled"`
	IntervalMinutes int   `json:"interval_minutes"`
	BatchSize       int   `json:"batch_size"`
	NextRunAt       int64 `json:"next_run_at"`
	LastRunAt       int64 `json:"last_run_at"`
	RemainingLyrics int   `json:"remaining_lyrics"`
	RemainingTag    int   `json:"remaining_tag"`
	RemainingVector int   `json:"remaining_vector"`
}

type CatalogJobState struct {
	Running       bool   `json:"running"`
	Kind          string `json:"kind"` // "" | "catalog_enrich" | "catalog_reindex"
	Phase         string `json:"phase"` // "" | "lyrics" | "tagging" | "embedding" | "done"
	Total         int    `json:"total"`
	LyricsFetched int    `json:"lyrics_fetched"`
	Tagged        int    `json:"tagged"`
	Embedded      int    `json:"embedded"`
	Failed        int    `json:"failed"`
	LastError     string `json:"last_error,omitempty"`
	StartedAt     int64  `json:"started_at,omitempty"`
	FinishedAt    int64  `json:"finished_at,omitempty"`
}

func (s *Service) SetNetEaseLyricsBaseURL(url string) {
	s.mu.Lock()
	s.neteaseBase = strings.TrimRight(strings.TrimSpace(url), "/")
	s.mu.Unlock()
}

func (s *Service) CatalogJobStatus() CatalogJobState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.catalogJob
}

func (s *Service) CatalogStats(ctx context.Context) (*domain.CatalogStats, error) {
	return s.store.GetCatalogStats(ctx)
}

func (s *Service) CatalogScheduleInfo(ctx context.Context) CatalogScheduleInfo {
	cfg := s.Config()
	s.mu.RLock()
	nextRun := s.catalogNextRunAt
	lastRun := s.catalogLastRunAt
	s.mu.RUnlock()

	info := CatalogScheduleInfo{
		AutoEnabled:     cfg.Enabled && cfg.ChatModel != "",
		IntervalMinutes: int(catalogCatchupInterval / time.Minute),
		BatchSize:       catalogCatchupBatch,
		NextRunAt:       nextRun,
		LastRunAt:       lastRun,
	}
	if st, err := s.store.GetCatalogStats(ctx); err == nil && st != nil {
		if st.TotalSongs > st.LyricsCount {
			info.RemainingLyrics = st.TotalSongs - st.LyricsCount
		}
		if st.TotalSongs > st.AITaggedSongs {
			info.RemainingTag = st.TotalSongs - st.AITaggedSongs
		}
		if st.TotalSongs > st.IndexedSongs {
			info.RemainingVector = st.TotalSongs - st.IndexedSongs
		}
	}
	return info
}

func (s *Service) catalogCatchupScheduler(ctx context.Context) {
	setNext := func(d time.Duration) {
		s.mu.Lock()
		s.catalogNextRunAt = time.Now().Add(d).UnixMilli()
		s.mu.Unlock()
	}

	setNext(catalogCatchupInitial)
	select {
	case <-ctx.Done():
		return
	case <-time.After(catalogCatchupInitial):
	}
	s.maybeTriggerCatalogCatchup(ctx)

	ticker := time.NewTicker(catalogCatchupInterval)
	defer ticker.Stop()
	for {
		setNext(catalogCatchupInterval)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.maybeTriggerCatalogCatchup(ctx)
		}
	}
}

func (s *Service) maybeTriggerCatalogCatchup(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	cfg := s.Config()
	if !cfg.Enabled || cfg.ChatModel == "" {
		return
	}
	s.mu.RLock()
	running := s.catalogJob.Running
	s.mu.RUnlock()
	if running {
		return
	}
	st, err := s.store.GetCatalogStats(ctx)
	if err != nil || st == nil || st.TotalSongs == 0 {
		return
	}
	needTag := st.AITaggedSongs < st.TotalSongs
	needVec := cfg.EmbeddingModel != "" && st.IndexedSongs < st.TotalSongs
	if !needTag && !needVec {
		return
	}
	started, serr := s.StartBatchEnrichCatalog(false, true)
	if serr != nil {
		slog.Warn("scheduled catalog ai catch-up failed to start", "err", serr)
	} else if started {
		slog.Info("scheduled catalog ai catch-up started",
			"total", st.TotalSongs,
			"tagged", st.AITaggedSongs,
			"indexed", st.IndexedSongs,
			"batch_size", catalogCatchupBatch,
		)
	}
}

const catalogBatchTagSystemPrompt = `你是专业华语/欧美/日韩音乐元数据与语义标签编辑。
请根据每首歌给出的歌名、歌手、专辑、已有流派/语种/标签以及歌词片段（如有），为每首歌补全精准的音乐属性与听感描述。

严格规则：
1. 只输出一个合法 JSON 对象，不要包含 Markdown 代码块或任何解释。
2. items 数组中每条记录必须原样返回输入给出的 id，不要漏掉或改写 id。
3. 务必充分结合【歌词意境】和【曲风/歌手特征】判断情绪与场景（例如歌词写失恋雨夜不要标欢快）。
4. 字段说明：
   - genre：主曲风（流行、粤语流行、摇滚、民谣、R&B、说唱、电子、古风、轻音乐、爵士、古典、ACG、原声）
   - mood：主情绪（伤感、治愈、放松、燃向、浪漫、怀旧、孤独、欢快、温暖、暗黑）
   - scene：主场景（深夜、通勤、学习、运动、雨天、开车、睡前、微醺、聚会）
   - language：语种（国语、粤语、英语、日语、韩语、纯音乐）
   - era：年代（2020s、2010s、2000s、1990s、经典）
   - tags：3-5 个简短中文检索标签（如 吉他、失恋、港乐、钢琴、氛围感、摇滚现场）
   - summary：18-40 字的听感与意境描述（写清曲风、情绪、歌词主题与适用场景）

输出 JSON 结构：
{"items":[{"id":"","genre":"","mood":"","scene":"","language":"","era":"","tags":[""],"summary":""}]}`

func (s *Service) fetchNetEaseLyricsSnippet(ctx context.Context, externalID string) string {
	raw := ext.FetchLyricsSnippet(ctx, externalID)
	if raw == "" {
		return ""
	}
	return StripLyricsTimestamps(raw, 260)
}

func (s *Service) fetchCatalogLyricsSnippet(ctx context.Context, title, artist, externalID string, durMS int64) string {
	if s.lyricsSvc != nil {
		if raw := s.lyricsSvc.FetchSnippet(ctx, title, artist, externalID, durMS); raw != "" {
			return StripLyricsTimestamps(raw, 260)
		}
	}
	return s.fetchNetEaseLyricsSnippet(ctx, externalID)
}

func (s *Service) StartBatchEnrichCatalog(force bool, fetchLyrics bool) (bool, error) {
	cfg := s.Config()
	if !cfg.Enabled || cfg.ChatModel == "" {
		return false, errors.New("ai is not enabled or chat model missing")
	}
	s.mu.Lock()
	if s.catalogJob.Running {
		s.mu.Unlock()
		return false, nil
	}
	baseCtx := s.bgCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	s.catalogJob = CatalogJobState{
		Running:   true,
		Kind:      "catalog_enrich",
		Phase:     "lyrics",
		StartedAt: pkg.NowMillis(),
	}
	s.mu.Unlock()

	go func() {
		defer func() {
			now := pkg.NowMillis()
			s.mu.Lock()
			s.catalogJob.Running = false
			s.catalogJob.Phase = "done"
			s.catalogJob.FinishedAt = now
			s.catalogLastRunAt = now
			s.mu.Unlock()
		}()
		s.runCatalogEnrichJob(baseCtx, force, fetchLyrics)
	}()
	return true, nil
}

func (s *Service) runCatalogEnrichJob(ctx context.Context, force, fetchLyrics bool) {
	limit := catalogCatchupBatch
	if force {
		limit = catalogMaxBatchLimit
	}
	songs, err := s.store.ListCatalogSongsForEnrich(ctx, !force, limit)
	if err != nil {
		s.mu.Lock()
		s.catalogJob.LastError = err.Error()
		s.mu.Unlock()
		return
	}
	cfg := s.Config()
	var extraVecSongs []domain.CatalogSong
	if !force && cfg.EmbeddingModel != "" && cfg.EmbeddingDim > 0 {
		if needVec, verr := s.store.ListCatalogSongsNeedingVector(ctx, cfg.EmbeddingModel, cfg.EmbeddingDim, catalogCatchupBatch); verr == nil {
			extraVecSongs = needVec
		}
	}
	s.mu.Lock()
	if len(songs) > 0 {
		s.catalogJob.Total = len(songs)
	} else {
		s.catalogJob.Total = len(extraVecSongs)
	}
	s.mu.Unlock()
	if len(songs) == 0 && len(extraVecSongs) == 0 {
		return
	}

	// Phase A: Fetch lyrics snippets for NetEase catalog songs missing lyrics.
	if fetchLyrics {
		s.mu.Lock()
		s.catalogJob.Phase = "lyrics"
		s.mu.Unlock()

		var needLyr []int
		for i := range songs {
			if songs[i].LyricsSnippet == "" && (s.lyricsSvc != nil || (songs[i].SourcePlatform == "netease" && songs[i].ExternalID != "")) {
				needLyr = append(needLyr, i)
			}
		}
		if len(needLyr) > 0 {
			sem := make(chan struct{}, 4)
			var wg sync.WaitGroup
			for _, idx := range needLyr {
				if ctx.Err() != nil {
					break
				}
				sem <- struct{}{}
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					defer func() { <-sem }()
					lctx, cancel := context.WithTimeout(ctx, 10*time.Second)
					snip := s.fetchCatalogLyricsSnippet(lctx, songs[i].Title, songs[i].Artist, songs[i].ExternalID, songs[i].DurationMS)
					cancel()
					if snip != "" {
						songs[i].LyricsSnippet = snip
						if err := s.store.UpdateCatalogSongLyrics(ctx, songs[i].ID, snip); err == nil {
							s.mu.Lock()
							s.catalogJob.LyricsFetched++
							s.mu.Unlock()
						}
					}
					select {
					case <-ctx.Done():
					case <-time.After(120 * time.Millisecond):
					}
				}(idx)
			}
			wg.Wait()
		}
	}

	// Phase B: Batch Gemini cloud tagging (20 songs per prompt, 3 concurrent workers).
	s.mu.Lock()
	s.catalogJob.Phase = "tagging"
	s.mu.Unlock()

	const batchSize = 20
	var batches [][]domain.CatalogSong
	for i := 0; i < len(songs); i += batchSize {
		end := i + batchSize
		if end > len(songs) {
			end = len(songs)
		}
		batches = append(batches, songs[i:end])
	}

	sem := make(chan struct{}, 3)
	var wg sync.WaitGroup
	for _, batch := range batches {
		if ctx.Err() != nil {
			break
		}
		sem <- struct{}{}
		wg.Add(1)
		go func(chunk []domain.CatalogSong) {
			defer wg.Done()
			defer func() { <-sem }()
			tctx, cancel := context.WithTimeout(ctx, 75*time.Second)
			defer cancel()
			tagged, err := s.tagCatalogBatch(tctx, chunk)
			s.mu.Lock()
			if err != nil {
				s.catalogJob.Failed += len(chunk)
				s.catalogJob.LastError = err.Error()
			} else {
				s.catalogJob.Tagged += tagged
				if tagged < len(chunk) {
					s.catalogJob.Failed += len(chunk) - tagged
				}
			}
			s.mu.Unlock()
		}(batch)
	}
	wg.Wait()

	// Phase C: Embed newly enriched catalog songs PLUS any previously tagged songs still missing vectors.
	cfg = s.Config()
	if cfg.EmbeddingModel != "" && ctx.Err() == nil {
		s.mu.Lock()
		s.catalogJob.Phase = "embedding"
		s.mu.Unlock()

		seenIDs := make(map[string]bool, len(songs)+len(extraVecSongs))
		ids := make([]string, 0, len(songs)+len(extraVecSongs))
		for _, cs := range songs {
			if !seenIDs[cs.ID] {
				seenIDs[cs.ID] = true
				ids = append(ids, cs.ID)
			}
		}
		if !force && cfg.EmbeddingDim > 0 {
			if needVec, verr := s.store.ListCatalogSongsNeedingVector(ctx, cfg.EmbeddingModel, cfg.EmbeddingDim, catalogCatchupBatch); verr == nil {
				for _, cs := range needVec {
					if !seenIDs[cs.ID] {
						seenIDs[cs.ID] = true
						ids = append(ids, cs.ID)
					}
				}
			}
		}
		for _, cs := range extraVecSongs {
			if !seenIDs[cs.ID] {
				seenIDs[cs.ID] = true
				ids = append(ids, cs.ID)
			}
		}
		const embBatch = 40
		for i := 0; i < len(ids); i += embBatch {
			if ctx.Err() != nil {
				break
			}
			end := i + embBatch
			if end > len(ids) {
				end = len(ids)
			}
			bctx, cancel := context.WithTimeout(ctx, 60*time.Second)
			n, err := s.EmbedCatalogSongs(bctx, ids[i:end], force)
			cancel()
			s.mu.Lock()
			if err != nil {
				s.catalogJob.LastError = err.Error()
			} else {
				s.catalogJob.Embedded += n
			}
			s.mu.Unlock()
		}
	}
	slog.Info("catalog ai enrichment finished",
		"total", len(songs),
		"lyrics", s.CatalogJobStatus().LyricsFetched,
		"tagged", s.CatalogJobStatus().Tagged,
		"embedded", s.CatalogJobStatus().Embedded,
	)
}

func (s *Service) tagCatalogBatch(ctx context.Context, chunk []domain.CatalogSong) (int, error) {
	if len(chunk) == 0 {
		return 0, nil
	}
	allowed := make(map[string]bool, len(chunk))
	var sb strings.Builder
	sb.WriteString("请为以下歌曲批量补全分类、标签和听感描述：\n\n")
	for _, cs := range chunk {
		allowed[cs.ID] = true
		lyr := cs.LyricsSnippet
		if len([]rune(lyr)) > 160 {
			lyr = string([]rune(lyr)[:160])
		}
		fmt.Fprintf(&sb, "- id=%s | 歌名=%s | 歌手=%s | 专辑=%s | 已有流派=%s | 已有语种=%s | 已有标签=%s",
			cs.ID, cs.Title, cs.Artist, cs.Album, cs.Genre, cs.Language, strings.Join(cs.Tags, ","))
		if lyr != "" {
			fmt.Fprintf(&sb, " | 歌词=%s", lyr)
		}
		sb.WriteByte('\n')
	}

	var parsed struct {
		Items []struct {
			ID       string   `json:"id"`
			Genre    string   `json:"genre"`
			Mood     string   `json:"mood"`
			Scene    string   `json:"scene"`
			Language string   `json:"language"`
			Era      string   `json:"era"`
			Tags     []string `json:"tags"`
			Summary  string   `json:"summary"`
		} `json:"items"`
	}
	if err := s.currentClient().ChatJSON(ctx, catalogBatchTagSystemPrompt, sb.String(), &parsed); err != nil {
		return 0, err
	}

	now := pkg.NowMillis()
	count := 0
	for _, it := range parsed.Items {
		id := strings.TrimSpace(it.ID)
		if !allowed[id] {
			continue
		}
		delete(allowed, id)
		cleanTags := make([]string, 0, len(it.Tags))
		seen := make(map[string]bool)
		for _, tg := range it.Tags {
			t := strings.TrimSpace(tg)
			if t != "" && !seen[t] && len(cleanTags) < 6 {
				seen[t] = true
				cleanTags = append(cleanTags, t)
			}
		}
		if err := s.store.UpdateCatalogSongAI(ctx, id, it.Genre, it.Mood, it.Scene, it.Language, it.Era, cleanTags, it.Summary, now); err == nil {
			count++
		}
	}
	return count, nil
}

func (s *Service) EmbedCatalogSongs(ctx context.Context, catalogIDs []string, force bool) (int, error) {
	cfg := s.Config()
	if !cfg.Enabled || cfg.EmbeddingModel == "" {
		return 0, errors.New("ai embedding model not configured")
	}
	type pendingDoc struct {
		catalogID string
		docText   string
		docHash   string
	}
	pending := make([]pendingDoc, 0, len(catalogIDs))
	for _, id := range catalogIDs {
		cs, err := s.store.GetCatalogSong(ctx, id)
		if err != nil || cs == nil {
			continue
		}
		doc, hash := BuildCatalogDocument(cs)
		if doc == "" {
			continue
		}
		if !force && s.vecIndex.HasHash(cs.ID, hash) {
			continue
		}
		pending = append(pending, pendingDoc{catalogID: cs.ID, docText: doc, docHash: hash})
	}
	if len(pending) == 0 {
		return 0, nil
	}

	const batchSize = 40
	client := s.currentClient()
	indexed := 0
	for i := 0; i < len(pending); i += batchSize {
		end := i + batchSize
		if end > len(pending) {
			end = len(pending)
		}
		chunk := pending[i:end]
		inputs := make([]string, len(chunk))
		for j, p := range chunk {
			inputs[j] = p.docText
		}
		vecs, err := client.Embed(ctx, inputs, cfg.EmbeddingDim)
		if err != nil {
			return indexed, err
		}
		now := pkg.NowMillis()
		for j, p := range chunk {
			vec := vecs[j]
			if err := s.store.UpsertCatalogEmbedding(ctx, &domain.CatalogEmbedding{
				CatalogID:  p.catalogID,
				Model:      cfg.EmbeddingModel,
				Dim:        len(vec),
				DocHash:    p.docHash,
				DocText:    p.docText,
				VectorBlob: EncodeFloat32s(vec),
				UpdatedAt:  now,
			}); err != nil {
				return indexed, err
			}
			s.vecIndex.Upsert(p.catalogID, p.docHash, p.docText, vec)
			indexed++
		}
	}
	return indexed, nil
}

func (s *Service) StartBatchReindexCatalog(force bool) (bool, error) {
	cfg := s.Config()
	if !cfg.Enabled || cfg.EmbeddingModel == "" {
		return false, errors.New("ai embedding model not configured")
	}
	s.mu.Lock()
	if s.catalogJob.Running {
		s.mu.Unlock()
		return false, nil
	}
	baseCtx := s.bgCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	s.catalogJob = CatalogJobState{
		Running:   true,
		Kind:      "catalog_reindex",
		Phase:     "embedding",
		StartedAt: pkg.NowMillis(),
	}
	s.mu.Unlock()

	go func() {
		defer func() {
			now := pkg.NowMillis()
			s.mu.Lock()
			s.catalogJob.Running = false
			s.catalogJob.Phase = "done"
			s.catalogJob.FinishedAt = now
			s.catalogLastRunAt = now
			s.mu.Unlock()
		}()
		songs, err := s.store.ListCatalogSongsForEnrich(baseCtx, false, catalogMaxBatchLimit)
		if err != nil {
			s.mu.Lock()
			s.catalogJob.LastError = err.Error()
			s.mu.Unlock()
			return
		}
		if force {
			_, _ = s.store.DeleteCatalogEmbeddingsNotMatching(baseCtx, cfg.EmbeddingModel, cfg.EmbeddingDim)
		}
		s.mu.Lock()
		s.catalogJob.Total = len(songs)
		s.mu.Unlock()

		ids := make([]string, len(songs))
		for i, cs := range songs {
			ids[i] = cs.ID
		}
		const embBatch = 40
		for i := 0; i < len(ids); i += embBatch {
			if baseCtx.Err() != nil {
				break
			}
			end := i + embBatch
			if end > len(ids) {
				end = len(ids)
			}
			bctx, cancel := context.WithTimeout(baseCtx, 60*time.Second)
			n, err := s.EmbedCatalogSongs(bctx, ids[i:end], force)
			cancel()
			s.mu.Lock()
			if err != nil {
				s.catalogJob.LastError = err.Error()
			} else {
				s.catalogJob.Embedded += n
			}
			s.mu.Unlock()
		}
	}()
	return true, nil
}

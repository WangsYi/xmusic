package ai

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"xmusic/internal/domain"
	"xmusic/internal/lyrics"
	"xmusic/internal/metadata"
	"xmusic/internal/pkg"
	"xmusic/internal/repo"
)

const maxRecentDiffs = 25

type AIRenameDiff struct {
	TrackID    string   `json:"track_id"`
	OldTitle   string   `json:"old_title"`
	OldArtist  string   `json:"old_artist"`
	NewTitle   string   `json:"new_title"`
	NewArtist  string   `json:"new_artist"`
	VersionTag string   `json:"version_tag,omitempty"`
	Tags       []string `json:"tags,omitempty"`
	Summary    string   `json:"summary,omitempty"`
	Changed    bool     `json:"changed"`
	Locked     bool     `json:"locked"`
	UpdatedAt  int64    `json:"updated_at"`
}

type JobState struct {
	Running     bool           `json:"running"`
	Kind        string         `json:"kind"` // "" | "clean_tag" | "reindex"
	Total       int            `json:"total"`
	Processed   int            `json:"processed"`
	Updated     int            `json:"updated"`
	Skipped     int            `json:"skipped"`
	Failed      int            `json:"failed"`
	LastError   string         `json:"last_error,omitempty"`
	StartedAt   int64          `json:"started_at,omitempty"`
	FinishedAt  int64          `json:"finished_at,omitempty"`
	RecentDiffs []AIRenameDiff `json:"recent_diffs,omitempty"`
}

type PublicStatus struct {
	Enabled       bool `json:"enabled"`
	SemanticReady bool `json:"semantic_ready"`
	DJReady       bool `json:"dj_ready"`
	IndexedCount  int  `json:"indexed_count"`
	TotalCount    int  `json:"total_count"`
}

type TestResult struct {
	ChatOK       bool   `json:"chat_ok"`
	ChatMS       int64  `json:"chat_ms"`
	ChatError    string `json:"chat_error,omitempty"`
	EmbeddingOK  bool   `json:"embedding_ok"`
	EmbeddingMS  int64  `json:"embedding_ms"`
	EmbeddingDim int    `json:"embedding_dim"`
	EmbedError   string `json:"embedding_error,omitempty"`
}

type SemanticTrackHit struct {
	Track  domain.TrackView `json:"track"`
	Score  float64          `json:"score"` // 0..100 display score
	Reason string           `json:"reason"`
}

type DJTrackSuggestion struct {
	Track  domain.TrackView `json:"track"`
	Reason string           `json:"reason"`
}

type DJExternalSuggestion struct {
	Query  string `json:"query"`
	Reason string `json:"reason"`
}

type DJPlaylistResult struct {
	Name                string                 `json:"name"`
	Description         string                 `json:"description"`
	Tracks              []DJTrackSuggestion    `json:"tracks"`
	ExternalSuggestions []DJExternalSuggestion `json:"external_suggestions"`
}

type cleanAndTagLLMOutput struct {
	CleanTitle  string   `json:"clean_title"`
	CleanArtist string   `json:"clean_artist"`
	CleanAlbum  string   `json:"clean_album"`
	VersionTag  string   `json:"version_tag"`
	Genre       string   `json:"genre"`
	Mood        string   `json:"mood"`
	Scene       string   `json:"scene"`
	Language    string   `json:"language"`
	Era         string   `json:"era"`
	Tags        []string `json:"tags"`
	Summary     string   `json:"summary"`
}

type Service struct {
	store        repo.Store
	secretKey    []byte
	coverScraper *metadata.CoverScraper
	lyricsSvc    *lyrics.Service
	vecIndex     *VectorIndex

	mu          sync.RWMutex
	cfg         Config
	client      *Client
	job              JobState
	catalogJob       CatalogJobState
	catalogNextRunAt int64
	catalogLastRunAt int64
	neteaseBase      string
	bgCtx            context.Context
	enrich           chan string
}

func NewService(store repo.Store, secretKey []byte) *Service {
	def := DefaultConfig()
	return &Service{
		store:       store,
		secretKey:   secretKey,
		vecIndex:    NewVectorIndex(def.EmbeddingModel, def.EmbeddingDim),
		cfg:         def,
		client:      NewClient(def),
		neteaseBase: "",
		enrich:      make(chan string, 128),
	}
}

func (s *Service) SetCoverScraper(sc *metadata.CoverScraper) {
	s.coverScraper = sc
}

func (s *Service) SetLyricsService(ls *lyrics.Service) {
	s.lyricsSvc = ls
}

func (s *Service) Start(ctx context.Context) {
	s.mu.Lock()
	s.bgCtx = ctx
	s.mu.Unlock()

	if cfg, err := LoadConfig(ctx, s.store, s.secretKey); err == nil {
		s.mu.Lock()
		s.cfg = cfg
		s.client = NewClient(cfg)
		s.mu.Unlock()
		if cfg.EmbeddingModel != "" && cfg.EmbeddingDim > 0 {
			if n, lerr := s.vecIndex.LoadFromStore(ctx, s.store, cfg.EmbeddingModel, cfg.EmbeddingDim); lerr == nil && n > 0 {
				slog.Info("loaded RAG track vector index", "model", cfg.EmbeddingModel, "dim", cfg.EmbeddingDim, "count", n)
			}
			if cn, cerr := s.vecIndex.LoadCatalogFromStore(ctx, s.store, cfg.EmbeddingModel, cfg.EmbeddingDim); cerr == nil && cn > 0 {
				slog.Info("loaded RAG catalog vector index", "model", cfg.EmbeddingModel, "dim", cfg.EmbeddingDim, "count", cn)
			}
		}
	} else {
		slog.Warn("failed to load AI config", "err", err)
	}

	go s.autoEnrichWorker(ctx)
	go s.catalogCatchupScheduler(ctx)
}

func (s *Service) autoEnrichWorker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case id := <-s.enrich:
			cfg := s.Config()
			if !cfg.Enabled {
				continue
			}
			ectx, cancel := context.WithTimeout(ctx, 45*time.Second)
			if cfg.AutoCleanOnIndex || cfg.AutoTagOnIndex {
				if _, err := s.CleanAndTagTrack(ectx, id, false); err != nil {
					slog.Debug("auto ai clean/tag skipped", "track_id", id, "err", err)
				}
			} else if cfg.AutoEmbedOnIndex && cfg.EmbeddingModel != "" {
				if _, err := s.EmbedTracks(ectx, []string{id}, false); err != nil {
					slog.Debug("auto ai embed skipped", "track_id", id, "err", err)
				}
			}
			cancel()
		}
	}
}

func (s *Service) EnqueueAutoEnrich(trackIDs []string) {
	cfg := s.Config()
	if !cfg.Enabled || (!cfg.AutoCleanOnIndex && !cfg.AutoTagOnIndex && !cfg.AutoEmbedOnIndex) {
		return
	}
	for _, id := range trackIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		select {
		case s.enrich <- id:
		default:
		}
	}
}

func (s *Service) Config() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

func (s *Service) PublicConfig() PublicConfig {
	return s.Config().ToPublic()
}

func (s *Service) currentClient() *Client {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.client
}

func (s *Service) UpdateConfig(ctx context.Context, next Config, keepExistingKey bool) (PublicConfig, error) {
	s.mu.RLock()
	old := s.cfg
	s.mu.RUnlock()

	if keepExistingKey && strings.TrimSpace(next.APIKey) == "" {
		next.APIKey = old.APIKey
	}
	next = NormalizeConfig(next)
	if err := SaveConfig(ctx, s.store, s.secretKey, next); err != nil {
		return PublicConfig{}, err
	}
	s.mu.Lock()
	s.cfg = next
	s.client = NewClient(next)
	s.mu.Unlock()

	if old.EmbeddingModel != next.EmbeddingModel || old.EmbeddingDim != next.EmbeddingDim {
		s.vecIndex.Reset(next.EmbeddingModel, next.EmbeddingDim)
		if next.EmbeddingModel != "" && next.EmbeddingDim > 0 {
			_, _ = s.vecIndex.LoadFromStore(ctx, s.store, next.EmbeddingModel, next.EmbeddingDim)
		}
	}
	return next.ToPublic(), nil
}

func (s *Service) SemanticReady() bool {
	cfg := s.Config()
	return cfg.Enabled && cfg.EmbeddingModel != "" && s.vecIndex.Count() > 0
}

func (s *Service) DJReady() bool {
	cfg := s.Config()
	return cfg.Enabled && cfg.ChatModel != ""
}

func (s *Service) PublicStatus(ctx context.Context) PublicStatus {
	cfg := s.Config()
	total := 0
	if s.store != nil {
		if st, err := s.store.GetAIStats(ctx, cfg.EmbeddingModel, cfg.EmbeddingDim); err == nil {
			total = st.TotalTracks
		}
	}
	indexed := s.vecIndex.Count()
	return PublicStatus{
		Enabled:       cfg.Enabled,
		SemanticReady: cfg.Enabled && cfg.EmbeddingModel != "" && indexed > 0,
		DJReady:       cfg.Enabled && cfg.ChatModel != "",
		IndexedCount:  indexed,
		TotalCount:    total,
	}
}

func (s *Service) AdminStatus(ctx context.Context) (JobState, *domain.AIEmbeddingStats) {
	cfg := s.Config()
	s.mu.RLock()
	job := s.job
	if len(s.job.RecentDiffs) > 0 {
		job.RecentDiffs = append([]AIRenameDiff(nil), s.job.RecentDiffs...)
	}
	s.mu.RUnlock()

	stats, err := s.store.GetAIStats(ctx, cfg.EmbeddingModel, cfg.EmbeddingDim)
	if err != nil {
		stats = &domain.AIEmbeddingStats{Model: cfg.EmbeddingModel, Dim: cfg.EmbeddingDim}
	}
	return job, stats
}

func (s *Service) ListModels(ctx context.Context) ([]string, error) {
	client := s.currentClient()
	return client.ListModels(ctx)
}

func (s *Service) TestConnection(ctx context.Context) TestResult {
	cfg := s.Config()
	client := s.currentClient()
	res := TestResult{}

	t0 := time.Now()
	var probe struct {
		OK bool `json:"ok"`
	}
	if err := client.ChatJSON(ctx, "你是一个 JSON 连通性测试助手。", `只返回合法 JSON：{"ok":true}`, &probe); err != nil {
		res.ChatError = err.Error()
	} else {
		res.ChatOK = probe.OK || true
	}
	res.ChatMS = time.Since(t0).Milliseconds()

	if cfg.EmbeddingModel != "" {
		t1 := time.Now()
		vecs, err := client.Embed(ctx, []string{"深夜听的伤感粤语歌"}, cfg.EmbeddingDim)
		if err != nil {
			res.EmbedError = err.Error()
		} else if len(vecs) > 0 {
			res.EmbeddingOK = true
			res.EmbeddingDim = len(vecs[0])
		}
		res.EmbeddingMS = time.Since(t1).Milliseconds()
	}
	return res
}

const cleanTagSystemPrompt = `你是专业华语/欧美/日韩音乐元数据编辑。请根据给定的歌曲原始标题、歌手、专辑、来源合集及歌词片段，清洗并提取标准化元数据。
严格规则：
1. 只输出一个合法 JSON 对象，不要包含 Markdown 代码块或任何解释。
2. clean_title：去除【Hi-Res】、4K、MV、歌词版、降调、自存、高音质、翻唱者营销前缀、录音棚修饰语等噪音，保留核心歌名（如果是 Live/翻唱/钢琴版/纯音乐，把版本放到 version_tag，歌名里保持干净）。
3. clean_artist：规范歌手名（如 B站搬运标题里歌手和歌名写反了，请自动纠正！未知填原歌手或空字符串）。
4. clean_album：已知官方专辑名可填，否则保持原 album 或空字符串。
5. version_tag：如 原版、Live、翻唱、钢琴版、纯音乐、伴奏、混音、合唱（原版可留空）。
6. genre：单个主曲风，如 流行、粤语流行、摇滚、民谣、R&B、说唱、电子、古风、轻音乐、爵士、ACG。
7. mood：1 个主情绪，如 伤感、治愈、放松、燃向、浪漫、怀旧、孤独、欢快、温暖。
8. scene：1 个主场景，如 深夜、通勤、专注、运动、雨天、开车、睡前、微醺、聚会。
9. language：如 国语、粤语、英语、日语、韩语、纯音乐。
10. era：如 2020s、2010s、2000s、1990s、经典。
11. tags：3-5 个简短中文检索标签。
12. summary：不超过 45 个字的听感与意境描述（供语义搜索使用，写清氛围、配器、情感与适用场景）。

输出 JSON 结构：
{"clean_title":"","clean_artist":"","clean_album":"","version_tag":"","genre":"","mood":"","scene":"","language":"","era":"","tags":[""],"summary":""}`

func (s *Service) CleanAndTagTrack(ctx context.Context, trackID string, dryRun bool) (*AIRenameDiff, error) {
	cfg := s.Config()
	if !cfg.Enabled || cfg.ChatModel == "" {
		return nil, errors.New("ai is not enabled or chat model missing")
	}
	tv, err := s.store.GetTrack(ctx, trackID)
	if err != nil {
		return nil, err
	}
	lyrText := ""
	if rec, lerr := s.store.GetSelectedLyrics(ctx, tv.ID); lerr == nil && rec != nil {
		lyrText = StripLyricsTimestamps(rec.Content, 240)
	}
	if lyrText == "" && s.lyricsSvc != nil {
		lctx, cancel := context.WithTimeout(ctx, 6*time.Second)
		if rec, lerr := s.lyricsSvc.GetOrFetch(lctx, tv, false); lerr == nil && rec != nil {
			lyrText = StripLyricsTimestamps(rec.Content, 240)
		}
		cancel()
	}

	var prompt strings.Builder
	fmt.Fprintf(&prompt, "原标题: %s\n原歌手: %s\n原专辑: %s\n来源合集: %s\n来源平台: %s\n",
		tv.Title, tv.Artist, tv.Album, tv.CollectionTitle, tv.PrimarySourceID)
	if tv.Genre != "" || tv.Mood != "" || tv.Scene != "" || tv.Language != "" {
		fmt.Fprintf(&prompt, "已有分类参考: 流派=%s 情绪=%s 场景=%s 语种=%s\n", tv.Genre, tv.Mood, tv.Scene, tv.Language)
	}
	if lyrText != "" {
		fmt.Fprintf(&prompt, "歌词片段: %s\n", lyrText)
	}

	var out cleanAndTagLLMOutput
	if err := s.currentClient().ChatJSON(ctx, cleanTagSystemPrompt, prompt.String(), &out); err != nil {
		return nil, err
	}

	newTitle := strings.TrimSpace(out.CleanTitle)
	newArtist := strings.TrimSpace(out.CleanArtist)
	newAlbum := strings.TrimSpace(out.CleanAlbum)
	if newTitle == "" {
		newTitle = tv.Title
	}
	if newArtist == "" {
		newArtist = tv.Artist
	}
	if newAlbum == "" {
		newAlbum = tv.Album
	}
	changed := (newTitle != tv.Title) || (newArtist != tv.Artist)

	cleanTags := make([]string, 0, len(out.Tags))
	seenTag := make(map[string]bool)
	for _, raw := range out.Tags {
		t := strings.TrimSpace(raw)
		if t != "" && !seenTag[t] && len(cleanTags) < 6 {
			seenTag[t] = true
			cleanTags = append(cleanTags, t)
		}
	}

	diff := &AIRenameDiff{
		TrackID:    tv.ID,
		OldTitle:   tv.Title,
		OldArtist:  tv.Artist,
		NewTitle:   newTitle,
		NewArtist:  newArtist,
		VersionTag: strings.TrimSpace(out.VersionTag),
		Tags:       cleanTags,
		Summary:    strings.TrimSpace(out.Summary),
		Changed:    changed,
		Locked:     tv.IsManualLocked,
		UpdatedAt:  pkg.NowMillis(),
	}
	if dryRun {
		return diff, nil
	}

	now := pkg.NowMillis()
	if !tv.IsManualLocked && (changed || newAlbum != tv.Album) {
		if err := s.store.UpdateTrackMetadata(ctx, tv.ID, newTitle, newArtist, newAlbum, ""); err != nil {
			return nil, err
		}
		if changed && s.coverScraper != nil {
			_ = s.store.UpdateTrackCover(ctx, tv.ID, "", 0)
			s.coverScraper.EnqueueTrack(tv.ID)
		}
		if changed && s.lyricsSvc != nil {
			if refreshed, gerr := s.store.GetTrack(ctx, tv.ID); gerr == nil {
				go func(t *domain.TrackView) {
					lctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
					defer cancel()
					_, _ = s.lyricsSvc.GetOrFetch(lctx, t, false)
				}(refreshed)
			}
		}
	} else {
		diff.NewTitle = tv.Title
		diff.NewArtist = tv.Artist
		diff.Changed = false
	}

	_ = s.store.UpdateTrackTaxonomy(
		ctx,
		tv.ID,
		strings.TrimSpace(out.Genre),
		strings.TrimSpace(out.Mood),
		strings.TrimSpace(out.Scene),
		strings.TrimSpace(out.Language),
		strings.TrimSpace(out.Era),
	)
	for _, tgName := range cleanTags {
		tg := &domain.Tag{Name: tgName, Category: "ai", Color: "#FA2D48"}
		if err := s.store.UpsertTag(ctx, tg); err == nil && tg.ID != "" {
			_ = s.store.AddTrackTag(ctx, tv.ID, tg.ID, "ai", 1.0)
		}
	}
	if err := s.store.UpdateTrackAIEnrich(ctx, tv.ID, strings.TrimSpace(out.Summary), strings.TrimSpace(out.VersionTag), now, now); err != nil {
		return nil, err
	}
	if cfg.EmbeddingModel != "" && cfg.AutoEmbedOnIndex {
		_, _ = s.EmbedTracks(ctx, []string{tv.ID}, false)
	}
	return diff, nil
}

func (s *Service) EmbedTracks(ctx context.Context, trackIDs []string, force bool) (int, error) {
	cfg := s.Config()
	if !cfg.Enabled || cfg.EmbeddingModel == "" {
		return 0, errors.New("ai embedding model not configured")
	}
	type pendingDoc struct {
		trackID string
		docText string
		docHash string
	}
	pending := make([]pendingDoc, 0, len(trackIDs))
	for _, id := range trackIDs {
		tv, err := s.store.GetTrack(ctx, id)
		if err != nil {
			continue
		}
		lyrText := ""
		if rec, lerr := s.store.GetSelectedLyrics(ctx, tv.ID); lerr == nil && rec != nil {
			lyrText = rec.Content
		}
		doc, hash := BuildTrackDocument(tv, lyrText)
		if doc == "" {
			continue
		}
		if !force && s.vecIndex.HasHash(tv.ID, hash) {
			continue
		}
		pending = append(pending, pendingDoc{trackID: tv.ID, docText: doc, docHash: hash})
	}
	if len(pending) == 0 {
		return 0, nil
	}

	const batchSize = 16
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
			if err := s.store.UpsertTrackEmbedding(ctx, &domain.TrackEmbedding{
				TrackID:    p.trackID,
				Model:      cfg.EmbeddingModel,
				Dim:        len(vec),
				DocHash:    p.docHash,
				DocText:    p.docText,
				VectorBlob: EncodeFloat32s(vec),
				UpdatedAt:  now,
			}); err != nil {
				return indexed, err
			}
			s.vecIndex.Upsert(p.trackID, p.docHash, p.docText, vec)
			indexed++
		}
	}
	return indexed, nil
}

func (s *Service) listAllTracks(ctx context.Context) ([]domain.TrackView, error) {
	const pageSize = 200
	const maxTracks = 20000
	out := make([]domain.TrackView, 0, pageSize)
	for offset := 0; offset < maxTracks; offset += pageSize {
		page, err := s.store.ListTracks(ctx, repo.ListTracksFilter{
			Limit:  pageSize,
			Offset: offset,
		})
		if err != nil {
			return nil, err
		}
		out = append(out, page...)
		if len(page) < pageSize {
			break
		}
	}
	return out, nil
}

func (s *Service) StartBatchCleanAndTag(force bool) (bool, error) {
	cfg := s.Config()
	if !cfg.Enabled || cfg.ChatModel == "" {
		return false, errors.New("ai is not enabled")
	}
	s.mu.Lock()
	if s.job.Running {
		s.mu.Unlock()
		return false, nil
	}
	baseCtx := s.bgCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	s.job = JobState{
		Running:   true,
		Kind:      "clean_tag",
		StartedAt: pkg.NowMillis(),
	}
	s.mu.Unlock()

	go func() {
		defer func() {
			s.mu.Lock()
			s.job.Running = false
			s.job.FinishedAt = pkg.NowMillis()
			s.mu.Unlock()
		}()
		all, err := s.listAllTracks(baseCtx)
		if err != nil {
			s.mu.Lock()
			s.job.LastError = err.Error()
			s.mu.Unlock()
			return
		}
		targets := make([]string, 0, len(all))
		for _, tr := range all {
			if force || tr.AICleanedAt == 0 || tr.AITaggedAt == 0 {
				targets = append(targets, tr.ID)
			}
		}
		s.mu.Lock()
		s.job.Total = len(targets)
		s.mu.Unlock()

		sem := make(chan struct{}, 2)
		var wg sync.WaitGroup
		for _, id := range targets {
			if baseCtx.Err() != nil {
				break
			}
			sem <- struct{}{}
			wg.Add(1)
			go func(tid string) {
				defer wg.Done()
				defer func() { <-sem }()
				tctx, cancel := context.WithTimeout(baseCtx, 45*time.Second)
				defer cancel()
				diff, err := s.CleanAndTagTrack(tctx, tid, false)
				s.mu.Lock()
				s.job.Processed++
				if err != nil {
					s.job.Failed++
					s.job.LastError = err.Error()
				} else if diff != nil {
					if diff.Changed {
						s.job.Updated++
					} else {
						s.job.Skipped++
					}
					s.job.RecentDiffs = append([]AIRenameDiff{*diff}, s.job.RecentDiffs...)
					if len(s.job.RecentDiffs) > maxRecentDiffs {
						s.job.RecentDiffs = s.job.RecentDiffs[:maxRecentDiffs]
					}
				}
				s.mu.Unlock()
			}(id)
		}
		wg.Wait()
	}()
	return true, nil
}

func (s *Service) StartBatchReindex(force bool) (bool, error) {
	cfg := s.Config()
	if !cfg.Enabled || cfg.EmbeddingModel == "" {
		return false, errors.New("ai embedding model not configured")
	}
	s.mu.Lock()
	if s.job.Running {
		s.mu.Unlock()
		return false, nil
	}
	baseCtx := s.bgCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	s.job = JobState{
		Running:   true,
		Kind:      "reindex",
		StartedAt: pkg.NowMillis(),
	}
	s.mu.Unlock()

	go func() {
		defer func() {
			s.mu.Lock()
			s.job.Running = false
			s.job.FinishedAt = pkg.NowMillis()
			s.mu.Unlock()
		}()
		all, err := s.listAllTracks(baseCtx)
		if err != nil {
			s.mu.Lock()
			s.job.LastError = err.Error()
			s.mu.Unlock()
			return
		}
		ids := make([]string, 0, len(all))
		for _, tr := range all {
			ids = append(ids, tr.ID)
		}
		s.mu.Lock()
		s.job.Total = len(ids)
		s.mu.Unlock()

		if force {
			_, _ = s.store.DeleteTrackEmbeddingsNotMatching(baseCtx, cfg.EmbeddingModel, cfg.EmbeddingDim)
		}

		const batchSize = 16
		for i := 0; i < len(ids); i += batchSize {
			if baseCtx.Err() != nil {
				break
			}
			end := i + batchSize
			if end > len(ids) {
				end = len(ids)
			}
			chunk := ids[i:end]
			bctx, cancel := context.WithTimeout(baseCtx, 45*time.Second)
			n, err := s.EmbedTracks(bctx, chunk, force)
			cancel()

			s.mu.Lock()
			s.job.Processed += len(chunk)
			if err != nil {
				s.job.Failed += len(chunk)
				s.job.LastError = err.Error()
			} else {
				s.job.Updated += n
				s.job.Skipped += len(chunk) - n
			}
			s.mu.Unlock()
		}
	}()
	return true, nil
}

// SemanticSearch performs calibrated hybrid RAG retrieval with strict relevance gating
// so unrelated queries do not flood search results with noisy cosine-floor matches.
func (s *Service) SemanticSearch(ctx context.Context, userID, query string, limit int) ([]SemanticTrackHit, error) {
	return s.semanticSearch(ctx, userID, query, limit, true)
}

type queryFacets struct {
	Languages []string
	Scenes    []string
	Moods     []string
	Genres    []string
}

func (f queryFacets) hasAny() bool {
	return len(f.Languages) > 0 || len(f.Scenes) > 0 || len(f.Moods) > 0 || len(f.Genres) > 0
}

type facetRule struct {
	canonical string
	keywords  []string
}

var (
	languageFacetRules = []facetRule{
		{canonical: "粤语", keywords: []string{"粤语", "广东话", "港乐", "cantonese"}},
		{canonical: "国语", keywords: []string{"国语", "华语", "中文", "普通话", "mandarin"}},
		{canonical: "英语", keywords: []string{"英语", "英文", "欧美", "english"}},
		{canonical: "日语", keywords: []string{"日语", "日文", "日系", "j-pop", "jpop", "japanese"}},
		{canonical: "韩语", keywords: []string{"韩语", "韩文", "k-pop", "kpop", "korean"}},
		{canonical: "纯音乐", keywords: []string{"纯音乐", "器乐", "伴奏", "instrumental"}},
	}
	sceneFacetRules = []facetRule{
		{canonical: "深夜", keywords: []string{"深夜", "夜晚", "晚上", "午夜", "失眠", "独处"}},
		{canonical: "睡前", keywords: []string{"睡前", "助眠", "睡觉", "哄睡", "胎教"}},
		{canonical: "雨天", keywords: []string{"雨天", "下雨", "雨夜"}},
		{canonical: "开车", keywords: []string{"开车", "驾驶", "公路", "兜风", "自驾"}},
		{canonical: "通勤", keywords: []string{"通勤", "上班", "地铁", "散步"}},
		{canonical: "运动", keywords: []string{"运动", "健身", "跑步", "锻炼"}},
		{canonical: "微醺", keywords: []string{"微醺", "酒吧", "夜店", "小酌"}},
		{canonical: "学习", keywords: []string{"学习", "专注", "写代码", "工作", "办公", "看书"}},
	}
	moodFacetRules = []facetRule{
		{canonical: "伤感", keywords: []string{"伤感", "悲伤", "难过", "失恋", "emo", "心碎", "痛苦", "流泪"}},
		{canonical: "治愈", keywords: []string{"治愈", "温暖", "疗愈", "舒缓", "解压"}},
		{canonical: "浪漫", keywords: []string{"浪漫", "甜蜜", "心动", "恋爱", "深情"}},
		{canonical: "燃向", keywords: []string{"燃向", "动感", "热血", "劲爆", "亢奋", "高能", "嗨"}},
		{canonical: "放松", keywords: []string{"放松", "轻松", "惬意", "慵懒", "舒缓"}},
		{canonical: "怀旧", keywords: []string{"怀旧", "经典", "回忆", "老歌", "青春", "复古"}},
		{canonical: "欢快", keywords: []string{"欢快", "开心", "快乐", "轻快", "活泼", "元气"}},
		{canonical: "温柔", keywords: []string{"温柔", "柔情", "细腻", "安静", "平静"}},
		{canonical: "暗黑", keywords: []string{"暗黑", "神秘", "压抑", "哥特"}},
	}
	genreFacetRules = []facetRule{
		{canonical: "摇滚", keywords: []string{"摇滚", "rock"}},
		{canonical: "流行", keywords: []string{"流行", "pop"}},
		{canonical: "轻音乐", keywords: []string{"轻音乐", "纯音乐", "背景音乐"}},
		{canonical: "古典", keywords: []string{"古典", "奏鸣曲", "交响", "莫扎特", "贝多芬", "肖邦"}},
		{canonical: "钢琴", keywords: []string{"钢琴", "piano"}},
		{canonical: "民谣", keywords: []string{"吉他", "民谣", "folk"}},
		{canonical: "说唱", keywords: []string{"说唱", "嘻哈", "rap", "hiphop", "hip-hop"}},
		{canonical: "电子", keywords: []string{"电子", "电音", "edm"}},
		{canonical: "爵士", keywords: []string{"爵士", "jazz"}},
		{canonical: "古风", keywords: []string{"古风", "中国风", "国风", "戏腔"}},
		{canonical: "R&B", keywords: []string{"r&b", "节奏布鲁斯"}},
		{canonical: "情歌", keywords: []string{"情歌"}},
	}
)

func matchFacetRules(lowerQ string, rules []facetRule) []string {
	var out []string
	for _, r := range rules {
		for _, kw := range r.keywords {
			if strings.Contains(lowerQ, kw) {
				out = append(out, r.canonical)
				break
			}
		}
	}
	return out
}

func extractQueryFacets(q string) queryFacets {
	lowerQ := strings.ToLower(strings.TrimSpace(q))
	return queryFacets{
		Languages: matchFacetRules(lowerQ, languageFacetRules),
		Scenes:    matchFacetRules(lowerQ, sceneFacetRules),
		Moods:     matchFacetRules(lowerQ, moodFacetRules),
		Genres:    matchFacetRules(lowerQ, genreFacetRules),
	}
}

func trackMatchesArtistInQuery(artist, lowerQ string) bool {
	if artist == "" {
		return false
	}
	tokens := strings.FieldsFunc(artist, func(r rune) bool {
		return r == '/' || r == ';' || r == ',' || r == '、' || r == '，'
	})
	for _, tok := range tokens {
		t := strings.TrimSpace(strings.ToLower(tok))
		if t == "" || t == "未知歌手" || t == "unknown" {
			continue
		}
		if len([]rune(t)) >= 2 && strings.Contains(lowerQ, t) {
			return true
		}
	}
	return false
}

func trackMatchesLanguage(tv *domain.TrackView, metaBlob, lang string) bool {
	langLow := strings.ToLower(lang)
	tvLangLow := strings.ToLower(strings.TrimSpace(tv.Language))
	tvGenreLow := strings.ToLower(strings.TrimSpace(tv.Genre))
	if tvLangLow != "" && strings.Contains(tvLangLow, langLow) {
		return true
	}
	if strings.Contains(tvGenreLow, langLow) || strings.Contains(metaBlob, langLow) {
		return true
	}
	if lang == "纯音乐" {
		if strings.Contains(tvGenreLow, "轻音乐") || strings.Contains(tvGenreLow, "古典") || strings.Contains(metaBlob, "钢琴") || strings.Contains(metaBlob, "纯音乐") || strings.Contains(metaBlob, "奏鸣曲") {
			return true
		}
	}
	if lang == "国语" && strings.Contains(tvLangLow, "华语") {
		return true
	}
	if lang == "粤语" && (strings.Contains(tvLangLow, "港") || strings.Contains(metaBlob, "粤语")) {
		return true
	}
	return false
}

func calibrateStrictScore(finalScore float64) float64 {
	// Map [0.62, 0.88] linearly into [65, 99].
	pct := 65.0 + ((finalScore-0.62)/(0.88-0.62))*34.0
	if pct > 99 {
		pct = 99
	}
	if pct < 65 {
		pct = 65
	}
	return pct
}

func (s *Service) semanticSearch(ctx context.Context, userID, query string, limit int, strict bool) ([]SemanticTrackHit, error) {
	cfg := s.Config()
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, nil
	}
	if !cfg.Enabled || cfg.EmbeddingModel == "" || s.vecIndex.Count() == 0 {
		return nil, errors.New("semantic search index not ready")
	}
	if limit <= 0 || limit > 30 {
		limit = 10
	}

	vecs, err := s.currentClient().Embed(ctx, []string{q}, cfg.EmbeddingDim)
	if err != nil || len(vecs) == 0 {
		return nil, fmt.Errorf("embed query: %w", err)
	}

	topK := 35
	minVec := float32(0.30)
	if strict {
		topK = 60
		minVec = 0.48
	}
	vecHits, stats := s.vecIndex.SearchWithStats(vecs[0], topK, minVec)
	kwHits, _ := s.store.SearchTracksForUser(ctx, userID, q, 20, 0)

	type candidate struct {
		trackID    string
		track      *domain.TrackView
		rawCos     float32
		finalScore float64
		kwMatched  bool
		lexMatch   bool
		facetHits  int
	}
	merged := make(map[string]*candidate, len(vecHits)+len(kwHits))
	for _, h := range vecHits {
		merged[h.TrackID] = &candidate{
			trackID: h.TrackID,
			rawCos:  h.Score,
		}
	}
	for _, tr := range kwHits {
		if c, ok := merged[tr.ID]; ok {
			c.kwMatched = true
		} else {
			merged[tr.ID] = &candidate{
				trackID:   tr.ID,
				kwMatched: true,
			}
		}
	}

	lowerQ := strings.ToLower(q)
	qRunes := len([]rune(lowerQ))
	facets := extractQueryFacets(q)
	hasFacets := facets.hasAny()
	hasCorpusStats := stats.Count >= 12 && stats.StdDev > 0.001

	passed := make([]*candidate, 0, len(merged))
	for _, c := range merged {
		var tv *domain.TrackView
		if repo.IsCatalogID(c.trackID) {
			cs, cerr := s.store.GetCatalogSong(ctx, c.trackID)
			if cerr != nil || cs == nil || cs.MatchedTrackID != "" {
				continue
			}
			tags := make([]domain.Tag, 0, len(cs.Tags))
			for _, tn := range cs.Tags {
				if tn != "" {
					tags = append(tags, domain.Tag{Name: tn, Category: "catalog"})
				}
			}
			tv = &domain.TrackView{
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
					AISummary:  cs.AISummary,
				},
				PrimarySourceID: "catalog",
				CollectionTitle: "发现曲库",
				Tags:            tags,
			}
		} else {
			var gerr error
			tv, gerr = s.store.GetTrackForUser(ctx, userID, c.trackID)
			if gerr != nil || tv == nil || tv.IsDisliked {
				continue
			}
		}
		c.track = tv

		titleLow := strings.ToLower(strings.TrimSpace(tv.Title))
		artistInQuery := trackMatchesArtistInQuery(tv.Artist, lowerQ)
		titleInQuery := (len([]rune(titleLow)) >= 2 && strings.Contains(lowerQ, titleLow)) ||
			(qRunes >= 2 && strings.Contains(titleLow, lowerQ))
		c.lexMatch = c.kwMatched || titleInQuery || artistInQuery

		var metaParts []string
		metaParts = append(metaParts, tv.Language, tv.Scene, tv.Mood, tv.Genre, tv.AISummary, tv.Title, tv.Artist)
		for _, tg := range tv.Tags {
			if tg.Name != "" {
				metaParts = append(metaParts, tg.Name)
			}
		}
		metaBlob := strings.ToLower(strings.Join(metaParts, " "))

		var facetBonus float64
		var langConflict bool
		if len(facets.Languages) > 0 {
			langMatch := false
			for _, lang := range facets.Languages {
				if trackMatchesLanguage(tv, metaBlob, lang) {
					langMatch = true
					break
				}
			}
			if langMatch {
				facetBonus += 0.08
				c.facetHits++
			} else if strings.TrimSpace(tv.Language) != "" {
				langConflict = true
				facetBonus -= 0.10
			}
		}
		for _, scene := range facets.Scenes {
			if strings.Contains(strings.ToLower(tv.Scene), strings.ToLower(scene)) || strings.Contains(metaBlob, strings.ToLower(scene)) {
				facetBonus += 0.045
				c.facetHits++
			}
		}
		for _, mood := range facets.Moods {
			if strings.Contains(strings.ToLower(tv.Mood), strings.ToLower(mood)) || strings.Contains(metaBlob, strings.ToLower(mood)) {
				facetBonus += 0.045
				c.facetHits++
			}
		}
		for _, genre := range facets.Genres {
			gLow := strings.ToLower(genre)
			if strings.Contains(strings.ToLower(tv.Genre), gLow) || strings.Contains(metaBlob, gLow) {
				facetBonus += 0.045
				c.facetHits++
			}
		}
		if facetBonus > 0.16 {
			facetBonus = 0.16
		}
		if facetBonus < -0.10 {
			facetBonus = -0.10
		}

		var lexBonus float64
		if c.lexMatch {
			lexBonus = 0.10
		}

		c.finalScore = float64(c.rawCos) + facetBonus + lexBonus

		if strict {
			// Hard reject language conflicts unless exact lexical/title match.
			if langConflict && !c.kwMatched && !titleInQuery {
				continue
			}

			keep := false
			switch {
			case c.lexMatch:
				keep = c.kwMatched || titleInQuery || (artistInQuery && (c.rawCos >= 0.60 || c.facetHits > 0))
			case hasFacets:
				if c.facetHits > 0 {
					keep = c.finalScore >= 0.64 && (!hasCorpusStats || c.rawCos >= stats.Mean)
				} else {
					keep = c.rawCos >= 0.70 && (!hasCorpusStats || c.rawCos >= stats.Mean+1.8*stats.StdDev)
				}
			default:
				keep = c.rawCos >= 0.67 && (!hasCorpusStats || (c.rawCos >= stats.Mean+2.0*stats.StdDev && c.rawCos >= stats.P50+0.06))
			}
			if !keep {
				continue
			}
		}

		passed = append(passed, c)
	}

	sort.Slice(passed, func(i, j int) bool {
		if passed[i].finalScore == passed[j].finalScore {
			return passed[i].rawCos > passed[j].rawCos
		}
		return passed[i].finalScore > passed[j].finalScore
	})

	if strict && len(passed) > 0 {
		best := passed[0].finalScore
		pruned := make([]*candidate, 0, len(passed))
		for _, c := range passed {
			if c.finalScore >= best-0.11 || c.finalScore >= 0.78 || c.kwMatched {
				pruned = append(pruned, c)
			}
		}
		passed = pruned
	}

	out := make([]SemanticTrackHit, 0, limit)
	for _, c := range passed {
		if len(out) >= limit {
			break
		}
		tv := c.track
		var pct float64
		if strict {
			pct = calibrateStrictScore(c.finalScore)
		} else {
			pct = c.finalScore * 100
			if pct > 99 {
				pct = 99
			}
			if pct < 0 {
				pct = 0
			}
		}
		parts := []string{fmt.Sprintf("匹配 %.0f%%", pct)}
		if repo.IsCatalogID(tv.ID) {
			parts = append(parts, "云端发现")
		}
		if tv.Scene != "" {
			parts = append(parts, tv.Scene)
		}
		if tv.Mood != "" {
			parts = append(parts, tv.Mood)
		}
		if tv.Genre != "" {
			parts = append(parts, tv.Genre)
		}
		out = append(out, SemanticTrackHit{
			Track:  *tv,
			Score:  pct,
			Reason: strings.Join(parts, " · "),
		})
	}
	return out, nil
}

const djSystemPrompt = `你是专业私人音乐 DJ。请根据用户的场景/心情描述，从给定的曲库候选列表里挑选并按最佳听感起承转合排序，组建一份专属歌单。
严格规则：
1. 只输出一个合法 JSON 对象，不要包含 Markdown 代码块或任何解释。
2. tracks 里只能使用候选列表给出的 track_id，不要编造不存在的 ID。
3. 每首歌曲写一句贴合用户需求的简短推荐理由（<=24字）。
4. 如果曲库里匹配曲目明显不足，可以在 external_suggestions 提供最多 3 个建议去外部源搜索的关键词和理由。

输出 JSON 结构：
{"name":"歌单名","description":"一句话歌单氛围说明","tracks":[{"id":"候选track_id","reason":"推荐理由"}],"external_suggestions":[{"query":"歌名 歌手","reason":"补充理由"}]}`

func (s *Service) GenerateDJPlaylist(ctx context.Context, userID, userPrompt string, limit int) (*DJPlaylistResult, error) {
	cfg := s.Config()
	if !cfg.Enabled || cfg.ChatModel == "" {
		return nil, errors.New("ai chat model not configured")
	}
	promptText := strings.TrimSpace(userPrompt)
	if promptText == "" {
		return nil, errors.New("prompt is required")
	}
	if limit <= 0 || limit > 30 {
		limit = 15
	}

	candidates := make([]domain.TrackView, 0, 35)
	seen := make(map[string]bool)
	if s.SemanticReady() {
		if semHits, err := s.semanticSearch(ctx, userID, promptText, 30, false); err == nil {
			for _, h := range semHits {
				if !seen[h.Track.ID] {
					seen[h.Track.ID] = true
					candidates = append(candidates, h.Track)
				}
			}
		}
	}
	if len(candidates) < 20 {
		if all, err := s.store.ListTracks(ctx, repo.ListTracksFilter{UserID: userID, Limit: 80}); err == nil {
			for _, tr := range all {
				if tr.IsDisliked || seen[tr.ID] {
					continue
				}
				seen[tr.ID] = true
				candidates = append(candidates, tr)
				if len(candidates) >= 40 {
					break
				}
			}
		}
	}
	if len(candidates) == 0 {
		return nil, errors.New("library has no tracks yet")
	}

	trackMap := make(map[string]domain.TrackView, len(candidates))
	var sb strings.Builder
	fmt.Fprintf(&sb, "用户需求: %s\n期望曲目数量: %d\n\n曲库候选列表:\n", promptText, limit)
	for _, tr := range candidates {
		trackMap[tr.ID] = tr
		fmt.Fprintf(&sb, "- id=%s | %s - %s | 流派:%s 情绪:%s 场景:%s 语种:%s | 简介:%s\n",
			tr.ID, tr.Title, tr.Artist, tr.Genre, tr.Mood, tr.Scene, tr.Language, tr.AISummary)
	}

	var parsed struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Tracks      []struct {
			ID     string `json:"id"`
			Reason string `json:"reason"`
		} `json:"tracks"`
		ExternalSuggestions []DJExternalSuggestion `json:"external_suggestions"`
	}
	if err := s.currentClient().ChatJSON(ctx, djSystemPrompt, sb.String(), &parsed); err != nil {
		return nil, err
	}

	res := &DJPlaylistResult{
		Name:                strings.TrimSpace(parsed.Name),
		Description:         strings.TrimSpace(parsed.Description),
		Tracks:              make([]DJTrackSuggestion, 0, len(parsed.Tracks)),
		ExternalSuggestions: make([]DJExternalSuggestion, 0),
	}
	if res.Name == "" {
		res.Name = "AI 定制歌单"
	}
	picked := make(map[string]bool)
	for _, t := range parsed.Tracks {
		tv, ok := trackMap[strings.TrimSpace(t.ID)]
		if !ok || picked[tv.ID] {
			continue
		}
		picked[tv.ID] = true
		res.Tracks = append(res.Tracks, DJTrackSuggestion{
			Track:  tv,
			Reason: strings.TrimSpace(t.Reason),
		})
		if len(res.Tracks) >= limit {
			break
		}
	}
	for _, ext := range parsed.ExternalSuggestions {
		q := strings.TrimSpace(ext.Query)
		if q == "" {
			continue
		}
		res.ExternalSuggestions = append(res.ExternalSuggestions, DJExternalSuggestion{
			Query:  q,
			Reason: strings.TrimSpace(ext.Reason),
		})
		if len(res.ExternalSuggestions) >= 3 {
			break
		}
	}
	return res, nil
}

const timelineSystemPrompt = `你是音乐合集时间轴解析专家。请根据合集标题、简介与精选/置顶评论，提取每首歌的起止时间与歌名/歌手。
严格规则：
1. 只输出合法 JSON 对象，不要包含 Markdown 代码块或任何解释。
2. start_sec 与 end_sec 必须是数字（秒），按时间严格递增，范围在 [0, total_sec] 之内。
3. 忽略片头/片尾/口播等非歌曲片段；如果找不到可靠时间轴，segments 返回空数组。

输出 JSON 结构：
{"segments":[{"start_sec":0,"end_sec":240,"title":"歌名","artist":"歌手"}]}`

// ParseCompilationTimeline uses the configured LLM as a fallback timeline splitter for
// single-P compilation videos whose description/comment formatting resists regex parsing.
func (s *Service) ParseCompilationTimeline(ctx context.Context, title, desc string, comments []string, totalDurMS int64) ([]domain.TimelineSegment, error) {
	cfg := s.Config()
	if !cfg.Enabled || cfg.ChatModel == "" {
		return nil, errors.New("ai chat model not enabled")
	}
	if totalDurMS <= 0 {
		return nil, errors.New("invalid total duration")
	}
	totalSec := totalDurMS / 1000
	var sb strings.Builder
	fmt.Fprintf(&sb, "合集标题: %s\n总时长(秒): %d\n", title, totalSec)
	if strings.TrimSpace(desc) != "" {
		d := desc
		if len([]rune(d)) > 2000 {
			d = string([]rune(d)[:2000])
		}
		fmt.Fprintf(&sb, "简介:\n%s\n", d)
	}
	if len(comments) > 0 {
		sb.WriteString("热门/置顶评论:\n")
		for i, c := range comments {
			if i >= 5 {
				break
			}
			cc := c
			if len([]rune(cc)) > 800 {
				cc = string([]rune(cc)[:800])
			}
			fmt.Fprintf(&sb, "- %s\n", cc)
		}
	}

	var parsed struct {
		Segments []struct {
			StartSec float64 `json:"start_sec"`
			EndSec   float64 `json:"end_sec"`
			Title    string  `json:"title"`
			Artist   string  `json:"artist"`
		} `json:"segments"`
	}
	if err := s.currentClient().ChatJSON(ctx, timelineSystemPrompt, sb.String(), &parsed); err != nil {
		return nil, err
	}

	out := make([]domain.TimelineSegment, 0, len(parsed.Segments))
	var lastEnd int64 = -1
	for i, seg := range parsed.Segments {
		t := strings.TrimSpace(seg.Title)
		if t == "" {
			continue
		}
		startMS := int64(seg.StartSec * 1000)
		endMS := int64(seg.EndSec * 1000)
		if endMS <= 0 && i+1 < len(parsed.Segments) {
			endMS = int64(parsed.Segments[i+1].StartSec * 1000)
		} else if endMS <= 0 {
			endMS = totalDurMS
		}
		if startMS < 0 {
			startMS = 0
		}
		if endMS > totalDurMS {
			endMS = totalDurMS
		}
		if startMS < lastEnd || endMS-startMS < 15000 {
			continue
		}
		lastEnd = endMS
		out = append(out, domain.TimelineSegment{
			Title:   t,
			Artist:  strings.TrimSpace(seg.Artist),
			StartMS: startMS,
			EndMS:   endMS,
		})
	}
	if len(out) < 2 {
		return nil, errors.New("insufficient valid segments parsed by ai")
	}
	return out, nil
}

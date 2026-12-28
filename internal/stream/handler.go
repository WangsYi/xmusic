package stream

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"xmusic/internal/cache"
	"xmusic/internal/config"
	"xmusic/internal/domain"
	"xmusic/internal/lyrics"
	"xmusic/internal/metadata"
	"xmusic/internal/pkg"
	"xmusic/internal/repo"
	"xmusic/internal/source"
)

type CatalogMaterializer interface {
	EnsureMaterialized(ctx context.Context, catalogID string) (*domain.TrackView, error)
}

const (
	streamCacheTTL     = 90 * time.Second
	streamCacheMaxSize = 128
)

type cachedStreamEntry struct {
	info      *source.StreamInfo
	expiresAt time.Time
}

type Handler struct {
	store        repo.Store
	registry     *source.Registry
	cacheMgr     *cache.Manager
	coverScraper  *metadata.CoverScraper
	lyricsSvc     *lyrics.Service
	catalog       CatalogMaterializer
	onStreamStart func(r *http.Request, resolvedTrackID string)
	httpClient    *http.Client

	mu       sync.RWMutex
	inflight map[string]bool
	bgCtx    context.Context

	streamCacheMu   sync.RWMutex
	streamCache     map[string]cachedStreamEntry
	liveProxyActive map[string]time.Time
}

func NewHandler(store repo.Store, registry *source.Registry, cacheMgr *cache.Manager) *Handler {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.MaxIdleConns = 64
	tr.MaxIdleConnsPerHost = 32
	tr.IdleConnTimeout = 90 * time.Second
	tr.ForceAttemptHTTP2 = true
	return &Handler{
		store:           store,
		registry:        registry,
		cacheMgr:        cacheMgr,
		httpClient:      &http.Client{Timeout: 0, Transport: tr}, // streaming responses can run long
		inflight:        make(map[string]bool),
		streamCache:     make(map[string]cachedStreamEntry),
		liveProxyActive: make(map[string]time.Time),
	}
}

func (h *Handler) SetOnStreamStart(fn func(r *http.Request, resolvedTrackID string)) {
	h.onStreamStart = fn
}

const liveProxyStickTTL = 10 * time.Minute

func (h *Handler) markLiveProxyActive(trackID string) {
	if trackID == "" {
		return
	}
	now := time.Now()
	h.streamCacheMu.Lock()
	if h.liveProxyActive == nil {
		h.liveProxyActive = make(map[string]time.Time)
	}
	if len(h.liveProxyActive) > 256 {
		for k, exp := range h.liveProxyActive {
			if now.After(exp) {
				delete(h.liveProxyActive, k)
			}
		}
	}
	h.liveProxyActive[trackID] = now.Add(liveProxyStickTTL)
	h.streamCacheMu.Unlock()
}

func (h *Handler) clearLiveProxyActive(trackID string) {
	if trackID == "" {
		return
	}
	h.streamCacheMu.Lock()
	delete(h.liveProxyActive, trackID)
	h.streamCacheMu.Unlock()
}

func (h *Handler) isLiveProxyActive(trackID string) bool {
	if trackID == "" {
		return false
	}
	h.streamCacheMu.RLock()
	exp, ok := h.liveProxyActive[trackID]
	h.streamCacheMu.RUnlock()
	return ok && time.Now().Before(exp)
}

func (h *Handler) getCachedStreamInfo(trackID string) *source.StreamInfo {
	h.streamCacheMu.RLock()
	entry, ok := h.streamCache[trackID]
	h.streamCacheMu.RUnlock()
	if !ok || entry.info == nil || time.Now().After(entry.expiresAt) {
		return nil
	}
	cp := *entry.info
	if entry.info.Headers != nil {
		cp.Headers = make(map[string]string, len(entry.info.Headers))
		for k, v := range entry.info.Headers {
			cp.Headers[k] = v
		}
	}
	return &cp
}

func (h *Handler) putCachedStreamInfo(trackID string, info *source.StreamInfo) {
	if trackID == "" || info == nil || info.URL == "" {
		return
	}
	cp := *info
	if info.Headers != nil {
		cp.Headers = make(map[string]string, len(info.Headers))
		for k, v := range info.Headers {
			cp.Headers[k] = v
		}
	}
	now := time.Now()
	h.streamCacheMu.Lock()
	if h.streamCache == nil {
		h.streamCache = make(map[string]cachedStreamEntry)
	}
	if len(h.streamCache) >= streamCacheMaxSize {
		for k, v := range h.streamCache {
			if now.After(v.expiresAt) {
				delete(h.streamCache, k)
			}
		}
		if len(h.streamCache) >= streamCacheMaxSize {
			for k := range h.streamCache {
				delete(h.streamCache, k)
				break
			}
		}
	}
	h.streamCache[trackID] = cachedStreamEntry{
		info:      &cp,
		expiresAt: now.Add(streamCacheTTL),
	}
	h.streamCacheMu.Unlock()
}

func (h *Handler) invalidateCachedStreamInfo(trackID string) {
	if trackID == "" {
		return
	}
	h.streamCacheMu.Lock()
	delete(h.streamCache, trackID)
	h.streamCacheMu.Unlock()
}

func (h *Handler) SetBackgroundContext(ctx context.Context) {
	h.mu.Lock()
	h.bgCtx = ctx
	h.mu.Unlock()
}

func (h *Handler) SetCoverScraper(sc *metadata.CoverScraper) {
	h.coverScraper = sc
}

func (h *Handler) SetLyricsService(ls *lyrics.Service) {
	h.lyricsSvc = ls
}

func (h *Handler) SetCatalogResolver(r CatalogMaterializer) {
	h.catalog = r
}

// PrefetchTracks accepts up to 3 upcoming track IDs, deduplicates in-flight prefetches,
// and asynchronously pre-prepares Audio (CID + GetStreamInfo + priority 5 L2 cache),
// Cover (scrape if unscraped + preload into local SSD cover cache), and Lyrics (into SQLite).
func (h *Handler) PrefetchTracks(ctx context.Context, trackIDs []string) int {
	const maxPrefetch = 3
	seen := make(map[string]bool, len(trackIDs))
	queuedIDs := make([]string, 0, maxPrefetch)

	for _, rawID := range trackIDs {
		if len(queuedIDs) >= maxPrefetch {
			break
		}
		id := strings.TrimSpace(rawID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true

		if repo.IsCatalogID(id) {
			if h.catalog == nil {
				continue
			}
			h.mu.Lock()
			if h.inflight[id] {
				h.mu.Unlock()
				continue
			}
			h.inflight[id] = true
			h.mu.Unlock()
			queuedIDs = append(queuedIDs, id)
			continue
		}

		tv, err := h.store.GetTrack(ctx, id)
		if err != nil {
			continue
		}
		asset, err := h.store.GetMediaAsset(ctx, tv.AssetID)
		if err != nil {
			continue
		}

		audioReady := fileExists(tv.SliceCachePath) || fileExists(asset.CachePath)
		coverReady := h.coverScraper == nil || (tv.CoverScrapedAt != 0 && (tv.CoverURL == "" || func() bool {
			_, _, hit := h.coverScraper.ReadCachedCover(tv.CoverURL)
			return hit
		}()))
		lyricsReady := h.lyricsSvc == nil
		if !lyricsReady {
			if _, err := h.store.GetSelectedLyrics(ctx, tv.ID); err == nil {
				lyricsReady = true
			}
		}
		if audioReady && coverReady && lyricsReady {
			continue
		}

		h.mu.Lock()
		if h.inflight[id] {
			h.mu.Unlock()
			continue
		}
		h.inflight[id] = true
		h.mu.Unlock()

		queuedIDs = append(queuedIDs, id)
	}

	if len(queuedIDs) == 0 {
		return 0
	}

	h.mu.Lock()
	baseCtx := h.bgCtx
	h.mu.Unlock()
	if baseCtx == nil {
		baseCtx = context.WithoutCancel(ctx)
	}

	go func() {
		defer func() {
			h.mu.Lock()
			for _, id := range queuedIDs {
				delete(h.inflight, id)
			}
			h.mu.Unlock()
		}()

		pctx, cancel := context.WithTimeout(baseCtx, 45*time.Second)
		defer cancel()

		audioCircuitOpen := false
		for _, id := range queuedIDs {
			if pctx.Err() != nil {
				return
			}
			realID := id
			if repo.IsCatalogID(id) {
				if h.catalog == nil {
					continue
				}
				if audioCircuitOpen {
					continue
				}
				tv, err := h.catalog.EnsureMaterialized(pctx, id)
				if err != nil {
					var ce *pkg.CircuitOpenError
					if errors.As(err, &ce) {
						slog.Warn("prefetch catalog aborted by circuit breaker", "catalog_id", id, "reason", ce.Reason)
						audioCircuitOpen = true
					} else {
						slog.Debug("prefetch catalog resolve skipped", "catalog_id", id, "err", err)
					}
					continue
				}
				realID = tv.ID
			}
			if !audioCircuitOpen {
				if err := h.prefetchAudio(pctx, realID); err != nil {
					var ce *pkg.CircuitOpenError
					if errors.As(err, &ce) {
						slog.Warn("prefetch audio aborted by circuit breaker", "track_id", realID, "reason", ce.Reason)
						audioCircuitOpen = true
					} else {
						slog.Debug("prefetch audio skipped", "track_id", realID, "err", err)
					}
				}
			}
			h.prefetchCoverAndLyrics(pctx, realID)
		}
	}()

	return len(queuedIDs)
}

func (h *Handler) prefetchCoverAndLyrics(ctx context.Context, trackID string) {
	if ctx.Err() != nil {
		return
	}
	tv, err := h.store.GetTrack(ctx, trackID)
	if err != nil {
		return
	}

	if h.coverScraper != nil {
		if tv.CoverScrapedAt == 0 {
			if res, ok, err := h.coverScraper.ScrapeAndSave(ctx, tv.ID); err == nil && ok {
				if res.Swapped {
					if refreshed, getErr := h.store.GetTrack(ctx, tv.ID); getErr == nil {
						tv = refreshed
					}
				} else if res.CoverURL != "" {
					tv.CoverURL = res.CoverURL
				}
			}
		}
		if tv.CoverURL != "" {
			_ = h.coverScraper.PreloadCoverImage(ctx, tv.CoverURL)
		}
	}

	if h.lyricsSvc != nil && ctx.Err() == nil {
		_, _ = h.lyricsSvc.GetOrFetch(ctx, tv, false)
	}
}

func (h *Handler) prefetchAudio(ctx context.Context, trackID string) error {
	tv, err := h.store.GetTrack(ctx, trackID)
	if err != nil {
		return err
	}
	asset, err := h.store.GetMediaAsset(ctx, tv.AssetID)
	if err != nil {
		return err
	}
	if fileExists(tv.SliceCachePath) || fileExists(asset.CachePath) {
		return nil
	}

	if h.getCachedStreamInfo(tv.ID) == nil {
		sources, err := h.store.ListTrackSources(ctx, tv.ID)
		if err != nil || len(sources) == 0 {
			return fmt.Errorf("no sources bound to track")
		}

		var resolved bool
		var lastErr error
		for _, src := range sources {
			prov, err := h.registry.Get(src.SourceID)
			if err != nil {
				lastErr = err
				continue
			}
			subID := src.SubID
			if subID == "" {
				item, err := prov.ResolveItem(ctx, source.SourceRef{
					SourceID:   src.SourceID,
					ExternalID: src.ExternalID,
				})
				if err != nil {
					lastErr = err
					var ce *pkg.CircuitOpenError
					if errors.As(err, &ce) {
						return ce
					}
					continue
				}
				if len(item.Pages) > 0 && item.Pages[0].SubID != "" {
					subID = item.Pages[0].SubID
					src.SubID = subID
					asset.SubID = subID
					_ = h.store.UpsertTrackSource(ctx, &src)
					_ = h.store.UpsertMediaAsset(ctx, asset)
				}
			}
			info, err := prov.GetStreamInfo(ctx, source.SourceRef{
				SourceID:   src.SourceID,
				ExternalID: src.ExternalID,
				SubID:      subID,
			}, source.StreamOption{})
			if err != nil {
				lastErr = err
				var ce *pkg.CircuitOpenError
				if errors.As(err, &ce) {
					return ce
				}
				continue
			}
			h.putCachedStreamInfo(tv.ID, info)
			resolved = true
			break
		}
		if !resolved {
			return lastErr
		}
	}

	if h.cacheMgr != nil {
		policy := h.cacheMgr.Policy()
		if policy == config.CachePolicyOnPlay || tv.IsPinned || tv.IsStarred {
			_ = h.cacheMgr.EnqueueTrackCache(ctx, asset.ID, tv.ID, 5)
		}
	}
	return nil
}

func (h *Handler) ServeTrackStream(w http.ResponseWriter, r *http.Request, trackID string) {
	ctx := r.Context()
	if repo.IsCatalogID(trackID) && h.catalog != nil {
		tv, err := h.catalog.EnsureMaterialized(ctx, trackID)
		if err != nil {
			var ce *pkg.CircuitOpenError
			if errors.As(err, &ce) {
				http.Error(w, ce.Error(), http.StatusTooManyRequests)
				return
			}
			http.Error(w, fmt.Sprintf("resolve catalog track failed: %v", err), http.StatusBadGateway)
			return
		}
		trackID = tv.ID
	}
	tv, err := h.store.GetTrack(ctx, trackID)
	if err != nil {
		http.Error(w, "track not found", http.StatusNotFound)
		return
	}
	asset, err := h.store.GetMediaAsset(ctx, tv.AssetID)
	if err != nil {
		http.Error(w, "media asset not found", http.StatusNotFound)
		return
	}

	now := pkg.NowMillis()
	_ = h.store.TouchTrackAccess(ctx, tv.ID, now)
	_ = h.store.TouchAssetAccess(ctx, asset.ID, now)
	if h.onStreamStart != nil && r.Method == http.MethodGet {
		h.onStreamStart(r, tv.ID)
	}

	// Only stay on upstream miss-proxy for non-zero Range continuations if this track
	// actually started playback from miss-proxy (NOT when byte 0 was already served from local cache!).
	stayOnLiveProxy := r.URL.Query().Get("live") == "1" && hasNonZeroByteRange(r.Header.Get("Range")) && h.isLiveProxyActive(tv.ID)

	// Path 1: Standalone slice cache hit -> HTTP 206 Range instant playback.
	if !stayOnLiveProxy && tv.SliceCachePath != "" && fileExists(tv.SliceCachePath) {
		h.clearLiveProxyActive(tv.ID)
		w.Header().Set("X-XMusic-Cache", "hit-slice")
		w.Header().Set("Content-Type", contentTypeForPath(tv.SliceCachePath))
		serveLocalFile(w, r, tv.SliceCachePath)
		return
	}

	// Path 2: Full parent asset cache hit.
	if !stayOnLiveProxy && asset.CachePath != "" && fileExists(asset.CachePath) {
		h.clearLiveProxyActive(tv.ID)
		if !tv.IsVirtualSlice {
			w.Header().Set("X-XMusic-Cache", "hit-asset")
			w.Header().Set("Content-Type", contentTypeForPath(asset.CachePath))
			serveLocalFile(w, r, asset.CachePath)
			return
		}
		// Instant local lossless slice (~50ms via ffmpeg -c copy).
		if slicedPath, err := h.cacheMgr.EnsureSliceCached(ctx, &tv.Track, asset, nil); err == nil {
			w.Header().Set("X-XMusic-Cache", "hit-sliced-now")
			w.Header().Set("Content-Type", contentTypeForPath(slicedPath))
			serveLocalFile(w, r, slicedPath)
			return
		} else {
			slog.Warn("local lossless slice failed, falling back to full asset", "track_id", tv.ID, "err", err)
			w.Header().Set("X-XMusic-Cache", "hit-asset-unsliced")
			w.Header().Set("Content-Type", contentTypeForPath(asset.CachePath))
			serveLocalFile(w, r, asset.CachePath)
			return
		}
	}

	// Path 3: Cache miss -> transparent online proxy with Bilibili header injection & short-TTL StreamInfo cache.
	resolveStream := func() (*source.StreamInfo, error) {
		sources, err := h.store.ListTrackSources(ctx, tv.ID)
		if err != nil || len(sources) == 0 {
			return nil, errors.New("no sources bound to track")
		}
		var lastErr error
		for _, src := range sources {
			prov, err := h.registry.Get(src.SourceID)
			if err != nil {
				lastErr = err
				continue
			}
			subID := src.SubID
			if subID == "" {
				// Lazy CID lookup for season/fav entries indexed without N+1 view bursts.
				item, err := prov.ResolveItem(ctx, source.SourceRef{
					SourceID:   src.SourceID,
					ExternalID: src.ExternalID,
				})
				if err != nil {
					lastErr = err
					var ce *pkg.CircuitOpenError
					if errors.As(err, &ce) {
						return nil, ce
					}
					continue
				}
				if len(item.Pages) > 0 && item.Pages[0].SubID != "" {
					subID = item.Pages[0].SubID
					src.SubID = subID
					asset.SubID = subID
					_ = h.store.UpsertTrackSource(ctx, &src)
					_ = h.store.UpsertMediaAsset(ctx, asset)
				}
			}
			info, err := prov.GetStreamInfo(ctx, source.SourceRef{
				SourceID:   src.SourceID,
				ExternalID: src.ExternalID,
				SubID:      subID,
			}, source.StreamOption{})
			if err != nil {
				lastErr = err
				var ce *pkg.CircuitOpenError
				if errors.As(err, &ce) {
					return nil, ce
				}
				_ = h.store.UpdateTrackSourceHealth(ctx, src.ID, src.HealthScore*0.8, src.FailCount+1, err.Error())
				continue
			}
			h.putCachedStreamInfo(tv.ID, info)
			return info, nil
		}
		return nil, lastErr
	}

	fromCache := false
	streamInfo := h.getCachedStreamInfo(tv.ID)
	if streamInfo != nil {
		fromCache = true
	} else {
		var rerr error
		streamInfo, rerr = resolveStream()
		if rerr != nil {
			var ce *pkg.CircuitOpenError
			if errors.As(rerr, &ce) {
				http.Error(w, ce.Error(), http.StatusTooManyRequests)
				return
			}
			http.Error(w, fmt.Sprintf("resolve upstream stream failed: %v", rerr), http.StatusBadGateway)
			return
		}
	}

	// Defer L2 background caching until GET actually delivers >= 256 KB (or clean EOF on short clips)
	// so rapid consecutive track skips never spawn wasted downloads or ffmpeg loudness scans.
	enqueueCacheOnCommit := func() {}
	if h.cacheMgr != nil {
		policy := h.cacheMgr.Policy()
		if policy == config.CachePolicyOnPlay || (policy == config.CachePolicyPinnedOnly && (tv.IsPinned || tv.IsStarred)) {
			var cacheOnce sync.Once
			enqueueCacheOnCommit = func() {
				cacheOnce.Do(func() {
					_ = h.cacheMgr.EnqueueTrackCache(context.WithoutCancel(ctx), asset.ID, tv.ID, 20)
				})
			}
		}
	}

	// Fast HEAD probing for DLNA speakers (never proxy a full upstream GET body for HEAD).
	if r.Method == http.MethodHead {
		if tv.IsVirtualSlice && r.URL.Query().Get("slice") == "1" {
			w.Header().Set("X-XMusic-Cache", "miss-stream-slice")
			w.Header().Set("Content-Type", "audio/mp4")
			w.Header().Set("Accept-Ranges", "none")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusOK)
			return
		}
		if err := h.serveUpstreamHead(w, r, tv.ID, streamInfo, fromCache, resolveStream); err != nil {
			http.Error(w, fmt.Sprintf("upstream head error: %v", err), http.StatusBadGateway)
		}
		return
	}

	// OpenSubsonic/third-party clients passing ?slice=1 expect a standalone [0..duration] stream for virtual slices.
	if tv.IsVirtualSlice && r.URL.Query().Get("slice") == "1" && h.cacheMgr != nil && h.cacheMgr.FFmpegAvailable() {
		startSec := fmt.Sprintf("%.3f", float64(tv.StartMS)/1000.0)
		endSec := fmt.Sprintf("%.3f", float64(tv.EndMS)/1000.0)
		args := []string{"-hide_banner", "-loglevel", "error"}
		if merged := formatFFmpegHeaders(streamInfo.Headers); merged != "" {
			args = append(args, "-headers", merged)
		}
		args = append(args, "-ss", startSec, "-to", endSec, "-i", streamInfo.URL, "-vn", "-c:a", "copy", "-f", "mp4", "-movflags", "frag_keyframe+empty_moov", "pipe:1")
		cmd := exec.CommandContext(ctx, "ffmpeg", args...)
		pkg.HideConsoleWindow(cmd)
		stdout, err := cmd.StdoutPipe()
		if err == nil && cmd.Start() == nil {
			w.Header().Set("X-XMusic-Cache", "miss-stream-slice")
			w.Header().Set("Content-Type", "audio/mp4")
			w.WriteHeader(http.StatusOK)
			_, _ = io.Copy(w, stdout)
			_ = cmd.Wait()
			return
		}
	}

	doUpstreamGet := func(info *source.StreamInfo, rangeHdr string) (*http.Response, error) {
		upReq, err := http.NewRequestWithContext(ctx, http.MethodGet, info.URL, nil)
		if err != nil {
			return nil, err
		}
		for k, v := range info.Headers {
			upReq.Header.Set(k, v)
		}
		if rangeHdr != "" {
			upReq.Header.Set("Range", rangeHdr)
		}
		return h.httpClient.Do(upReq)
	}

	reqRange := r.Header.Get("Range")
	activeInfo := streamInfo
	resp, err := doUpstreamGet(activeInfo, reqRange)
	if err != nil {
		if fromCache {
			h.invalidateCachedStreamInfo(tv.ID)
			if fresh, rerr := resolveStream(); rerr == nil {
				activeInfo = fresh
				resp, err = doUpstreamGet(activeInfo, reqRange)
			}
		}
		if err != nil {
			http.Error(w, fmt.Sprintf("upstream proxy error: %v", err), http.StatusBadGateway)
			return
		}
	}
	if fromCache && (resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusGone || resp.StatusCode == http.StatusNotFound) {
		_ = resp.Body.Close()
		h.invalidateCachedStreamInfo(tv.ID)
		if fresh, rerr := resolveStream(); rerr == nil {
			activeInfo = fresh
			if retryResp, retryErr := doUpstreamGet(activeInfo, reqRange); retryErr == nil {
				resp = retryResp
			} else {
				http.Error(w, fmt.Sprintf("upstream proxy error: %v", retryErr), http.StatusBadGateway)
				return
			}
		} else {
			http.Error(w, fmt.Sprintf("resolve upstream stream failed: %v", rerr), http.StatusBadGateway)
			return
		}
	}

	if r.Method == http.MethodGet && r.URL.Query().Get("live") == "1" {
		h.markLiveProxyActive(tv.ID)
	}
	w.Header().Set("X-XMusic-Cache", "miss-proxy")
	if ct := resp.Header.Get("Content-Type"); ct != "" && ct != "application/octet-stream" {
		w.Header().Set("Content-Type", ct)
	} else {
		w.Header().Set("Content-Type", "audio/mp4")
	}
	for _, hdr := range []string{"Content-Length", "Content-Range", "Accept-Ranges"} {
		if v := resp.Header.Get(hdr); v != "" {
			w.Header().Set(hdr, v)
		}
	}
	if w.Header().Get("Accept-Ranges") == "" {
		w.Header().Set("Accept-Ranges", "bytes")
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(resp.StatusCode)

	startOffset, expectedLen := parseStreamWindow(resp)
	const cacheCommitThreshold = 256 * 1024
	cw := &thresholdWriter{
		w:         w,
		threshold: cacheCommitThreshold,
		onReach:   enqueueCacheOnCommit,
	}

	_, copyErr := io.Copy(cw, resp.Body)
	_ = resp.Body.Close()

	// Transparent mid-stream Range resume if upstream CDN (e.g. Bilibili at ~2m15s) drops early.
	const maxMidStreamResumes = 3
	for resumes := 0; resumes < maxMidStreamResumes &&
		expectedLen > 0 &&
		cw.written < expectedLen &&
		ctx.Err() == nil &&
		cw.writeErr == nil &&
		resp.StatusCode >= 200 && resp.StatusCode < 300; resumes++ {
		nextStart := startOffset + cw.written
		nextEnd := startOffset + expectedLen - 1
		nextRange := fmt.Sprintf("bytes=%d-%d", nextStart, nextEnd)
		slog.Debug("resuming dropped upstream audio stream", "track_id", tv.ID, "offset", nextStart, "expected", expectedLen, "attempt", resumes+1, "prev_err", copyErr)

		nextResp, rerr := doUpstreamGet(activeInfo, nextRange)
		if rerr != nil || nextResp.StatusCode == http.StatusForbidden || nextResp.StatusCode == http.StatusGone || nextResp.StatusCode == http.StatusNotFound {
			if nextResp != nil {
				_ = nextResp.Body.Close()
			}
			h.invalidateCachedStreamInfo(tv.ID)
			fresh, ferr := resolveStream()
			if ferr != nil {
				break
			}
			activeInfo = fresh
			nextResp, rerr = doUpstreamGet(activeInfo, nextRange)
			if rerr != nil {
				break
			}
		}
		if nextResp.StatusCode != http.StatusPartialContent {
			_ = nextResp.Body.Close()
			break
		}
		_, copyErr = io.Copy(cw, nextResp.Body)
		_ = nextResp.Body.Close()
		if cw.writeErr != nil {
			break
		}
	}

	if copyErr == nil && cw.written > 0 && (expectedLen <= 0 || cw.written >= expectedLen) && resp.StatusCode >= 200 && resp.StatusCode < 300 {
		enqueueCacheOnCommit()
	}
}

type thresholdWriter struct {
	w         io.Writer
	threshold int64
	written   int64
	triggered bool
	writeErr  error
	onReach   func()
}

func (tw *thresholdWriter) Write(p []byte) (int, error) {
	n, err := tw.w.Write(p)
	tw.written += int64(n)
	if err != nil {
		tw.writeErr = err
	}
	if !tw.triggered && tw.written >= tw.threshold {
		tw.triggered = true
		if tw.onReach != nil {
			tw.onReach()
		}
	}
	return n, err
}

func hasNonZeroByteRange(rangeHdr string) bool {
	s := strings.TrimSpace(rangeHdr)
	if !strings.HasPrefix(strings.ToLower(s), "bytes=") {
		return false
	}
	spec := strings.TrimSpace(s[6:])
	if comma := strings.IndexByte(spec, ','); comma >= 0 {
		spec = spec[:comma]
	}
	dash := strings.IndexByte(spec, '-')
	if dash <= 0 {
		return false
	}
	start, err := strconv.ParseInt(strings.TrimSpace(spec[:dash]), 10, 64)
	return err == nil && start > 0
}

func parseStreamWindow(resp *http.Response) (startOffset int64, expectedLen int64) {
	if cr := strings.TrimSpace(resp.Header.Get("Content-Range")); cr != "" {
		// e.g. "bytes 100-199/500"
		if strings.HasPrefix(strings.ToLower(cr), "bytes ") {
			rest := strings.TrimSpace(cr[6:])
			if slash := strings.IndexByte(rest, '/'); slash > 0 {
				span := rest[:slash]
				if dash := strings.IndexByte(span, '-'); dash > 0 {
					s, err1 := strconv.ParseInt(strings.TrimSpace(span[:dash]), 10, 64)
					e, err2 := strconv.ParseInt(strings.TrimSpace(span[dash+1:]), 10, 64)
					if err1 == nil && err2 == nil && e >= s {
						return s, e - s + 1
					}
				}
			}
		}
	}
	if resp.ContentLength > 0 {
		return 0, resp.ContentLength
	}
	return 0, 0
}

func (h *Handler) serveUpstreamHead(
	w http.ResponseWriter,
	r *http.Request,
	trackID string,
	streamInfo *source.StreamInfo,
	fromCache bool,
	resolveStream func() (*source.StreamInfo, error),
) error {
	ctx := r.Context()
	probe := func(info *source.StreamInfo) (contentType, contentLength string, status int, err error) {
		headReq, err := http.NewRequestWithContext(ctx, http.MethodHead, info.URL, nil)
		if err != nil {
			return "", "", 0, err
		}
		for k, v := range info.Headers {
			headReq.Header.Set(k, v)
		}
		resp, err := h.httpClient.Do(headReq)
		if err == nil {
			ct := resp.Header.Get("Content-Type")
			cl := resp.Header.Get("Content-Length")
			st := resp.StatusCode
			_ = resp.Body.Close()
			if st >= 200 && st < 300 && cl != "" && cl != "0" {
				return ct, cl, st, nil
			}
			// Many music CDNs (including Bilibili edges) reject HEAD with 403/404/405/501;
			// always fall back to a 1-byte Range GET before giving up.
		}

		// Fallback to Range: bytes=0-0 GET to discover total size without downloading audio.
		getReq, err := http.NewRequestWithContext(ctx, http.MethodGet, info.URL, nil)
		if err != nil {
			return "", "", 0, err
		}
		for k, v := range info.Headers {
			getReq.Header.Set(k, v)
		}
		getReq.Header.Set("Range", "bytes=0-0")
		gResp, err := h.httpClient.Do(getReq)
		if err != nil {
			return "", "", 0, err
		}
		ct := gResp.Header.Get("Content-Type")
		cl := parseTotalLengthFromContentRange(gResp.Header.Get("Content-Range"))
		if cl == "" && gResp.StatusCode == http.StatusOK {
			cl = gResp.Header.Get("Content-Length")
		}
		st := gResp.StatusCode
		_ = gResp.Body.Close()
		return ct, cl, st, nil
	}

	ct, cl, st, err := probe(streamInfo)
	if (err != nil || (fromCache && (st == http.StatusForbidden || st == http.StatusGone || st == http.StatusNotFound))) && fromCache {
		h.invalidateCachedStreamInfo(trackID)
		fresh, rerr := resolveStream()
		if rerr != nil {
			return rerr
		}
		ct, cl, st, err = probe(fresh)
	}
	if err != nil {
		return err
	}
	if st >= 400 {
		w.WriteHeader(st)
		return nil
	}

	w.Header().Set("X-XMusic-Cache", "miss-head")
	if ct != "" && ct != "application/octet-stream" {
		w.Header().Set("Content-Type", ct)
	} else {
		w.Header().Set("Content-Type", "audio/mp4")
	}
	if cl != "" && cl != "0" {
		w.Header().Set("Content-Length", cl)
	}
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	return nil
}

func parseTotalLengthFromContentRange(cr string) string {
	// e.g. "bytes 0-0/123456"
	cr = strings.TrimSpace(cr)
	idx := strings.LastIndex(cr, "/")
	if idx < 0 || idx+1 >= len(cr) {
		return ""
	}
	total := strings.TrimSpace(cr[idx+1:])
	if total == "" || total == "*" {
		return ""
	}
	return total
}

func serveLocalFile(w http.ResponseWriter, r *http.Request, filePath string) {
	f, err := os.Open(filePath)
	if err != nil {
		http.Error(w, "open cache file failed", http.StatusInternalServerError)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		http.Error(w, "stat cache file failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	http.ServeContent(w, r, fi.Name(), time.Unix(fi.ModTime().Unix(), 0), f)
}

func contentTypeForPath(p string) string {
	if len(p) >= 5 && p[len(p)-5:] == ".flac" {
		return "audio/flac"
	}
	return "audio/mp4"
}

func formatFFmpegHeaders(headers map[string]string) string {
	if len(headers) == 0 {
		return ""
	}
	keys := make([]string, 0, len(headers))
	for k := range headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		kk := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(k, "\r", ""), "\n", ""))
		vv := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(headers[k], "\r", ""), "\n", ""))
		if kk == "" || vv == "" {
			continue
		}
		b.WriteString(kk)
		b.WriteString(": ")
		b.WriteString(vv)
		b.WriteString("\r\n")
	}
	return b.String()
}

func fileExists(p string) bool {
	if p == "" {
		return false
	}
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir() && fi.Size() > 0
}

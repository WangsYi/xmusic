package cache

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"math/rand"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"xmusic/internal/config"
	"xmusic/internal/domain"
	"xmusic/internal/pkg"
	"xmusic/internal/repo"
	"xmusic/internal/source"
)

var (
	eburIntegratedRe = regexp.MustCompile(`I:\s*(-?\d+(?:\.\d+)?)\s*LUFS`)
	eburPeakRe       = regexp.MustCompile(`Peak:\s*(-?\d+(?:\.\d+)?)\s*dBFS`)
)

// GuardChecker is satisfied by ext.SourceGuard so the background cache worker
// never probes an upstream source while it is in risk-control cooldown.
type GuardChecker interface {
	IsRateLimited() bool
	GuardStatus() pkg.GuardStatus
}

type Manager struct {
	mu          sync.RWMutex
	cfg         *config.Config
	store       repo.Store
	registry    *source.Registry
	guard       GuardChecker
	httpClient  *http.Client
	sf          singleflight.Group
	ffmpegAvail bool
	wakeCh      chan struct{}

	paused        bool
	jobTimes      []time.Time
	bgCtx         context.Context
	sliceInflight map[string]bool
}

func NewManager(cfg *config.Config, store repo.Store, registry *source.Registry, guard GuardChecker) *Manager {
	_, err := exec.LookPath(cfg.Cache.FFmpegPath)
	return &Manager{
		cfg:           cfg,
		store:         store,
		registry:      registry,
		guard:         guard,
		httpClient:    &http.Client{Timeout: 5 * time.Minute},
		ffmpegAvail:   err == nil,
		wakeCh:        make(chan struct{}, 1),
		sliceInflight: make(map[string]bool),
	}
}

func (m *Manager) FFmpegAvailable() bool {
	return m.ffmpegAvail
}

func (m *Manager) Policy() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cfg.Cache.Policy
}

func (m *Manager) MaxL2MB() int64 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cfg.Cache.MaxL2MB
}

func (m *Manager) IsPaused() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.paused
}

func (m *Manager) SetPaused(paused bool) {
	m.mu.Lock()
	m.paused = paused
	m.mu.Unlock()
	if !paused {
		m.Wake()
	}
}

func (m *Manager) CacheMaxPerHour() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cfg.SourceGuard.CacheMaxPerHour
}

func (m *Manager) DownloadLimitKBPS() int64 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cfg.SourceGuard.DownloadLimitKBPS
}

func (m *Manager) IdleWindow() (enabled bool, startHour, endHour int) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cfg.SourceGuard.CacheIdleWindowEnabled, m.cfg.SourceGuard.CacheIdleStartHour, m.cfg.SourceGuard.CacheIdleEndHour
}

func (m *Manager) UpdateIdleWindow(enabled *bool, startHour, endHour *int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if enabled != nil {
		m.cfg.SourceGuard.CacheIdleWindowEnabled = *enabled
	}
	if startHour != nil && *startHour >= 0 && *startHour <= 23 {
		m.cfg.SourceGuard.CacheIdleStartHour = *startHour
	}
	if endHour != nil && *endHour >= 0 && *endHour <= 23 {
		m.cfg.SourceGuard.CacheIdleEndHour = *endHour
	}
}

func (m *Manager) inIdleWindow(now time.Time) bool {
	m.mu.RLock()
	en := m.cfg.SourceGuard.CacheIdleWindowEnabled
	start := m.cfg.SourceGuard.CacheIdleStartHour
	end := m.cfg.SourceGuard.CacheIdleEndHour
	m.mu.RUnlock()
	if !en {
		return true
	}
	h := now.Hour()
	if start == end {
		return true
	}
	if start < end {
		return h >= start && h < end
	}
	// Overnight wrap (e.g., 23:00 -> 07:00)
	return h >= start || h < end
}

func (m *Manager) UpdateSettings(policy string, maxL2MB int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if config.IsValidCachePolicy(policy) {
		m.cfg.Cache.Policy = policy
	}
	if maxL2MB > 0 {
		m.cfg.Cache.MaxL2MB = maxL2MB
	}
}

func (m *Manager) UpdateTrafficSettings(maxPerHour *int, downloadLimitKBPS *int64, paused *bool) {
	m.mu.Lock()
	if maxPerHour != nil && *maxPerHour > 0 {
		m.cfg.SourceGuard.CacheMaxPerHour = *maxPerHour
	}
	if downloadLimitKBPS != nil && *downloadLimitKBPS >= 0 {
		m.cfg.SourceGuard.DownloadLimitKBPS = *downloadLimitKBPS
	}
	if paused != nil {
		m.paused = *paused
	}
	unpaused := paused != nil && !*paused
	m.mu.Unlock()
	if unpaused {
		m.Wake()
	}
}

func (m *Manager) pruneJobTimesLocked(now time.Time) {
	cutoff := now.Add(-time.Hour)
	i := 0
	for i < len(m.jobTimes) && m.jobTimes[i].Before(cutoff) {
		i++
	}
	if i > 0 {
		m.jobTimes = append(m.jobTimes[:0], m.jobTimes[i:]...)
	}
}

func (m *Manager) CacheJobsLastHour() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneJobTimesLocked(time.Now())
	return len(m.jobTimes)
}

func (m *Manager) recordJobRun() {
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.jobTimes = append(m.jobTimes, now)
	m.pruneJobTimesLocked(now)
}

func (m *Manager) canRunAnotherJob() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.paused {
		return false
	}
	m.pruneJobTimesLocked(time.Now())
	return len(m.jobTimes) < m.cfg.SourceGuard.CacheMaxPerHour
}

func (m *Manager) cooldownDuration() time.Duration {
	m.mu.RLock()
	minMS := m.cfg.SourceGuard.CacheCooldownMinMS
	maxMS := m.cfg.SourceGuard.CacheCooldownMaxMS
	m.mu.RUnlock()
	if minMS <= 0 {
		minMS = 3000
	}
	if maxMS <= minMS {
		return time.Duration(minMS) * time.Millisecond
	}
	return time.Duration(minMS+rand.Intn(maxMS-minMS+1)) * time.Millisecond
}

func (m *Manager) Wake() {
	select {
	case m.wakeCh <- struct{}{}:
	default:
	}
}

func (m *Manager) EnqueueTrackCache(ctx context.Context, assetID, trackID string, priority int) error {
	job := &domain.CacheJob{
		AssetID:     assetID,
		TrackID:     trackID,
		TargetTier:  "l2",
		Priority:    priority,
		QualityPref: m.cfg.SourceGuard.Quality,
	}
	if err := m.store.EnqueueCacheJob(ctx, job); err != nil {
		return err
	}
	m.Wake()
	return nil
}

// StartWorker runs the polite, circuit-breaker-aware background cache queue loop.
func (m *Manager) StartWorker(ctx context.Context) {
	m.mu.Lock()
	m.bgCtx = ctx
	m.mu.Unlock()

	// Gentle startup sweep: auto-slice any already-cached compilation assets into standalone singles.
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(10 * time.Second):
		}
		cols, err := m.store.ListCollections(ctx)
		if err != nil {
			return
		}
		for _, col := range cols {
			if ctx.Err() != nil {
				return
			}
			assets, err := m.store.ListAssetsByCollection(ctx, col.ID)
			if err != nil {
				continue
			}
			for i := range assets {
				a := assets[i]
				if a.CachePath != "" && fileExists(a.CachePath) {
					_, _ = m.SliceAssetVirtualTracks(ctx, &a)
				}
			}
		}
	}()

	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-m.wakeCh:
				m.drainJobs(ctx)
			case <-ticker.C:
				m.drainJobs(ctx)
			}
		}
	}()
}

func (m *Manager) drainJobs(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}
		// Never touch upstream while paused, cooling down, or hourly budget exhausted.
		if m.IsPaused() {
			return
		}
		if m.guard != nil && m.guard.IsRateLimited() {
			return
		}
		if !m.canRunAnotherJob() {
			return
		}

		job, err := m.store.ClaimNextCacheJob(ctx, pkg.NowMillis())
		if err != nil {
			return
		}
		// Outside the idle cache window, defer low-priority bulk import jobs (priority < 60).
		if job.Priority < 60 && !m.inIdleWindow(time.Now()) {
			deferUntil := pkg.NowMillis() + int64(15*time.Minute/time.Millisecond)
			attempts := job.Attempts - 1
			if attempts < 0 {
				attempts = 0
			}
			_ = m.store.UpdateCacheJob(ctx, job.ID, "queued", 0, attempts, deferUntil, "deferred until idle window")
			return
		}
		slog.Info("cache job started", "job_id", job.ID, "track_id", job.TrackID, "asset_id", job.AssetID)
		if err := m.processJob(ctx, job); err != nil {
			var ce *pkg.CircuitOpenError
			if errors.As(err, &ce) {
				// Risk-control cooldown: requeue cleanly without consuming retry attempts.
				nextRetry := pkg.NowMillis() + ce.RetryAfter.Milliseconds()
				attempts := job.Attempts - 1
				if attempts < 0 {
					attempts = 0
				}
				_ = m.store.UpdateCacheJob(ctx, job.ID, "queued", 0, attempts, nextRetry, ce.Error())
				slog.Warn("cache worker paused by circuit breaker", "retry_after_sec", int(ce.RetryAfter.Seconds()), "reason", ce.Reason)
				return
			}
			slog.Warn("cache job failed", "job_id", job.ID, "err", err)
			status := "queued"
			nextRetry := pkg.NowMillis() + int64(60*time.Second/time.Millisecond)
			if job.Attempts >= 3 {
				status = "failed"
				nextRetry = 0
			}
			_ = m.store.UpdateCacheJob(ctx, job.ID, status, 0, job.Attempts, nextRetry, err.Error())
		} else {
			m.recordJobRun()
			_ = m.store.UpdateCacheJob(ctx, job.ID, "done", 100, job.Attempts, 0, "")
			slog.Info("cache job completed", "job_id", job.ID, "track_id", job.TrackID)
		}

		// Polite anti-risk cooldown between background cache jobs (default 3–8 seconds).
		delay := m.cooldownDuration()
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

func (m *Manager) processJob(ctx context.Context, job *domain.CacheJob) error {
	asset, err := m.store.GetMediaAsset(ctx, job.AssetID)
	if err != nil {
		return err
	}

	if job.TrackID == "" {
		info, err := m.resolveStream(ctx, asset, job.QualityPref)
		if err != nil {
			return err
		}
		cachedPath, err := m.EnsureAssetCached(ctx, asset, info)
		if err != nil {
			return err
		}
		if cachedPath != "" {
			asset.CachePath = cachedPath
			m.triggerAutoSlice(asset)
		}
		return nil
	}

	tv, err := m.store.GetTrack(ctx, job.TrackID)
	if err != nil {
		return err
	}
	var info *source.StreamInfo
	if !fileExists(asset.CachePath) {
		info, err = m.resolveStream(ctx, asset, job.QualityPref)
		if err != nil {
			return err
		}
	}
	path, err := m.EnsureSliceCached(ctx, &tv.Track, asset, info)
	if err != nil {
		return err
	}
	if tv.IsVirtualSlice && fileExists(asset.CachePath) {
		m.triggerAutoSlice(asset)
	}

	// Best-effort EBU R128 loudness scan + 120-bar waveform peaks generation.
	if m.ffmpegAvail {
		if tv.LoudnessLUFS == nil {
			if lufs, peak, rg, err := m.AnalyzeAudioMeta(ctx, path); err == nil {
				_ = m.store.UpdateTrackAudioMeta(ctx, tv.ID, lufs, peak, rg)
			} else {
				slog.Debug("loudness scan skipped", "track_id", tv.ID, "err", err)
			}
		}
		if tv.WaveformJSON == "" {
			if wf, err := m.GenerateWaveformPeaks(ctx, path, 120); err == nil {
				_ = m.store.UpdateTrackWaveform(ctx, tv.ID, wf)
			}
		}
	}

	_, _ = m.EvictIfNeeded(ctx)
	return nil
}

func (m *Manager) resolveStream(ctx context.Context, asset *domain.MediaAsset, quality string) (*source.StreamInfo, error) {
	prov, err := m.registry.Get(asset.SourceID)
	if err != nil {
		return nil, err
	}
	subID := asset.SubID
	if subID == "" {
		// Lazy CID resolution for fav/season entries indexed without N+1 view bursts.
		item, err := prov.ResolveItem(ctx, source.SourceRef{
			SourceID:   asset.SourceID,
			ExternalID: asset.ExternalID,
		})
		if err != nil {
			return nil, err
		}
		if len(item.Pages) > 0 && item.Pages[0].SubID != "" {
			subID = item.Pages[0].SubID
			asset.SubID = subID
			_ = m.store.UpsertMediaAsset(ctx, asset)
		}
	}
	return prov.GetStreamInfo(ctx, source.SourceRef{
		SourceID:   asset.SourceID,
		ExternalID: asset.ExternalID,
		SubID:      subID,
	}, source.StreamOption{Quality: quality})
}

func (m *Manager) AssetPath(assetID string) string {
	return filepath.Join(m.cfg.AssetsDir(), assetID+".m4a")
}

func (m *Manager) SlicePath(trackID string) string {
	return filepath.Join(m.cfg.SlicesDir(), trackID+".m4a")
}

func (m *Manager) EnsureAssetCached(ctx context.Context, asset *domain.MediaAsset, info *source.StreamInfo) (string, error) {
	if fileExists(asset.CachePath) {
		return asset.CachePath, nil
	}
	target := m.AssetPath(asset.ID)
	if fileExists(target) {
		if fi, err := os.Stat(target); err == nil && fi.Size() > 0 {
			_ = m.store.UpdateAssetCache(ctx, asset.ID, "l2", target, fi.Size())
			return target, nil
		}
	}

	v, err, _ := m.sf.Do("asset:"+asset.ID, func() (any, error) {
		if info == nil {
			return "", fmt.Errorf("stream info required to download asset %s", asset.ID)
		}
		tmpPath := filepath.Join(m.cfg.TmpDir(), asset.ID+".part")
		defer func() { _ = os.Remove(tmpPath) }()

		f, err := os.Create(tmpPath)
		if err != nil {
			return "", err
		}

		// Download with transparent HTTP Range resume to survive upstream CDN ~2m15s disconnects.
		var written int64
		var expectedTotal int64
		var downloadErr error
		const maxResumes = 4
		for attempt := 0; attempt <= maxResumes; attempt++ {
			req, rerr := http.NewRequestWithContext(ctx, http.MethodGet, info.URL, nil)
			if rerr != nil {
				downloadErr = rerr
				break
			}
			for k, val := range info.Headers {
				req.Header.Set(k, val)
			}
			if written > 0 {
				req.Header.Set("Range", fmt.Sprintf("bytes=%d-", written))
			}
			resp, derr := m.httpClient.Do(req)
			if derr != nil {
				downloadErr = derr
				break
			}
			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				_ = resp.Body.Close()
				downloadErr = fmt.Errorf("upstream download http %d", resp.StatusCode)
				break
			}
			if written == 0 && resp.ContentLength > 0 {
				expectedTotal = resp.ContentLength
			} else if written > 0 && resp.StatusCode != http.StatusPartialContent {
				_ = resp.Body.Close()
				downloadErr = fmt.Errorf("upstream ignored Range resume (http %d)", resp.StatusCode)
				break
			}

			// Polite CDN bandwidth throttling prevents download spikes from stressing upstream.
			srcReader := pkg.NewThrottledReader(resp.Body, m.DownloadLimitKBPS())
			n, cerr := io.Copy(f, srcReader)
			_ = resp.Body.Close()
			written += n
			if cerr == nil && (expectedTotal <= 0 || written >= expectedTotal) {
				downloadErr = nil
				break
			}
			downloadErr = cerr
			if expectedTotal > 0 && written < expectedTotal && ctx.Err() == nil && attempt < maxResumes {
				slog.Debug("resuming dropped cache download", "asset_id", asset.ID, "written", written, "total", expectedTotal, "attempt", attempt+1, "err", cerr)
				continue
			}
			break
		}
		closeErr := f.Close()
		if downloadErr != nil {
			return "", downloadErr
		}
		if closeErr != nil {
			return "", closeErr
		}
		if written < 1024 {
			return "", fmt.Errorf("downloaded file too small (%d bytes)", written)
		}

		finalPath := tmpPath
		finalSize := written
		if m.ffmpegAvail {
			remuxPath := filepath.Join(m.cfg.TmpDir(), asset.ID+".remux.m4a")
			defer func() { _ = os.Remove(remuxPath) }()
			if err := m.remuxToFaststartM4A(ctx, tmpPath, remuxPath); err != nil {
				return "", err
			}
			fi, err := os.Stat(remuxPath)
			if err != nil || fi.Size() < 1024 {
				return "", fmt.Errorf("ffmpeg produced invalid remuxed output")
			}
			finalPath = remuxPath
			finalSize = fi.Size()
		}

		if err := os.Rename(finalPath, target); err != nil {
			return "", err
		}
		if err := m.store.UpdateAssetCache(ctx, asset.ID, "l2", target, finalSize); err != nil {
			return "", err
		}
		assetCopy := *asset
		assetCopy.CachePath = target
		assetCopy.CacheSizeBytes = finalSize
		m.triggerAutoSlice(&assetCopy)
		return target, nil
	})
	if err != nil {
		return "", err
	}
	return v.(string), nil
}

// triggerAutoSlice launches a non-blocking local ffmpeg split job when bgCtx is active.
func (m *Manager) triggerAutoSlice(asset *domain.MediaAsset) {
	if !m.ffmpegAvail || asset == nil || asset.CachePath == "" {
		return
	}
	m.mu.RLock()
	bg := m.bgCtx
	m.mu.RUnlock()
	if bg == nil {
		return
	}
	assetCopy := *asset
	go func() {
		_, _ = m.SliceAssetVirtualTracks(bg, &assetCopy)
	}()
}

// SliceAssetVirtualTracks splits every unsliced virtual child track of a cached compilation
// asset into a standalone lossless +faststart .m4a single (zero network / zero upstream load).
func (m *Manager) SliceAssetVirtualTracks(ctx context.Context, asset *domain.MediaAsset) (int, error) {
	if !m.ffmpegAvail || asset == nil || !fileExists(asset.CachePath) {
		return 0, nil
	}
	m.mu.Lock()
	if m.sliceInflight == nil {
		m.sliceInflight = make(map[string]bool)
	}
	if m.sliceInflight[asset.ID] {
		m.mu.Unlock()
		return 0, nil
	}
	m.sliceInflight[asset.ID] = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.sliceInflight, asset.ID)
		m.mu.Unlock()
	}()

	tracks, err := m.store.ListTracksByAsset(ctx, asset.ID)
	if err != nil {
		return 0, err
	}
	sliced := 0
	failed := 0
	virtualTotal := 0
	nonVirtualCount := 0
	for i := range tracks {
		if ctx.Err() != nil {
			break
		}
		tr := &tracks[i]
		if !tr.IsVirtualSlice {
			nonVirtualCount++
			continue
		}
		virtualTotal++
		if fileExists(tr.SliceCachePath) || fileExists(m.SlicePath(tr.ID)) {
			continue
		}
		path, err := m.EnsureSliceCached(ctx, &tr.Track, asset, nil)
		if err != nil {
			failed++
			slog.Warn("auto-slice track failed", "asset_id", asset.ID, "track_id", tr.ID, "err", err)
			continue
		}
		sliced++
		if tr.LoudnessLUFS == nil {
			if lufs, peak, rg, err := m.AnalyzeAudioMeta(ctx, path); err == nil {
				_ = m.store.UpdateTrackAudioMeta(ctx, tr.ID, lufs, peak, rg)
			}
		}
		if tr.WaveformJSON == "" {
			if wf, err := m.GenerateWaveformPeaks(ctx, path, 120); err == nil {
				_ = m.store.UpdateTrackWaveform(ctx, tr.ID, wf)
			}
		}
	}
	if sliced > 0 || failed > 0 {
		slog.Info("auto-sliced compilation asset into singles", "asset_id", asset.ID, "sliced", sliced, "failed", failed)
	}

	if virtualTotal >= 2 {
		m.ensureCompilationPlaylistForAsset(ctx, asset, tracks)
	}

	// Once EVERY virtual track is verified sliced into its own standalone file on disk,
	// remove the redundant parent compilation file to save disk space.
	if ctx.Err() == nil && failed == 0 && virtualTotal >= 2 && nonVirtualCount == 0 {
		refreshed, gerr := m.store.ListTracksByAsset(ctx, asset.ID)
		if gerr == nil && len(refreshed) == virtualTotal {
			allVerified := true
			for i := range refreshed {
				sp := refreshed[i].SliceCachePath
				if sp == "" || sp == asset.CachePath {
					allVerified = false
					break
				}
				fi, serr := os.Stat(sp)
				if serr != nil || fi.Size() < 1024 {
					allVerified = false
					break
				}
			}
			if allVerified {
				var freed int64
				if fi, serr := os.Stat(asset.CachePath); serr == nil {
					freed = fi.Size()
				}
				if rmErr := os.Remove(asset.CachePath); rmErr == nil || errors.Is(rmErr, os.ErrNotExist) {
					_ = m.store.ClearAssetCache(ctx, asset.ID)
					slog.Info("removed parent compilation asset after all singles sliced",
						"asset_id", asset.ID, "singles", virtualTotal, "freed_bytes", freed)
				}
			}
		}
	}
	return sliced, nil
}

func (m *Manager) ensureCompilationPlaylistForAsset(ctx context.Context, asset *domain.MediaAsset, tracks []domain.TrackView) {
	if asset == nil || asset.CollectionID == "" || len(tracks) < 2 {
		return
	}
	col, err := m.store.GetCollection(ctx, asset.CollectionID)
	if err != nil || col == nil {
		return
	}
	name := strings.TrimSpace(col.Title)
	if name == "" {
		return
	}
	origin := "collection:" + col.ID
	playlists, err := m.store.ListPlaylists(ctx, repo.DefaultUserID)
	if err != nil {
		return
	}
	var target *domain.Playlist
	for i := range playlists {
		if playlists[i].SourceOrigin == origin {
			target = &playlists[i]
			break
		}
	}
	if target == nil {
		for i := range playlists {
			if playlists[i].Name == name {
				target = &playlists[i]
				break
			}
		}
	}
	if target == nil {
		desc := "自动拆分合辑"
		if col.ExternalID != "" {
			desc += " · " + col.ExternalID
		}
		target = &domain.Playlist{
			UserID:       repo.DefaultUserID,
			Name:         name,
			Description:  desc,
			CoverURL:     col.CoverURL,
			Kind:         "normal",
			SourceOrigin: origin,
			CachePolicy:  "inherit",
		}
		if err := m.store.CreatePlaylist(ctx, target); err != nil {
			return
		}
	}
	for _, tr := range tracks {
		_ = m.store.AddPlaylistTrack(ctx, target.ID, tr.ID)
	}
}

// remuxToFaststartM4A converts fragmented DASH/m4s (or WebM/Opus) audio into a
// progressive +faststart M4A file playable natively on Android Chrome & Safari.
func (m *Manager) remuxToFaststartM4A(ctx context.Context, inPath, outPath string) error {
	copyArgs := []string{
		"-y", "-hide_banner", "-loglevel", "error",
		"-i", inPath,
		"-vn",
		"-c:a", "copy",
		"-movflags", "+faststart",
		outPath,
	}
	cmd := exec.CommandContext(ctx, m.cfg.Cache.FFmpegPath, copyArgs...)
	pkg.HideConsoleWindow(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err == nil {
		if fi, serr := os.Stat(outPath); serr == nil && fi.Size() >= 1024 {
			return nil
		}
	}
	copyErr := strings.TrimSpace(stderr.String())
	_ = os.Remove(outPath)

	transcodeArgs := []string{
		"-y", "-hide_banner", "-loglevel", "error",
		"-i", inPath,
		"-vn",
		"-c:a", "aac",
		"-b:a", "192k",
		"-movflags", "+faststart",
		outPath,
	}
	cmd2 := exec.CommandContext(ctx, m.cfg.Cache.FFmpegPath, transcodeArgs...)
	pkg.HideConsoleWindow(cmd2)
	var stderr2 bytes.Buffer
	cmd2.Stderr = &stderr2
	if err := cmd2.Run(); err != nil {
		return fmt.Errorf("ffmpeg remux failed (copy=%s, transcode=%s): %w", copyErr, strings.TrimSpace(stderr2.String()), err)
	}
	return nil
}

// EnsureSliceCached returns a standalone .m4a file path for the track.
// For virtual slices, it uses zero-reencoding `ffmpeg -c copy` when ffmpeg is available.
func (m *Manager) EnsureSliceCached(ctx context.Context, track *domain.Track, asset *domain.MediaAsset, info *source.StreamInfo) (string, error) {
	if !track.IsVirtualSlice {
		p, err := m.EnsureAssetCached(ctx, asset, info)
		if err != nil {
			return "", err
		}
		if fi, err := os.Stat(p); err == nil {
			_ = m.store.UpdateTrackSliceCache(ctx, track.ID, "l2", p, fi.Size())
		}
		return p, nil
	}

	if fileExists(track.SliceCachePath) {
		return track.SliceCachePath, nil
	}
	target := m.SlicePath(track.ID)
	if fileExists(target) {
		if fi, err := os.Stat(target); err == nil && fi.Size() > 0 {
			_ = m.store.UpdateTrackSliceCache(ctx, track.ID, "l2", target, fi.Size())
			return target, nil
		}
	}

	v, err, _ := m.sf.Do("slice:"+track.ID, func() (any, error) {
		if !m.ffmpegAvail {
			return "", fmt.Errorf("ffmpeg is required for lossless virtual slicing")
		}
		inputPath := asset.CachePath
		if !fileExists(inputPath) {
			downloaded, err := m.EnsureAssetCached(ctx, asset, info)
			if err != nil {
				return "", err
			}
			inputPath = downloaded
		}

		tmpPath := filepath.Join(m.cfg.TmpDir(), track.ID+".slice.m4a")
		defer func() { _ = os.Remove(tmpPath) }()

		startSec := fmt.Sprintf("%.3f", float64(track.StartMS)/1000.0)
		endSec := fmt.Sprintf("%.3f", float64(track.EndMS)/1000.0)

		args := []string{
			"-y", "-hide_banner", "-loglevel", "error",
			"-ss", startSec,
			"-to", endSec,
			"-i", inputPath,
			"-vn",
			"-c:a", "copy",
			"-movflags", "+faststart",
			tmpPath,
		}
		cmd := exec.CommandContext(ctx, m.cfg.Cache.FFmpegPath, args...)
		pkg.HideConsoleWindow(cmd)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			return "", fmt.Errorf("ffmpeg slice failed: %w: %s", err, strings.TrimSpace(stderr.String()))
		}
		fi, err := os.Stat(tmpPath)
		if err != nil || fi.Size() < 1024 {
			return "", fmt.Errorf("ffmpeg produced invalid slice output")
		}
		if err := os.Rename(tmpPath, target); err != nil {
			return "", err
		}
		if err := m.store.UpdateTrackSliceCache(ctx, track.ID, "l2", target, fi.Size()); err != nil {
			return "", err
		}
		return target, nil
	})
	if err != nil {
		return "", err
	}
	return v.(string), nil
}

// AnalyzeAudioMeta runs EBU R128 loudness analysis via ffmpeg and returns (LUFS, TruePeak dBFS, ReplayGain dB).
func (m *Manager) AnalyzeAudioMeta(ctx context.Context, filePath string) (float64, float64, float64, error) {
	if !m.ffmpegAvail {
		return 0, 0, 0, fmt.Errorf("ffmpeg not available")
	}
	cmd := exec.CommandContext(ctx, m.cfg.Cache.FFmpegPath,
		"-hide_banner", "-nostats", "-i", filePath,
		"-af", "ebur128=peak=true",
		"-f", "null", "-",
	)
	pkg.HideConsoleWindow(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return 0, 0, 0, fmt.Errorf("ffmpeg ebur128 failed: %w", err)
	}
	return ParseEBUR128Output(stderr.String())
}

func ParseEBUR128Output(output string) (lufs float64, peak float64, replayGain float64, err error) {
	iMatches := eburIntegratedRe.FindAllStringSubmatch(output, -1)
	if len(iMatches) == 0 {
		return 0, 0, 0, fmt.Errorf("integrated loudness not found in ebur128 output")
	}
	lufs, err = strconv.ParseFloat(iMatches[len(iMatches)-1][1], 64)
	if err != nil {
		return 0, 0, 0, err
	}
	pMatches := eburPeakRe.FindAllStringSubmatch(output, -1)
	if len(pMatches) > 0 {
		peak, _ = strconv.ParseFloat(pMatches[len(pMatches)-1][1], 64)
	}
	replayGain = -14.0 - lufs
	if replayGain > 12.0 {
		replayGain = 12.0
	}
	if replayGain < -15.0 {
		replayGain = -15.0
	}
	return lufs, peak, replayGain, nil
}

// GenerateWaveformPeaks extracts normalized [0..1] amplitude bars via ffmpeg s16le pipe.
func (m *Manager) GenerateWaveformPeaks(ctx context.Context, filePath string, bars int) (string, error) {
	if !m.ffmpegAvail {
		return "", fmt.Errorf("ffmpeg not available")
	}
	if bars <= 0 {
		bars = 120
	}
	cmd := exec.CommandContext(ctx, m.cfg.Cache.FFmpegPath,
		"-hide_banner", "-loglevel", "error",
		"-i", filePath,
		"-ac", "1", "-ar", "2000",
		"-f", "s16le", "pipe:1",
	)
	pkg.HideConsoleWindow(cmd)
	raw, err := cmd.Output()
	if err != nil || len(raw) < bars*2 {
		return "", fmt.Errorf("waveform decode failed: %w", err)
	}
	totalSamples := len(raw) / 2
	chunk := totalSamples / bars
	if chunk < 1 {
		chunk = 1
	}
	peaks := make([]float64, bars)
	maxPeak := 0.001
	for i := 0; i < bars; i++ {
		start := i * chunk
		end := start + chunk
		if end > totalSamples {
			end = totalSamples
		}
		var localMax float64
		for s := start; s < end; s++ {
			v := int16(binary.LittleEndian.Uint16(raw[s*2 : s*2+2]))
			amp := math.Abs(float64(v)) / 32768.0
			if amp > localMax {
				localMax = amp
			}
		}
		peaks[i] = localMax
		if localMax > maxPeak {
			maxPeak = localMax
		}
	}
	for i := range peaks {
		peaks[i] = math.Round((peaks[i]/maxPeak)*100) / 100
		if peaks[i] < 0.08 {
			peaks[i] = 0.08
		}
	}
	b, err := json.Marshal(peaks)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// ArchiveTrackToL3 promotes a track's cached audio into the permanent L3 archive directory.
func (m *Manager) ArchiveTrackToL3(ctx context.Context, trackID string) (string, error) {
	tv, err := m.store.GetTrack(ctx, trackID)
	if err != nil {
		return "", err
	}
	asset, err := m.store.GetMediaAsset(ctx, tv.AssetID)
	if err != nil {
		return "", err
	}
	var srcPath string
	if fileExists(tv.SliceCachePath) {
		srcPath = tv.SliceCachePath
	} else {
		var info *source.StreamInfo
		if !fileExists(asset.CachePath) {
			info, err = m.resolveStream(ctx, asset, m.cfg.SourceGuard.Quality)
			if err != nil {
				return "", err
			}
		}
		srcPath, err = m.EnsureSliceCached(ctx, &tv.Track, asset, info)
		if err != nil {
			return "", err
		}
	}

	if err := os.MkdirAll(m.cfg.Storage.ArchiveDir, 0o755); err != nil {
		return "", err
	}
	dst := filepath.Join(m.cfg.Storage.ArchiveDir, tv.ID+".m4a")
	if srcPath != dst {
		in, err := os.Open(srcPath)
		if err != nil {
			return "", err
		}
		out, err := os.Create(dst + ".part")
		if err != nil {
			_ = in.Close()
			return "", err
		}
		_, copyErr := io.Copy(out, in)
		_ = in.Close()
		closeErr := out.Close()
		if copyErr != nil {
			_ = os.Remove(dst + ".part")
			return "", copyErr
		}
		if closeErr != nil {
			_ = os.Remove(dst + ".part")
			return "", closeErr
		}
		if err := os.Rename(dst+".part", dst); err != nil {
			return "", err
		}
	}
	fi, err := os.Stat(dst)
	if err != nil {
		return "", err
	}
	if err := m.store.UpdateTrackArchive(ctx, tv.ID, dst, fi.Size()); err != nil {
		return "", err
	}
	return dst, nil
}

// EvictIfNeeded enforces MaxL2MB quota using LRU while protecting pinned & starred tracks.
func (m *Manager) EvictIfNeeded(ctx context.Context) (int64, error) {
	maxBytes := m.MaxL2MB() * 1024 * 1024
	stats, err := m.store.GetCacheStats(ctx, m.Policy(), m.MaxL2MB())
	if err != nil {
		return 0, err
	}
	if stats.TotalBytes <= maxBytes {
		return 0, nil
	}

	var freed int64
	slices, err := m.store.ListEvictableSlices(ctx, 100)
	if err == nil {
		for _, t := range slices {
			if stats.TotalBytes-freed <= maxBytes {
				break
			}
			if t.SliceCachePath != "" && strings.HasPrefix(t.SliceCachePath, m.cfg.SlicesDir()) {
				_ = os.Remove(t.SliceCachePath)
			}
			_ = m.store.ClearSliceCache(ctx, t.ID)
			freed += t.SliceSizeBytes
		}
	}

	if stats.TotalBytes-freed > maxBytes {
		assets, err := m.store.ListEvictableAssets(ctx, 100)
		if err == nil {
			for _, a := range assets {
				if stats.TotalBytes-freed <= maxBytes {
					break
				}
				if a.CachePath != "" {
					_ = os.Remove(a.CachePath)
				}
				_ = m.store.ClearAssetCache(ctx, a.ID)
				freed += a.CacheSizeBytes
			}
		}
	}
	return freed, nil
}

func fileExists(p string) bool {
	if p == "" {
		return false
	}
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir() && fi.Size() > 0
}

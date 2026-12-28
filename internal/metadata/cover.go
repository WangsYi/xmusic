//go:build !xmusic_ext

package metadata

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"xmusic/internal/ext"
	"xmusic/internal/pkg"
	"xmusic/internal/repo"
	"xmusic/internal/source"
)

const (
	defaultITunesBaseURL = "https://itunes.apple.com"
	defaultHTTPTimeout   = 8 * time.Second
	maxCoverCacheBytes   = 8 << 20
)

type Options struct {
	ITunesBaseURL string
	CacheDir      string
	HTTPClient    *http.Client
	ImageClient   *http.Client
	ScrapeDelay   time.Duration
}

type CoverResult struct {
	CoverURL string
	Source   string
	Score    float64
	Swapped  bool
}

type coverCacheMeta struct {
	ContentType string `json:"content_type"`
}

// CoverScraper manages local SSD cover caching and cover metadata enrichment via
// user-configured custom endpoints or public iTunes Search.
type CoverScraper struct {
	store      repo.Store
	registry   *source.Registry
	itunesBase string
	coversDir  string
	httpClient *http.Client
	imgClient  *http.Client
	delay      time.Duration

	queueCh chan string
	mu      sync.Mutex
	queued  map[string]bool
	started bool
}

func NewCoverScraper(store repo.Store, opt Options) *CoverScraper {
	base := strings.TrimRight(strings.TrimSpace(opt.ITunesBaseURL), "/")
	if base == "" {
		base = defaultITunesBaseURL
	}
	client := opt.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: defaultHTTPTimeout}
	}
	imgClient := opt.ImageClient
	if imgClient == nil {
		imgClient = pkg.NewSafeHTTPClient(12*time.Second, false)
	}
	coversDir := ""
	if cd := strings.TrimSpace(opt.CacheDir); cd != "" {
		coversDir = filepath.Join(cd, "covers")
		_ = os.MkdirAll(coversDir, 0o755)
	}
	delay := opt.ScrapeDelay
	if delay <= 0 {
		delay = 500 * time.Millisecond
	}
	return &CoverScraper{
		store:      store,
		itunesBase: base,
		coversDir:  coversDir,
		httpClient: client,
		imgClient:  imgClient,
		delay:      delay,
		queueCh:    make(chan string, 256),
		queued:     make(map[string]bool),
	}
}

func (c *CoverScraper) CoversDir() string             { return c.coversDir }
func (c *CoverScraper) SetRegistry(r *source.Registry) { c.registry = r }

func (c *CoverScraper) coverCachePaths(rawURL string) (string, string, bool) {
	if c.coversDir == "" || strings.TrimSpace(rawURL) == "" {
		return "", "", false
	}
	sum := sha256.Sum256([]byte(strings.TrimSpace(rawURL)))
	name := hex.EncodeToString(sum[:])
	return filepath.Join(c.coversDir, name+".img"), filepath.Join(c.coversDir, name+".json"), true
}

func (c *CoverScraper) ReadCachedCover(rawURL string) ([]byte, string, bool) {
	binPath, metaPath, ok := c.coverCachePaths(rawURL)
	if !ok {
		return nil, "", false
	}
	data, err := os.ReadFile(binPath)
	if err != nil || len(data) == 0 {
		return nil, "", false
	}
	ct := "image/jpeg"
	if mb, err := os.ReadFile(metaPath); err == nil {
		var meta coverCacheMeta
		if json.Unmarshal(mb, &meta) == nil && meta.ContentType != "" {
			ct = meta.ContentType
		}
	}
	return data, ct, true
}

func (c *CoverScraper) WriteCachedCover(rawURL string, data []byte, contentType string) error {
	binPath, metaPath, ok := c.coverCachePaths(rawURL)
	if !ok || len(data) == 0 || len(data) > maxCoverCacheBytes {
		return nil
	}
	if err := os.WriteFile(binPath, data, 0o644); err != nil {
		return err
	}
	ct := strings.TrimSpace(contentType)
	if ct == "" {
		ct = "image/jpeg"
	}
	mb, _ := json.Marshal(coverCacheMeta{ContentType: ct})
	_ = os.WriteFile(metaPath, mb, 0o644)
	return nil
}

func (c *CoverScraper) PreloadCoverImage(ctx context.Context, rawURL string) error {
	if _, _, hit := c.ReadCachedCover(rawURL); hit {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "XMusic/0.4.0")
	ext.ApplyReferer(req)
	resp, err := c.imgClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxCoverCacheBytes))
	if err != nil || len(data) == 0 {
		return nil
	}
	return c.WriteCachedCover(rawURL, data, resp.Header.Get("Content-Type"))
}

func (c *CoverScraper) StartWorker(ctx context.Context) {
	c.mu.Lock()
	if c.started {
		c.mu.Unlock()
		return
	}
	c.started = true
	c.mu.Unlock()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case id := <-c.queueCh:
				_, _, _ = c.ScrapeAndSave(ctx, id)
				c.mu.Lock()
				delete(c.queued, id)
				c.mu.Unlock()
				select {
				case <-ctx.Done():
					return
				case <-time.After(c.delay):
				}
			}
		}
	}()
}

func (c *CoverScraper) EnqueueTrack(trackID string) bool {
	id := strings.TrimSpace(trackID)
	if id == "" {
		return false
	}
	c.mu.Lock()
	if c.queued[id] {
		c.mu.Unlock()
		return false
	}
	c.queued[id] = true
	c.mu.Unlock()
	select {
	case c.queueCh <- id:
		return true
	default:
		c.mu.Lock()
		delete(c.queued, id)
		c.mu.Unlock()
		return false
	}
}

func (c *CoverScraper) ScrapeTrack(ctx context.Context, trackID string) (CoverResult, bool, error) {
	return c.ScrapeAndSave(ctx, trackID)
}

func (c *CoverScraper) ScrapeAndSave(ctx context.Context, trackID string) (CoverResult, bool, error) {
	tr, err := c.store.GetTrack(ctx, trackID)
	if err != nil {
		return CoverResult{}, false, err
	}
	res, ok := c.SearchCover(ctx, tr.Title, tr.Artist)
	if !ok || res.CoverURL == "" {
		_ = c.store.UpdateTrackCover(ctx, tr.ID, tr.CoverURL, time.Now().UnixMilli())
		return CoverResult{}, false, nil
	}
	_ = c.PreloadCoverImage(ctx, res.CoverURL)
	if err := c.store.UpdateTrackCover(ctx, tr.ID, res.CoverURL, time.Now().UnixMilli()); err != nil {
		return res, false, err
	}
	return res, true, nil
}

func (c *CoverScraper) SearchCover(ctx context.Context, title, artist string) (CoverResult, bool) {
	// 1. Enabled JS/source CoverProvider plugins (sorted deterministically by ID).
	if c.registry != nil {
		provs := c.registry.List()
		sort.Slice(provs, func(i, j int) bool { return provs[i].ID() < provs[j].ID() })
		for _, prov := range provs {
			if cp, ok := prov.(source.CoverProvider); ok && prov.Capabilities()&source.CapCover != 0 {
				if cand, err := cp.GetCover(ctx, title, artist); err == nil && cand != nil && strings.TrimSpace(cand.CoverURL) != "" {
					sc := cand.Score
					if sc <= 0 {
						sc = 85
					}
					src := strings.TrimSpace(cand.Source)
					if src == "" {
						src = prov.ID()
					}
					return CoverResult{CoverURL: strings.TrimSpace(cand.CoverURL), Source: src, Score: sc}, true
				}
			}
		}
	}
	// 2. User-configured cover endpoint (or compiled extension hook).
	if u, src, sc, ok := ext.FetchCover(ctx, title, artist); ok && u != "" {
		return CoverResult{CoverURL: u, Source: src, Score: float64(sc)}, true
	}
	// 3. Public iTunes Search API.
	query := strings.TrimSpace(title + " " + artist)
	if query == "" {
		return CoverResult{}, false
	}
	endpoint := c.itunesBase + "/search?media=music&entity=song&limit=5&term=" + url.QueryEscape(query)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return CoverResult{}, false
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return CoverResult{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return CoverResult{}, false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil {
		return CoverResult{}, false
	}
	var out struct {
		Results []struct {
			ArtworkURL100 string `json:"artworkUrl100"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &out); err != nil || len(out.Results) == 0 {
		return CoverResult{}, false
	}
	art := strings.Replace(out.Results[0].ArtworkURL100, "100x100bb", "600x600bb", 1)
	if art == "" {
		return CoverResult{}, false
	}
	return CoverResult{CoverURL: art, Source: "itunes", Score: 75}, true
}

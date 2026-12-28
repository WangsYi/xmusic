package nativeapp

import (
	"bytes"
	"container/list"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	_ "golang.org/x/image/webp"

	"xmusic/internal/ext"
)

const (
	defaultCoverMaxEntries = 48
	defaultCoverMaxSide    = 256
	maxCoverFetchBytes     = 8 << 20
)

// CoverEntry caches a decoded GPU-ready bitmap and ambient palette.
// Raw compressed bytes are NOT retained per entry; only the single active track's
// artwork is cached in CoverCache for SMTC/MPRIS NowPlaying updates.
type CoverEntry struct {
	URL         string
	Bitmap      *ui.Bitmap
	Palette     AmbientPalette
	LocalBacked bool
}

// CoverCache provides async HTTP/local cover loading with a bounded LRU cache.
// It supports PNG, JPEG, GIF, and WebP (via x/image/webp blank import).
type CoverCache struct {
	origin     string
	localRead  func(rawURL string) ([]byte, string, bool)
	httpClient *http.Client
	maxEntries int
	maxSide    int
	onReady    func(url string, entry *CoverEntry)

	mu       sync.Mutex
	lru      *list.List
	items    map[string]*list.Element
	inflight map[string]bool
	failed   map[string]time.Time
	rawURL   string
	rawData  []byte
}

type coverNode struct {
	key   string
	entry *CoverEntry
}

// NewCoverCache creates a bounded LRU cover cache.
func NewCoverCache(origin string, localRead func(string) ([]byte, string, bool), onReady func(string, *CoverEntry)) *CoverCache {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.MaxIdleConns = 16
	tr.MaxIdleConnsPerHost = 8
	tr.IdleConnTimeout = 60 * time.Second
	return &CoverCache{
		origin:     strings.TrimRight(strings.TrimSpace(origin), "/"),
		localRead:  localRead,
		httpClient: &http.Client{Timeout: 12 * time.Second, Transport: tr},
		maxEntries: defaultCoverMaxEntries,
		maxSide:    defaultCoverMaxSide,
		onReady:    onReady,
		lru:        list.New(),
		items:      make(map[string]*list.Element),
		inflight:   make(map[string]bool),
		failed:     make(map[string]time.Time),
	}
}

// SetOrigin updates the local server origin used for resolving relative "/api/..." cover URLs.
func (c *CoverCache) SetOrigin(origin string) {
	c.mu.Lock()
	c.origin = strings.TrimRight(strings.TrimSpace(origin), "/")
	c.mu.Unlock()
}

// SetOnReady updates the callback invoked when an async cover finishes decoding.
func (c *CoverCache) SetOnReady(fn func(string, *CoverEntry)) {
	c.mu.Lock()
	c.onReady = fn
	c.mu.Unlock()
}

// Get returns the cached bitmap (or nil if not yet loaded) and starts an async fetch on miss.
func (c *CoverCache) Get(rawURL string) *ui.Bitmap {
	e := c.GetEntry(rawURL)
	if e == nil {
		return nil
	}
	return e.Bitmap
}

// GetEntry returns the cached CoverEntry (or nil on miss) and kicks off async loading if needed.
func (c *CoverCache) GetEntry(rawURL string) *CoverEntry {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return nil
	}
	c.mu.Lock()
	if el, ok := c.items[u]; ok {
		c.lru.MoveToFront(el)
		e := el.Value.(*coverNode).entry
		c.mu.Unlock()
		return e
	}
	if exp, ok := c.failed[u]; ok && time.Now().Before(exp) {
		c.mu.Unlock()
		return nil
	}
	if c.inflight[u] {
		c.mu.Unlock()
		return nil
	}
	c.inflight[u] = true
	c.mu.Unlock()

	go c.fetchAndStore(u)
	return nil
}

// Peek returns a cached entry without triggering a fetch.
func (c *CoverCache) Peek(rawURL string) *CoverEntry {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[u]; ok {
		c.lru.MoveToFront(el)
		return el.Value.(*coverNode).entry
	}
	return nil
}

// Clear empties the cache.
func (c *CoverCache) Clear() {
	c.mu.Lock()
	c.lru.Init()
	c.items = make(map[string]*list.Element)
	c.failed = make(map[string]time.Time)
	c.rawURL = ""
	c.rawData = nil
	c.mu.Unlock()
}

// Trim evicts the oldest LRU entries until at most keep remain in memory.
func (c *CoverCache) Trim(keep int) {
	if keep < 0 {
		keep = 0
	}
	c.mu.Lock()
	for c.lru.Len() > keep {
		back := c.lru.Back()
		if back == nil {
			break
		}
		c.lru.Remove(back)
		delete(c.items, back.Value.(*coverNode).key)
	}
	if keep <= 4 {
		c.failed = make(map[string]time.Time)
	}
	c.mu.Unlock()
}

// SetActiveRawURL designates the single cover URL whose raw compressed bytes
// should be kept in memory for OS NowPlaying (SMTC/MPRIS) artwork.
func (c *CoverCache) SetActiveRawURL(rawURL string) {
	u := strings.TrimSpace(rawURL)
	c.mu.Lock()
	if c.rawURL != u {
		c.rawURL = u
		c.rawData = nil
	}
	c.mu.Unlock()
}

// PeekRaw returns the cached raw bytes for rawURL if it matches the single active slot.
// It never performs I/O and is safe to call on the UI thread.
func (c *CoverCache) PeekRaw(rawURL string) []byte {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.rawURL == u && len(c.rawData) > 0 {
		return c.rawData
	}
	return nil
}

// LoadRaw returns raw bytes for rawURL (checking the single active slot, then local disk/HTTP).
// Do not call on the UI thread unless guaranteed to be cached.
func (c *CoverCache) LoadRaw(rawURL string) []byte {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return nil
	}
	c.mu.Lock()
	if c.rawURL == u && len(c.rawData) > 0 {
		b := c.rawData
		c.mu.Unlock()
		return b
	}
	c.mu.Unlock()

	data, _ := c.loadBytes(u)
	if len(data) == 0 {
		return nil
	}
	c.mu.Lock()
	if c.rawURL == u {
		c.rawData = data
	}
	c.mu.Unlock()
	return data
}

// ReleaseLocalPixels drops CPU RGBA pixel buffers on all locally backed cached bitmaps,
// attaching a disk-only restore callback. Must be called on the main UI thread.
func (c *CoverCache) ReleaseLocalPixels() {
	c.mu.Lock()
	entries := make([]*CoverEntry, 0, c.lru.Len())
	for el := c.lru.Front(); el != nil; el = el.Next() {
		e := el.Value.(*coverNode).entry
		if e != nil && e.LocalBacked && e.Bitmap != nil {
			entries = append(entries, e)
		}
	}
	c.mu.Unlock()

	for _, e := range entries {
		u := e.URL
		e.Bitmap.ReleasePixelsWith(func() (image.Image, error) {
			b := c.loadLocalBytes(u)
			if len(b) == 0 {
				return nil, os.ErrNotExist
			}
			img, _, err := image.Decode(bytes.NewReader(b))
			return img, err
		})
	}
}

func (c *CoverCache) fetchAndStore(u string) {
	defer func() {
		c.mu.Lock()
		delete(c.inflight, u)
		c.mu.Unlock()
	}()

	data, localBacked := c.loadBytes(u)
	if len(data) == 0 {
		c.mu.Lock()
		c.failed[u] = time.Now().Add(45 * time.Second)
		c.mu.Unlock()
		return
	}

	bmp, err := ui.DecodeBitmapScaled(data, c.maxSide)
	if err != nil {
		c.mu.Lock()
		c.failed[u] = time.Now().Add(60 * time.Second)
		c.mu.Unlock()
		return
	}

	palette := ExtractAmbientPaletteFromBytes(data)
	entry := &CoverEntry{
		URL:         u,
		Bitmap:      bmp,
		Palette:     palette,
		LocalBacked: localBacked,
	}

	c.mu.Lock()
	if c.rawURL == u {
		c.rawData = data
	}
	if el, ok := c.items[u]; ok {
		el.Value.(*coverNode).entry = entry
		c.lru.MoveToFront(el)
	} else {
		el := c.lru.PushFront(&coverNode{key: u, entry: entry})
		c.items[u] = el
		for c.lru.Len() > c.maxEntries {
			back := c.lru.Back()
			if back == nil {
				break
			}
			c.lru.Remove(back)
			delete(c.items, back.Value.(*coverNode).key)
		}
	}
	cb := c.onReady
	c.mu.Unlock()

	if cb != nil {
		cb(u, entry)
	}
}

func (c *CoverCache) loadLocalBytes(u string) []byte {
	// 1. Local file path.
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "/") && !strings.HasPrefix(u, "//") {
		if b, err := os.ReadFile(u); err == nil && len(b) > 0 && int64(len(b)) <= maxCoverFetchBytes {
			return b
		}
	}

	// 2. XMusic CoverScraper SSD cache hit.
	if c.localRead != nil {
		if b, _, ok := c.localRead(u); ok && len(b) > 0 {
			return b
		}
	}
	return nil
}

func (c *CoverCache) loadBytes(u string) ([]byte, bool) {
	if b := c.loadLocalBytes(u); len(b) > 0 {
		return b, true
	}

	// 3. Build target URL (support protocol-relative and relative /api/... paths).
	target := u
	if strings.HasPrefix(target, "//") {
		target = "https:" + target
	} else if strings.HasPrefix(target, "/") {
		c.mu.Lock()
		origin := c.origin
		c.mu.Unlock()
		if origin == "" {
			return nil, false
		}
		target = origin + target
	}

	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		return nil, false
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	ext.ApplyReferer(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxCoverFetchBytes))
	if err != nil || len(data) == 0 {
		return nil, false
	}
	return data, false
}

// ExtractAmbientPaletteFromBytes decodes an image and extracts a dominant + secondary RGB pair.
func ExtractAmbientPaletteFromBytes(data []byte) AmbientPalette {
	if len(data) == 0 {
		return DefaultAmbientPalette
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return DefaultAmbientPalette
	}
	return ExtractAmbientPalette(img)
}

// ExtractAmbientPalette samples img on a coarse grid, buckets vibrant pixels by hue,
// and returns a harmonious primary + secondary RGB pair suitable for ambient gradients.
func ExtractAmbientPalette(img image.Image) AmbientPalette {
	if img == nil {
		return DefaultAmbientPalette
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return DefaultAmbientPalette
	}

	const buckets = 12
	type bucket struct {
		weight float64
		r, g, b float64
	}
	var bins [buckets]bucket
	var totalR, totalG, totalB, totalW float64

	stepX := max(1, w/24)
	stepY := max(1, h/24)

	for y := b.Min.Y; y < b.Max.Y; y += stepY {
		for x := b.Min.X; x < b.Max.X; x += stepX {
			cr, cg, cb, ca := img.At(x, y).RGBA()
			if ca < 0x8000 {
				continue
			}
			r := float64(cr>>8) / 255.0
			g := float64(cg>>8) / 255.0
			bl := float64(cb>>8) / 255.0

			totalR += r
			totalG += g
			totalB += bl
			totalW++

			mx := math.Max(r, math.Max(g, bl))
			mn := math.Min(r, math.Min(g, bl))
			delta := mx - mn
			lum := 0.299*r + 0.587*g + 0.114*bl
			if lum < 0.08 || lum > 0.94 {
				continue
			}
			sat := 0.0
			if mx > 0 {
				sat = delta / mx
			}
			if sat < 0.15 {
				continue
			}

			var hue float64
			switch {
			case delta < 1e-5:
				hue = 0
			case mx == r:
				hue = math.Mod((g-bl)/delta, 6)
			case mx == g:
				hue = (bl-r)/delta + 2
			default:
				hue = (r-g)/delta + 4
			}
			if hue < 0 {
				hue += 6
			}
			idx := int(hue*2) % buckets
			// Favor rich mid-bright saturated colors.
			weight := sat * (1.0 - math.Abs(lum-0.48)*1.3)
			if weight < 0.05 {
				weight = 0.05
			}
			bins[idx].weight += weight
			bins[idx].r += r * weight
			bins[idx].g += g * weight
			bins[idx].b += bl * weight
		}
	}

	best1, best2 := -1, -1
	for i := 0; i < buckets; i++ {
		if bins[i].weight <= 0 {
			continue
		}
		if best1 < 0 || bins[i].weight > bins[best1].weight {
			best1 = i
		}
	}
	if best1 < 0 {
		// Monochrome/neutral artwork: derive a refined tinted pair from average luminance.
		if totalW <= 0 {
			return DefaultAmbientPalette
		}
		ar := totalR / totalW
		ag := totalG / totalW
		ab := totalB / totalW
		p1 := clampAmbientRGB(ar*0.85+0.12, ag*0.85+0.10, ab*0.85+0.16)
		p2 := clampAmbientRGB(ar*0.45+0.08, ag*0.45+0.08, ab*0.45+0.18)
		return AmbientPalette{p1, p2}
	}

	// Pick secondary bucket at least 2 hue steps away when available.
	for i := 0; i < buckets; i++ {
		if i == best1 || bins[i].weight <= 0 {
			continue
		}
		dist := i - best1
		if dist < 0 {
			dist = -dist
		}
		if dist > buckets/2 {
			dist = buckets - dist
		}
		if dist < 2 {
			continue
		}
		if best2 < 0 || bins[i].weight > bins[best2].weight {
			best2 = i
		}
	}

	c1 := binToRGB(bins[best1].r/bins[best1].weight, bins[best1].g/bins[best1].weight, bins[best1].b/bins[best1].weight)
	var c2 [3]uint8
	if best2 >= 0 {
		c2 = binToRGB(bins[best2].r/bins[best2].weight, bins[best2].g/bins[best2].weight, bins[best2].b/bins[best2].weight)
	} else {
		// Shift primary darker & slightly cooler for smooth atmospheric gradient.
		c2 = clampAmbientRGB(float64(c1[0])/255.0*0.58, float64(c1[1])/255.0*0.50, math.Min(1, float64(c1[2])/255.0*0.72+0.10))
	}
	return AmbientPalette{c1, c2}
}

func binToRGB(r, g, b float64) [3]uint8 {
	return clampAmbientRGB(r, g, b)
}

func clampAmbientRGB(r, g, b float64) [3]uint8 {
	toByte := func(v float64) uint8 {
		if v < 0.08 {
			v = 0.08
		}
		if v > 0.92 {
			v = 0.92
		}
		return uint8(math.Round(v * 255))
	}
	return [3]uint8{toByte(r), toByte(g), toByte(b)}
}

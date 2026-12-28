//go:build !xmusic_remote

package nativeapp

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"xmusic/internal/app"
	"xmusic/internal/audioplayer"
	"xmusic/internal/domain"
	"xmusic/internal/ext"
	"xmusic/internal/importer"
	"xmusic/internal/library"
	"xmusic/internal/repo"
	"xmusic/internal/source"
)

const (
	nowPlayingCommands = mygo.MediaPlay | mygo.MediaPause | mygo.MediaStop |
		mygo.MediaNext | mygo.MediaPrevious | mygo.MediaSeek

	trayItemToggleMain = "toggle-main"
	trayItemNowPlaying = "now-playing"
	trayItemPlayPause  = "play-pause"
	trayItemPrev       = "prev"
	trayItemNext       = "next"
	trayItemLyrics     = "lyrics"
	trayItemLyricsLock = "lyrics-lock"
	trayItemMini       = "mini"
	trayItemStrip      = "strip"
	trayItemQuit       = "quit"

	lyricTickInterval = 16 * time.Millisecond // ~60fps smooth karaoke sweep & level meter
)

// Controller is the single in-process reactive core powering the native GPU Main Window,
// Desktop Lyrics overlay, and Mini Player without any WebView or IPC serialization.
type Controller struct {
	rt      *app.Runtime
	engine  audioplayer.Backend
	covers  *CoverCache
	userID       string
	dataDir      string
	bootstrapDir string

	// Reactive UI Signals — read inside mygo/ui views & components.
	ActiveTab       *ui.Signal[NavTab]
	NowPlayingOpen  *ui.Signal[bool]
	QueueDrawerOpen *ui.Signal[bool]
	Toast           *ui.Signal[ToastMessage]
	CoverTick       *ui.Signal[int64]

	CurrentTrack      *ui.Signal[TrackRef]
	IsPlaying         *ui.Signal[bool]
	IsPaused          *ui.Signal[bool]
	IsBuffering       *ui.Signal[bool]
	PositionMS        *ui.Signal[int64]
	DurationMS        *ui.Signal[int64]
	Volume            *ui.Signal[float64]
	Muted             *ui.Signal[bool]
	PlayMode          *ui.Signal[PlayMode]
	Autoplay          *ui.Signal[bool]
	ReplayGainEnabled *ui.Signal[bool]
	PlaybackError     *ui.Signal[string]
	FFmpegAvailable   *ui.Signal[bool]

	AmbientColors *ui.Signal[AmbientPalette]
	AudioLevels   *ui.Signal[AudioLevels]

	LyricLines        *ui.Signal[[]LyricLine]
	LyricOffsetMS     *ui.Signal[int]
	ActiveLineIdx     *ui.Signal[int]
	LineProgress      *ui.Signal[float64]
	LyricsLoading     *ui.Signal[bool]
	LyricsError       *ui.Signal[string]
	CurrentLyricText  *ui.Memo[string]
	CurrentLyricTrans *ui.Memo[string]
	NextLyricText     *ui.Memo[string]

	Queue      *ui.Signal[[]TrackRef]
	QueueIndex *ui.Signal[int]

	RoamMode        *ui.Signal[RoamMode]
	DailyTracks     *ui.Signal[[]TrackRef]
	RoamTracks      *ui.Signal[[]TrackRef]
	DiscoverLoading *ui.Signal[bool]

	Charts          *ui.Signal[[]domain.PlatformChart]
	SelectedChartID *ui.Signal[string]
	ChartItems      *ui.Signal[[]domain.PlatformChartItem]
	ChartsLoading   *ui.Signal[bool]

	LibraryTracks  *ui.Signal[[]TrackRef]
	LibraryTotal   *ui.Signal[int]
	LibraryFacets  *ui.Signal[*domain.LibraryFacets]
	LibraryFilter  *ui.Signal[LibraryFilterState]
	LibraryLoading *ui.Signal[bool]

	Playlists          *ui.Signal[[]domain.Playlist]
	PlaylistFilter     *ui.Signal[PlaylistFilter]
	SelectedPlaylistID *ui.Signal[string]
	PlaylistTracks     *ui.Signal[[]TrackRef]
	PlaylistsLoading   *ui.Signal[bool]

	SearchSources *ui.Signal[[]SearchSourceOption]
	SearchSource  *ui.Signal[string]
	SearchQuery   *ui.Signal[string]
	SearchResults *ui.Signal[[]SearchResultItem]
	SearchHasMore *ui.Signal[bool]
	SearchLoading *ui.Signal[bool]
	SearchError   *ui.Signal[string]

	LyricsVisible   *ui.Signal[bool]
	LyricsLocked    *ui.Signal[bool]
	LyricsPrefs     *ui.Signal[LyricsPrefs]
	WindowMode      *ui.Signal[WindowMode]
	MiniVisible     *ui.Signal[bool]
	StripVisible    *ui.Signal[bool]
	MiniExpanded    *ui.Signal[bool]
	MiniAlwaysOnTop *ui.Signal[bool]

	BiliStatus       *ui.Signal[BiliStatusSummary]
	SyncStatus       *ui.Signal[CatalogSyncSummary]
	ChartsRefreshing *ui.Signal[bool]

	// Internal state guarded by mu.
	mu             sync.Mutex
	prefs          NativePrefs
	hooks          OverlayHooks
	uiCtx          *ui.Context
	postFn         func(func())
	mainWin        *mygo.Window
	queue          []TrackRef
	queueIdx       int
	currentTrack   TrackRef
	lyricLines     []LyricLine
	lyricOffsetMS  int
	playStartAt    time.Time
	playStartPosMS int64
	searchPage     int
	searchSeq      uint64
	playGen        atomic.Uint64
	toastSeq       atomic.Int64
	coverTickSeq   atomic.Int64
	closed         bool
	prefsWG        sync.WaitGroup

	// 60fps ticker lifecycle (runs ONLY while playing in foreground).
	tickMu       sync.Mutex
	tickCancel   context.CancelFunc
	tickOn       bool
	inBackground atomic.Bool

	// Play-mode / volume / tray / OS media sync.
	tray           *mygo.Tray
	trayMenu       *mygo.Menu
	cleanupHooks   []func()
	shortcutsInit  bool
	thumbReady     bool
	lastThumbPlay  bool
	lastTrayLabel  string
	lastTrayPlay   bool
	lastTrayInit   bool
	lastNPTrackKey string
	lastNPActive   bool
	lastNPPlay     bool
	lastNPPosMS    int64
	lastNPTime     time.Time

	ctx    context.Context
	cancel context.CancelFunc
	rng    *rand.Rand
}

// New creates a Controller wired directly to the embedded XMusic app.Runtime.
// Call AttachUI once the main window view mounts, then optionally SetOverlayHooks,
// InitTray, and InitMediaAndShortcuts.
func New(rt *app.Runtime, ffmpegPath string) *Controller {
	ctx, cancel := context.WithCancel(context.Background())

	dataDir := ""
	origin := ""
	var localCoverRead func(string) ([]byte, string, bool)
	if rt != nil {
		dataDir = rt.UserDataDir
		if dataDir == "" {
			dataDir = rt.DataDir
		}
		origin = rt.Origin
		if rt.CoverScraper != nil {
			localCoverRead = rt.CoverScraper.ReadCachedCover
		}
	}

	prefs := LoadNativePrefs(dataDir)

	c := &Controller{
		rt:      rt,
		userID:  repo.DefaultUserID,
		dataDir: dataDir,
		prefs:   prefs,
		ctx:     ctx,
		cancel:  cancel,
		rng:     rand.New(rand.NewSource(time.Now().UnixNano())),

		ActiveTab:       ui.NewSignal(prefs.LastTab),
		NowPlayingOpen:  ui.NewSignal(false),
		QueueDrawerOpen: ui.NewSignal(false),
		Toast:           ui.NewSignal(ToastMessage{}),
		CoverTick:       ui.NewSignal(int64(0)),

		CurrentTrack:      ui.NewSignal(TrackRef{}),
		IsPlaying:         ui.NewSignal(false),
		IsPaused:          ui.NewSignal(false),
		IsBuffering:       ui.NewSignal(false),
		PositionMS:        ui.NewSignal(int64(0)),
		DurationMS:        ui.NewSignal(int64(0)),
		Volume:            ui.NewSignal(prefs.Volume),
		Muted:             ui.NewSignal(prefs.Muted),
		PlayMode:          ui.NewSignal(prefs.PlayMode),
		Autoplay:          ui.NewSignal(prefs.Autoplay),
		ReplayGainEnabled: ui.NewSignal(prefs.ReplayGainEnabled),
		PlaybackError:     ui.NewSignal(""),
		FFmpegAvailable:   ui.NewSignal(false),

		AmbientColors: ui.NewSignal(DefaultAmbientPalette),
		AudioLevels:   ui.NewSignal(AudioLevels{}),

		LyricLines:    ui.NewSignalFunc([]LyricLine(nil), LyricLinesEqual),
		LyricOffsetMS: ui.NewSignal(0),
		ActiveLineIdx: ui.NewSignal(-1),
		LineProgress:  ui.NewSignal(0.0),
		LyricsLoading: ui.NewSignal(false),
		LyricsError:   ui.NewSignal(""),

		Queue:      ui.NewSignalFunc([]TrackRef(nil), TrackListEqual),
		QueueIndex: ui.NewSignal(-1),

		RoamMode:        ui.NewSignal(RoamDefault),
		DailyTracks:     ui.NewSignalFunc([]TrackRef(nil), TrackListEqual),
		RoamTracks:      ui.NewSignalFunc([]TrackRef(nil), TrackListEqual),
		DiscoverLoading: ui.NewSignal(false),

		Charts:          ui.NewSignalFunc([]domain.PlatformChart(nil), nil),
		SelectedChartID: ui.NewSignal(""),
		ChartItems:      ui.NewSignalFunc([]domain.PlatformChartItem(nil), nil),
		ChartsLoading:   ui.NewSignal(false),

		LibraryTracks:  ui.NewSignalFunc([]TrackRef(nil), TrackListEqual),
		LibraryTotal:   ui.NewSignal(0),
		LibraryFacets:  ui.NewSignalFunc((*domain.LibraryFacets)(nil), nil),
		LibraryFilter:  ui.NewSignal(LibraryFilterState{Scope: ScopeAll, Sort: "recent"}),
		LibraryLoading: ui.NewSignal(false),

		Playlists:          ui.NewSignalFunc([]domain.Playlist(nil), nil),
		PlaylistFilter:     ui.NewSignal(PlaylistAll),
		SelectedPlaylistID: ui.NewSignal(""),
		PlaylistTracks:     ui.NewSignalFunc([]TrackRef(nil), TrackListEqual),
		PlaylistsLoading:   ui.NewSignal(false),

		SearchSources: ui.NewSignalFunc([]SearchSourceOption(nil), nil),
		SearchSource:  ui.NewSignal("local"),
		SearchQuery:   ui.NewSignal(""),
		SearchResults: ui.NewSignalFunc([]SearchResultItem(nil), SearchResultsEqual),
		SearchHasMore: ui.NewSignal(false),
		SearchLoading: ui.NewSignal(false),
		SearchError:   ui.NewSignal(""),

		LyricsVisible:   ui.NewSignal(false),
		LyricsLocked:    ui.NewSignal(prefs.LyricsLocked),
		LyricsPrefs:     ui.NewSignal(prefs.LyricsPrefs),
		WindowMode:      ui.NewSignal(WindowModeMain),
		MiniVisible:     ui.NewSignal(false),
		StripVisible:    ui.NewSignal(false),
		MiniExpanded:    ui.NewSignal(prefs.MiniExpanded),
		MiniAlwaysOnTop: ui.NewSignal(prefs.MiniAlwaysOnTop),

		BiliStatus:       ui.NewSignal(BiliStatusSummary{}),
		SyncStatus:       ui.NewSignal(CatalogSyncSummary{SyncEnabled: true, IntervalHours: 2, CachePolicy: "cache_on_play", CacheMaxL2MB: 20480}),
		ChartsRefreshing: ui.NewSignal(false),
		queueIdx:         -1,
	}

	c.CurrentLyricText = ui.NewMemo(func() string {
		idx := c.ActiveLineIdx.Get()
		lines := c.LyricLines.Get()
		if idx >= 0 && idx < len(lines) {
			return lines[idx].Text
		}
		tr := c.CurrentTrack.Get()
		if tr.Title != "" && len(lines) == 0 {
			return tr.Title
		}
		return ""
	})
	c.CurrentLyricTrans = ui.NewMemo(func() string {
		idx := c.ActiveLineIdx.Get()
		lines := c.LyricLines.Get()
		if idx >= 0 && idx < len(lines) {
			return lines[idx].Trans
		}
		return ""
	})
	c.NextLyricText = ui.NewMemo(func() string {
		idx := c.ActiveLineIdx.Get()
		lines := c.LyricLines.Get()
		next := idx + 1
		if next >= 0 && next < len(lines) {
			return lines[next].Text
		}
		return ""
	})

	c.covers = NewCoverCache(origin, localCoverRead, func(url string, entry *CoverEntry) {
		c.onCoverReady(url, entry)
	})

	c.engine = audioplayer.NewDefault(ffmpegPath, audioplayer.Callbacks{
		OnEnded: func(trackID string) {
			c.handleEngineEnded(trackID)
		},
		OnError: func(trackID string, err error) {
			c.handleEngineError(trackID, err)
		},
		OnBuffering: func(trackID string, buffering bool) {
			c.postUI(func() {
				if c.currentTrack.ID == trackID {
					c.IsBuffering.Set(buffering)
				}
			})
		},
	})
	c.engine.SetVolume(prefs.Volume)
	c.engine.SetMuted(prefs.Muted)
	c.engine.SetReplayGainEnabled(prefs.ReplayGainEnabled)
	c.FFmpegAvailable.Set(c.engine.FFmpegAvailable())
	if rt != nil && rt.CacheMgr != nil && (prefs.CachePolicy != "" || prefs.CacheMaxL2MB > 0) {
		rt.CacheMgr.UpdateSettings(prefs.CachePolicy, prefs.CacheMaxL2MB)
	}

	c.refreshSearchSources()
	c.RefreshBiliStatus()
	c.RefreshSyncStatus()
	return c
}

// Runtime returns the underlying embedded XMusic backend runtime.
// SetAudioBackend replaces the active playback backend (for mobile ExoPlayer/AVPlayer hosts or tests).
func (c *Controller) SetAudioBackend(b audioplayer.Backend) {
	if b == nil {
		return
	}
	c.mu.Lock()
	old := c.engine
	c.engine = b
	c.mu.Unlock()
	if old != nil && old != b {
		old.Close()
	}
	c.FFmpegAvailable.Set(b.FFmpegAvailable())
}

func (c *Controller) Runtime() *app.Runtime { return c.rt }

// DisplayDataDir returns a human-readable data directory or remote server label for Settings UI.
func (c *Controller) DisplayDataDir() string {
	if c.rt != nil {
		if c.rt.UserDataDir != "" {
			return c.rt.UserDataDir
		}
		if c.rt.DataDir != "" {
			return c.rt.DataDir
		}
	}
	return c.dataDir
}

// SetBootstrapDir records the OS default user config dir holding data-dir.json.
func (c *Controller) SetBootstrapDir(dir string) {
	c.mu.Lock()
	c.bootstrapDir = dir
	c.mu.Unlock()
}

// ChangeDataDir validates and saves a new data directory pointer for the next launch.
func (c *Controller) ChangeDataDir(newDir string) error {
	c.mu.Lock()
	boot := c.bootstrapDir
	c.mu.Unlock()
	if boot == "" {
		boot = c.dataDir
	}
	if err := SaveDataDirConfig(boot, newDir); err != nil {
		c.showToast(err.Error(), true)
		return err
	}
	c.showToast("已更改数据目录，重启 XMusic 后生效", false)
	return nil
}

// MainWindow returns the attached main *mygo.Window (may be nil in headless tests).
func (c *Controller) MainWindow() *mygo.Window {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.mainWin
}

// Covers returns the bounded LRU CoverCache for async *ui.Bitmap loading.
func (c *Controller) Covers() *CoverCache { return c.covers }

// AttachUI binds the primary mygo/ui Context so background goroutines marshal Signal writes
// safely onto the OS UI main thread.
func (c *Controller) AttachUI(ctx *ui.Context) {
	c.mu.Lock()
	c.uiCtx = ctx
	c.mu.Unlock()
}

// SetPostFunc overrides UI-thread marshaling (useful in headless tests).
func (c *Controller) SetPostFunc(fn func(func())) {
	c.mu.Lock()
	c.postFn = fn
	c.mu.Unlock()
}

// AttachMainWindow registers the main *mygo.Window for Windows taskbar thumbbar integration.
func (c *Controller) AttachMainWindow(win *mygo.Window) {
	c.mu.Lock()
	c.mainWin = win
	c.mu.Unlock()
}

// SetOverlayHooks wires lazy-create / destroy callbacks for Desktop Lyrics and Mini Player windows.
func (c *Controller) SetOverlayHooks(hooks OverlayHooks) {
	c.mu.Lock()
	c.hooks = hooks
	c.mu.Unlock()
}

// Bootstrap loads initial Discover, Charts, Library, and Playlists data asynchronously.
func (c *Controller) Bootstrap() {
	c.RefreshDiscover(false)
	c.RefreshCharts()
	c.RefreshLibrary()
	c.RefreshPlaylists()
	c.RefreshBiliStatus()
	c.RefreshSyncStatus()
	c.refreshSearchSources()
}

func (c *Controller) postUI(fn func()) {
	if fn == nil {
		return
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	postFn := c.postFn
	ctx := c.uiCtx
	c.mu.Unlock()

	if postFn != nil {
		postFn(fn)
		return
	}
	if ctx != nil {
		ctx.Post(fn)
		return
	}
	fn()
}

func (c *Controller) showToast(text string, isError bool) {
	id := c.toastSeq.Add(1)
	c.postUI(func() {
		c.Toast.Set(ToastMessage{ID: id, Text: text, IsError: isError})
	})
	go func() {
		timer := time.NewTimer(3500 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-c.ctx.Done():
			return
		case <-timer.C:
			c.postUI(func() {
				if c.Toast.Peek().ID == id {
					c.Toast.Set(ToastMessage{})
				}
			})
		}
	}()
}

// SetTab switches the active top-level view and persists it.
func (c *Controller) SetTab(tab NavTab) {
	c.postUI(func() {
		c.ActiveTab.Set(tab)
	})
	c.mu.Lock()
	c.prefs.LastTab = tab
	prefs := c.prefs
	c.mu.Unlock()
	c.savePrefsAsync(prefs)
}

// SetNowPlayingOpen toggles the full-screen immersive Now Playing sheet.
func (c *Controller) SetNowPlayingOpen(open bool) {
	c.postUI(func() {
		c.NowPlayingOpen.Set(open)
	})
}

// SetQueueDrawerOpen toggles the queue drawer.
func (c *Controller) SetQueueDrawerOpen(open bool) {
	c.postUI(func() {
		c.QueueDrawerOpen.Set(open)
	})
}

// --- Cover & Ambient Palette ---

func (c *Controller) onCoverReady(rawURL string, entry *CoverEntry) {
	tick := c.coverTickSeq.Add(1)
	c.postUI(func() {
		c.CoverTick.Set(tick)
		if c.currentTrack.CoverURL == rawURL && entry != nil {
			c.AmbientColors.Set(entry.Palette)
			c.syncNowPlaying()
		}
	})
}

// CoverBitmap returns a cached *ui.Bitmap for rawURL or starts an async fetch on miss.
func (c *Controller) CoverBitmap(rawURL string) *ui.Bitmap {
	if c.covers == nil {
		return nil
	}
	return c.covers.Get(rawURL)
}

// --- Queue & Playback ---

// PlayQueue sets the playback queue and starts playing the track at index.
func (c *Controller) PlayQueue(tracks []TrackRef, index int) {
	if len(tracks) == 0 {
		return
	}
	if index < 0 || index >= len(tracks) {
		index = 0
	}
	cp := make([]TrackRef, len(tracks))
	copy(cp, tracks)
	c.mu.Lock()
	c.queue = cp
	c.queueIdx = index
	c.mu.Unlock()
	c.postUI(func() {
		c.Queue.Set(cp)
		c.QueueIndex.Set(index)
	})
	c.startTrack(cp[index])
}

// PlayTrack plays a single track immediately (selecting it if already in the queue, else replacing queue).
func (c *Controller) PlayTrack(tr TrackRef) {
	c.mu.Lock()
	found := -1
	for i := range c.queue {
		if c.queue[i].ID == tr.ID {
			found = i
			break
		}
	}
	if found >= 0 {
		c.queueIdx = found
		c.mu.Unlock()
		c.postUI(func() { c.QueueIndex.Set(found) })
		c.startTrack(tr)
		return
	}
	c.mu.Unlock()
	c.PlayQueue([]TrackRef{tr}, 0)
}

// PlayQueueIndex switches playback to an existing queue entry.
func (c *Controller) PlayQueueIndex(index int) {
	c.mu.Lock()
	if index < 0 || index >= len(c.queue) {
		c.mu.Unlock()
		return
	}
	c.queueIdx = index
	tr := c.queue[index]
	c.mu.Unlock()
	c.postUI(func() { c.QueueIndex.Set(index) })
	c.startTrack(tr)
}

// RemoveFromQueue removes the entry at index from the queue.
func (c *Controller) RemoveFromQueue(index int) {
	c.mu.Lock()
	if index < 0 || index >= len(c.queue) {
		c.mu.Unlock()
		return
	}
	c.queue = append(c.queue[:index], c.queue[index+1:]...)
	if c.queueIdx == index {
		if c.queueIdx >= len(c.queue) {
			c.queueIdx = len(c.queue) - 1
		}
	} else if index < c.queueIdx {
		c.queueIdx--
	}
	cp := make([]TrackRef, len(c.queue))
	copy(cp, c.queue)
	idx := c.queueIdx
	c.mu.Unlock()
	c.postUI(func() {
		c.Queue.Set(cp)
		c.QueueIndex.Set(idx)
	})
}

// ClearQueue empties the queue and stops playback.
func (c *Controller) ClearQueue() {
	c.mu.Lock()
	c.queue = nil
	c.queueIdx = -1
	c.mu.Unlock()
	c.Stop()
	c.postUI(func() {
		c.Queue.Set(nil)
		c.QueueIndex.Set(-1)
	})
}

func (c *Controller) startTrack(tr TrackRef) {
	gen := c.playGen.Add(1)
	c.recordCurrentPlayEvent("switch")

	// Pre-populate ambient palette if cover is cached; otherwise kick off async fetch.
	palette := DefaultAmbientPalette
	if tr.CoverURL != "" && c.covers != nil {
		if entry := c.covers.GetEntry(tr.CoverURL); entry != nil {
			palette = entry.Palette
		}
	}

	c.mu.Lock()
	c.currentTrack = tr
	c.lyricLines = nil
	c.lyricOffsetMS = 0
	c.playStartAt = time.Now()
	c.playStartPosMS = 0
	c.mu.Unlock()

	c.postUI(func() {
		c.CurrentTrack.Set(tr)
		c.DurationMS.Set(tr.DurationMS)
		c.PositionMS.Set(0)
		c.ActiveLineIdx.Set(-1)
		c.LineProgress.Set(0)
		c.LyricLines.Set(nil)
		c.LyricOffsetMS.Set(0)
		c.LyricsError.Set("")
		c.PlaybackError.Set("")
		c.IsBuffering.Set(true)
		c.AmbientColors.Set(palette)
	})

	go c.resolveAndPlay(gen, tr)
}

func (c *Controller) resolveAndPlay(gen uint64, tr TrackRef) {
	if c.rt == nil {
		c.postUI(func() {
			if c.playGen.Load() == gen {
				c.IsBuffering.Set(false)
				c.PlaybackError.Set("后端运行时未就绪")
			}
		})
		return
	}

	var tv *domain.TrackView
	var err error

	if repo.IsCatalogID(tr.ID) && c.rt.CatalogSvc != nil {
		tv, err = c.rt.CatalogSvc.EnsureMaterialized(c.ctx, tr.ID)
	} else if c.rt.Store != nil {
		tv, err = c.rt.Store.GetTrackForUser(c.ctx, c.userID, tr.ID)
	}
	if c.playGen.Load() != gen {
		return
	}
	if err != nil || tv == nil {
		msg := "无法加载曲目"
		if err != nil {
			msg = err.Error()
		}
		c.postUI(func() {
			if c.playGen.Load() == gen {
				c.IsBuffering.Set(false)
				c.IsPlaying.Set(false)
				c.PlaybackError.Set(msg)
			}
		})
		c.showToast(msg, true)
		return
	}

	// Build audioplayer.PlaySource: direct file path on cache hit, loopback proxy on online miss.
	src := audioplayer.PlaySource{
		TrackID:    tv.ID,
		TruePeakDB: tv.TruePeakDB,
	}
	if tv.ReplayGainDB != nil {
		src.ReplayGainDB = *tv.ReplayGainDB
	}

	var asset *domain.MediaAsset
	if tv.AssetID != "" && c.rt.Store != nil {
		asset, _ = c.rt.Store.GetMediaAsset(c.ctx, tv.AssetID)
	}

	switch {
	case fileExists(tv.SliceCachePath):
		src.FilePath = tv.SliceCachePath
	case asset != nil && fileExists(asset.CachePath):
		src.FilePath = asset.CachePath
		if tv.IsVirtualSlice {
			src.StartMS = tv.StartMS
			src.EndMS = tv.EndMS
		}
	default:
		src.StreamURL = strings.TrimRight(c.rt.Origin, "/") + "/api/v1/stream/" + tv.ID + "?live=1"
		if tv.IsVirtualSlice {
			src.StartMS = tv.StartMS
			src.EndMS = tv.EndMS
		}
	}

	// Enrich CurrentTrack with materialized TrackView details (real ID, cover, starred, duration).
	resolvedRef := TrackRefFromView(*tv)
	resolvedRef.Reason = tr.Reason

	c.mu.Lock()
	c.currentTrack = resolvedRef
	if c.queueIdx >= 0 && c.queueIdx < len(c.queue) && c.queue[c.queueIdx].ID == tr.ID {
		c.queue[c.queueIdx] = resolvedRef
	}
	c.playStartAt = time.Now()
	c.playStartPosMS = 0
	c.mu.Unlock()

	if resolvedRef.CoverURL != "" && c.covers != nil {
		c.covers.GetEntry(resolvedRef.CoverURL)
	}

	c.postUI(func() {
		if c.playGen.Load() != gen {
			return
		}
		c.CurrentTrack.Set(resolvedRef)
		if resolvedRef.DurationMS > 0 {
			c.DurationMS.Set(resolvedRef.DurationMS)
		}
	})

	if err := c.engine.Play(src); err != nil {
		if c.playGen.Load() != gen {
			return
		}
		msg := err.Error()
		c.postUI(func() {
			c.IsBuffering.Set(false)
			c.IsPlaying.Set(false)
			c.IsPaused.Set(false)
			c.PlaybackError.Set(msg)
		})
		c.showToast("播放失败: "+msg, true)
		return
	}

	if c.playGen.Load() != gen {
		return
	}

	c.postUI(func() {
		c.IsPlaying.Set(true)
		c.IsPaused.Set(false)
		c.IsBuffering.Set(false)
		c.PlaybackError.Set("")
		c.syncMediaChrome()
	})
	c.startTicker()

	// Kick off lyrics fetch + prefetch next 2 tracks in queue.
	go c.loadLyricsForTrack(gen, tv, false)
	go c.prefetchUpcoming()
}

func (c *Controller) prefetchUpcoming() {
	if c.rt == nil || c.rt.StreamH == nil {
		return
	}
	c.mu.Lock()
	ids := make([]string, 0, 2)
	for off := 1; off <= 2; off++ {
		idx := c.queueIdx + off
		if idx >= 0 && idx < len(c.queue) {
			ids = append(ids, c.queue[idx].ID)
		}
	}
	c.mu.Unlock()
	if len(ids) > 0 {
		c.rt.StreamH.PrefetchTracks(c.ctx, ids)
	}
}

// TogglePlay pauses if playing, resumes if paused, or starts the current/first queued track.
func (c *Controller) TogglePlay() {
	if c.engine.IsPlaying() {
		c.Pause()
		return
	}
	if c.engine.IsPaused() {
		c.Resume()
		return
	}
	c.mu.Lock()
	var tr TrackRef
	if c.currentTrack.ID != "" {
		tr = c.currentTrack
	} else if len(c.queue) > 0 {
		idx := c.queueIdx
		if idx < 0 || idx >= len(c.queue) {
			idx = 0
		}
		tr = c.queue[idx]
		c.queueIdx = idx
	}
	c.mu.Unlock()
	if tr.ID != "" {
		c.startTrack(tr)
	}
}

// Pause pauses active playback and stops the 60fps lyric ticker immediately (0% idle CPU).
func (c *Controller) Pause() {
	c.engine.Pause()
	c.stopTicker()
	pos := c.engine.PositionMS()
	c.postUI(func() {
		c.IsPlaying.Set(false)
		c.IsPaused.Set(true)
		c.PositionMS.Set(pos)
		c.AudioLevels.Set(AudioLevels{})
		c.syncMediaChrome()
	})
}

// Resume resumes paused playback and restarts the 60fps lyric ticker.
func (c *Controller) Resume() {
	c.engine.Resume()
	c.postUI(func() {
		c.IsPlaying.Set(true)
		c.IsPaused.Set(false)
		c.syncMediaChrome()
	})
	c.startTicker()
}

// Stop halts playback and resets progress & meters.
func (c *Controller) Stop() {
	c.playGen.Add(1)
	c.engine.Stop()
	c.stopTicker()
	c.postUI(func() {
		c.IsPlaying.Set(false)
		c.IsPaused.Set(false)
		c.IsBuffering.Set(false)
		c.PositionMS.Set(0)
		c.ActiveLineIdx.Set(-1)
		c.LineProgress.Set(0)
		c.AudioLevels.Set(AudioLevels{})
		c.syncMediaChrome()
	})
}

// Seek seeks playback to posMS and updates lyric position immediately.
func (c *Controller) Seek(posMS int64) {
	if posMS < 0 {
		posMS = 0
	}
	dur := c.DurationMS.Peek()
	if dur > 0 && posMS > dur {
		posMS = dur
	}
	if err := c.engine.Seek(posMS); err != nil {
		c.showToast("跳转失败: "+err.Error(), true)
		return
	}
	c.mu.Lock()
	lines := c.lyricLines
	off := c.lyricOffsetMS
	c.mu.Unlock()
	idx, prog := FindActiveLyric(lines, posMS, off, dur)
	c.postUI(func() {
		c.PositionMS.Set(posMS)
		c.ActiveLineIdx.Set(idx)
		c.LineProgress.Set(prog)
		c.syncNowPlaying()
	})
}

// Next advances to the next track according to PlayMode (or auto-roams if Autoplay is on).
func (c *Controller) Next() {
	c.advanceQueue(false)
}

// Prev moves to the previous track (or restarts if past 3 seconds).
func (c *Controller) Prev() {
	if c.engine.PositionMS() > 3000 {
		c.Seek(0)
		return
	}
	c.mu.Lock()
	n := len(c.queue)
	if n == 0 {
		c.mu.Unlock()
		return
	}
	prevIdx := c.queueIdx - 1
	if prevIdx < 0 {
		prevIdx = n - 1
	}
	c.queueIdx = prevIdx
	tr := c.queue[prevIdx]
	c.mu.Unlock()
	c.postUI(func() { c.QueueIndex.Set(prevIdx) })
	c.startTrack(tr)
}

func (c *Controller) advanceQueue(fromEnded bool) {
	c.mu.Lock()
	mode := c.prefs.PlayMode
	autoplay := c.prefs.Autoplay
	n := len(c.queue)
	idx := c.queueIdx
	var nextIdx int
	var tr TrackRef
	switch {
	case n == 0:
		c.mu.Unlock()
		if autoplay && c.rt != nil && c.rt.RecEng != nil {
			go c.autoplayNextRoam()
		}
		return
	case fromEnded && mode == PlayModeRepeat:
		nextIdx = idx
		if nextIdx < 0 || nextIdx >= n {
			nextIdx = 0
		}
	case mode == PlayModeShuffle && n > 1:
		nextIdx = c.rng.Intn(n)
		if nextIdx == idx {
			nextIdx = (nextIdx + 1) % n
		}
	default:
		nextIdx = idx + 1
		if nextIdx >= n {
			if fromEnded && autoplay && c.rt != nil && c.rt.RecEng != nil {
				c.mu.Unlock()
				go c.autoplayNextRoam()
				return
			}
			nextIdx = 0
		}
	}
	c.queueIdx = nextIdx
	tr = c.queue[nextIdx]
	c.mu.Unlock()
	c.postUI(func() { c.QueueIndex.Set(nextIdx) })
	c.startTrack(tr)
}

func (c *Controller) autoplayNextRoam() {
	if c.rt == nil || c.rt.RecEng == nil {
		return
	}
	res, err := c.rt.RecEng.Recommend(c.ctx, domain.RecommendRequest{
		Mode:   string(c.RoamMode.Peek()),
		UserID: c.userID,
		Limit:  10,
	})
	if err != nil || res == nil || len(res.Tracks) == 0 {
		return
	}
	tracks := make([]TrackRef, 0, len(res.Tracks))
	for _, rt := range res.Tracks {
		ref := TrackRefFromView(rt.TrackView)
		ref.Reason = rt.Reason
		tracks = append(tracks, ref)
	}
	c.PlayQueue(tracks, 0)
}

func (c *Controller) handleEngineEnded(trackID string) {
	c.mu.Lock()
	cur := c.currentTrack.ID
	c.mu.Unlock()
	if cur == "" || (trackID != "" && cur != trackID) {
		return
	}
	c.stopTicker()
	c.recordCurrentPlayEvent("completed")
	c.advanceQueue(true)
}

func (c *Controller) handleEngineError(trackID string, err error) {
	c.mu.Lock()
	cur := c.currentTrack.ID
	c.mu.Unlock()
	if cur != "" && trackID != "" && cur != trackID {
		return
	}
	c.stopTicker()
	msg := "音频播放出错"
	if err != nil {
		msg = err.Error()
	}
	c.postUI(func() {
		c.IsPlaying.Set(false)
		c.IsPaused.Set(false)
		c.IsBuffering.Set(false)
		c.PlaybackError.Set(msg)
		c.AudioLevels.Set(AudioLevels{})
		c.syncMediaChrome()
	})
	c.showToast(msg, true)
}

func (c *Controller) recordCurrentPlayEvent(reason string) {
	if c.rt == nil || c.rt.Store == nil {
		return
	}
	c.mu.Lock()
	tr := c.currentTrack
	started := c.playStartAt
	c.mu.Unlock()
	if tr.ID == "" || repo.IsCatalogID(tr.ID) || started.IsZero() {
		return
	}
	playedMS := time.Since(started).Milliseconds()
	if playedMS < 2000 {
		return
	}
	ratio := 0.0
	if tr.DurationMS > 0 {
		ratio = float64(playedMS) / float64(tr.DurationMS)
		if ratio > 1 {
			ratio = 1
		}
	}
	now := time.Now()
	endReason := reason
	if reason == "switch" {
		if ratio < 0.25 {
			endReason = "early_skip"
		} else if ratio < 0.85 {
			endReason = "mid_skip"
		} else {
			endReason = "completed"
		}
	}
	go func() {
		_ = c.rt.Store.RecordPlayEvent(c.ctx, &domain.PlayEvent{
			UserID:          c.userID,
			TrackID:         tr.ID,
			StartedAt:       started.UnixMilli(),
			PlayedMS:        playedMS,
			CompletionRatio: ratio,
			EndReason:       endReason,
			ModeContext:     string(c.RoamMode.Peek()),
			HourOfDay:       now.Hour(),
			Weekday:         int(now.Weekday()),
			ClientType:      "native-desktop",
		})
	}()
}

// --- Volume / Mode / ReplayGain ---

func (c *Controller) SetVolume(v float64) {
	if v < 0 {
		v = 0
	} else if v > 1 {
		v = 1
	}
	c.engine.SetVolume(v)
	c.mu.Lock()
	c.prefs.Volume = v
	prefs := c.prefs
	c.mu.Unlock()
	c.postUI(func() { c.Volume.Set(v) })
	c.savePrefsAsync(prefs)
}

func (c *Controller) ToggleMute() {
	next := !c.Muted.Peek()
	c.engine.SetMuted(next)
	c.mu.Lock()
	c.prefs.Muted = next
	prefs := c.prefs
	c.mu.Unlock()
	c.postUI(func() { c.Muted.Set(next) })
	c.savePrefsAsync(prefs)
}

func (c *Controller) CyclePlayMode() {
	var next PlayMode
	switch c.PlayMode.Peek() {
	case PlayModeSequence:
		next = PlayModeShuffle
	case PlayModeShuffle:
		next = PlayModeRepeat
	default:
		next = PlayModeSequence
	}
	c.SetPlayMode(next)
}

func (c *Controller) SetPlayMode(mode PlayMode) {
	c.mu.Lock()
	c.prefs.PlayMode = mode
	prefs := c.prefs
	c.mu.Unlock()
	c.postUI(func() { c.PlayMode.Set(mode) })
	c.savePrefsAsync(prefs)
}

func (c *Controller) SetAutoplay(on bool) {
	c.mu.Lock()
	c.prefs.Autoplay = on
	prefs := c.prefs
	c.mu.Unlock()
	c.postUI(func() { c.Autoplay.Set(on) })
	c.savePrefsAsync(prefs)
}

func (c *Controller) SetReplayGainEnabled(on bool) {
	c.engine.SetReplayGainEnabled(on)
	c.mu.Lock()
	c.prefs.ReplayGainEnabled = on
	prefs := c.prefs
	c.mu.Unlock()
	c.postUI(func() { c.ReplayGainEnabled.Set(on) })
	c.savePrefsAsync(prefs)
}

// --- 60fps Lyric Clock & Audio Levels ---

// SetBackground pauses the 33ms lyric/meter UI ticker while the app is backgrounded or screen-off,
// eliminating unnecessary wakeups on mobile. When returning to foreground, playback state syncs immediately.
func (c *Controller) SetBackground(bg bool) {
	c.inBackground.Store(bg)
	if setter, ok := c.engine.(interface{ SetBackground(bool) }); ok {
		setter.SetBackground(bg)
	}
	if bg {
		c.stopTicker()
		return
	}
	if c.engine != nil && c.engine.IsPlaying() {
		pos := c.engine.PositionMS()
		c.mu.Lock()
		lines := c.lyricLines
		off := c.lyricOffsetMS
		dur := c.currentTrack.DurationMS
		c.mu.Unlock()
		idx, prog := FindActiveLyric(lines, pos, off, dur)
		c.postUI(func() {
			c.PositionMS.Set(pos)
			c.ActiveLineIdx.Set(idx)
			c.LineProgress.Set(prog)
		})
		c.startTicker()
	}
}

func (c *Controller) startTicker() {
	if c.inBackground.Load() {
		return
	}
	c.tickMu.Lock()
	if c.tickOn {
		c.tickMu.Unlock()
		return
	}
	tctx, cancel := context.WithCancel(c.ctx)
	c.tickCancel = cancel
	c.tickOn = true
	c.tickMu.Unlock()

	go func() {
		ticker := time.NewTicker(lyricTickInterval)
		defer ticker.Stop()
		for {
			select {
			case <-tctx.Done():
				return
			case <-ticker.C:
				if !c.engine.IsPlaying() {
					continue
				}
				if !c.anyWindowVisible() {
					continue
				}
				pos := c.engine.PositionMS()
				lv := c.engine.Levels()
				c.mu.Lock()
				lines := c.lyricLines
				off := c.lyricOffsetMS
				dur := c.currentTrack.DurationMS
				c.mu.Unlock()
				idx, prog := FindActiveLyric(lines, pos, off, dur)
				c.postUI(func() {
					c.PositionMS.Set(pos)
					c.ActiveLineIdx.Set(idx)
					c.LineProgress.Set(prog)
					c.AudioLevels.Set(AudioLevels{
						RMS:  lv.RMS,
						Peak: lv.Peak,
						Bass: lv.Bass,
						Mid:  lv.Mid,
						High: lv.High,
					})
				})
			}
		}
	}()
}

func (c *Controller) stopTicker() {
	c.tickMu.Lock()
	cancel := c.tickCancel
	c.tickCancel = nil
	c.tickOn = false
	c.tickMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (c *Controller) anyWindowVisible() bool {
	c.mu.Lock()
	h := c.hooks
	c.mu.Unlock()
	if c.LyricsVisible.Peek() || c.MiniVisible.Peek() || c.StripVisible.Peek() {
		return true
	}
	if h.IsMainVisible != nil {
		return h.IsMainVisible()
	}
	return true
}

// --- Lyrics ---

func (c *Controller) loadLyricsForTrack(gen uint64, tv *domain.TrackView, force bool) {
	if c.rt == nil || c.rt.LyricsSvc == nil || tv == nil {
		return
	}
	c.postUI(func() {
		if c.playGen.Load() == gen {
			c.LyricsLoading.Set(true)
			c.LyricsError.Set("")
		}
	})
	rec, err := c.rt.LyricsSvc.GetOrFetch(c.ctx, tv, force)
	if c.playGen.Load() != gen {
		return
	}
	if err != nil {
		c.postUI(func() {
			c.LyricsLoading.Set(false)
			c.LyricsError.Set(err.Error())
		})
		return
	}
	if rec == nil {
		c.postUI(func() { c.LyricsLoading.Set(false) })
		return
	}
	lines, parsedOffset := ParseLRC(rec.Content, rec.Translation, rec.Romaji)
	offset := rec.OffsetMS
	if offset == 0 && parsedOffset != 0 {
		offset = parsedOffset
	}
	c.mu.Lock()
	c.lyricLines = lines
	c.lyricOffsetMS = offset
	dur := c.currentTrack.DurationMS
	c.mu.Unlock()
	pos := c.engine.PositionMS()
	idx, prog := FindActiveLyric(lines, pos, offset, dur)
	c.postUI(func() {
		c.LyricsLoading.Set(false)
		c.LyricLines.Set(lines)
		c.LyricOffsetMS.Set(offset)
		c.ActiveLineIdx.Set(idx)
		c.LineProgress.Set(prog)
	})
}

// RefetchLyrics forces a fresh lyric lookup for the current track.
func (c *Controller) RefetchLyrics() {
	c.mu.Lock()
	tr := c.currentTrack
	c.mu.Unlock()
	if tr.ID == "" || c.rt == nil || c.rt.Store == nil {
		return
	}
	gen := c.playGen.Load()
	go func() {
		tv, err := c.rt.Store.GetTrackForUser(c.ctx, c.userID, tr.ID)
		if err != nil || tv == nil {
			return
		}
		c.loadLyricsForTrack(gen, tv, true)
	}()
}

// AdjustLyricOffset shifts lyrics by deltaMS (e.g. +500 or -500 ms) and persists to SQLite.
func (c *Controller) AdjustLyricOffset(deltaMS int) {
	c.mu.Lock()
	tr := c.currentTrack
	next := c.lyricOffsetMS + deltaMS
	c.lyricOffsetMS = next
	lines := c.lyricLines
	c.mu.Unlock()
	if tr.ID == "" {
		return
	}
	pos := c.engine.PositionMS()
	idx, prog := FindActiveLyric(lines, pos, next, tr.DurationMS)
	c.postUI(func() {
		c.LyricOffsetMS.Set(next)
		c.ActiveLineIdx.Set(idx)
		c.LineProgress.Set(prog)
	})
	if c.rt != nil && c.rt.LyricsSvc != nil {
		go func() {
			_, _ = c.rt.LyricsSvc.UpdateOffset(c.ctx, tr.ID, next)
		}()
	}
}

// --- Track Actions ---

func (c *Controller) ToggleStar(trackID string) {
	if c.rt == nil || c.rt.Store == nil || strings.TrimSpace(trackID) == "" {
		return
	}
	go func() {
		var trID = trackID
		if repo.IsCatalogID(trackID) && c.rt.CatalogSvc != nil {
			if tv, err := c.rt.CatalogSvc.EnsureMaterialized(c.ctx, trackID); err == nil && tv != nil {
				trID = tv.ID
			}
		}
		st, _ := c.rt.Store.GetTrackState(c.ctx, c.userID, trID)
		next := true
		if st != nil && st.IsStarred {
			next = false
		}
		if err := c.rt.Store.SetTrackStarred(c.ctx, c.userID, trID, next); err != nil {
			c.showToast("收藏操作失败: "+err.Error(), true)
			return
		}
		c.postUI(func() {
			if c.currentTrack.ID == trackID || c.currentTrack.ID == trID {
				c.currentTrack.IsStarred = next
				c.CurrentTrack.Set(c.currentTrack)
			}
		})
		c.RefreshLibrary()
	}()
}

func (c *Controller) ToggleDislike(trackID string) {
	if c.rt == nil || c.rt.Store == nil || strings.TrimSpace(trackID) == "" {
		return
	}
	go func() {
		if repo.IsCatalogID(trackID) {
			_ = c.rt.Store.SetCatalogDisliked(c.ctx, c.userID, trackID, true)
			c.showToast("已减少此类推荐", false)
			return
		}
		st, _ := c.rt.Store.GetTrackState(c.ctx, c.userID, trackID)
		next := true
		if st != nil && st.IsDisliked {
			next = false
		}
		if err := c.rt.Store.SetTrackDisliked(c.ctx, c.userID, trackID, next); err != nil {
			c.showToast("操作失败: "+err.Error(), true)
			return
		}
		if next && c.currentTrack.ID == trackID {
			c.Next()
		}
	}()
}

func (c *Controller) TogglePin(trackID string) {
	if c.rt == nil || c.rt.Store == nil || repo.IsCatalogID(trackID) {
		return
	}
	go func() {
		tv, err := c.rt.Store.GetTrackForUser(c.ctx, c.userID, trackID)
		if err != nil || tv == nil {
			return
		}
		next := !tv.IsPinned
		if err := c.rt.Store.SetTrackPinned(c.ctx, trackID, next); err != nil {
			c.showToast("置顶失败: "+err.Error(), true)
			return
		}
		c.RefreshLibrary()
	}()
}

func (c *Controller) CacheTrack(trackID string) {
	if c.rt == nil || c.rt.CacheMgr == nil || c.rt.Store == nil || repo.IsCatalogID(trackID) {
		return
	}
	go func() {
		tv, err := c.rt.Store.GetTrackForUser(c.ctx, c.userID, trackID)
		if err != nil || tv == nil {
			return
		}
		if err := c.rt.CacheMgr.EnqueueTrackCache(c.ctx, tv.AssetID, tv.ID, 10); err != nil {
			c.showToast("缓存入队失败: "+err.Error(), true)
			return
		}
		c.showToast("已加入离线缓存队列", false)
	}()
}

func (c *Controller) SwapArtistTitle(trackID string) {
	if c.rt == nil || c.rt.Store == nil || repo.IsCatalogID(trackID) {
		return
	}
	go func() {
		if err := c.rt.Store.SwapTrackArtistTitle(c.ctx, trackID); err != nil {
			c.showToast("交换失败: "+err.Error(), true)
			return
		}
		if tv, err := c.rt.Store.GetTrackForUser(c.ctx, c.userID, trackID); err == nil && tv != nil {
			ref := TrackRefFromView(*tv)
			c.postUI(func() {
				if c.currentTrack.ID == trackID {
					c.currentTrack = ref
					c.CurrentTrack.Set(ref)
				}
			})
		}
		c.RefreshLibrary()
		c.showToast("已交换歌手与歌名", false)
	}()
}

// --- Discover / Roam ---

func (c *Controller) SetRoamMode(mode RoamMode) {
	c.postUI(func() { c.RoamMode.Set(mode) })
	c.RefreshDiscover(true)
}

func (c *Controller) RefreshDiscover(refresh bool) {
	if c.rt == nil || c.rt.RecEng == nil {
		return
	}
	mode := c.RoamMode.Peek()
	c.postUI(func() { c.DiscoverLoading.Set(true) })
	go func() {
		daily, dErr := c.rt.RecEng.Recommend(c.ctx, domain.RecommendRequest{
			Mode:    "daily",
			UserID:  c.userID,
			Limit:   20,
			Refresh: refresh,
		})
		roamMode := string(mode)
		if mode == RoamHeart {
			roamMode = "recent_loved"
		}
		roam, rErr := c.rt.RecEng.Recommend(c.ctx, domain.RecommendRequest{
			Mode:    roamMode,
			UserID:  c.userID,
			Limit:   25,
			Refresh: refresh,
		})
		if dErr != nil && rErr != nil {
			c.showToast("推荐加载失败: "+dErr.Error(), true)
		}
		dailyRefs := convertRecommended(daily)
		roamRefs := convertRecommended(roam)
		c.postUI(func() {
			c.DailyTracks.Set(dailyRefs)
			c.RoamTracks.Set(roamRefs)
			c.DiscoverLoading.Set(false)
		})
	}()
}

func convertRecommended(res *domain.RecommendResult) []TrackRef {
	if res == nil {
		return nil
	}
	out := make([]TrackRef, 0, len(res.Tracks))
	for _, rt := range res.Tracks {
		ref := TrackRefFromView(rt.TrackView)
		ref.Reason = rt.Reason
		out = append(out, ref)
	}
	return out
}

// --- Charts ---

func (c *Controller) RefreshCharts() {
	if c.rt == nil || c.rt.ChartsSvc == nil {
		return
	}
	c.postUI(func() { c.ChartsLoading.Set(true) })
	go func() {
		list, err := c.rt.ChartsSvc.ListCharts(c.ctx)
		if err != nil {
			c.showToast("榜单加载失败: "+err.Error(), true)
			c.postUI(func() { c.ChartsLoading.Set(false) })
			return
		}
		sel := c.SelectedChartID.Peek()
		if sel == "" && len(list) > 0 {
			sel = list[0].ID
		}
		c.postUI(func() {
			c.Charts.Set(list)
			c.SelectedChartID.Set(sel)
			c.ChartsLoading.Set(false)
		})
		if sel != "" {
			c.SelectChart(sel)
		}
	}()
}

func (c *Controller) SelectChart(chartID string) {
	if c.rt == nil || c.rt.ChartsSvc == nil || chartID == "" {
		return
	}
	c.postUI(func() {
		c.SelectedChartID.Set(chartID)
		c.ChartsLoading.Set(true)
	})
	go func() {
		detail, err := c.rt.ChartsSvc.GetChartDetail(c.ctx, chartID)
		if err != nil || detail == nil {
			if err != nil {
				c.showToast("榜单详情失败: "+err.Error(), true)
			}
			c.postUI(func() { c.ChartsLoading.Set(false) })
			return
		}
		c.postUI(func() {
			c.ChartItems.Set(detail.Items)
			c.ChartsLoading.Set(false)
		})
	}()
}

func (c *Controller) PlayChartItem(itemID string) {
	if c.rt == nil || c.rt.ChartsSvc == nil || itemID == "" {
		return
	}
	c.postUI(func() { c.IsBuffering.Set(true) })
	go func() {
		res, err := c.rt.ChartsSvc.ResolveAndPlayItem(c.ctx, itemID)
		if err != nil || res == nil || res.Track == nil {
			c.postUI(func() { c.IsBuffering.Set(false) })
			msg := "榜单解析失败"
			if err != nil {
				msg = err.Error()
			}
			c.showToast(msg, true)
			return
		}
		if len(res.QueueTracks) > 0 {
			queue := make([]TrackRef, 0, len(res.QueueTracks))
			idx := 0
			for i, tv := range res.QueueTracks {
				if tv.ID == res.Track.ID {
					idx = i
				}
				queue = append(queue, TrackRefFromView(tv))
			}
			c.PlayQueue(queue, idx)
			return
		}
		c.PlayTrack(TrackRefFromView(*res.Track))
	}()
}

func (c *Controller) PlayAllChart(chartID string) {
	items := c.ChartItems.Peek()
	if len(items) == 0 && chartID != "" {
		c.SelectChart(chartID)
		return
	}
	if len(items) > 0 {
		c.PlayChartItem(items[0].ID)
	}
}

// --- Library ---

func (c *Controller) SetLibraryFilter(f LibraryFilterState) {
	c.postUI(func() { c.LibraryFilter.Set(f) })
	c.RefreshLibrary()
}

func (c *Controller) RefreshLibrary() {
	if c.rt == nil || c.rt.Store == nil {
		return
	}
	f := c.LibraryFilter.Peek()
	scope := string(f.Scope)
	if scope == "" {
		scope = string(ScopeAll)
	}
	c.postUI(func() { c.LibraryLoading.Set(true) })
	go func() {
		facets, _ := c.rt.Store.GetLibraryFacets(c.ctx, c.userID, scope)
		tracks, total, err := c.rt.Store.BrowseLibrary(c.ctx, repo.LibraryBrowseFilter{
			UserID:   c.userID,
			Scope:    scope,
			Artist:   f.Artist,
			Language: f.Language,
			Genre:    f.Genre,
			Mood:     f.Mood,
			Scene:    f.Scene,
			Era:      f.Era,
			Tag:      f.Tag,
			Query:    f.Query,
			Sort:     f.Sort,
			Limit:    200,
			Offset:   0,
		})
		if err != nil {
			c.showToast("曲库加载失败: "+err.Error(), true)
			c.postUI(func() { c.LibraryLoading.Set(false) })
			return
		}
		refs := make([]TrackRef, 0, len(tracks))
		for _, tv := range tracks {
			refs = append(refs, TrackRefFromView(tv))
		}
		c.postUI(func() {
			c.LibraryFacets.Set(facets)
			c.LibraryTracks.Set(refs)
			c.LibraryTotal.Set(total)
			c.LibraryLoading.Set(false)
		})
	}()
}

// --- Playlists ---

func (c *Controller) SetPlaylistFilter(f PlaylistFilter) {
	c.postUI(func() { c.PlaylistFilter.Set(f) })
	c.RefreshPlaylists()
}

func (c *Controller) RefreshPlaylists() {
	if c.rt == nil || c.rt.Store == nil {
		return
	}
	filter := c.PlaylistFilter.Peek()
	c.postUI(func() { c.PlaylistsLoading.Set(true) })
	go func() {
		all, err := c.rt.Store.ListPlaylists(c.ctx, c.userID)
		if err != nil {
			c.showToast("歌单加载失败: "+err.Error(), true)
			c.postUI(func() { c.PlaylistsLoading.Set(false) })
			return
		}
		filtered := filterPlaylists(all, c.userID, filter)
		sel := c.SelectedPlaylistID.Peek()
		if sel == "" && len(filtered) > 0 {
			sel = filtered[0].ID
		}
		c.postUI(func() {
			c.Playlists.Set(filtered)
			c.SelectedPlaylistID.Set(sel)
			c.PlaylistsLoading.Set(false)
		})
		if sel != "" {
			c.SelectPlaylist(sel)
		}
	}()
}

func filterPlaylists(all []domain.Playlist, userID string, f PlaylistFilter) []domain.Playlist {
	if f == "" || f == PlaylistAll {
		return all
	}
	out := make([]domain.Playlist, 0, len(all))
	for _, pl := range all {
		switch f {
		case PlaylistMine:
			if pl.UserID == userID && pl.Kind != "imported" && pl.Kind != "smart" {
				out = append(out, pl)
			}
		case PlaylistImported:
			if pl.Kind == "imported" {
				out = append(out, pl)
			}
		case PlaylistSmart:
			if pl.Kind == "smart" {
				out = append(out, pl)
			}
		case PlaylistPublic:
			if pl.IsPublic {
				out = append(out, pl)
			}
		default:
			out = append(out, pl)
		}
	}
	return out
}

func (c *Controller) SelectPlaylist(playlistID string) {
	if c.rt == nil || c.rt.Store == nil || playlistID == "" {
		return
	}
	c.postUI(func() {
		c.SelectedPlaylistID.Set(playlistID)
		c.PlaylistsLoading.Set(true)
	})
	go func() {
		pl, err := c.rt.Store.GetPlaylist(c.ctx, playlistID)
		if err != nil || pl == nil {
			c.postUI(func() { c.PlaylistsLoading.Set(false) })
			return
		}
		var tracks []domain.TrackView
		if pl.Kind == "smart" {
			all, err := c.rt.Store.ListTracks(c.ctx, repo.ListTracksFilter{UserID: c.userID, Limit: 500})
			if err == nil {
				tracks = library.EvaluateSmartPlaylist(all, pl.SmartRulesJSON)
			}
		} else {
			tracks, err = c.rt.Store.ListPlaylistTracksForUser(c.ctx, c.userID, playlistID)
		}
		if err != nil {
			c.showToast("加载歌单曲目失败: "+err.Error(), true)
			c.postUI(func() { c.PlaylistsLoading.Set(false) })
			return
		}
		refs := make([]TrackRef, 0, len(tracks))
		for _, tv := range tracks {
			refs = append(refs, TrackRefFromView(tv))
		}
		c.postUI(func() {
			c.PlaylistTracks.Set(refs)
			c.PlaylistsLoading.Set(false)
		})
	}()
}

func (c *Controller) CreatePlaylist(name, description string) {
	name = strings.TrimSpace(name)
	if name == "" || c.rt == nil || c.rt.Store == nil {
		return
	}
	go func() {
		pl := &domain.Playlist{
			UserID:      c.userID,
			Name:        name,
			Description: strings.TrimSpace(description),
			Kind:        "normal",
		}
		if err := c.rt.Store.CreatePlaylist(c.ctx, pl); err != nil {
			c.showToast("创建歌单失败: "+err.Error(), true)
			return
		}
		c.postUI(func() { c.SelectedPlaylistID.Set(pl.ID) })
		c.RefreshPlaylists()
		c.showToast("已创建歌单「"+name+"」", false)
	}()
}

func (c *Controller) DeletePlaylist(playlistID string) {
	if c.rt == nil || c.rt.Store == nil || playlistID == "" {
		return
	}
	go func() {
		if err := c.rt.Store.DeletePlaylist(c.ctx, playlistID); err != nil {
			c.showToast("删除歌单失败: "+err.Error(), true)
			return
		}
		c.postUI(func() {
			if c.SelectedPlaylistID.Peek() == playlistID {
				c.SelectedPlaylistID.Set("")
				c.PlaylistTracks.Set(nil)
			}
		})
		c.RefreshPlaylists()
	}()
}

func (c *Controller) AddTrackToPlaylist(playlistID, trackID string) {
	if c.rt == nil || c.rt.Store == nil || playlistID == "" || trackID == "" {
		return
	}
	go func() {
		if err := c.rt.Store.AddPlaylistTrack(c.ctx, playlistID, trackID); err != nil {
			c.showToast("添加失败: "+err.Error(), true)
			return
		}
		c.showToast("已添加到歌单", false)
		if c.SelectedPlaylistID.Peek() == playlistID {
			c.SelectPlaylist(playlistID)
		}
	}()
}

func (c *Controller) RemoveTrackFromPlaylist(playlistID, trackID string) {
	if c.rt == nil || c.rt.Store == nil || playlistID == "" || trackID == "" {
		return
	}
	go func() {
		if err := c.rt.Store.RemovePlaylistTrack(c.ctx, playlistID, trackID); err != nil {
			c.showToast("移除失败: "+err.Error(), true)
			return
		}
		if c.SelectedPlaylistID.Peek() == playlistID {
			c.SelectPlaylist(playlistID)
		}
	}()
}

func (c *Controller) ClonePlaylist(playlistID string) {
	if c.rt == nil || c.rt.Store == nil || playlistID == "" {
		return
	}
	go func() {
		src, err := c.rt.Store.GetPlaylist(c.ctx, playlistID)
		if err != nil || src == nil {
			c.showToast("歌单不存在", true)
			return
		}
		cloneOrigin := "cloned:" + src.ID
		if existing, err := c.rt.Store.FindUserPlaylistByOrigin(c.ctx, c.userID, cloneOrigin); err == nil && existing != nil {
			c.showToast("已收藏过该歌单", false)
			c.postUI(func() { c.SelectedPlaylistID.Set(existing.ID) })
			c.RefreshPlaylists()
			return
		}
		tracks, err := c.rt.Store.ListPlaylistTracksForUser(c.ctx, c.userID, src.ID)
		if err != nil {
			c.showToast("克隆失败: "+err.Error(), true)
			return
		}
		cloned := &domain.Playlist{
			UserID:       c.userID,
			Name:         src.Name,
			Description:  src.Description,
			CoverURL:     src.CoverURL,
			Kind:         "normal",
			SourceOrigin: cloneOrigin,
			CachePolicy:  src.CachePolicy,
		}
		if err := c.rt.Store.CreatePlaylist(c.ctx, cloned); err != nil {
			c.showToast("克隆失败: "+err.Error(), true)
			return
		}
		ids := make([]string, 0, len(tracks))
		for _, tr := range tracks {
			ids = append(ids, tr.ID)
		}
		if len(ids) > 0 {
			_, _ = c.rt.Store.AddPlaylistTracksBulk(c.ctx, cloned.ID, ids)
		}
		c.showToast("已克隆歌单「"+cloned.Name+"」", false)
		c.postUI(func() { c.SelectedPlaylistID.Set(cloned.ID) })
		c.RefreshPlaylists()
	}()
}

// ImportInput handles extension-recognized source URLs as well as text/CSV/M3U/JSON/configured imports.
func (c *Controller) ImportInput(raw string, customName string) {
	raw = strings.TrimSpace(raw)
	if raw == "" || c.rt == nil {
		return
	}
	go func() {
		if _, ok, _ := ext.ParseInput(c.ctx, raw); ok {
			if c.rt.Indexer == nil {
				c.showToast("索引服务未就绪", true)
				return
			}
			res, err := c.rt.Indexer.IndexInput(c.ctx, raw, false)
			if err != nil {
				c.showToast("音源导入失败: "+err.Error(), true)
				return
			}
			c.showToast(fmt.Sprintf("已导入「%s」共 %d 首", res.Collection.Title, len(res.Tracks)), false)
			c.RefreshLibrary()
			c.RefreshPlaylists()
			return
		}
		if c.rt.Importer == nil {
			c.showToast("导入服务未就绪", true)
			return
		}
		plat := importer.DetectPlatform("", raw)
		parsed, err := importer.ParsePlaylistRich(c.ctx, plat, raw)
		if err != nil {
			c.showToast("解析失败: "+err.Error(), true)
			return
		}
		name := strings.TrimSpace(customName)
		if name == "" {
			name = parsed.Name
		}
		pl, count, err := c.rt.Importer.FastImportTracks(c.ctx, c.userID, plat, name, parsed.CoverURL, raw, parsed.Tracks)
		if err != nil {
			c.showToast("导入歌单失败: "+err.Error(), true)
			return
		}
		c.showToast(fmt.Sprintf("已导入「%s」共 %d 首", pl.Name, count), false)
		c.postUI(func() { c.SelectedPlaylistID.Set(pl.ID) })
		c.RefreshPlaylists()
	}()
}

// --- Multi-Source Search (Local + Bilibili + YouTube + Plugins) ---

func (c *Controller) refreshSearchSources() {
	opts := []SearchSourceOption{
		{ID: "local", Name: "本地曲库", Local: true},
	}
	if c.rt != nil && c.rt.Registry != nil {
		for _, p := range c.rt.Registry.List() {
			if p.Capabilities()&source.CapSearch != 0 {
				opts = append(opts, SearchSourceOption{
					ID:   p.ID(),
					Name: p.Name(),
				})
			}
		}
	}
	c.postUI(func() {
		c.SearchSources.Set(opts)
	})
}

// Search executes a multi-source search against "local", "bilibili", "youtube", or any plugin source.
// Errors are ALWAYS surfaced clearly in SearchError (never silently replaced with an empty list).
func (c *Controller) Search(sourceID, query string, loadMore bool) {
	sourceID = strings.TrimSpace(sourceID)
	if sourceID == "" {
		sourceID = "local"
	}
	query = strings.TrimSpace(query)

	c.mu.Lock()
	c.searchSeq++
	seq := c.searchSeq
	page := 1
	if loadMore {
		page = c.searchPage + 1
	}
	c.searchPage = page
	c.mu.Unlock()

	c.postUI(func() {
		c.SearchSource.Set(sourceID)
		c.SearchQuery.Set(query)
		c.SearchError.Set("")
		if !loadMore {
			c.SearchResults.Set(nil)
		}
	})
	if query == "" {
		return
	}

	c.postUI(func() { c.SearchLoading.Set(true) })

	go func() {
		items, hasMore, err := c.execSearch(sourceID, query, page)
		c.mu.Lock()
		stale := seq != c.searchSeq
		c.mu.Unlock()
		if stale {
			return
		}
		if err != nil {
			c.postUI(func() {
				c.SearchLoading.Set(false)
				c.SearchError.Set(err.Error())
				c.SearchHasMore.Set(false)
			})
			return
		}
		c.postUI(func() {
			if loadMore {
				prev := c.SearchResults.Peek()
				merged := make([]SearchResultItem, 0, len(prev)+len(items))
				merged = append(merged, prev...)
				merged = append(merged, items...)
				c.SearchResults.Set(merged)
			} else {
				c.SearchResults.Set(items)
			}
			c.SearchHasMore.Set(hasMore)
			c.SearchLoading.Set(false)
		})
	}()
}

func (c *Controller) execSearch(sourceID, query string, page int) ([]SearchResultItem, bool, error) {
	if c.rt == nil {
		return nil, false, errors.New("后端运行时未就绪")
	}
	if sourceID == "local" {
		if c.rt.Store == nil {
			return nil, false, errors.New("数据库未就绪")
		}
		const pageSize = 40
		tracks, err := c.rt.Store.SearchTracksForUser(c.ctx, c.userID, query, pageSize, (page-1)*pageSize)
		if err != nil {
			return nil, false, err
		}
		items := make([]SearchResultItem, 0, len(tracks))
		for _, tv := range tracks {
			ref := TrackRefFromView(tv)
			items = append(items, SearchResultItem{
				Key:        "local:" + tv.ID,
				SourceID:   "local",
				IsLocal:    true,
				Track:      &ref,
				Title:      tv.Title,
				Artist:     tv.Artist,
				CoverURL:   tv.CoverURL,
				DurationMS: tv.DurationMS,
			})
		}
		return items, len(tracks) >= pageSize, nil
	}

	if c.rt.Registry == nil {
		return nil, false, errors.New("搜索源注册表未就绪")
	}
	provider, err := c.rt.Registry.Get(sourceID)
	if err != nil {
		return nil, false, fmt.Errorf("未找到音源 %s: %w", sourceID, err)
	}
	res, err := provider.Search(c.ctx, source.SearchRequest{
		Keyword:  query,
		Page:     page,
		PageSize: 20,
	})
	if err != nil {
		return nil, false, err
	}
	if res == nil {
		return nil, false, nil
	}
	items := make([]SearchResultItem, 0, len(res.Items))
	for _, it := range res.Items {
		items = append(items, SearchResultItem{
			Key:          it.SourceID + ":" + it.ExternalID,
			SourceID:     it.SourceID,
			IsLocal:      false,
			Remote:       it,
			Title:        it.Title,
			Artist:       it.Author,
			CoverURL:     it.CoverURL,
			DurationMS:   it.DurationMS,
			IsCollection: it.IsCollection,
			PlayCount:    it.PlayCount,
		})
	}
	return items, res.HasMore, nil
}

// PlaySearchItem plays a local hit directly or resolves/indexes an upstream item on a goroutine.
func (c *Controller) PlaySearchItem(item SearchResultItem) {
	if item.IsLocal && item.Track != nil {
		c.PlayTrack(*item.Track)
		return
	}
	if c.rt == nil || c.rt.Indexer == nil {
		c.showToast("索引服务未就绪", true)
		return
	}
	c.postUI(func() { c.IsBuffering.Set(true) })
	go func() {
		input := item.Remote.ExternalID
		if norm, ok := ext.NormalizePlayInput(item.SourceID, item.Remote.ExternalID); ok {
			input = norm
		} else if item.SourceID != "" {
			input = item.SourceID + ":" + item.Remote.ExternalID
		}
		res, err := c.rt.Indexer.IndexInput(c.ctx, input, false)
		if err != nil || res == nil || len(res.Tracks) == 0 {
			c.postUI(func() { c.IsBuffering.Set(false) })
			msg := "解析音源失败"
			if err != nil {
				msg = err.Error()
			}
			c.showToast(msg, true)
			return
		}
		queue := make([]TrackRef, 0, len(res.Tracks))
		for _, tv := range res.Tracks {
			queue = append(queue, TrackRefFromView(tv))
		}
		c.PlayQueue(queue, 0)
	}()
}

// --- Optional Built-in Source Auth & Guard ---

func (c *Controller) RefreshBiliStatus() {
	if c.rt == nil || c.rt.PrimaryAuth == nil {
		return
	}
	go func() {
		st := c.rt.PrimaryAuth.Status(c.ctx)
		sum := BiliStatusSummary{
			LoggedIn:         st.LoggedIn,
			Username:         st.Username,
			MID:              st.MID,
			VIPLabel:         st.VIPLabel,
			CircuitOpen:      st.CircuitOpen,
			RemainingSec:     int(st.RemainingSec),
			LastRiskCode:     st.LastRiskCode,
			LastRiskMsg:      st.LastRiskMsg,
			RequestsLastHour: st.RequestsLastHour,
		}
		c.postUI(func() { c.BiliStatus.Set(sum) })
	}()
}

func (c *Controller) SaveBiliCookie(sessData, biliJCT, dedeUserID string) error {
	if c.rt == nil || c.rt.PrimaryAuth == nil {
		return errors.New("当前版本未编译内置平台登录扩展")
	}
	if err := c.rt.PrimaryAuth.SaveCookie(c.ctx, c.userID, sessData, biliJCT, dedeUserID); err != nil {
		return err
	}
	c.RefreshBiliStatus()
	c.showToast("已保存音源登录凭据", false)
	return nil
}

func (c *Controller) LogoutBili() {
	if c.rt == nil || c.rt.PrimaryAuth == nil {
		return
	}
	go func() {
		_ = c.rt.PrimaryAuth.Logout(c.ctx)
		c.RefreshBiliStatus()
		c.showToast("已退出音源登录", false)
	}()
}

func (c *Controller) ResetBiliGuard() {
	if c.rt == nil || c.rt.PrimaryAuth == nil {
		return
	}
	c.rt.PrimaryAuth.ResetGuard()
	c.RefreshBiliStatus()
	c.showToast("已重置 B 站风控熔断器", false)
}

// RefreshSyncStatus refreshes the catalog sync and L2 cache policy snapshot for Settings UI.
func (c *Controller) RefreshSyncStatus() {
	if c.rt == nil {
		return
	}
	go func() {
		sum := CatalogSyncSummary{
			SyncEnabled:   true,
			IntervalHours: 2,
			CachePolicy:   "cache_on_play",
			CacheMaxL2MB:  20480,
		}
		if c.rt.CacheMgr != nil {
			sum.CachePolicy = c.rt.CacheMgr.Policy()
			sum.CacheMaxL2MB = c.rt.CacheMgr.MaxL2MB()
		}
		if c.rt.CatalogSvc != nil {
			if st, err := c.rt.CatalogSvc.Status(c.ctx); err == nil && st != nil {
				sum.SyncEnabled = st.SyncEnabled
				sum.IntervalHours = st.IntervalHours
				sum.Running = st.Running
				sum.LastSyncAt = st.LastSyncAt
				sum.LastAdded = st.LastAdded
				sum.LastError = st.LastError
				if st.Stats != nil {
					sum.TotalSongs = st.Stats.TotalSongs
					sum.MaterializedSongs = st.Stats.MaterializedSongs
				}
			}
		}
		c.postUI(func() {
			c.SyncStatus.Set(sum)
		})
	}()
}

// SetCatalogSyncEnabled toggles periodic discovery catalog synchronization.
func (c *Controller) SetCatalogSyncEnabled(enabled bool) {
	if c.rt == nil || c.rt.CatalogSvc == nil {
		return
	}
	go func() {
		if _, err := c.rt.CatalogSvc.UpdateConfig(c.ctx, &enabled, nil); err != nil {
			c.showToast("保存同步开关失败: "+err.Error(), true)
			return
		}
		c.RefreshSyncStatus()
		if enabled {
			c.showToast("已开启发现曲库自动同步", false)
		} else {
			c.showToast("已暂停发现曲库自动同步", false)
		}
	}()
}

// SetCatalogSyncInterval sets the discovery catalog sync interval in hours (1-168).
func (c *Controller) SetCatalogSyncInterval(hours int) {
	if c.rt == nil || c.rt.CatalogSvc == nil {
		return
	}
	go func() {
		if _, err := c.rt.CatalogSvc.UpdateConfig(c.ctx, nil, &hours); err != nil {
			c.showToast("保存同步周期失败: "+err.Error(), true)
			return
		}
		c.RefreshSyncStatus()
		c.showToast(fmt.Sprintf("自动同步周期已设为每 %d 小时", hours), false)
	}()
}

// TriggerCatalogSyncNow starts an immediate background discovery catalog sync.
func (c *Controller) TriggerCatalogSyncNow() {
	if c.rt == nil || c.rt.CatalogSvc == nil {
		return
	}
	if c.SyncStatus.Peek().Running {
		c.showToast("发现曲库同步正在进行中…", false)
		return
	}
	c.showToast("已开始同步发现曲库…", false)
	go func() {
		added, updated, err := c.rt.CatalogSvc.SyncNow(c.ctx)
		if err != nil {
			c.showToast("曲库同步失败: "+err.Error(), true)
		} else {
			c.showToast(fmt.Sprintf("曲库同步完成：新增 %d 首，更新 %d 首", added, updated), false)
		}
		c.RefreshSyncStatus()
	}()
}

// TriggerChartsRefreshNow refreshes all hot charts in the background.
func (c *Controller) TriggerChartsRefreshNow() {
	if c.rt == nil || c.rt.ChartsSvc == nil {
		return
	}
	if c.ChartsRefreshing.Peek() {
		c.showToast("榜单正在刷新中…", false)
		return
	}
	c.postUI(func() { c.ChartsRefreshing.Set(true) })
	c.showToast("正在刷新全部热歌榜单…", false)
	go func() {
		n := c.rt.ChartsSvc.RefreshAll(c.ctx)
		c.postUI(func() { c.ChartsRefreshing.Set(false) })
		c.showToast(fmt.Sprintf("已刷新 %d 个热歌榜单", n), false)
		c.RefreshCharts()
	}()
}

// SetCacheStrategy updates the audio L2 cache policy and size cap, persisting to native-prefs.json.
func (c *Controller) SetCacheStrategy(policy string, maxL2MB int64) {
	if c.rt != nil && c.rt.CacheMgr != nil {
		c.rt.CacheMgr.UpdateSettings(policy, maxL2MB)
	}
	c.mu.Lock()
	if policy != "" {
		c.prefs.CachePolicy = policy
	}
	if maxL2MB > 0 {
		c.prefs.CacheMaxL2MB = maxL2MB
	}
	prefs := c.prefs
	c.mu.Unlock()
	c.savePrefsAsync(prefs)
	c.RefreshSyncStatus()
	c.showToast("已更新音频缓存策略", false)
}

// --- Overlay Window Controls (delegated via OverlayHooks) ---

func (c *Controller) ShowMain() {
	c.mu.Lock()
	h := c.hooks
	c.mu.Unlock()
	c.postUI(func() {
		c.WindowMode.Set(WindowModeMain)
		c.MiniVisible.Set(false)
		c.StripVisible.Set(false)
	})
	if h.HideMini != nil {
		h.HideMini()
	}
	if h.HideStrip != nil {
		h.HideStrip()
	}
	if h.ShowMain != nil {
		h.ShowMain()
	}
	c.refreshTrayMenu()
}

func (c *Controller) HideMain() {
	c.mu.Lock()
	h := c.hooks
	c.mu.Unlock()
	if h.HideMain != nil {
		h.HideMain()
	}
	c.refreshTrayMenu()
}

func (c *Controller) MinimizeMain() {
	c.mu.Lock()
	w := c.mainWin
	c.mu.Unlock()
	if w != nil && !w.IsDestroyed() {
		w.Minimize()
	}
}

func (c *Controller) ToggleMaximizeMain() bool {
	c.mu.Lock()
	w := c.mainWin
	c.mu.Unlock()
	if w == nil || w.IsDestroyed() {
		return false
	}
	w.ToggleMaximize()
	return w.IsMaximized()
}

func (c *Controller) IsMainMaximized() bool {
	c.mu.Lock()
	w := c.mainWin
	c.mu.Unlock()
	if w == nil || w.IsDestroyed() {
		return false
	}
	return w.IsMaximized()
}

func (c *Controller) CloseMain() {
	c.mu.Lock()
	w := c.mainWin
	c.mu.Unlock()
	if w != nil && !w.IsDestroyed() {
		w.Close()
		return
	}
	c.HideMain()
}

func (c *Controller) ToggleMainVisibility() {
	c.mu.Lock()
	h := c.hooks
	c.mu.Unlock()
	if h.IsMainVisible != nil && h.IsMainVisible() {
		c.HideMain()
	} else {
		c.ShowMain()
	}
}

func (c *Controller) ToggleDesktopLyrics() bool {
	next := !c.LyricsVisible.Peek()
	c.mu.Lock()
	h := c.hooks
	c.mu.Unlock()
	c.postUI(func() { c.LyricsVisible.Set(next) })
	if next && h.ShowLyrics != nil {
		h.ShowLyrics()
	} else if !next && h.HideLyrics != nil {
		h.HideLyrics()
	}
	c.refreshTrayMenu()
	return next
}

func (c *Controller) ToggleLyricsLocked() bool {
	next := !c.LyricsLocked.Peek()
	c.SetLyricsLocked(next)
	return next
}

func (c *Controller) SetLyricsLocked(locked bool) {
	c.mu.Lock()
	c.prefs.LyricsLocked = locked
	prefs := c.prefs
	h := c.hooks
	c.mu.Unlock()
	c.postUI(func() { c.LyricsLocked.Set(locked) })
	if h.SetLyricsLocked != nil {
		h.SetLyricsLocked(locked)
	}
	c.refreshTrayMenu()
	c.savePrefsAsync(prefs)
}

func (c *Controller) UpdateLyricsPrefs(lp LyricsPrefs) LyricsPrefs {
	norm := NormalizeLyricsPrefs(lp)
	c.mu.Lock()
	c.prefs.LyricsPrefs = norm
	prefs := c.prefs
	h := c.hooks
	c.mu.Unlock()
	c.postUI(func() { c.LyricsPrefs.Set(norm) })
	if h.ApplyLyricsPrefs != nil {
		h.ApplyLyricsPrefs(norm)
	}
	c.savePrefsAsync(prefs)
	return norm
}

// ShowMiniMode enters the exclusive Mini Player window mode (hides Main & Strip).
func (c *Controller) ShowMiniMode() {
	c.mu.Lock()
	h := c.hooks
	c.mu.Unlock()
	c.postUI(func() {
		c.WindowMode.Set(WindowModeMini)
		c.MiniVisible.Set(true)
		c.StripVisible.Set(false)
	})
	if h.HideMain != nil {
		h.HideMain()
	}
	if h.HideStrip != nil {
		h.HideStrip()
	}
	if h.ShowMini != nil {
		h.ShowMini()
	}
	c.refreshTrayMenu()
}

// ShowStripMode enters the exclusive Minimal Lyric Strip mode (hides Main & Mini).
func (c *Controller) ShowStripMode() {
	c.mu.Lock()
	h := c.hooks
	c.mu.Unlock()
	c.postUI(func() {
		c.WindowMode.Set(WindowModeStrip)
		c.MiniVisible.Set(false)
		c.StripVisible.Set(true)
	})
	if h.HideMain != nil {
		h.HideMain()
	}
	if h.HideMini != nil {
		h.HideMini()
	}
	if h.ShowStrip != nil {
		h.ShowStrip()
	}
	c.refreshTrayMenu()
}

// ToggleMiniPlayer switches between Mini Player mode and Main Window mode (mutually exclusive).
func (c *Controller) ToggleMiniPlayer() bool {
	if c.MiniVisible.Peek() {
		c.ShowMain()
		return false
	}
	c.ShowMiniMode()
	return true
}

// ToggleStripMode switches between Minimal Lyric Strip mode and Main Window mode (mutually exclusive).
func (c *Controller) ToggleStripMode() bool {
	if c.StripVisible.Peek() {
		c.ShowMain()
		return false
	}
	c.ShowStripMode()
	return true
}

func (c *Controller) SetMiniExpanded(expanded bool) {
	c.mu.Lock()
	c.prefs.MiniExpanded = expanded
	prefs := c.prefs
	h := c.hooks
	c.mu.Unlock()
	c.postUI(func() { c.MiniExpanded.Set(expanded) })
	if h.SetMiniExpanded != nil {
		h.SetMiniExpanded(expanded)
	}
	c.savePrefsAsync(prefs)
}

func (c *Controller) SetMiniAlwaysOnTop(on bool) {
	c.mu.Lock()
	c.prefs.MiniAlwaysOnTop = on
	prefs := c.prefs
	h := c.hooks
	c.mu.Unlock()
	c.postUI(func() { c.MiniAlwaysOnTop.Set(on) })
	if h.SetMiniAlwaysOnTop != nil {
		h.SetMiniAlwaysOnTop(on)
	}
	c.savePrefsAsync(prefs)
}

// SaveLyricsPos persists the Desktop Lyrics overlay screen coordinates.
func (c *Controller) SaveLyricsPos(x, y int) {
	c.mu.Lock()
	c.prefs.LyricsPos = WindowPos{X: x, Y: y, Set: true}
	prefs := c.prefs
	c.mu.Unlock()
	c.savePrefsAsync(prefs)
}

// SaveMiniPos persists the Mini Player window screen coordinates.
func (c *Controller) SaveMiniPos(x, y int) {
	c.mu.Lock()
	c.prefs.MiniPos = WindowPos{X: x, Y: y, Set: true}
	prefs := c.prefs
	c.mu.Unlock()
	c.savePrefsAsync(prefs)
}

// SaveStripPos persists the Minimal Lyric Strip window screen coordinates.
func (c *Controller) SaveStripPos(x, y int) {
	c.mu.Lock()
	c.prefs.StripPos = WindowPos{X: x, Y: y, Set: true}
	prefs := c.prefs
	c.mu.Unlock()
	c.savePrefsAsync(prefs)
}

// PrefsSnapshot returns a copy of the current persisted preferences.
func (c *Controller) PrefsSnapshot() NativePrefs {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.prefs
}

func (c *Controller) QuitApp() {
	c.mu.Lock()
	h := c.hooks
	c.mu.Unlock()
	if h.Quit != nil {
		h.Quit()
		return
	}
	mygo.App.Quit()
}

// --- System Tray, OS NowPlaying (SMTC/MPRIS), ThumbBar & Global Shortcuts ---

// InitTray creates the native system tray using Linux SNI vs Win/Mac popup conventions.
func (c *Controller) InitTray() error {
	iconPNG, isTemplate := TrayIconPNG()
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:             "xmusic-native-tray",
		Icon:           iconPNG,
		IconIsTemplate: isTemplate,
		ToolTip:        "XMusic",
	})
	if err != nil {
		slog.Warn("native tray init failed", "err", err)
		return err
	}
	menu := c.buildTrayMenu()
	c.mu.Lock()
	c.tray = tray
	c.trayMenu = menu
	c.cleanupHooks = append(c.cleanupHooks, tray.OnMenuWillOpen(func() {
		c.refreshTrayMenu()
	}))
	if runtime.GOOS == "linux" {
		tray.SetMenu(menu)
		c.cleanupHooks = append(c.cleanupHooks, tray.OnClick(func() {
			c.ToggleMainVisibility()
		}))
	} else {
		c.cleanupHooks = append(c.cleanupHooks, tray.OnClick(func() {
			c.ToggleMainVisibility()
		}))
		c.cleanupHooks = append(c.cleanupHooks, tray.OnRightClick(func() {
			c.refreshTrayMenu()
			tray.SetMenu(menu)
			defer tray.SetMenu(nil)
			tray.PopUpMenu()
		}))
	}
	c.mu.Unlock()
	c.refreshTrayMenu()
	return nil
}

func (c *Controller) buildTrayMenu() *mygo.Menu {
	return mygo.NewMenu([]*mygo.MenuItem{
		{ID: trayItemToggleMain, Label: "隐藏主窗口", Click: func(*mygo.MenuItem, *mygo.Window) { c.ToggleMainVisibility() }},
		mygo.Separator(),
		{ID: trayItemNowPlaying, Label: "未在播放", Disabled: true},
		{ID: trayItemPlayPause, Label: "播放", Click: func(*mygo.MenuItem, *mygo.Window) { c.TogglePlay() }},
		{ID: trayItemPrev, Label: "上一首", Click: func(*mygo.MenuItem, *mygo.Window) { c.Prev() }},
		{ID: trayItemNext, Label: "下一首", Click: func(*mygo.MenuItem, *mygo.Window) { c.Next() }},
		mygo.Separator(),
		{ID: trayItemLyrics, Label: "桌面歌词", Type: mygo.MenuItemCheckbox, Click: func(*mygo.MenuItem, *mygo.Window) { c.ToggleDesktopLyrics() }},
		{ID: trayItemLyricsLock, Label: "锁定桌面歌词", Type: mygo.MenuItemCheckbox, Click: func(*mygo.MenuItem, *mygo.Window) { c.ToggleLyricsLocked() }},
		mygo.Separator(),
		{ID: trayItemMini, Label: "迷你播放器（小窗）", Type: mygo.MenuItemCheckbox, Click: func(*mygo.MenuItem, *mygo.Window) { c.ToggleMiniPlayer() }},
		{ID: trayItemStrip, Label: "极简歌词条", Type: mygo.MenuItemCheckbox, Click: func(*mygo.MenuItem, *mygo.Window) { c.ToggleStripMode() }},
		mygo.Separator(),
		{ID: trayItemQuit, Label: "退出 XMusic", Click: func(*mygo.MenuItem, *mygo.Window) { c.QuitApp() }},
	})
}

func (c *Controller) refreshTrayMenu() {
	c.mu.Lock()
	menu := c.trayMenu
	tray := c.tray
	h := c.hooks
	tr := c.currentTrack
	c.mu.Unlock()
	if menu == nil {
		return
	}
	mainVis := true
	if h.IsMainVisible != nil {
		mainVis = h.IsMainVisible()
	}
	if it := menu.ItemByID(trayItemToggleMain); it != nil {
		if mainVis {
			it.SetLabel("隐藏主窗口")
		} else {
			it.SetLabel("显示主窗口")
		}
	}
	label := formatTrackLabel(tr)
	if it := menu.ItemByID(trayItemNowPlaying); it != nil {
		it.SetLabel(label)
	}
	if it := menu.ItemByID(trayItemPlayPause); it != nil {
		if c.IsPlaying.Peek() {
			it.SetLabel("暂停")
		} else {
			it.SetLabel("播放")
		}
	}
	if it := menu.ItemByID(trayItemLyrics); it != nil {
		it.SetChecked(c.LyricsVisible.Peek())
	}
	if it := menu.ItemByID(trayItemLyricsLock); it != nil {
		it.SetChecked(c.LyricsLocked.Peek())
	}
	if it := menu.ItemByID(trayItemMini); it != nil {
		it.SetChecked(c.MiniVisible.Peek())
	}
	if it := menu.ItemByID(trayItemStrip); it != nil {
		it.SetChecked(c.StripVisible.Peek())
	}
	if tray != nil {
		tip := "XMusic"
		if tr.Title != "" {
			tip = "XMusic — " + label
		}
		tray.SetToolTip(tip)
	}
}

func formatTrackLabel(tr TrackRef) string {
	t := strings.TrimSpace(tr.Title)
	if t == "" {
		return "未在播放"
	}
	a := strings.TrimSpace(tr.Artist)
	s := t
	if a != "" {
		s = t + " — " + a
	}
	runes := []rune(s)
	if len(runes) > 36 {
		return string(runes[:35]) + "…"
	}
	return s
}

// InitMediaAndShortcuts registers OS NowPlaying (SMTC/Control Center/MPRIS),
// Windows taskbar thumbbar buttons, and the 6 global shortcuts.
func (c *Controller) InitMediaAndShortcuts() {
	offNP := mygo.NowPlaying.OnCommand(func(cmd mygo.MediaCommand, pos time.Duration) {
		switch cmd {
		case mygo.MediaPlay:
			if !c.engine.IsPlaying() {
				c.TogglePlay()
			}
		case mygo.MediaPause, mygo.MediaStop:
			if c.engine.IsPlaying() {
				c.Pause()
			}
		case mygo.MediaNext:
			c.Next()
		case mygo.MediaPrevious:
			c.Prev()
		case mygo.MediaSeek:
			c.Seek(pos.Milliseconds())
		}
	})
	c.mu.Lock()
	c.cleanupHooks = append(c.cleanupHooks, offNP)
	c.mu.Unlock()

	c.initThumbBar()
	c.registerGlobalShortcuts()
}

func (c *Controller) registerGlobalShortcuts() {
	bindings := []struct {
		acc  string
		opts mygo.GlobalShortcutOptions
		fn   func()
	}{
		{"CmdOrCtrl+Alt+Space", mygo.GlobalShortcutOptions{ID: "xmusic-toggle-play", Description: "播放 / 暂停 XMusic"}, c.TogglePlay},
		{"CmdOrCtrl+Alt+Left", mygo.GlobalShortcutOptions{ID: "xmusic-prev-track", Description: "XMusic 上一首"}, c.Prev},
		{"CmdOrCtrl+Alt+Right", mygo.GlobalShortcutOptions{ID: "xmusic-next-track", Description: "XMusic 下一首"}, c.Next},
		{"CmdOrCtrl+Alt+L", mygo.GlobalShortcutOptions{ID: "xmusic-toggle-lyrics", Description: "显示 / 隐藏桌面歌词"}, func() { c.ToggleDesktopLyrics() }},
		{"CmdOrCtrl+Alt+M", mygo.GlobalShortcutOptions{ID: "xmusic-toggle-mini", Description: "切换迷你播放器（小窗）"}, func() { c.ToggleMiniPlayer() }},
		{"CmdOrCtrl+Alt+S", mygo.GlobalShortcutOptions{ID: "xmusic-toggle-strip", Description: "切换极简歌词条"}, func() { c.ToggleStripMode() }},
		{"CmdOrCtrl+Alt+K", mygo.GlobalShortcutOptions{ID: "xmusic-toggle-lyrics-lock", Description: "锁定 / 解锁桌面歌词"}, func() { c.ToggleLyricsLocked() }},
	}
	registered := false
	for _, b := range bindings {
		if err := mygo.GlobalShortcut.RegisterWith(b.acc, b.opts, b.fn); err != nil {
			slog.Warn("native global shortcut skipped", "acc", b.acc, "err", err)
		} else {
			registered = true
		}
	}
	if registered {
		c.mu.Lock()
		c.shortcutsInit = true
		c.mu.Unlock()
	}
}

func (c *Controller) initThumbBar() {
	c.mu.Lock()
	win := c.mainWin
	c.mu.Unlock()
	if win == nil || win.IsDestroyed() {
		return
	}
	playing := c.IsPlaying.Peek()
	if err := win.SetThumbBar(c.thumbButtons(playing)); err != nil {
		if !errors.Is(err, errors.ErrUnsupported) {
			slog.Debug("native thumbbar skipped", "err", err)
		}
		return
	}
	c.mu.Lock()
	c.thumbReady = true
	c.lastThumbPlay = playing
	c.mu.Unlock()
}

func (c *Controller) thumbButtons(isPlaying bool) []mygo.ThumbButton {
	playIcon := ThumbPlayIconPNG()
	playTip := "播放"
	if isPlaying {
		playIcon = ThumbPauseIconPNG()
		playTip = "暂停"
	}
	return []mygo.ThumbButton{
		{Icon: ThumbPrevIconPNG(), ToolTip: "上一首", Click: func(*mygo.ThumbButton, *mygo.Window) { c.Prev() }},
		{Icon: playIcon, ToolTip: playTip, Click: func(*mygo.ThumbButton, *mygo.Window) { c.TogglePlay() }},
		{Icon: ThumbNextIconPNG(), ToolTip: "下一首", Click: func(*mygo.ThumbButton, *mygo.Window) { c.Next() }},
	}
}

func (c *Controller) syncMediaChrome() {
	playing := c.IsPlaying.Peek()
	c.syncNowPlaying()
	c.syncTrayPlayback(playing)

	c.mu.Lock()
	h := c.hooks
	ready := c.thumbReady
	changed := c.lastThumbPlay != playing
	if changed {
		c.lastThumbPlay = playing
	}
	win := c.mainWin
	c.mu.Unlock()

	if h.SetThumbBar != nil && changed {
		h.SetThumbBar(playing)
	}
	if ready && changed && win != nil && !win.IsDestroyed() {
		_ = win.SetThumbBar(c.thumbButtons(playing))
	}
}

func (c *Controller) syncTrayPlayback(playing bool) {
	c.mu.Lock()
	label := formatTrackLabel(c.currentTrack)
	changed := !c.lastTrayInit || c.lastTrayLabel != label || c.lastTrayPlay != playing
	if changed {
		c.lastTrayInit = true
		c.lastTrayLabel = label
		c.lastTrayPlay = playing
	}
	c.mu.Unlock()
	if changed {
		c.refreshTrayMenu()
	}
}

func (c *Controller) syncNowPlaying() {
	c.mu.Lock()
	tr := c.currentTrack
	c.mu.Unlock()
	playing := c.IsPlaying.Peek()
	posMS := c.engine.PositionMS()
	now := time.Now()

	if tr.ID == "" && tr.Title == "" {
		c.mu.Lock()
		was := c.lastNPActive
		c.lastNPActive = false
		c.lastNPTrackKey = ""
		c.mu.Unlock()
		if was {
			mygo.NowPlaying.Clear()
		}
		return
	}

	pbState := mygo.PlaybackPaused
	if playing {
		pbState = mygo.PlaybackPlaying
	}
	key := tr.ID + "|" + tr.Title + "|" + tr.Artist + "|" + tr.CoverURL
	var art []byte
	if tr.CoverURL != "" && c.covers != nil {
		c.covers.SetActiveRawURL(tr.CoverURL)
		art = c.covers.PeekRaw(tr.CoverURL)
	}

	c.mu.Lock()
	trackChanged := !c.lastNPActive || c.lastNPTrackKey != key
	playChanged := c.lastNPPlay != playing
	expected := c.lastNPPosMS
	if c.lastNPPlay && !c.lastNPTime.IsZero() {
		expected += now.Sub(c.lastNPTime).Milliseconds()
	}
	drift := posMS - expected
	if drift < 0 {
		drift = -drift
	}
	seekJumped := !trackChanged && drift > 2000
	if trackChanged || playChanged || seekJumped {
		c.lastNPActive = true
		c.lastNPTrackKey = key
		c.lastNPPlay = playing
		c.lastNPPosMS = posMS
		c.lastNPTime = now
	}
	c.mu.Unlock()

	if trackChanged && len(art) == 0 && tr.CoverURL != "" && c.covers != nil {
		coverURL := tr.CoverURL
		trackKey := key
		go func() {
			if data := c.covers.LoadRaw(coverURL); len(data) > 0 {
				c.mu.Lock()
				stillCurrent := c.lastNPActive && c.lastNPTrackKey == trackKey
				if stillCurrent {
					c.lastNPTrackKey = "" // force NowPlaying.Set update with artwork
				}
				c.mu.Unlock()
				if stillCurrent {
					c.syncNowPlaying()
				}
			}
		}()
	}

	pos := time.Duration(max(0, posMS)) * time.Millisecond
	dur := time.Duration(max(0, tr.DurationMS)) * time.Millisecond
	if trackChanged {
		mygo.NowPlaying.Set(mygo.NowPlayingInfo{
			Title:    tr.Title,
			Artist:   tr.Artist,
			Album:    tr.Album,
			Artwork:  art,
			Duration: dur,
			Position: pos,
			Rate:     1.0,
			State:    pbState,
			Commands: nowPlayingCommands,
		})
		return
	}
	if playChanged || seekJumped {
		mygo.NowPlaying.SetPlayback(pbState, pos)
	}
}

// Close persists preferences, halts the ticker, unregisters system hooks, and closes audio.
func (c *Controller) Close() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	hooks := c.cleanupHooks
	c.cleanupHooks = nil
	tray := c.tray
	c.tray = nil
	shortcutsInit := c.shortcutsInit
	c.shortcutsInit = false
	npActive := c.lastNPActive
	c.lastNPActive = false
	prefs := c.prefs
	c.mu.Unlock()

	c.stopTicker()
	c.cancel()
	for _, fn := range hooks {
		if fn != nil {
			fn()
		}
	}
	if shortcutsInit {
		mygo.GlobalShortcut.UnregisterAll()
	}
	if npActive {
		mygo.NowPlaying.Clear()
	}
	if tray != nil {
		tray.Destroy()
	}
	if c.engine != nil {
		c.engine.Close()
	}
	c.prefsWG.Wait()
	_ = SaveNativePrefs(c.dataDir, prefs)
}

func (c *Controller) savePrefsAsync(prefs NativePrefs) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.prefsWG.Add(1)
	dataDir := c.dataDir
	c.mu.Unlock()
	go func() {
		defer c.prefsWG.Done()
		_ = SaveNativePrefs(dataDir, prefs)
	}()
}

func fileExists(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	st, err := os.Stat(path)
	return err == nil && !st.IsDir() && st.Size() > 0
}

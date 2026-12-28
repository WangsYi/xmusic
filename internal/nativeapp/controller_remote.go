//go:build xmusic_remote

package nativeapp

import (
	"context"
	"fmt"
	"math/rand"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"xmusic/internal/audioplayer"
	"xmusic/internal/domain"
	"xmusic/internal/remoteclient"
)

// Controller drives the pure-Go GPU desktop/mobile UI against a REMOTE XMusic server
// over HTTPS REST APIs. Built with -tags xmusic_remote, it completely excludes
// internal/app, modernc.org/sqlite, goja, charts, catalog, and scrapers.
type Controller struct {
	remote  *remoteclient.Client
	engine  audioplayer.Backend
	covers  *CoverCache
	dataDir string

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

	LyricLines       *ui.Signal[[]LyricLine]
	LyricOffsetMS    *ui.Signal[int]
	ActiveLineIdx    *ui.Signal[int]
	LineProgress     *ui.Signal[float64]
	LyricsLoading    *ui.Signal[bool]
	LyricsError      *ui.Signal[string]
	CurrentLyricText *ui.Memo[string]
	NextLyricText    *ui.Memo[string]

	Queue      *ui.Signal[[]TrackRef]
	QueueIndex *ui.Signal[int]

	RoamMode        *ui.Signal[RoamMode]
	DailyTracks     *ui.Signal[[]TrackRef]
	RoamTracks      *ui.Signal[[]TrackRef]
	DiscoverLoading *ui.Signal[bool]

	Charts           *ui.Signal[[]domain.PlatformChart]
	SelectedChartID  *ui.Signal[string]
	ChartItems       *ui.Signal[[]domain.PlatformChartItem]
	ChartsLoading    *ui.Signal[bool]
	ChartsRefreshing *ui.Signal[bool]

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

	SearchQuery   *ui.Signal[string]
	SearchSource  *ui.Signal[string]
	SearchSources *ui.Signal[[]SearchSourceOption]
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

	BiliStatus *ui.Signal[BiliStatusSummary]
	SyncStatus *ui.Signal[CatalogSyncSummary]

	mu            sync.Mutex
	prefs         NativePrefs
	hooks         OverlayHooks
	uiCtx         *ui.Context
	postFn        func(func())
	mainWin       *mygo.Window
	bootstrapDir  string
	queue         []TrackRef
	queueIdx      int
	currentTrack  TrackRef
	lyricLines    []LyricLine
	lyricOffsetMS int
	searchPage    int
	searchSeq     uint64
	playGen       atomic.Uint64
	toastSeq      atomic.Int64
	coverTickSeq  atomic.Int64
	closed        bool
	allPlaylists  []domain.Playlist

	tickMu       sync.Mutex
	tickCancel   context.CancelFunc
	tickOn       bool
	inBackground atomic.Bool

	tray          *mygo.Tray
	cleanupHooks  []func()
	shortcutsInit bool
	lastNPKey     string
	lastNPActive  bool
	lastNPPlay    bool

	ctx    context.Context
	cancel context.CancelFunc
	rng    *rand.Rand
}

// NewRemote creates a Controller talking exclusively to a remote XMusic server via remoteclient.Client.
func NewRemote(remote *remoteclient.Client, dataDir, ffmpegPath string) *Controller {
	ctx, cancel := context.WithCancel(context.Background())
	prefs := LoadNativePrefs(dataDir)
	if strings.TrimSpace(ffmpegPath) == "" && runtime.GOOS != "android" && runtime.GOOS != "ios" {
		if p, err := exec.LookPath("ffmpeg"); err == nil {
			ffmpegPath = p
		}
	}

	c := &Controller{
		remote:  remote,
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

		Charts:           ui.NewSignalFunc([]domain.PlatformChart(nil), nil),
		SelectedChartID:  ui.NewSignal(""),
		ChartItems:       ui.NewSignalFunc([]domain.PlatformChartItem(nil), nil),
		ChartsLoading:    ui.NewSignal(false),
		ChartsRefreshing: ui.NewSignal(false),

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

		SearchQuery:   ui.NewSignal(""),
		SearchSource:  ui.NewSignal("local"),
		SearchSources: ui.NewSignalFunc([]SearchSourceOption{{ID: "local", Name: "曲库", Local: true}, {ID: "bilibili", Name: "Bilibili"}, {ID: "youtube", Name: "YouTube"}}, nil),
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

		BiliStatus: ui.NewSignal(BiliStatusSummary{}),
		SyncStatus: ui.NewSignal(CatalogSyncSummary{SyncEnabled: true, IntervalHours: 2, CachePolicy: "cache_on_play", CacheMaxL2MB: 20480}),
		queueIdx:   -1,
	}

	c.CurrentLyricText = ui.NewMemo(func() string {
		idx := c.ActiveLineIdx.Get()
		lines := c.LyricLines.Get()
		if idx >= 0 && idx < len(lines) {
			return lines[idx].Text
		}
		return ""
	})
	c.NextLyricText = ui.NewMemo(func() string {
		idx := c.ActiveLineIdx.Get()
		lines := c.LyricLines.Get()
		if next := idx + 1; next >= 0 && next < len(lines) {
			return lines[next].Text
		}
		return ""
	})

	origin := ""
	if remote != nil {
		origin = remote.ServerURL()
	}
	c.covers = NewCoverCache(origin, nil, func(rawURL string, entry *CoverEntry) {
		tick := c.coverTickSeq.Add(1)
		c.postUI(func() {
			c.CoverTick.Set(tick)
			if c.currentTrack.CoverURL == rawURL && entry != nil {
				c.AmbientColors.Set(entry.Palette)
				c.syncNowPlaying()
			}
		})
	})

	c.engine = audioplayer.NewDefault(ffmpegPath, audioplayer.Callbacks{
		OnEnded: func(trackID string) {
			c.handleEnded(trackID)
		},
		OnError: func(trackID string, err error) {
			c.handleError(trackID, err)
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
	return c
}

func (c *Controller) DisplayDataDir() string {
	if c.remote != nil && c.remote.ServerURL() != "" {
		return "远端服务器：" + c.remote.ServerURL()
	}
	return c.dataDir
}

func (c *Controller) SetBootstrapDir(dir string) {
	c.mu.Lock()
	c.bootstrapDir = dir
	c.mu.Unlock()
}

func (c *Controller) ChangeDataDir(newDir string) error {
	c.showToast("远端版使用服务器数据，无需本地数据目录", false)
	return nil
}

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

func (c *Controller) Covers() *CoverCache { return c.covers }

func (c *Controller) CoverBitmap(rawURL string) *ui.Bitmap {
	if c.covers == nil {
		return nil
	}
	return c.covers.Get(c.resolveCover(rawURL))
}

func (c *Controller) resolveCover(raw string) string {
	if c.remote != nil {
		return c.remote.ResolveURL(raw)
	}
	return raw
}

func (c *Controller) AttachUI(ctx *ui.Context) {
	c.mu.Lock()
	c.uiCtx = ctx
	c.mu.Unlock()
}

func (c *Controller) SetPostFunc(fn func(func())) {
	c.mu.Lock()
	c.postFn = fn
	c.mu.Unlock()
}

func (c *Controller) AttachMainWindow(win *mygo.Window) {
	c.mu.Lock()
	c.mainWin = win
	c.mu.Unlock()
}

func (c *Controller) MainWindow() *mygo.Window {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.mainWin
}

func (c *Controller) SetOverlayHooks(hooks OverlayHooks) {
	c.mu.Lock()
	c.hooks = hooks
	c.mu.Unlock()
}

func (c *Controller) PrefsSnapshot() NativePrefs {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.prefs
}

func (c *Controller) savePrefsAsync() {
	c.mu.Lock()
	prefs := c.prefs
	c.mu.Unlock()
	go func() { _ = SaveNativePrefs(c.dataDir, prefs) }()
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
		t := time.NewTimer(3500 * time.Millisecond)
		defer t.Stop()
		select {
		case <-c.ctx.Done():
		case <-t.C:
			c.postUI(func() {
				if c.Toast.Peek().ID == id {
					c.Toast.Set(ToastMessage{})
				}
			})
		}
	}()
}

func (c *Controller) Bootstrap() {
	c.RefreshDiscover(false)
	c.RefreshCharts()
	c.RefreshLibrary()
	c.RefreshPlaylists()
	c.RefreshBiliStatus()
	c.RefreshSyncStatus()
	c.refreshSources()
}

func (c *Controller) refreshSources() {
	if c.remote == nil {
		return
	}
	go func() {
		list, err := c.remote.ListSources(c.ctx)
		if err != nil || len(list) == 0 {
			return
		}
		opts := []SearchSourceOption{{ID: "local", Name: "曲库", Local: true}}
		for _, s := range list {
			opts = append(opts, SearchSourceOption{ID: s.ID, Name: s.Name})
		}
		c.postUI(func() { c.SearchSources.Set(opts) })
	}()
}

// --- Playback & Queue ---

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

func (c *Controller) PlayTrack(tr TrackRef) {
	c.mu.Lock()
	found := -1
	for i, q := range c.queue {
		if q.ID == tr.ID {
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
	cp := append([]TrackRef(nil), c.queue...)
	cp = append(cp, tr)
	idx := len(cp) - 1
	c.queue = cp
	c.queueIdx = idx
	c.mu.Unlock()
	c.postUI(func() {
		c.Queue.Set(cp)
		c.QueueIndex.Set(idx)
	})
	c.startTrack(tr)
}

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

func (c *Controller) RemoveFromQueue(index int) {
	c.mu.Lock()
	if index < 0 || index >= len(c.queue) {
		c.mu.Unlock()
		return
	}
	cp := append([]TrackRef(nil), c.queue[:index]...)
	cp = append(cp, c.queue[index+1:]...)
	c.queue = cp
	if c.queueIdx >= len(cp) {
		c.queueIdx = len(cp) - 1
	}
	idx := c.queueIdx
	c.mu.Unlock()
	c.postUI(func() {
		c.Queue.Set(cp)
		c.QueueIndex.Set(idx)
	})
}

func (c *Controller) ClearQueue() {
	c.mu.Lock()
	c.queue = nil
	c.queueIdx = -1
	c.mu.Unlock()
	c.stopTicker()
	c.engine.Stop()
	c.postUI(func() {
		c.Queue.Set(nil)
		c.QueueIndex.Set(-1)
		c.IsPlaying.Set(false)
		c.IsPaused.Set(false)
		c.CurrentTrack.Set(TrackRef{})
	})
}

func (c *Controller) startTrack(tr TrackRef) {
	if c.remote == nil || tr.ID == "" {
		return
	}
	gen := c.playGen.Add(1)
	tr.CoverURL = c.resolveCover(tr.CoverURL)
	c.mu.Lock()
	c.currentTrack = tr
	c.lyricLines = nil
	c.lyricOffsetMS = 0
	c.mu.Unlock()

	c.postUI(func() {
		c.CurrentTrack.Set(tr)
		c.DurationMS.Set(tr.DurationMS)
		c.PositionMS.Set(0)
		c.IsBuffering.Set(true)
		c.PlaybackError.Set("")
		c.LyricLines.Set(nil)
		c.ActiveLineIdx.Set(-1)
		c.LineProgress.Set(0)
	})

	if tr.CoverURL != "" && c.covers != nil {
		if entry := c.covers.GetEntry(tr.CoverURL); entry != nil {
			c.postUI(func() { c.AmbientColors.Set(entry.Palette) })
		}
	}

	c.loadLyrics(tr.ID, false)

	go func() {
		src := audioplayer.PlaySource{
			TrackID:   tr.ID,
			StreamURL: c.remote.StreamURL(tr.ID),
			Headers:   c.remote.StreamHeaders(),
		}
		if c.playGen.Load() != gen {
			return
		}
		if err := c.engine.Play(src); err != nil {
			if c.playGen.Load() != gen {
				return
			}
			c.postUI(func() {
				c.IsBuffering.Set(false)
				c.IsPlaying.Set(false)
				c.PlaybackError.Set(err.Error())
			})
			c.showToast("播放失败: "+err.Error(), true)
			return
		}
		if c.playGen.Load() != gen {
			return
		}
		c.postUI(func() {
			c.IsBuffering.Set(false)
			c.IsPlaying.Set(true)
			c.IsPaused.Set(false)
		})
		c.startTicker()
		c.syncNowPlaying()
		go c.remote.RecordPlayEvent(c.ctx, tr.ID, 0, "play_start")
		// Prefetch next track softly on the server.
		c.mu.Lock()
		nextIdx := c.queueIdx + 1
		var nextID string
		if nextIdx >= 0 && nextIdx < len(c.queue) {
			nextID = c.queue[nextIdx].ID
		}
		c.mu.Unlock()
		if nextID != "" {
			go c.remote.Prefetch(c.ctx, nextID)
		}
	}()
}

func (c *Controller) TogglePlay() {
	if c.engine.IsPlaying() {
		c.engine.Pause()
		c.stopTicker()
		c.postUI(func() {
			c.IsPlaying.Set(false)
			c.IsPaused.Set(true)
		})
		c.syncNowPlaying()
		return
	}
	if c.engine.IsPaused() {
		c.engine.Resume()
		c.startTicker()
		c.postUI(func() {
			c.IsPlaying.Set(true)
			c.IsPaused.Set(false)
		})
		c.syncNowPlaying()
		return
	}
	c.mu.Lock()
	cur := c.currentTrack
	q := c.queue
	idx := c.queueIdx
	c.mu.Unlock()
	if cur.ID != "" {
		c.startTrack(cur)
	} else if len(q) > 0 {
		if idx < 0 || idx >= len(q) {
			idx = 0
		}
		c.PlayQueueIndex(idx)
	}
}

func (c *Controller) Seek(posMS int64) {
	if posMS < 0 {
		posMS = 0
	}
	if err := c.engine.Seek(posMS); err != nil {
		c.showToast("跳转失败: "+err.Error(), true)
		return
	}
	c.postUI(func() { c.PositionMS.Set(posMS) })
	c.updateLyricCursor(posMS)
}

func (c *Controller) Prev() {
	if c.engine.PositionMS() > 3000 {
		c.Seek(0)
		return
	}
	c.mu.Lock()
	if len(c.queue) == 0 {
		c.mu.Unlock()
		return
	}
	idx := c.queueIdx - 1
	if idx < 0 {
		idx = len(c.queue) - 1
	}
	c.queueIdx = idx
	tr := c.queue[idx]
	c.mu.Unlock()
	c.postUI(func() { c.QueueIndex.Set(idx) })
	c.startTrack(tr)
}

func (c *Controller) Next() {
	c.mu.Lock()
	if len(c.queue) == 0 {
		c.mu.Unlock()
		return
	}
	mode := c.prefs.PlayMode
	idx := c.queueIdx
	switch mode {
	case PlayModeShuffle:
		if len(c.queue) > 1 {
			idx = c.rng.Intn(len(c.queue))
		}
	case PlayModeRepeat:
		// stay on current
	default:
		idx++
		if idx >= len(c.queue) {
			idx = 0
		}
	}
	c.queueIdx = idx
	tr := c.queue[idx]
	c.mu.Unlock()
	c.postUI(func() { c.QueueIndex.Set(idx) })
	c.startTrack(tr)
}

func (c *Controller) handleEnded(trackID string) {
	c.mu.Lock()
	cur := c.currentTrack.ID
	auto := c.prefs.Autoplay
	c.mu.Unlock()
	if cur != "" && cur != trackID {
		return
	}
	if auto {
		c.Next()
	} else {
		c.stopTicker()
		c.postUI(func() {
			c.IsPlaying.Set(false)
			c.IsPaused.Set(false)
		})
	}
}

func (c *Controller) handleError(trackID string, err error) {
	c.stopTicker()
	c.postUI(func() {
		if c.currentTrack.ID == trackID {
			c.IsPlaying.Set(false)
			c.IsBuffering.Set(false)
			c.PlaybackError.Set(err.Error())
		}
	})
	c.showToast("播放错误: "+err.Error(), true)
}

func (c *Controller) SetVolume(v float64) {
	if v < 0 {
		v = 0
	} else if v > 1 {
		v = 1
	}
	c.engine.SetVolume(v)
	c.mu.Lock()
	c.prefs.Volume = v
	c.mu.Unlock()
	c.postUI(func() { c.Volume.Set(v) })
	c.savePrefsAsync()
}

func (c *Controller) ToggleMute() {
	c.mu.Lock()
	next := !c.prefs.Muted
	c.prefs.Muted = next
	c.mu.Unlock()
	c.engine.SetMuted(next)
	c.postUI(func() { c.Muted.Set(next) })
	c.savePrefsAsync()
}

func (c *Controller) CyclePlayMode() {
	c.mu.Lock()
	var next PlayMode
	switch c.prefs.PlayMode {
	case PlayModeSequence:
		next = PlayModeShuffle
	case PlayModeShuffle:
		next = PlayModeRepeat
	default:
		next = PlayModeSequence
	}
	c.prefs.PlayMode = next
	c.mu.Unlock()
	c.postUI(func() { c.PlayMode.Set(next) })
	c.savePrefsAsync()
}

func (c *Controller) SetAutoplay(on bool) {
	c.mu.Lock()
	c.prefs.Autoplay = on
	c.mu.Unlock()
	c.postUI(func() { c.Autoplay.Set(on) })
	c.savePrefsAsync()
}

func (c *Controller) SetReplayGainEnabled(on bool) {
	c.engine.SetReplayGainEnabled(on)
	c.mu.Lock()
	c.prefs.ReplayGainEnabled = on
	c.mu.Unlock()
	c.postUI(func() { c.ReplayGainEnabled.Set(on) })
	c.savePrefsAsync()
}

// --- 60fps Lyric Clock (stops at 0% idle CPU when paused) ---

// SetBackground pauses the 33ms lyric/meter UI ticker while the app is backgrounded or screen-off.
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
		c.updateLyricCursor(pos)
		c.postUI(func() { c.PositionMS.Set(pos) })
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
	tctx, tcancel := context.WithCancel(c.ctx)
	c.tickCancel = tcancel
	c.tickOn = true
	c.tickMu.Unlock()

	go func() {
		tk := time.NewTicker(33 * time.Millisecond)
		defer tk.Stop()
		for {
			select {
			case <-tctx.Done():
				return
			case <-tk.C:
				if !c.engine.IsPlaying() {
					continue
				}
				pos := c.engine.PositionMS()
				lv := c.engine.Levels()
				c.updateLyricCursor(pos)
				c.postUI(func() {
					c.PositionMS.Set(pos)
					c.AudioLevels.Set(AudioLevels{RMS: lv.RMS, Peak: lv.Peak, Bass: lv.Bass, Mid: lv.Mid, High: lv.High})
				})
			}
		}
	}()
}

func (c *Controller) stopTicker() {
	c.tickMu.Lock()
	if c.tickCancel != nil {
		c.tickCancel()
		c.tickCancel = nil
	}
	c.tickOn = false
	c.tickMu.Unlock()
}

func (c *Controller) loadLyrics(trackID string, force bool) {
	if c.remote == nil || trackID == "" {
		return
	}
	c.postUI(func() {
		c.LyricsLoading.Set(true)
		c.LyricsError.Set("")
	})
	go func() {
		rec, err := c.remote.GetLyrics(c.ctx, trackID, force)
		c.mu.Lock()
		stillCurrent := c.currentTrack.ID == trackID
		c.mu.Unlock()
		if !stillCurrent {
			return
		}
		if err != nil {
			c.postUI(func() {
				c.LyricsLoading.Set(false)
				c.LyricsError.Set(err.Error())
			})
			return
		}
		var lines []LyricLine
		offset := 0
		if rec != nil {
			lines, offset = ParseLRC(rec.Content, rec.Translation, rec.Romaji)
			if rec.OffsetMS != 0 {
				offset = rec.OffsetMS
			}
		}
		c.mu.Lock()
		c.lyricLines = lines
		c.lyricOffsetMS = offset
		c.mu.Unlock()
		c.postUI(func() {
			c.LyricsLoading.Set(false)
			c.LyricLines.Set(lines)
			c.LyricOffsetMS.Set(offset)
		})
		c.updateLyricCursor(c.engine.PositionMS())
	}()
}

func (c *Controller) RefetchLyrics() {
	c.mu.Lock()
	id := c.currentTrack.ID
	c.mu.Unlock()
	if id != "" {
		c.loadLyrics(id, true)
	}
}

func (c *Controller) AdjustLyricOffset(deltaMS int) {
	c.mu.Lock()
	c.lyricOffsetMS += deltaMS
	off := c.lyricOffsetMS
	c.mu.Unlock()
	c.postUI(func() { c.LyricOffsetMS.Set(off) })
	c.updateLyricCursor(c.engine.PositionMS())
}

func (c *Controller) updateLyricCursor(posMS int64) {
	c.mu.Lock()
	lines := c.lyricLines
	off := c.lyricOffsetMS
	c.mu.Unlock()
	if len(lines) == 0 {
		return
	}
	eff := posMS + int64(off)
	idx := -1
	for i := range lines {
		if lines[i].TimeMS <= eff {
			idx = i
		} else {
			break
		}
	}
	var prog float64
	if idx >= 0 {
		start := lines[idx].TimeMS
		end := start + 4000
		if idx+1 < len(lines) {
			end = lines[idx+1].TimeMS
		}
		if end > start {
			prog = float64(eff-start) / float64(end-start)
			if prog < 0 {
				prog = 0
			} else if prog > 1 {
				prog = 1
			}
		}
	}
	c.postUI(func() {
		c.ActiveLineIdx.Set(idx)
		c.LineProgress.Set(prog)
	})
}

// --- Track Actions ---

func (c *Controller) ToggleStar(trackID string) {
	if c.remote == nil || trackID == "" {
		return
	}
	go func() {
		tv, err := c.remote.GetTrack(c.ctx, trackID)
		if err != nil {
			c.showToast("操作失败: "+err.Error(), true)
			return
		}
		next := !tv.IsStarred
		if err := c.remote.SetStar(c.ctx, trackID, next); err != nil {
			c.showToast("收藏操作失败: "+err.Error(), true)
			return
		}
		c.mu.Lock()
		if c.currentTrack.ID == trackID {
			c.currentTrack.IsStarred = next
			cur := c.currentTrack
			c.mu.Unlock()
			c.postUI(func() { c.CurrentTrack.Set(cur) })
		} else {
			c.mu.Unlock()
		}
		c.RefreshLibrary()
	}()
}

func (c *Controller) ToggleDislike(trackID string) {
	if c.remote == nil || trackID == "" {
		return
	}
	go func() {
		if err := c.remote.SetDislike(c.ctx, trackID, true); err != nil {
			c.showToast("操作失败: "+err.Error(), true)
			return
		}
		c.showToast("已减少此类推荐", false)
		if c.currentTrack.ID == trackID {
			c.Next()
		}
	}()
}

func (c *Controller) TogglePin(trackID string) {
	if c.remote == nil || trackID == "" {
		return
	}
	go func() {
		tv, err := c.remote.GetTrack(c.ctx, trackID)
		if err != nil {
			return
		}
		if err := c.remote.SetPin(c.ctx, trackID, !tv.IsPinned); err != nil {
			c.showToast("置顶失败: "+err.Error(), true)
			return
		}
		c.RefreshLibrary()
	}()
}

func (c *Controller) CacheTrack(trackID string) {
	if c.remote == nil || trackID == "" {
		return
	}
	go func() {
		if err := c.remote.CacheTrack(c.ctx, trackID); err != nil {
			c.showToast("缓存入队失败: "+err.Error(), true)
			return
		}
		c.showToast("已通知服务器缓存此曲目", false)
	}()
}

func (c *Controller) SwapArtistTitle(trackID string) {
	if c.remote == nil || trackID == "" {
		return
	}
	go func() {
		if err := c.remote.SwapArtistTitle(c.ctx, trackID); err != nil {
			c.showToast("交换失败: "+err.Error(), true)
			return
		}
		c.RefreshLibrary()
		c.showToast("已交换歌手 / 歌名", false)
	}()
}

// --- Views Data Loaders ---

func (c *Controller) SetTab(tab NavTab) {
	c.mu.Lock()
	c.prefs.LastTab = tab
	c.mu.Unlock()
	c.postUI(func() { c.ActiveTab.Set(tab) })
	c.savePrefsAsync()
}

func (c *Controller) SetNowPlayingOpen(open bool) {
	c.postUI(func() { c.NowPlayingOpen.Set(open) })
}

func (c *Controller) SetQueueDrawerOpen(open bool) {
	c.postUI(func() { c.QueueDrawerOpen.Set(open) })
}

func (c *Controller) SetRoamMode(mode RoamMode) {
	c.postUI(func() { c.RoamMode.Set(mode) })
	c.RefreshDiscover(true)
}

func (c *Controller) RefreshDiscover(force bool) {
	if c.remote == nil {
		return
	}
	mode := string(c.RoamMode.Peek())
	c.postUI(func() { c.DiscoverLoading.Set(true) })
	go func() {
		tracks, err := c.remote.Recommend(c.ctx, mode, 20, force)
		c.postUI(func() { c.DiscoverLoading.Set(false) })
		if err != nil {
			c.showToast("获取推荐失败: "+err.Error(), true)
			return
		}
		refs := make([]TrackRef, 0, len(tracks))
		for _, rt := range tracks {
			r := TrackRefFromView(rt.TrackView)
			r.CoverURL = c.resolveCover(r.CoverURL)
			r.Reason = rt.Reason
			refs = append(refs, r)
		}
		c.postUI(func() {
			c.DailyTracks.Set(refs)
			c.RoamTracks.Set(refs)
		})
	}()
}

func (c *Controller) RefreshCharts() {
	if c.remote == nil {
		return
	}
	c.postUI(func() { c.ChartsLoading.Set(true) })
	go func() {
		list, err := c.remote.ListCharts(c.ctx)
		c.postUI(func() { c.ChartsLoading.Set(false) })
		if err != nil {
			c.showToast("获取榜单失败: "+err.Error(), true)
			return
		}
		for i := range list {
			list[i].CoverURL = c.resolveCover(list[i].CoverURL)
		}
		c.postUI(func() { c.Charts.Set(list) })
		sel := c.SelectedChartID.Peek()
		if sel == "" && len(list) > 0 {
			c.SelectChart(list[0].ID)
		} else if sel != "" {
			c.SelectChart(sel)
		}
	}()
}

func (c *Controller) SelectChart(chartID string) {
	if c.remote == nil || chartID == "" {
		return
	}
	c.postUI(func() {
		c.SelectedChartID.Set(chartID)
		c.ChartsLoading.Set(true)
	})
	go func() {
		detail, err := c.remote.GetChart(c.ctx, chartID)
		c.postUI(func() { c.ChartsLoading.Set(false) })
		if err != nil || detail == nil {
			return
		}
		items := detail.Items
		for i := range items {
			items[i].CoverURL = c.resolveCover(items[i].CoverURL)
		}
		c.postUI(func() { c.ChartItems.Set(items) })
	}()
}

func (c *Controller) PlayChartItem(itemID string) {
	if c.remote == nil || itemID == "" {
		return
	}
	c.showToast("正在解析榜单曲目…", false)
	go func() {
		res, err := c.remote.PlayChartItem(c.ctx, itemID)
		if err != nil || res == nil || res.Track == nil {
			msg := "解析失败"
			if err != nil {
				msg += ": " + err.Error()
			}
			c.showToast(msg, true)
			return
		}
		tr := TrackRefFromView(*res.Track)
		if len(res.QueueTracks) > 0 {
			q := make([]TrackRef, 0, len(res.QueueTracks))
			idx := 0
			for i, tv := range res.QueueTracks {
				r := TrackRefFromView(tv)
				r.CoverURL = c.resolveCover(r.CoverURL)
				if r.ID == tr.ID {
					idx = i
				}
				q = append(q, r)
			}
			c.PlayQueue(q, idx)
			return
		}
		c.PlayTrack(tr)
	}()
}

func (c *Controller) PlayAllChart(chartID string) {
	items := c.ChartItems.Peek()
	if len(items) == 0 {
		return
	}
	c.PlayChartItem(items[0].ID)
}

func (c *Controller) SetLibraryFilter(f LibraryFilterState) {
	c.postUI(func() { c.LibraryFilter.Set(f) })
	c.RefreshLibrary()
}

func (c *Controller) RefreshLibrary() {
	if c.remote == nil {
		return
	}
	f := c.LibraryFilter.Peek()
	c.postUI(func() { c.LibraryLoading.Set(true) })
	go func() {
		q := url.Values{"limit": {"200"}, "offset": {"0"}}
		if f.Scope != "" {
			q.Set("scope", string(f.Scope))
		}
		if f.Query != "" {
			q.Set("q", f.Query)
		}
		if f.Genre != "" {
			q.Set("genre", f.Genre)
		}
		if f.Mood != "" {
			q.Set("mood", f.Mood)
		}
		if f.Artist != "" {
			q.Set("artist", f.Artist)
		}
		if f.Language != "" {
			q.Set("language", f.Language)
		}
		if f.Sort != "" {
			q.Set("sort", f.Sort)
		}
		res, err := c.remote.BrowseLibrary(c.ctx, q)
		facets, _ := c.remote.LibraryFacets(c.ctx, string(f.Scope))
		c.postUI(func() { c.LibraryLoading.Set(false) })
		if err != nil {
			c.showToast("读取曲库失败: "+err.Error(), true)
			return
		}
		refs := make([]TrackRef, 0, len(res.Items))
		for _, tv := range res.Items {
			r := TrackRefFromView(tv)
			r.CoverURL = c.resolveCover(r.CoverURL)
			refs = append(refs, r)
		}
		c.postUI(func() {
			c.LibraryTracks.Set(refs)
			c.LibraryTotal.Set(res.Total)
			if facets != nil {
				c.LibraryFacets.Set(facets)
			}
		})
	}()
}

func (c *Controller) SetPlaylistFilter(f PlaylistFilter) {
	c.postUI(func() { c.PlaylistFilter.Set(f) })
	c.applyPlaylistFilter()
}

func (c *Controller) applyPlaylistFilter() {
	f := c.PlaylistFilter.Peek()
	c.mu.Lock()
	all := append([]domain.Playlist(nil), c.allPlaylists...)
	c.mu.Unlock()
	filtered := make([]domain.Playlist, 0, len(all))
	for _, p := range all {
		switch f {
		case PlaylistSmart:
			if p.Kind != "smart" {
				continue
			}
		case PlaylistPublic:
			if !p.IsPublic {
				continue
			}
		case PlaylistImported:
			if p.Kind != "imported" {
				continue
			}
		case PlaylistMine:
			if p.Kind == "smart" || p.IsPublic {
				continue
			}
		}
		filtered = append(filtered, p)
	}
	c.postUI(func() { c.Playlists.Set(filtered) })
}

func (c *Controller) RefreshPlaylists() {
	if c.remote == nil {
		return
	}
	c.postUI(func() { c.PlaylistsLoading.Set(true) })
	go func() {
		pls, err := c.remote.ListPlaylists(c.ctx)
		c.postUI(func() { c.PlaylistsLoading.Set(false) })
		if err != nil {
			return
		}
		for i := range pls {
			pls[i].CoverURL = c.resolveCover(pls[i].CoverURL)
		}
		c.mu.Lock()
		c.allPlaylists = pls
		c.mu.Unlock()
		c.applyPlaylistFilter()
		sel := c.SelectedPlaylistID.Peek()
		if sel == "" && len(pls) > 0 {
			c.SelectPlaylist(pls[0].ID)
		} else if sel != "" {
			c.SelectPlaylist(sel)
		}
	}()
}

func (c *Controller) SelectPlaylist(id string) {
	if c.remote == nil || id == "" {
		return
	}
	c.postUI(func() {
		c.SelectedPlaylistID.Set(id)
		c.PlaylistsLoading.Set(true)
	})
	go func() {
		_, tracks, err := c.remote.GetPlaylist(c.ctx, id)
		c.postUI(func() { c.PlaylistsLoading.Set(false) })
		if err != nil {
			return
		}
		refs := make([]TrackRef, 0, len(tracks))
		for _, tv := range tracks {
			r := TrackRefFromView(tv)
			r.CoverURL = c.resolveCover(r.CoverURL)
			refs = append(refs, r)
		}
		c.postUI(func() { c.PlaylistTracks.Set(refs) })
	}()
}

func (c *Controller) CreatePlaylist(name, desc string) {
	if c.remote == nil {
		return
	}
	go func() {
		if _, err := c.remote.CreatePlaylist(c.ctx, name, desc); err != nil {
			c.showToast("创建歌单失败: "+err.Error(), true)
			return
		}
		c.showToast("已创建歌单", false)
		c.RefreshPlaylists()
	}()
}

func (c *Controller) DeletePlaylist(id string) {
	if c.remote == nil {
		return
	}
	go func() {
		if err := c.remote.DeletePlaylist(c.ctx, id); err != nil {
			c.showToast("删除歌单失败: "+err.Error(), true)
			return
		}
		c.showToast("已删除歌单", false)
		c.RefreshPlaylists()
	}()
}

func (c *Controller) ClonePlaylist(id string) {
	if c.remote == nil {
		return
	}
	go func() {
		if err := c.remote.ClonePlaylist(c.ctx, id); err != nil {
			c.showToast("克隆失败: "+err.Error(), true)
			return
		}
		c.showToast("已克隆到我的歌单", false)
		c.RefreshPlaylists()
	}()
}

func (c *Controller) AddTrackToPlaylist(pid, tid string) {
	if c.remote == nil {
		return
	}
	go func() {
		if err := c.remote.AddTrackToPlaylist(c.ctx, pid, tid); err != nil {
			c.showToast("添加失败: "+err.Error(), true)
			return
		}
		c.showToast("已添加到歌单", false)
		c.RefreshPlaylists()
	}()
}

func (c *Controller) RemoveTrackFromPlaylist(pid, tid string) {
	if c.remote == nil {
		return
	}
	go func() {
		if err := c.remote.RemoveTrackFromPlaylist(c.ctx, pid, tid); err != nil {
			c.showToast("移除失败: "+err.Error(), true)
			return
		}
		c.SelectPlaylist(pid)
	}()
}

func (c *Controller) ImportInput(raw, name string) {
	if c.remote == nil {
		return
	}
	go func() {
		if err := c.remote.StartImport(c.ctx, raw, name); err != nil {
			c.showToast("导入失败: "+err.Error(), true)
			return
		}
		c.showToast("已在服务器开始导入任务", false)
	}()
}

// --- Search ---

func (c *Controller) Search(src, query string, loadMore bool) {
	if c.remote == nil {
		return
	}
	q := strings.TrimSpace(query)
	if src == "" {
		src = "local"
	}
	if q == "" {
		c.postUI(func() {
			c.SearchQuery.Set("")
			c.SearchSource.Set(src)
			c.SearchResults.Set(nil)
			c.SearchHasMore.Set(false)
			c.SearchError.Set("")
		})
		return
	}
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
		c.SearchQuery.Set(q)
		c.SearchSource.Set(src)
		c.SearchLoading.Set(true)
		c.SearchError.Set("")
		if !loadMore {
			c.SearchResults.Set(nil)
		}
	})

	go func() {
		if src == "local" {
			tracks, err := c.remote.LocalSearch(c.ctx, q, 60)
			if seq != c.searchSeq {
				return
			}
			c.postUI(func() { c.SearchLoading.Set(false) })
			if err != nil {
				c.postUI(func() { c.SearchError.Set(err.Error()) })
				return
			}
			items := make([]SearchResultItem, 0, len(tracks))
			for _, tv := range tracks {
				tr := TrackRefFromView(tv)
				tr.CoverURL = c.resolveCover(tr.CoverURL)
				items = append(items, SearchResultItem{
					Key:        "local:" + tr.ID,
					SourceID:   tr.PrimarySourceID,
					Title:      tr.Title,
					Artist:     tr.Artist,
					CoverURL:   tr.CoverURL,
					DurationMS: tr.DurationMS,
					IsLocal:    true,
					Track:      &tr,
				})
			}
			c.postUI(func() {
				c.SearchResults.Set(items)
				c.SearchHasMore.Set(false)
			})
			return
		}

		res, err := c.remote.UnifiedSearch(c.ctx, src, q, page)
		if seq != c.searchSeq {
			return
		}
		c.postUI(func() { c.SearchLoading.Set(false) })
		if err != nil {
			c.postUI(func() { c.SearchError.Set(err.Error()) })
			return
		}
		items := make([]SearchResultItem, 0, len(res.Items))
		for _, it := range res.Items {
			items = append(items, SearchResultItem{
				Key:          fmt.Sprintf("%s:%s", it.SourceID, it.ExternalID),
				SourceID:     it.SourceID,
				Remote:       it,
				Title:        it.Title,
				Artist:       it.Author,
				CoverURL:     c.resolveCover(it.CoverURL),
				DurationMS:   it.DurationMS,
				PlayCount:    it.PlayCount,
				IsCollection: it.IsCollection,
			})
		}
		c.postUI(func() {
			if loadMore {
				cur := append([]SearchResultItem(nil), c.SearchResults.Peek()...)
				cur = append(cur, items...)
				c.SearchResults.Set(cur)
			} else {
				c.SearchResults.Set(items)
			}
			c.SearchHasMore.Set(res.HasMore)
		})
	}()
}

func (c *Controller) PlaySearchItem(it SearchResultItem) {
	if it.IsLocal && it.Track != nil {
		c.PlayTrack(*it.Track)
		return
	}
	if c.remote == nil {
		return
	}
	c.showToast("正在通过服务器解析播放…", false)
	go func() {
		tv, err := c.remote.PlaySearchItem(c.ctx, it.SourceID, it.Remote.ExternalID, it.Title, it.Artist, it.CoverURL, it.DurationMS)
		if err != nil || tv == nil {
			msg := "解析失败"
			if err != nil {
				msg += ": " + err.Error()
			}
			c.showToast(msg, true)
			return
		}
		c.PlayTrack(TrackRefFromView(*tv))
	}()
}

// --- Settings / Server Strategy ---

func (c *Controller) RefreshBiliStatus() {
	if c.remote == nil {
		return
	}
	go func() {
		gs, err := c.remote.BiliGuard(c.ctx)
		if err != nil || gs == nil {
			return
		}
		c.postUI(func() {
			c.BiliStatus.Set(BiliStatusSummary{
				CircuitOpen:      gs.CircuitOpen,
				RemainingSec:     gs.RemainingSec,
				LastRiskCode:     gs.LastRiskCode,
				LastRiskMsg:      gs.LastRiskMsg,
				RequestsLastHour: gs.RequestsLastHour,
			})
		})
	}()
}

func (c *Controller) SaveBiliCookie(sessData, biliJCT, dedeUserID string) error {
	if c.remote == nil {
		return nil
	}
	if err := c.remote.SaveBiliCookie(c.ctx, sessData, biliJCT, dedeUserID); err != nil {
		return err
	}
	c.RefreshBiliStatus()
	c.showToast("已保存服务器 B 站凭据", false)
	return nil
}

func (c *Controller) LogoutBili() {
	if c.remote == nil {
		return
	}
	go func() {
		_ = c.remote.LogoutBili(c.ctx)
		c.RefreshBiliStatus()
		c.showToast("已退出服务器 B 站账号", false)
	}()
}

func (c *Controller) ResetBiliGuard() {
	if c.remote == nil {
		return
	}
	go func() {
		_ = c.remote.ResetBiliGuard(c.ctx)
		c.RefreshBiliStatus()
		c.showToast("已重置服务器风控熔断器", false)
	}()
}

func (c *Controller) RefreshSyncStatus() {
	if c.remote == nil {
		return
	}
	go func() {
		sum := CatalogSyncSummary{SyncEnabled: true, IntervalHours: 2, CachePolicy: "cache_on_play", CacheMaxL2MB: 20480}
		if cc, err := c.remote.GetCacheConfig(c.ctx); err == nil && cc != nil {
			if cc.CachePolicy != "" {
				sum.CachePolicy = cc.CachePolicy
			}
			if cc.MaxL2MB > 0 {
				sum.CacheMaxL2MB = cc.MaxL2MB
			}
		}
		if st, err := c.remote.CatalogStatus(c.ctx); err == nil && st != nil {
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
		c.postUI(func() { c.SyncStatus.Set(sum) })
	}()
}

func (c *Controller) SetCatalogSyncEnabled(enabled bool) {
	if c.remote == nil {
		return
	}
	go func() {
		if err := c.remote.UpdateCatalogConfig(c.ctx, &enabled, nil); err != nil {
			c.showToast("需要管理员权限："+err.Error(), true)
			return
		}
		c.RefreshSyncStatus()
	}()
}

func (c *Controller) SetCatalogSyncInterval(hours int) {
	if c.remote == nil {
		return
	}
	go func() {
		if err := c.remote.UpdateCatalogConfig(c.ctx, nil, &hours); err != nil {
			c.showToast("需要管理员权限："+err.Error(), true)
			return
		}
		c.RefreshSyncStatus()
	}()
}

func (c *Controller) TriggerCatalogSyncNow() {
	if c.remote == nil {
		return
	}
	go func() {
		if err := c.remote.SyncCatalogNow(c.ctx); err != nil {
			c.showToast("触发同步失败："+err.Error(), true)
			return
		}
		c.showToast("已在服务器启动发现曲库同步", false)
		c.RefreshSyncStatus()
	}()
}

func (c *Controller) TriggerChartsRefreshNow() {
	if c.remote == nil {
		return
	}
	go func() {
		n, err := c.remote.RefreshCharts(c.ctx)
		if err != nil {
			c.showToast("刷新榜单失败："+err.Error(), true)
			return
		}
		c.showToast(fmt.Sprintf("服务器已刷新 %d 个榜单", n), false)
		c.RefreshCharts()
	}()
}

func (c *Controller) SetCacheStrategy(policy string, maxL2MB int64) {
	if c.remote == nil {
		return
	}
	go func() {
		if err := c.remote.UpdateCacheConfig(c.ctx, policy, maxL2MB); err != nil {
			c.showToast("更新缓存策略失败："+err.Error(), true)
			return
		}
		c.RefreshSyncStatus()
		c.showToast("已更新服务器缓存策略", false)
	}()
}

// --- Desktop Window / Overlay Modes ---

func (c *Controller) ToggleDesktopLyrics() {
	vis := !c.LyricsVisible.Peek()
	c.mu.Lock()
	h := c.hooks
	c.mu.Unlock()
	c.postUI(func() { c.LyricsVisible.Set(vis) })
	if vis && h.ShowLyrics != nil {
		h.ShowLyrics()
	} else if !vis && h.HideLyrics != nil {
		h.HideLyrics()
	}
}

func (c *Controller) ToggleLyricsLocked() {
	c.SetLyricsLocked(!c.LyricsLocked.Peek())
}

func (c *Controller) SetLyricsLocked(locked bool) {
	c.mu.Lock()
	c.prefs.LyricsLocked = locked
	h := c.hooks
	c.mu.Unlock()
	c.postUI(func() { c.LyricsLocked.Set(locked) })
	if h.SetLyricsLocked != nil {
		h.SetLyricsLocked(locked)
	}
	c.savePrefsAsync()
}

func (c *Controller) UpdateLyricsPrefs(lp LyricsPrefs) LyricsPrefs {
	norm := NormalizeLyricsPrefs(lp)
	c.mu.Lock()
	c.prefs.LyricsPrefs = norm
	h := c.hooks
	c.mu.Unlock()
	c.postUI(func() { c.LyricsPrefs.Set(norm) })
	if h.ApplyLyricsPrefs != nil {
		h.ApplyLyricsPrefs(norm)
	}
	c.savePrefsAsync()
	return norm
}

func (c *Controller) SaveLyricsPos(x, y int) {
	c.mu.Lock()
	c.prefs.LyricsPos = WindowPos{X: x, Y: y, Set: true}
	c.mu.Unlock()
	c.savePrefsAsync()
}

func (c *Controller) SaveMiniPos(x, y int) {
	c.mu.Lock()
	c.prefs.MiniPos = WindowPos{X: x, Y: y, Set: true}
	c.mu.Unlock()
	c.savePrefsAsync()
}

func (c *Controller) SaveStripPos(x, y int) {
	c.mu.Lock()
	c.prefs.StripPos = WindowPos{X: x, Y: y, Set: true}
	c.mu.Unlock()
	c.savePrefsAsync()
}

func (c *Controller) setWindowMode(mode WindowMode) {
	c.mu.Lock()
	h := c.hooks
	c.mu.Unlock()
	c.postUI(func() {
		c.WindowMode.Set(mode)
		c.MiniVisible.Set(mode == WindowModeMini)
		c.StripVisible.Set(mode == WindowModeStrip)
	})
	switch mode {
	case WindowModeMini:
		if h.HideStrip != nil {
			h.HideStrip()
		}
		if h.HideMain != nil {
			h.HideMain()
		}
		if h.ShowMini != nil {
			h.ShowMini()
		}
	case WindowModeStrip:
		if h.HideMini != nil {
			h.HideMini()
		}
		if h.HideMain != nil {
			h.HideMain()
		}
		if h.ShowStrip != nil {
			h.ShowStrip()
		}
	default:
		if h.HideMini != nil {
			h.HideMini()
		}
		if h.HideStrip != nil {
			h.HideStrip()
		}
		if h.ShowMain != nil {
			h.ShowMain()
		}
	}
}

func (c *Controller) ShowMain()      { c.setWindowMode(WindowModeMain) }
func (c *Controller) ShowMiniMode()  { c.setWindowMode(WindowModeMini) }
func (c *Controller) ShowStripMode() { c.setWindowMode(WindowModeStrip) }

func (c *Controller) ToggleMiniPlayer() {
	if c.WindowMode.Peek() == WindowModeMini {
		c.ShowMain()
	} else {
		c.ShowMiniMode()
	}
}

func (c *Controller) SetMiniExpanded(exp bool) {
	c.mu.Lock()
	c.prefs.MiniExpanded = exp
	h := c.hooks
	c.mu.Unlock()
	c.postUI(func() { c.MiniExpanded.Set(exp) })
	if h.SetMiniExpanded != nil {
		h.SetMiniExpanded(exp)
	}
	c.savePrefsAsync()
}

func (c *Controller) SetMiniAlwaysOnTop(on bool) {
	c.mu.Lock()
	c.prefs.MiniAlwaysOnTop = on
	h := c.hooks
	c.mu.Unlock()
	c.postUI(func() { c.MiniAlwaysOnTop.Set(on) })
	if h.SetMiniAlwaysOnTop != nil {
		h.SetMiniAlwaysOnTop(on)
	}
	c.savePrefsAsync()
}

func (c *Controller) MinimizeMain() {
	if w := c.MainWindow(); w != nil && !w.IsDestroyed() {
		w.Minimize()
	}
}

func (c *Controller) ToggleMaximizeMain() bool {
	w := c.MainWindow()
	if w == nil || w.IsDestroyed() {
		return false
	}
	if w.IsMaximized() {
		w.Unmaximize()
		return false
	}
	w.Maximize()
	return true
}

func (c *Controller) IsMainMaximized() bool {
	w := c.MainWindow()
	return w != nil && !w.IsDestroyed() && w.IsMaximized()
}

func (c *Controller) CloseMain() {
	c.mu.Lock()
	h := c.hooks
	c.mu.Unlock()
	if h.HideMain != nil {
		h.HideMain()
	}
}

func (c *Controller) InitTray() error {
	if runtime.GOOS == "android" || runtime.GOOS == "ios" {
		return nil
	}
	iconPNG, isTemplate := TrayIconPNG()
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:             "xmusic-remote-tray",
		Icon:           iconPNG,
		IconIsTemplate: isTemplate,
		ToolTip:        "XMusic Remote",
	})
	if err != nil {
		return err
	}
	m := mygo.NewMenu([]*mygo.MenuItem{
		{Label: "显示主窗口", Click: func(*mygo.MenuItem, *mygo.Window) { c.ShowMain() }},
		{Label: "迷你播放器", Click: func(*mygo.MenuItem, *mygo.Window) { c.ShowMiniMode() }},
		{Label: "极简歌词条", Click: func(*mygo.MenuItem, *mygo.Window) { c.ShowStripMode() }},
		mygo.Separator(),
		{Label: "播放 / 暂停", Click: func(*mygo.MenuItem, *mygo.Window) { c.TogglePlay() }},
		{Label: "上一首", Click: func(*mygo.MenuItem, *mygo.Window) { c.Prev() }},
		{Label: "下一首", Click: func(*mygo.MenuItem, *mygo.Window) { c.Next() }},
		mygo.Separator(),
		{Label: "退出", Click: func(*mygo.MenuItem, *mygo.Window) {
			c.mu.Lock()
			q := c.hooks.Quit
			c.mu.Unlock()
			if q != nil {
				q()
			} else {
				mygo.App.Quit()
			}
		}},
	})
	tray.SetMenu(m)
	offClick := tray.OnClick(func() { c.ShowMain() })
	c.mu.Lock()
	c.tray = tray
	c.cleanupHooks = append(c.cleanupHooks, offClick)
	c.mu.Unlock()
	return nil
}

func (c *Controller) InitMediaAndShortcuts() {
	c.mu.Lock()
	if c.shortcutsInit {
		c.mu.Unlock()
		return
	}
	c.shortcutsInit = true
	c.mu.Unlock()
	if runtime.GOOS == "android" || runtime.GOOS == "ios" {
		return
	}
	offNP := mygo.NowPlaying.OnCommand(func(cmd mygo.MediaCommand, pos time.Duration) {
		switch cmd {
		case mygo.MediaPlay:
			if !c.engine.IsPlaying() {
				c.TogglePlay()
			}
		case mygo.MediaPause, mygo.MediaStop:
			if c.engine.IsPlaying() {
				c.TogglePlay()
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

	bindings := []struct {
		acc  string
		opts mygo.GlobalShortcutOptions
		fn   func()
	}{
		{"CmdOrCtrl+Alt+Space", mygo.GlobalShortcutOptions{ID: "xmusic-remote-toggle-play", Description: "播放 / 暂停"}, c.TogglePlay},
		{"CmdOrCtrl+Alt+Left", mygo.GlobalShortcutOptions{ID: "xmusic-remote-prev-track", Description: "上一首"}, c.Prev},
		{"CmdOrCtrl+Alt+Right", mygo.GlobalShortcutOptions{ID: "xmusic-remote-next-track", Description: "下一首"}, c.Next},
		{"CmdOrCtrl+Alt+L", mygo.GlobalShortcutOptions{ID: "xmusic-remote-toggle-lyrics", Description: "显示 / 隐藏桌面歌词"}, c.ToggleDesktopLyrics},
		{"CmdOrCtrl+Alt+K", mygo.GlobalShortcutOptions{ID: "xmusic-remote-toggle-lyrics-lock", Description: "锁定 / 解锁桌面歌词"}, c.ToggleLyricsLocked},
		{"CmdOrCtrl+Alt+M", mygo.GlobalShortcutOptions{ID: "xmusic-remote-toggle-mini", Description: "切换迷你播放器"}, c.ToggleMiniPlayer},
		{"CmdOrCtrl+Alt+S", mygo.GlobalShortcutOptions{ID: "xmusic-remote-toggle-strip", Description: "切换极简歌词条"}, c.ShowStripMode},
	}
	registered := false
	for _, b := range bindings {
		if err := mygo.GlobalShortcut.RegisterWith(b.acc, b.opts, b.fn); err == nil {
			registered = true
		}
	}
	if registered {
		c.mu.Lock()
		c.cleanupHooks = append(c.cleanupHooks, func() { mygo.GlobalShortcut.UnregisterAll() })
		c.mu.Unlock()
	}
}

func (c *Controller) syncNowPlaying() {
	if runtime.GOOS == "android" || runtime.GOOS == "ios" {
		return
	}
	c.mu.Lock()
	tr := c.currentTrack
	c.mu.Unlock()
	playing := c.engine.IsPlaying()
	if tr.ID == "" {
		if c.lastNPActive {
			c.lastNPActive = false
			mygo.NowPlaying.Clear()
		}
		return
	}
	pb := mygo.PlaybackPaused
	if playing {
		pb = mygo.PlaybackPlaying
	}
	key := tr.ID + "|" + tr.Title + "|" + tr.Artist
	if !c.lastNPActive || c.lastNPKey != key {
		c.lastNPActive = true
		c.lastNPKey = key
		c.lastNPPlay = playing
		mygo.NowPlaying.Set(mygo.NowPlayingInfo{
			Title:    tr.Title,
			Artist:   tr.Artist,
			Album:    tr.Album,
			Duration: time.Duration(max(0, tr.DurationMS)) * time.Millisecond,
			Position: time.Duration(max(0, c.engine.PositionMS())) * time.Millisecond,
			State:    pb,
		})
		return
	}
	if c.lastNPPlay != playing {
		c.lastNPPlay = playing
		mygo.NowPlaying.SetPlayback(pb, time.Duration(max(0, c.engine.PositionMS()))*time.Millisecond)
	}
}

func (c *Controller) Close() {
	c.stopTicker()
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
	c.mu.Unlock()

	for _, fn := range hooks {
		fn()
	}
	if tray != nil {
		tray.Destroy()
	}
	if c.engine != nil {
		c.engine.Close()
	}
	c.cancel()
}

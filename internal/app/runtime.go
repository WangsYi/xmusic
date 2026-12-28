package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"xmusic/internal/ai"
	"xmusic/internal/api/rest"
	"xmusic/internal/api/subsonic"
	"xmusic/internal/cache"
	"xmusic/internal/cast"
	"xmusic/internal/catalog"
	"xmusic/internal/charts"
	"xmusic/internal/config"
	"xmusic/internal/ext"
	"xmusic/internal/importer"
	"xmusic/internal/indexer"
	"xmusic/internal/lyrics"
	"xmusic/internal/metadata"
	"xmusic/internal/pkg"
	"xmusic/internal/recommender"
	"xmusic/internal/repo/sqlite"
	"xmusic/internal/source"
	"xmusic/internal/source/extractor"
	"xmusic/internal/source/jsplugin"
	"xmusic/internal/stream"
	"xmusic/web"
)

// Options configures how the embedded XMusic HTTP & media runtime starts.
type Options struct {
	ConfigPath     string
	DesktopMode    bool
	UserDataDir    string
	ListenAddr     string
	AutoLocalAdmin bool
	MobileMode     bool
}

// Runtime holds a running XMusic backend instance and owns its lifecycle.
type Runtime struct {
	Config       *config.Config
	Store        *sqlite.Store
	Registry     *source.Registry
	Guard        ext.SourceGuard
	PrimaryAuth  ext.PrimarySourceAuth
	CacheMgr     *cache.Manager
	ChartsSvc    *charts.Service
	CatalogSvc   *catalog.Service
	RecEng       *recommender.Engine
	LyricsSvc    *lyrics.Service
	Importer     *importer.Service
	AISvc        *ai.Service
	CoverScraper *metadata.CoverScraper
	StreamH      *stream.Handler
	Indexer      *indexer.Service
	PluginsDir   string
	RestServer   *rest.Server
	HTTPServer   *http.Server
	Listener     net.Listener
	Addr         string
	Origin       string
	UserDataDir  string
	DataDir      string

	stopWorker context.CancelFunc
	serveErrCh chan error
	closeOnce  sync.Once
}

var desktopConfigEnvMu sync.Mutex

// Start initializes storage, source providers, optional extensions, background workers,
// REST/SPA routes, and begins serving HTTP traffic on the bound listener.
func Start(ctx context.Context, opts Options) (*Runtime, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	_ = mime.AddExtensionType(".webmanifest", "application/manifest+json")

	logBuf := pkg.NewLogBuffer(300)
	textHandler := slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})
	logger := slog.New(pkg.NewTeeSlogHandler(textHandler, logBuf))
	slog.SetDefault(logger)

	cfg, userDataDir, err := loadRuntimeConfig(opts)
	if err != nil {
		return nil, fmt.Errorf("load config: %w", err)
	}

	store, err := sqlite.Open(cfg.DBPath())
	if err != nil {
		return nil, fmt.Errorf("open database %s: %w", cfg.DBPath(), err)
	}
	if err := store.EnsureAffinityV2(ctx); err != nil {
		slog.Warn("affinity v2 recompute skipped", "err", err)
	}

	ln, err := net.Listen("tcp", cfg.Server.Addr)
	if err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("listen %s: %w", cfg.Server.Addr, err)
	}

	actualAddr := ln.Addr().String()
	origin := listenerOrigin(ln.Addr())

	registry := source.NewRegistry()

	extRes, err := ext.Bootstrap(ctx, ext.BootstrapDeps{
		ConfigPath: opts.ConfigPath,
		Config:     cfg,
		Store:      store,
		Registry:   registry,
	})
	if err != nil {
		slog.Warn("extension bootstrap warning", "err", err)
		extRes = &ext.BootstrapResult{}
	}

	extMgr := extractor.NewManager(strings.TrimSpace(os.Getenv("XMUSIC_YTDLP_PATH")), cfg.SourceGuard.MaxConcurrency, store, registry, cfg.SecretKey)
	if err := extMgr.LoadAll(ctx); err != nil {
		slog.Warn("load generic extractor sources failed", "err", err)
	}

	pluginMgr := jsplugin.NewManager(cfg.Storage.PluginsDir, cfg.Plugins.TimeoutSec, cfg.Plugins.AllowPrivateNet, store, registry)
	pluginMgr.SetExtractorBridge(extMgr)
	if err := pluginMgr.LoadAll(ctx); err != nil {
		slog.Warn("load js plugins failed", "err", err)
	}

	var cacheGuard cache.GuardChecker
	if extRes.Guard != nil {
		cacheGuard = extRes.Guard
	}
	cacheMgr := cache.NewManager(cfg, store, registry, cacheGuard)
	workerCtx, stopWorker := context.WithCancel(context.Background())
	cacheMgr.StartWorker(workerCtx)

	coverScraper := metadata.NewCoverScraper(store, metadata.Options{
		CacheDir: cfg.Storage.CacheDir,
	})
	coverScraper.SetRegistry(registry)
	coverScraper.StartWorker(workerCtx)

	idx := indexer.NewService(store, registry)
	idx.SetCoverScraper(coverScraper)
	idx.SetURLParser(func(raw string) (source.SourceRef, bool) {
		if ref, ok := extMgr.ParseInput(raw); ok {
			return ref, true
		}
		provs := registry.List()
		sort.Slice(provs, func(i, j int) bool { return provs[i].ID() < provs[j].ID() })
		for _, prov := range provs {
			if mp, ok := prov.(source.InputMatcherProvider); ok && prov.Capabilities()&source.CapMatchInput != 0 {
				if ref, matched, err := mp.MatchInput(context.Background(), raw); err == nil && matched {
					return ref, true
				}
			}
		}
		return source.SourceRef{}, false
	})

	lyricsSvc := lyrics.NewService(store, registry)

	aiSvc := ai.NewService(store, cfg.SecretKey)
	aiSvc.SetCoverScraper(coverScraper)
	aiSvc.SetLyricsService(lyricsSvc)
	aiSvc.Start(workerCtx)
	idx.SetAIEnrichHook(aiSvc.EnqueueAutoEnrich)
	idx.SetAITimelineParser(aiSvc.ParseCompilationTimeline)

	streamH := stream.NewHandler(store, registry, cacheMgr)
	streamH.SetBackgroundContext(workerCtx)
	streamH.SetCoverScraper(coverScraper)
	streamH.SetLyricsService(lyricsSvc)

	chartsSvc := charts.NewService(store, registry, idx, coverScraper, extRes.Guard, charts.Options{})
	chartsSvc.SetCacheManager(cacheMgr)
	chartsSvc.SetLyricsService(lyricsSvc)
	if !opts.MobileMode {
		chartsSvc.StartScheduler(workerCtx)
	}

	catalogSvc := catalog.NewService(store, registry, idx, coverScraper, catalog.Options{})
	catalogSvc.SetPostSyncHook(func(added int) {
		if aiSvc.Config().Enabled {
			_, _ = aiSvc.StartBatchEnrichCatalog(false, true)
		}
	})
	streamH.SetCatalogResolver(catalogSvc)
	if !opts.MobileMode {
		catalogSvc.StartScheduler(workerCtx)
	}

	castMgr := cast.NewManager(store, catalogSvc, actualAddr)
	castMgr.SetBackgroundContext(workerCtx)
	castMgr.SetPrefetcher(streamH)

	if !opts.MobileMode {
		go func() {
			select {
			case <-workerCtx.Done():
				return
			case <-time.After(15 * time.Second):
			}
			tracks, err := store.ListTracksNeedingCover(workerCtx, 200)
			if err != nil {
				slog.Warn("startup cover backfill query failed", "err", err)
				return
			}
			queued := 0
			for _, tr := range tracks {
				if coverScraper.EnqueueTrack(tr.ID) {
					queued++
				}
			}
			if queued > 0 {
				slog.Info("startup cover backfill queued", "count", queued)
			}
		}()
	}

	subsonicH := subsonic.NewHandler(cfg.Subsonic, store, streamH, lyricsSvc)
	recEng := recommender.NewEngine(store)
	recEng.SetVectorRecommender(aiSvc)
	impSvc := importer.NewService(store, registry, idx, cacheMgr)

	staticFS, err := web.DistFS()
	if err != nil {
		slog.Warn("embedded frontend not available", "err", err)
	}

	if err := store.EnsureDefaultAdminUser(ctx, cfg.Subsonic.Username, cfg.Subsonic.Password); err != nil {
		slog.Warn("ensure default admin user failed", "err", err)
	}

	srv := rest.NewServer(cfg, store, registry, extRes.Guard, pluginMgr, lyricsSvc, subsonicH, recEng, impSvc, idx, cacheMgr, streamH, staticFS, logBuf)
	srv.SetChartsService(chartsSvc)
	srv.SetCatalogService(catalogSvc)
	srv.SetCastManager(castMgr)
	srv.SetCoverScraper(coverScraper)
	srv.SetAIService(aiSvc)
	srv.SetExtractorManager(extMgr)
	if extRes.MountRoutes != nil {
		srv.MountExtensionRoutes(extRes.MountRoutes)
	}
	if opts.DesktopMode || opts.AutoLocalAdmin {
		srv.SetAutoLocalAdmin(true)
	}

	httpSrv := &http.Server{
		Addr:              actualAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	rt := &Runtime{
		Config:       cfg,
		Store:        store,
		Registry:     registry,
		Guard:        extRes.Guard,
		PrimaryAuth:  extRes.PrimaryAuth,
		CacheMgr:     cacheMgr,
		ChartsSvc:    chartsSvc,
		CatalogSvc:   catalogSvc,
		RecEng:       recEng,
		LyricsSvc:    lyricsSvc,
		Importer:     impSvc,
		AISvc:        aiSvc,
		CoverScraper: coverScraper,
		StreamH:      streamH,
		Indexer:      idx,
		PluginsDir:   cfg.Storage.PluginsDir,
		RestServer:   srv,
		HTTPServer:   httpSrv,
		Listener:     ln,
		Addr:         actualAddr,
		Origin:       origin,
		UserDataDir:  userDataDir,
		DataDir:      cfg.Storage.DataDir,
		stopWorker:   stopWorker,
		serveErrCh:   make(chan error, 1),
	}

	go func() {
		extStatus := ext.CurrentStatus(extRes.Guard != nil)
		slog.Info("XMusic server listening",
			"addr", actualAddr,
			"origin", origin,
			"desktop_mode", opts.DesktopMode,
			"db", cfg.DBPath(),
			"cache_dir", cfg.Storage.CacheDir,
			"policy", cfg.Cache.Policy,
			"ffmpeg", cacheMgr.FFmpegAvailable(),
			"builtin_sources", extStatus.BuiltinSources,
		)
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			rt.serveErrCh <- err
			return
		}
		rt.serveErrCh <- nil
	}()

	return rt, nil
}

// Err returns the channel receiving the HTTP server exit error (if any).
func (r *Runtime) Err() <-chan error {
	if r == nil {
		return nil
	}
	return r.serveErrCh
}

// Wait blocks until the HTTP server exits.
func (r *Runtime) Wait() error {
	if r == nil {
		return nil
	}
	return <-r.serveErrCh
}

// Shutdown gracefully stops background workers, the HTTP server, and SQLite.
func (r *Runtime) Shutdown(ctx context.Context) error {
	return r.Close(ctx)
}

// Close gracefully stops background workers, the HTTP server, and SQLite.
func (r *Runtime) Close(ctx context.Context) error {
	if r == nil {
		return nil
	}
	var err error
	r.closeOnce.Do(func() {
		if r.stopWorker != nil {
			r.stopWorker()
		}
		if ctx == nil {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
		}
		if r.HTTPServer != nil {
			err = r.HTTPServer.Shutdown(ctx)
		}
		if r.Listener != nil {
			_ = r.Listener.Close()
		}
		if r.Store != nil {
			_ = r.Store.Close()
		}
	})
	return err
}

func loadRuntimeConfig(opts Options) (*config.Config, string, error) {
	if opts.DesktopMode {
		userDir := strings.TrimSpace(opts.UserDataDir)
		if userDir == "" {
			base, err := os.UserConfigDir()
			if err != nil {
				base = "."
			}
			userDir = filepath.Join(base, "XMusic")
		}
		if err := os.MkdirAll(userDir, 0o755); err != nil {
			return nil, "", fmt.Errorf("create user data dir: %w", err)
		}
		desktopConfigEnvMu.Lock()
		defer desktopConfigEnvMu.Unlock()

		setDefaultEnv := func(k, v string) func() {
			prev, existed := os.LookupEnv(k)
			if !existed {
				_ = os.Setenv(k, v)
			}
			return func() {
				if !existed {
					_ = os.Unsetenv(k)
				} else {
					_ = os.Setenv(k, prev)
				}
			}
		}
		addr := strings.TrimSpace(opts.ListenAddr)
		if addr == "" {
			addr = "127.0.0.1:0"
		}
		restores := []func(){
			setDefaultEnv("XMUSIC_ADDR", addr),
			setDefaultEnv("XMUSIC_DATA_DIR", filepath.Join(userDir, "data")),
			setDefaultEnv("XMUSIC_CACHE_DIR", filepath.Join(userDir, "cache")),
			setDefaultEnv("XMUSIC_ARCHIVE_DIR", filepath.Join(userDir, "archive")),
			setDefaultEnv("XMUSIC_PLUGINS_DIR", filepath.Join(userDir, "plugins")),
		}
		defer func() {
			for i := len(restores) - 1; i >= 0; i-- {
				restores[i]()
			}
		}()

		cfgPath := strings.TrimSpace(opts.ConfigPath)
		if cfgPath == "" {
			cfgPath = filepath.Join(userDir, "config.yaml")
		}
		cfg, err := config.Load(cfgPath)
		if err != nil {
			return nil, "", err
		}
		if opts.ListenAddr != "" {
			cfg.Server.Addr = opts.ListenAddr
		}
		return cfg, userDir, nil
	}

	cfg, err := config.Load(opts.ConfigPath)
	if err != nil {
		return nil, "", err
	}
	if opts.ListenAddr != "" {
		cfg.Server.Addr = opts.ListenAddr
	}
	return cfg, "", nil
}

func listenerOrigin(addr net.Addr) string {
	tcpAddr, ok := addr.(*net.TCPAddr)
	if !ok {
		return "http://" + addr.String()
	}
	port := tcpAddr.Port
	ip := tcpAddr.IP
	if ip == nil || ip.IsUnspecified() {
		return fmt.Sprintf("http://127.0.0.1:%d", port)
	}
	if ip.To4() == nil {
		return fmt.Sprintf("http://[%s]:%d", ip.String(), port)
	}
	return fmt.Sprintf("http://%s:%d", ip.String(), port)
}

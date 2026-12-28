package io.xmusic.app

import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.os.PowerManager
import android.webkit.CookieManager
import androidx.annotation.OptIn
import androidx.media3.common.AudioAttributes
import androidx.media3.common.C
import androidx.media3.common.MediaItem
import androidx.media3.common.PlaybackException
import androidx.media3.common.Player
import androidx.media3.common.Timeline
import androidx.media3.common.util.UnstableApi
import androidx.media3.database.StandaloneDatabaseProvider
import androidx.media3.datasource.DataSpec
import androidx.media3.datasource.cache.CacheDataSource
import androidx.media3.datasource.cache.CacheKeyFactory
import androidx.media3.datasource.cache.CacheWriter
import androidx.media3.datasource.cache.LeastRecentlyUsedCacheEvictor
import androidx.media3.datasource.cache.SimpleCache
import androidx.media3.datasource.okhttp.OkHttpDataSource
import androidx.media3.exoplayer.DefaultLoadControl
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.source.DefaultMediaSourceFactory
import androidx.media3.session.MediaSession
import androidx.media3.session.MediaSessionService
import okhttp3.Call
import okhttp3.Callback
import okhttp3.ConnectionPool
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import org.json.JSONObject
import java.io.File
import java.io.IOException
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicLong
import kotlin.math.max
import kotlin.math.min
import kotlin.math.pow

@OptIn(UnstableApi::class)
class PlaybackService : MediaSessionService() {

    private var mediaSession: MediaSession? = null
    private lateinit var player: ExoPlayer
    private val mainHandler = Handler(Looper.getMainLooper())
    private val preloadExecutor = Executors.newSingleThreadExecutor()
    private val preloadGeneration = AtomicLong(0L)
    private var preloadRunnable: Runnable? = null
    @Volatile private var activeCacheWriter: CacheWriter? = null
    private var mediaCache: SimpleCache? = null
    private var cacheDataSourceFactory: CacheDataSource.Factory? = null
    private var connectivityManager: ConnectivityManager? = null
    private var networkCallback: ConnectivityManager.NetworkCallback? = null
    private var errorRetryRunnable: Runnable? = null
    private var stableResetRunnable: Runnable? = null
    private var recoveryWakeLock: PowerManager.WakeLock? = null
    private var httpConnectionPool: ConnectionPool? = null
    private var sharedHttpClient: OkHttpClient? = null
    private var lastActivityTrackId: String = ""
    private var lastActivityReportAtMs: Long = 0L
    private var trackRetryCount = 0
    private var consecutiveTrackSkips = 0
    private var lastErrorMediaId = ""
    @Volatile private var pendingNetworkRecovery = false

    companion object {
        const val EXTRA_REPLAY_GAIN_DB = "xmusic_replay_gain_db"
        const val EXTRA_DURATION_MS = "xmusic_duration_ms"
        private const val MEDIA_CACHE_MAX_BYTES = 1536L * 1024 * 1024 // 1.5 GB persistent LRU
        private const val PRELOAD_LOOKAHEAD_COUNT = 1
        private const val PRELOAD_FAST_BYTES = 1024L * 1024L // 1 MB (~35-45s of next track for 5G handoffs)
        private const val PRELOAD_DEBOUNCE_MS = 3000L
        private const val PRELOAD_MIN_ACTIVE_BUFFER_MS = 15_000L
        private const val MAX_TRACK_RETRIES = 2
        private const val MAX_CONSECUTIVE_SKIPS = 5
        private const val RECOVERY_WAKELOCK_TIMEOUT_MS = 45_000L
        private const val ACTIVITY_DEDUP_MS = 180_000L
        private val JSON_MEDIA_TYPE = "application/json; charset=utf-8".toMediaType()

        @Volatile
        var userVolume: Float = 0.85f

        @Volatile
        var activeReplayGainDb: Float = 0.0f

        @Volatile
        var isRecoveringFromError: Boolean = false

        @Volatile
        private var sharedCache: SimpleCache? = null

        @Synchronized
        fun getSharedCache(context: Context): SimpleCache {
            sharedCache?.let { return it }
            val appCtx = context.applicationContext
            // Store under filesDir (not cacheDir) so Android/ColorOS cleaners don't wipe played songs.
            val legacyDir = File(appCtx.cacheDir, "media_cache")
            if (legacyDir.exists()) {
                Thread {
                    try {
                        legacyDir.deleteRecursively()
                    } catch (_: Throwable) {
                        // ignore cleanup failure
                    }
                }.start()
            }
            val cacheDir = File(appCtx.filesDir, "media_cache").apply { mkdirs() }
            // One-time cleanup of legacy unversioned mixed-byte cache entries from <= v1.3.2
            val marker = File(cacheDir, ".v133_clean")
            if (!marker.exists()) {
                try {
                    cacheDir.listFiles()?.forEach { child ->
                        if (child.name != ".v133_clean") {
                            child.deleteRecursively()
                        }
                    }
                    marker.createNewFile()
                } catch (_: Throwable) {
                    // ignore migration cleanup failure
                }
            }
            val dbProvider = StandaloneDatabaseProvider(appCtx)
            val evictor = LeastRecentlyUsedCacheEvictor(MEDIA_CACHE_MAX_BYTES)
            return SimpleCache(cacheDir, evictor, dbProvider).also {
                sharedCache = it
            }
        }

        @Synchronized
        private fun getOrCreateCache(service: PlaybackService): SimpleCache = getSharedCache(service)

        fun computeEffectiveVolume(userVol: Float, replayGainDb: Float): Float {
            val clampedUser = max(0f, min(1f, userVol))
            val clampedDb = max(-15f, min(0f, replayGainDb))
            val gain = 10.0.pow(clampedDb / 20.0).toFloat()
            return max(0f, min(1f, clampedUser * gain))
        }
    }

    override fun onCreate() {
        super.onCreate()

        // 5G-hardened OkHttp: short 30s idle pool TTL, 15s HTTP/2 ping to catch dead CGNAT sockets,
        // bounded 12s read timeout (never 90s+ silent stalls), and pool eviction before retry.
        val connPool = ConnectionPool(4, 30, TimeUnit.SECONDS)
        httpConnectionPool = connPool
        val okHttpClient = OkHttpClient.Builder()
            .connectionPool(connPool)
            .connectTimeout(8, TimeUnit.SECONDS)
            .readTimeout(12, TimeUnit.SECONDS)
            .writeTimeout(10, TimeUnit.SECONDS)
            .pingInterval(15, TimeUnit.SECONDS)
            .retryOnConnectionFailure(true)
            .followRedirects(true)
            .followSslRedirects(true)
            .addInterceptor { chain ->
                val req = chain.request()
                val builder = req.newBuilder()
                    .header("User-Agent", "XMusic-Android/1.3.5")
                val cookie = try {
                    CookieManager.getInstance().getCookie(req.url.toString())
                } catch (_: Throwable) {
                    null
                }
                if (!cookie.isNullOrBlank()) {
                    builder.header("Cookie", cookie)
                }
                val finalReq = builder.build()
                if (finalReq.method != "GET") {
                    return@addInterceptor chain.proceed(finalReq)
                }
                val delays = longArrayOf(400L)
                var attempt = 0
                while (true) {
                    try {
                        val resp: Response = chain.proceed(finalReq)
                        if (resp.code != 502 && resp.code != 503 && resp.code != 504) {
                            return@addInterceptor resp
                        }
                        if (attempt >= delays.size || chain.call().isCanceled()) {
                            return@addInterceptor resp
                        }
                        resp.close()
                        try {
                            connPool.evictAll()
                        } catch (_: Throwable) {}
                    } catch (e: IOException) {
                        if (attempt >= delays.size || chain.call().isCanceled()) {
                            throw e
                        }
                        try {
                            connPool.evictAll()
                        } catch (_: Throwable) {}
                    }
                    try {
                        Thread.sleep(delays[attempt])
                    } catch (_: InterruptedException) {
                        Thread.currentThread().interrupt()
                        throw IOException("Retry interrupted")
                    }
                    attempt++
                }
                @Suppress("UNREACHABLE_CODE")
                chain.proceed(finalReq)
            }
            .build()
        sharedHttpClient = okHttpClient

        val upstreamFactory = OkHttpDataSource.Factory(okHttpClient)
        val cache = getOrCreateCache(this)
        val dsFactory = CacheDataSource.Factory()
            .setCache(cache)
            .setUpstreamDataSourceFactory(upstreamFactory)
            .setFlags(CacheDataSource.FLAG_IGNORE_CACHE_ON_ERROR)
        mediaCache = cache
        cacheDataSourceFactory = dsFactory

        val loadControl = DefaultLoadControl.Builder()
            .setBufferDurationsMs(
                /* minBufferMs = */ 25_000,
                /* maxBufferMs = */ 60_000,
                /* bufferForPlaybackMs = */ 800,
                /* bufferForPlaybackAfterRebufferMs = */ 2_000
            )
            .setPrioritizeTimeOverSizeThresholds(true)
            .build()

        val audioAttributes = AudioAttributes.Builder()
            .setUsage(C.USAGE_MEDIA)
            .setContentType(C.AUDIO_CONTENT_TYPE_MUSIC)
            .build()

        player = ExoPlayer.Builder(this)
            .setMediaSourceFactory(DefaultMediaSourceFactory(dsFactory))
            .setLoadControl(loadControl)
            .setAudioAttributes(audioAttributes, /* handleAudioFocus = */ true)
            .setHandleAudioBecomingNoisy(true)
            .setWakeMode(C.WAKE_MODE_LOCAL)
            .build()

        player.volume = computeEffectiveVolume(userVolume, activeReplayGainDb)
        player.addListener(object : Player.Listener {
            override fun onMediaItemTransition(mediaItem: MediaItem?, reason: Int) {
                val db = mediaItem?.mediaMetadata?.extras?.getFloat(EXTRA_REPLAY_GAIN_DB, 0f) ?: 0f
                activeReplayGainDb = db
                player.volume = computeEffectiveVolume(userVolume, db)
                cancelErrorRetry()
                if (reason != Player.MEDIA_ITEM_TRANSITION_REASON_AUTO) {
                    trackRetryCount = 0
                    consecutiveTrackSkips = 0
                    pendingNetworkRecovery = false
                    isRecoveringFromError = false
                }
                cancelPreload()
                if (player.isPlaying && player.playbackState == Player.STATE_READY) {
                    reportNativePlayStarted(mediaItem)
                }
            }

            override fun onPlaybackStateChanged(playbackState: Int) {
                if (playbackState == Player.STATE_BUFFERING) {
                    cancelPreload()
                } else if (playbackState == Player.STATE_READY && player.isPlaying) {
                    pendingNetworkRecovery = false
                    releaseRecoveryWakeLock()
                    scheduleStableErrorReset()
                    scheduleLookaheadPreload()
                    reportNativePlayStarted(player.currentMediaItem)
                }
            }

            override fun onIsPlayingChanged(isPlaying: Boolean) {
                if (isPlaying && player.playbackState == Player.STATE_READY) {
                    pendingNetworkRecovery = false
                    releaseRecoveryWakeLock()
                    scheduleStableErrorReset()
                    scheduleLookaheadPreload()
                    reportNativePlayStarted(player.currentMediaItem)
                } else if (!isPlaying) {
                    cancelStableErrorReset()
                    cancelPendingPreloadRunnable()
                }
            }

            override fun onPlayerError(error: PlaybackException) {
                handleNativePlaybackError(error)
            }

            override fun onTimelineChanged(timeline: Timeline, reason: Int) {
                if (player.isPlaying && player.playbackState == Player.STATE_READY) {
                    scheduleLookaheadPreload()
                }
            }

            override fun onShuffleModeEnabledChanged(shuffleModeEnabled: Boolean) {
                cancelPreload()
                if (player.isPlaying && player.playbackState == Player.STATE_READY) {
                    scheduleLookaheadPreload()
                }
            }

            override fun onRepeatModeChanged(repeatMode: Int) {
                if (player.isPlaying && player.playbackState == Player.STATE_READY) {
                    scheduleLookaheadPreload()
                }
            }
        })

        registerPlaybackNetworkWatcher()

        val sessionActivityIntent = Intent(this, MainActivity::class.java).apply {
            flags = Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP
        }
        val sessionActivityPendingIntent = PendingIntent.getActivity(
            this,
            0,
            sessionActivityIntent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
        )

        mediaSession = MediaSession.Builder(this, player)
            .setSessionActivity(sessionActivityPendingIntent)
            .build()
    }

    override fun onGetSession(controllerInfo: MediaSession.ControllerInfo): MediaSession? {
        return mediaSession
    }

    // Keep the mediaPlayback foreground service promoted during screen-off 5G recovery/buffering
    // so ColorOS/Android Hans Freezer never freezes network sockets or kills the process mid-retry.
    override fun onUpdateNotification(session: MediaSession, startInForegroundRequired: Boolean) {
        val keepForeground = startInForegroundRequired ||
            pendingNetworkRecovery ||
            isRecoveringFromError ||
            errorRetryRunnable != null ||
            (::player.isInitialized && player.playWhenReady && player.mediaItemCount > 0)
        super.onUpdateNotification(session, keepForeground)
    }

    override fun onTaskRemoved(rootIntent: Intent?) {
        val p = mediaSession?.player
        val recovering = pendingNetworkRecovery || errorRetryRunnable != null
        if (p == null || (!p.playWhenReady && !recovering) || p.mediaItemCount == 0 || p.playbackState == Player.STATE_ENDED) {
            stopSelf()
        }
    }

    private fun acquireRecoveryWakeLock(timeoutMs: Long = RECOVERY_WAKELOCK_TIMEOUT_MS) {
        try {
            val wl = recoveryWakeLock ?: run {
                val pm = getSystemService(Context.POWER_SERVICE) as? PowerManager ?: return
                pm.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "xmusic:recovery").apply {
                    setReferenceCounted(false)
                    recoveryWakeLock = this
                }
            }
            wl.acquire(timeoutMs)
        } catch (_: Throwable) {
            // ignore wake lock failure
        }
    }

    private fun releaseRecoveryWakeLock() {
        try {
            recoveryWakeLock?.let { wl ->
                if (wl.isHeld) {
                    wl.release()
                }
            }
        } catch (_: Throwable) {
            // ignore release failure
        }
    }

    private fun isNetworkValidated(): Boolean {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.M) return true
        return try {
            val cm = connectivityManager ?: (getSystemService(Context.CONNECTIVITY_SERVICE) as? ConnectivityManager)
            val net = cm?.activeNetwork ?: return false
            val caps = cm.getNetworkCapabilities(net) ?: return false
            caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED)
        } catch (_: Throwable) {
            true
        }
    }

    private fun cancelErrorRetry() {
        errorRetryRunnable?.let { mainHandler.removeCallbacks(it) }
        errorRetryRunnable = null
    }

    private fun cancelStableErrorReset() {
        stableResetRunnable?.let { mainHandler.removeCallbacks(it) }
        stableResetRunnable = null
    }

    private fun scheduleStableErrorReset() {
        cancelStableErrorReset()
        val r = Runnable {
            stableResetRunnable = null
            if (::player.isInitialized && player.isPlaying) {
                trackRetryCount = 0
                consecutiveTrackSkips = 0
                pendingNetworkRecovery = false
                isRecoveringFromError = false
            }
        }
        stableResetRunnable = r
        mainHandler.postDelayed(r, 5_000L)
    }

    private fun evictCachedUriAsync(uri: android.net.Uri?) {
        val u = uri ?: return
        val cache = mediaCache ?: return
        preloadExecutor.execute {
            try {
                val spec = DataSpec.Builder().setUri(u).build()
                val key = CacheKeyFactory.DEFAULT.buildCacheKey(spec)
                cache.removeResource(key)
            } catch (_: Throwable) {
                // ignore cache eviction error
            }
        }
    }

    private fun shouldEvictCacheForError(error: PlaybackException, retryCountBefore: Int): Boolean {
        // Keep already-downloaded bytes on first transient network timeout so 5G resumes smoothly
        // instead of re-downloading from byte 0; always evict on parsing/HTTP/EOF errors or 2nd retry.
        if (retryCountBefore >= 1) return true
        return when (error.errorCode) {
            PlaybackException.ERROR_CODE_IO_NETWORK_CONNECTION_FAILED,
            PlaybackException.ERROR_CODE_IO_NETWORK_CONNECTION_TIMEOUT -> false
            else -> true
        }
    }

    private fun handleNativePlaybackError(error: PlaybackException) {
        cancelPreload()
        cancelErrorRetry()
        cancelStableErrorReset()

        val curItem = player.currentMediaItem ?: return
        val mediaId = curItem.mediaId
        val failedIdx = player.currentMediaItemIndex
        val resumePos = max(0L, player.currentPosition)
        if (mediaId != lastErrorMediaId) {
            lastErrorMediaId = mediaId
            trackRetryCount = 0
        }

        // Flush dead 5G/CGNAT sockets immediately so the next attempt dials a fresh connection.
        try {
            httpConnectionPool?.evictAll()
        } catch (_: Throwable) {}

        if (shouldEvictCacheForError(error, trackRetryCount)) {
            evictCachedUriAsync(curItem.localConfiguration?.uri)
        }

        if (trackRetryCount < MAX_TRACK_RETRIES) {
            trackRetryCount += 1
            pendingNetworkRecovery = true
            isRecoveringFromError = true
            // Hold a bounded wake lock + keep foreground service alive so Doze/ColorOS never
            // freezes 5G sockets or delays our 1.2s/3.5s recovery timer while screen is off.
            acquireRecoveryWakeLock(RECOVERY_WAKELOCK_TIMEOUT_MS)
            mediaSession?.let { onUpdateNotification(it, true) }
            val delayMs = if (trackRetryCount == 1) 1200L else 3500L
            val retry = Runnable {
                errorRetryRunnable = null
                if (!::player.isInitialized || player.mediaItemCount == 0) {
                    releaseRecoveryWakeLock()
                    return@Runnable
                }
                val safeIdx = failedIdx.coerceIn(0, player.mediaItemCount - 1)
                player.seekTo(safeIdx, resumePos)
                player.prepare()
                player.playWhenReady = true
                player.play()
            }
            errorRetryRunnable = retry
            mainHandler.postDelayed(retry, delayMs)
            return
        }

        // Track failed after retries: skip natively so background playback never stalls when WebView is frozen.
        if (consecutiveTrackSkips < MAX_CONSECUTIVE_SKIPS && player.mediaItemCount > 1) {
            consecutiveTrackSkips += 1
            trackRetryCount = 0
            pendingNetworkRecovery = true
            isRecoveringFromError = true
            acquireRecoveryWakeLock(RECOVERY_WAKELOCK_TIMEOUT_MS)
            mediaSession?.let { onUpdateNotification(it, true) }
            val skip = Runnable {
                errorRetryRunnable = null
                if (!::player.isInitialized || player.mediaItemCount <= 1) {
                    releaseRecoveryWakeLock()
                    return@Runnable
                }
                if (player.hasNextMediaItem()) {
                    player.seekToNextMediaItem()
                } else {
                    player.seekTo(0, 0L)
                }
                player.prepare()
                player.playWhenReady = true
                player.play()
            }
            errorRetryRunnable = skip
            mainHandler.postDelayed(skip, 1200L)
        } else {
            // Stay ready for automatic network recovery once connectivity returns; if 5G is already
            // validated (transient upstream glitch), schedule one calm recovery probe in 15s.
            pendingNetworkRecovery = true
            isRecoveringFromError = false
            if (isNetworkValidated() && player.mediaItemCount > 0) {
                acquireRecoveryWakeLock(25_000L)
                mediaSession?.let { onUpdateNotification(it, true) }
                val probe = Runnable {
                    errorRetryRunnable = null
                    if (!::player.isInitialized || player.mediaItemCount == 0 || player.isPlaying) {
                        releaseRecoveryWakeLock()
                        return@Runnable
                    }
                    consecutiveTrackSkips = 0
                    trackRetryCount = 0
                    val idx = player.currentMediaItemIndex.coerceIn(0, player.mediaItemCount - 1)
                    player.seekTo(idx, max(0L, player.currentPosition))
                    player.prepare()
                    player.playWhenReady = true
                    player.play()
                }
                errorRetryRunnable = probe
                mainHandler.postDelayed(probe, 15_000L)
            } else {
                releaseRecoveryWakeLock()
            }
        }
    }

    private fun registerPlaybackNetworkWatcher() {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.N) return
        val cm = getSystemService(Context.CONNECTIVITY_SERVICE) as? ConnectivityManager ?: return
        connectivityManager = cm
        val cb = object : ConnectivityManager.NetworkCallback() {
            override fun onCapabilitiesChanged(network: Network, caps: NetworkCapabilities) {
                if (!caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED)) return
                if (!pendingNetworkRecovery) return
                mainHandler.post {
                    if (!pendingNetworkRecovery || !::player.isInitialized || player.mediaItemCount == 0) return@post
                    if (player.isPlaying) {
                        pendingNetworkRecovery = false
                        return@post
                    }
                    pendingNetworkRecovery = false
                    cancelErrorRetry()
                    trackRetryCount = 0
                    consecutiveTrackSkips = 0
                    val pos = max(0L, player.currentPosition)
                    val idx = player.currentMediaItemIndex.coerceIn(0, player.mediaItemCount - 1)
                    player.seekTo(idx, pos)
                    player.prepare()
                    player.playWhenReady = true
                    player.play()
                }
            }
        }
        try {
            cm.registerDefaultNetworkCallback(cb)
            networkCallback = cb
        } catch (_: Throwable) {
            networkCallback = null
        }
    }

    private fun cancelPendingPreloadRunnable() {
        preloadRunnable?.let { mainHandler.removeCallbacks(it) }
        preloadRunnable = null
    }

    private fun cancelPreload() {
        preloadGeneration.incrementAndGet()
        cancelPendingPreloadRunnable()
        try {
            activeCacheWriter?.cancel()
        } catch (_: Throwable) {
            // ignore cancellation race
        } finally {
            activeCacheWriter = null
        }
    }

    private fun scheduleLookaheadPreload() {
        cancelPendingPreloadRunnable()
        val r = Runnable {
            preloadRunnable = null
            enqueueUpcomingPreloads()
        }
        preloadRunnable = r
        mainHandler.postDelayed(r, PRELOAD_DEBOUNCE_MS)
    }

    private fun enqueueUpcomingPreloads() {
        if (!::player.isInitialized || !player.playWhenReady || !player.isPlaying || player.playbackState != Player.STATE_READY) {
            return
        }
        val aheadMs = player.bufferedPosition - player.currentPosition
        val duration = player.duration
        if (aheadMs < PRELOAD_MIN_ACTIVE_BUFFER_MS &&
            duration != C.TIME_UNSET &&
            player.bufferedPosition < duration - 2_000L
        ) {
            scheduleLookaheadPreload()
            return
        }
        val cache = mediaCache ?: return
        val dsFactory = cacheDataSourceFactory ?: return
        val timeline = player.currentTimeline
        if (timeline.isEmpty) return

        val curIdx = player.currentMediaItemIndex
        if (curIdx == C.INDEX_UNSET || curIdx >= timeline.windowCount) return

        val shuffle = player.shuffleModeEnabled
        val repeatMode = player.repeatMode
        val window = Timeline.Window()
        val seenIds = HashSet<String>()
        timeline.getWindow(curIdx, window).mediaItem.mediaId.takeIf { it.isNotEmpty() }?.let {
            seenIds.add(it)
        }

        val targets = ArrayList<MediaItem>(PRELOAD_LOOKAHEAD_COUNT)
        var idx = curIdx
        var steps = 0
        val maxSteps = timeline.windowCount.coerceAtLeast(1)
        while (targets.size < PRELOAD_LOOKAHEAD_COUNT && steps < maxSteps) {
            steps++
            val nextIdx = timeline.getNextWindowIndex(idx, repeatMode, shuffle)
            val resolvedIdx = if (nextIdx != C.INDEX_UNSET) {
                nextIdx
            } else if (repeatMode == Player.REPEAT_MODE_OFF) {
                break
            } else {
                val wrapped = timeline.getNextWindowIndex(idx, Player.REPEAT_MODE_ALL, shuffle)
                if (wrapped == C.INDEX_UNSET) break else wrapped
            }
            if (resolvedIdx == curIdx && timeline.windowCount > 1) break
            val item = timeline.getWindow(resolvedIdx, window).mediaItem
            val id = item.mediaId
            val uri = item.localConfiguration?.uri
            if (uri != null && (uri.scheme == "http" || uri.scheme == "https") && seenIds.add(id.ifEmpty { uri.toString() })) {
                targets.add(item)
            }
            idx = resolvedIdx
        }

        if (targets.isEmpty()) return

        // Battery-friendly single-track lookahead (1 MB for immediate Next only).
        data class PreloadTask(val item: MediaItem, val targetBytes: Long, val skipIfCachedBytes: Long)
        val tasks = listOf(PreloadTask(targets[0], PRELOAD_FAST_BYTES, 768L * 1024L))

        val gen = preloadGeneration.incrementAndGet()
        preloadExecutor.execute {
            for (task in tasks) {
                if (preloadGeneration.get() != gen || Thread.currentThread().isInterrupted) return@execute
                val uri = task.item.localConfiguration?.uri ?: continue
                val dataSpec = DataSpec.Builder()
                    .setUri(uri)
                    .setPosition(0L)
                    .setLength(task.targetBytes)
                    .build()
                val cacheKey = CacheKeyFactory.DEFAULT.buildCacheKey(dataSpec)
                val cached = try {
                    cache.getCachedBytes(cacheKey, 0L, task.targetBytes)
                } catch (_: Throwable) {
                    0L
                }
                if (cached >= task.skipIfCachedBytes) continue
                var writerRef: CacheWriter? = null
                try {
                    val dataSource = dsFactory.createDataSourceForDownloading()
                    val writer = CacheWriter(
                        dataSource,
                        dataSpec,
                        null,
                        CacheWriter.ProgressListener { _, _, _ ->
                            if (preloadGeneration.get() != gen || Thread.currentThread().isInterrupted) {
                                writerRef?.cancel()
                            }
                        }
                    )
                    writerRef = writer
                    activeCacheWriter = writer
                    if (preloadGeneration.get() != gen) {
                        writer.cancel()
                        return@execute
                    }
                    writer.cache()
                } catch (_: Throwable) {
                    // Best-effort preload; ignore cancellation or transient network errors.
                } finally {
                    if (activeCacheWriter === writerRef) {
                        activeCacheWriter = null
                    }
                }
            }
        }
    }

    /**
     * Fire-and-forget play-start activity ping directly from PlaybackService so even
     * screen-off background playback that hits local SimpleCache or relay Nginx cache
     * appears in Admin -> User Activity. Reuses the existing OkHttp pool with zero timers.
     */
    private fun reportNativePlayStarted(mediaItem: MediaItem?) {
        val item = mediaItem ?: return
        val trackId = item.mediaId.trim()
        if (trackId.isEmpty()) return
        val uri = item.localConfiguration?.uri ?: return
        val scheme = uri.scheme?.lowercase() ?: return
        val host = uri.host ?: return
        if (scheme != "http" && scheme != "https") return

        val now = android.os.SystemClock.elapsedRealtime()
        if (trackId == lastActivityTrackId && now - lastActivityReportAtMs < ACTIVITY_DEDUP_MS) {
            return
        }
        lastActivityTrackId = trackId
        lastActivityReportAtMs = now

        val client = sharedHttpClient ?: return
        val portPart = if (uri.port > 0) ":${uri.port}" else ""
        val endpoint = "$scheme://$host$portPart/api/v1/events/play"
        val payload = JSONObject()
            .put("track_id", trackId)
            .put("played_ms", 0)
            .put("completion_ratio", 0.0)
            .put("end_reason", "started")
            .put("client_type", "android")
            .toString()

        val req = Request.Builder()
            .url(endpoint)
            .post(payload.toRequestBody(JSON_MEDIA_TYPE))
            .build()

        client.newCall(req).enqueue(object : Callback {
            override fun onFailure(call: Call, e: IOException) {
                // Best-effort telemetry; never interrupt playback or retry aggressively.
            }

            override fun onResponse(call: Call, response: Response) {
                response.close()
            }
        })
    }

    override fun onDestroy() {
        cancelErrorRetry()
        cancelStableErrorReset()
        cancelPreload()
        releaseRecoveryWakeLock()
        try {
            httpConnectionPool?.evictAll()
        } catch (_: Throwable) {}
        networkCallback?.let { cb ->
            try {
                connectivityManager?.unregisterNetworkCallback(cb)
            } catch (_: Throwable) {}
            networkCallback = null
        }
        preloadExecutor.shutdownNow()
        mediaSession?.run {
            player.release()
            release()
            mediaSession = null
        }
        super.onDestroy()
    }
}

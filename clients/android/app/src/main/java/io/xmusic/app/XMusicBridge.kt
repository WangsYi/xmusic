package io.xmusic.app

import android.annotation.SuppressLint
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.os.PowerManager
import android.provider.Settings
import android.webkit.JavascriptInterface
import android.webkit.WebView
import androidx.media3.common.MediaItem
import androidx.media3.common.MediaMetadata
import androidx.media3.common.PlaybackException
import androidx.media3.common.Player
import androidx.media3.session.MediaController
import org.json.JSONArray
import org.json.JSONObject
import kotlin.math.max

class XMusicBridge(
    private val context: Context,
    private val webView: WebView,
    private val onReloadRequested: () -> Unit,
) {
    private val mainHandler = Handler(Looper.getMainLooper())
    private var controller: MediaController? = null
    private var tickerRunning = false
    @Volatile private var isForeground = true
    private val pendingActions = ArrayDeque<Pair<String, (MediaController) -> Unit>>()
    private val dlnaCaster = XMusicDlnaCaster(context) { obj -> emitEvent(obj) }
    private val updater = AppUpdater(context) { status, percent, message ->
        val obj = JSONObject()
            .put("type", "updateProgress")
            .put("status", status)
            .put("percent", percent)
        if (!message.isNullOrBlank()) {
            obj.put("message", message)
        }
        emitEvent(obj)
    }

    private fun isEffectivelyPlaying(ctrl: MediaController): Boolean {
        return ctrl.isPlaying || (ctrl.playWhenReady && ctrl.playbackState == Player.STATE_BUFFERING)
    }

    private fun ensurePlaying(ctrl: MediaController) {
        ctrl.playWhenReady = true
        if (ctrl.playbackState == Player.STATE_IDLE || ctrl.playbackState == Player.STATE_ENDED) {
            ctrl.prepare()
        }
        ctrl.play()
        startTicker()
        emitState(ctrl)
    }

    private val progressTicker = object : Runnable {
        override fun run() {
            val ctrl = controller
            if (isForeground && ctrl != null && isEffectivelyPlaying(ctrl)) {
                emitState(ctrl)
                mainHandler.postDelayed(this, 500L)
            } else {
                tickerRunning = false
            }
        }
    }

    private val controllerListener = object : Player.Listener {
        override fun onIsPlayingChanged(isPlaying: Boolean) {
            val ctrl = controller ?: return
            emitState(ctrl)
            if (isEffectivelyPlaying(ctrl)) {
                startTicker()
            } else {
                stopTicker()
            }
        }

        override fun onPlaybackStateChanged(playbackState: Int) {
            val ctrl = controller ?: return
            emitState(ctrl)
            if (isEffectivelyPlaying(ctrl)) {
                startTicker()
            } else {
                stopTicker()
            }
            if (playbackState == Player.STATE_ENDED) {
                val trackId = ctrl.currentMediaItem?.mediaId ?: ""
                emitEvent(
                    JSONObject()
                        .put("type", "ended")
                        .put("trackId", trackId)
                )
            }
        }

        override fun onMediaItemTransition(mediaItem: MediaItem?, reason: Int) {
            val ctrl = controller ?: return
            val trackId = mediaItem?.mediaId ?: ""
            // Volume / ReplayGain is managed solely by PlaybackService to avoid dual-write races.
            emitEvent(
                JSONObject()
                    .put("type", "trackChanged")
                    .put("trackId", trackId)
            )
            emitState(ctrl)
        }

        override fun onPlayerError(error: PlaybackException) {
            val trackId = controller?.currentMediaItem?.mediaId ?: ""
            val msg = error.localizedMessage ?: error.errorCodeName
            // Defer briefly so PlaybackService's native self-healing sets isRecoveringFromError first;
            // only surface fatal error to WebView JS when native recovery is exhausted (prevents dual-skip fights).
            mainHandler.postDelayed({
                if (!PlaybackService.isRecoveringFromError) {
                    emitEvent(
                        JSONObject()
                            .put("type", "error")
                            .put("trackId", trackId)
                            .put("message", "播放失败: $msg")
                    )
                }
            }, 250L)
        }
    }

    fun attachController(ctrl: MediaController) {
        mainHandler.post {
            controller?.removeListener(controllerListener)
            controller = ctrl
            ctrl.addListener(controllerListener)
            ctrl.volume = PlaybackService.computeEffectiveVolume(
                PlaybackService.userVolume,
                PlaybackService.activeReplayGainDb
            )

            // If reopening while audio is already playing (or buffering to play) in background,
            // keep it playing untouched and discard any stale cold-start replay commands queued by WebView init.
            if (isEffectivelyPlaying(ctrl) && ctrl.mediaItemCount > 0) {
                pendingActions.clear()
                val activeId = ctrl.currentMediaItem?.mediaId ?: ""
                if (activeId.isNotEmpty()) {
                    emitEvent(JSONObject().put("type", "trackChanged").put("trackId", activeId))
                }
                emitState(ctrl)
                startTicker()
                return@post
            }

            while (pendingActions.isNotEmpty()) {
                val (_, action) = pendingActions.removeFirst()
                try {
                    action(ctrl)
                } catch (_: Throwable) {
                    // ignore individual queued command failures
                }
            }
            emitState(ctrl)
            if (isEffectivelyPlaying(ctrl)) {
                startTicker()
            }
        }
    }

    private fun withController(tag: String = "", replaceSameTag: Boolean = false, action: (MediaController) -> Unit) {
        mainHandler.post {
            val ctrl = controller
            if (ctrl != null) {
                action(ctrl)
                return@post
            }
            if (replaceSameTag && tag.isNotEmpty()) {
                pendingActions.removeAll { it.first == tag }
            }
            if (pendingActions.size >= 16) {
                pendingActions.removeFirst()
            }
            pendingActions.addLast(tag to action)
        }
    }

    fun detach() {
        dlnaCaster.shutdown()
        mainHandler.post {
            stopTicker()
            controller?.removeListener(controllerListener)
            controller = null
        }
    }

    fun setForeground(foreground: Boolean) {
        isForeground = foreground
        mainHandler.post {
            if (!foreground) {
                stopTicker()
            } else {
                controller?.let { ctrl ->
                    emitState(ctrl)
                    if (isEffectivelyPlaying(ctrl)) {
                        startTicker()
                    }
                }
            }
        }
    }

    fun syncCurrentState() {
        mainHandler.post {
            if (isForeground) {
                controller?.let { emitState(it) }
            }
        }
    }

    private fun startTicker() {
        if (!isForeground) return
        if (!tickerRunning) {
            tickerRunning = true
            mainHandler.postDelayed(progressTicker, 500L)
        }
    }

    private fun stopTicker() {
        tickerRunning = false
        mainHandler.removeCallbacks(progressTicker)
    }

    private fun emitState(ctrl: MediaController) {
        val currentItem = ctrl.currentMediaItem
        val extraDur = currentItem?.mediaMetadata?.extras?.getLong(PlaybackService.EXTRA_DURATION_MS, 0L) ?: 0L
        val dur = if (ctrl.duration > 0L && ctrl.duration != androidx.media3.common.C.TIME_UNSET) {
            ctrl.duration
        } else {
            extraDur
        }
        val payload = JSONObject()
            .put("type", "state")
            .put("playing", ctrl.isPlaying)
            .put("positionMs", max(0L, ctrl.currentPosition))
            .put("durationMs", max(0L, dur))
            .put("trackId", currentItem?.mediaId ?: "")
            .put("buffering", ctrl.playbackState == Player.STATE_BUFFERING)
        emitEvent(payload)
    }

    private fun emitEvent(obj: JSONObject) {
        // Never wake up a backgrounded/frozen WebView with JS evaluations (major battery & ColorOS-kill saver).
        if (!isForeground) return
        val js = "window.__xmusicNativeEvent && window.__xmusicNativeEvent(${obj});"
        mainHandler.post {
            if (!isForeground) return@post
            try {
                webView.evaluateJavascript(js, null)
            } catch (_: Throwable) {
                // Ignore if WebView is shutting down.
            }
        }
    }

    private fun parseMediaItems(queueJson: String): List<MediaItem> {
        val arr = JSONArray(queueJson)
        val out = ArrayList<MediaItem>(arr.length())
        for (i in 0 until arr.length()) {
            val obj = arr.optJSONObject(i) ?: continue
            val id = obj.optString("id", "").trim()
            val streamUrl = obj.optString("streamUrl", "").trim()
            if (id.isEmpty() || streamUrl.isEmpty()) continue
            val title = obj.optString("title", "未知曲目")
            val artist = obj.optString("artist", "未知歌手")
            val album = obj.optString("album", "XMusic")
            val coverUrl = obj.optString("coverUrl", "").trim()
            val durationMs = obj.optLong("durationMs", 0L)
            val replayGainDb = obj.optDouble("replayGainDb", 0.0).toFloat()

            val extras = Bundle().apply {
                putFloat(PlaybackService.EXTRA_REPLAY_GAIN_DB, replayGainDb)
                putLong(PlaybackService.EXTRA_DURATION_MS, durationMs)
            }
            val metaBuilder = MediaMetadata.Builder()
                .setTitle(title)
                .setArtist(artist)
                .setAlbumTitle(album)
                .setExtras(extras)
            if (coverUrl.isNotEmpty()) {
                metaBuilder.setArtworkUri(Uri.parse(coverUrl))
            }
            val item = MediaItem.Builder()
                .setMediaId(id)
                .setUri(streamUrl)
                .setMediaMetadata(metaBuilder.build())
                .build()
            out.add(item)
        }
        return out
    }

    @JavascriptInterface
    fun getInfo(): String {
        val pm = context.getSystemService(Context.POWER_SERVICE) as? PowerManager
        val ignoring = try {
            pm?.isIgnoringBatteryOptimizations(context.packageName) ?: false
        } catch (_: Throwable) {
            false
        }
        val pkgInfo = try {
            context.packageManager.getPackageInfo(context.packageName, 0)
        } catch (_: Throwable) {
            null
        }
        val vName = pkgInfo?.versionName ?: "1.0.0"
        val vCode = if (android.os.Build.VERSION.SDK_INT >= android.os.Build.VERSION_CODES.P) {
            pkgInfo?.longVersionCode ?: 1L
        } else {
            @Suppress("DEPRECATION")
            pkgInfo?.versionCode?.toLong() ?: 1L
        }
        return JSONObject()
            .put("platform", "android")
            .put("engine", "media3-exoplayer")
            .put("versionName", vName)
            .put("versionCode", vCode)
            .put("ignoringBatteryOptimizations", ignoring)
            .put("supportsInAppUpdate", true)
            .put("supportsPhoneCast", true)
            .toString()
    }

    @JavascriptInterface
    fun setQueueAndPlay(queueJson: String, startIndex: Int, playWhenReady: Boolean) {
        val items = try {
            parseMediaItems(queueJson)
        } catch (_: Throwable) {
            return
        }
        if (items.isEmpty()) return
        val safeIdx = startIndex.coerceIn(0, items.lastIndex)
        withController(tag = "setQueueAndPlay", replaceSameTag = true) { ctrl ->
            val targetId = items[safeIdx].mediaId
            var sameQueue = ctrl.mediaItemCount == items.size
            if (sameQueue) {
                for (i in items.indices) {
                    if (ctrl.getMediaItemAt(i).mediaId != items[i].mediaId) {
                        sameQueue = false
                        break
                    }
                }
            }
            // Never reset the currently playing track back to 00:00 on redundant sync calls.
            if (sameQueue && isEffectivelyPlaying(ctrl) && ctrl.currentMediaItem?.mediaId == targetId && ctrl.currentPosition > 1500L) {
                emitState(ctrl)
                startTicker()
                return@withController
            }
            val db = items[safeIdx].mediaMetadata.extras?.getFloat(PlaybackService.EXTRA_REPLAY_GAIN_DB, 0f) ?: 0f
            PlaybackService.activeReplayGainDb = db
            ctrl.volume = PlaybackService.computeEffectiveVolume(PlaybackService.userVolume, db)
            if (sameQueue) {
                ctrl.seekTo(safeIdx, 0L)
            } else {
                ctrl.setMediaItems(items, safeIdx, 0L)
                ctrl.prepare()
            }
            if (playWhenReady) {
                ensurePlaying(ctrl)
            } else {
                ctrl.playWhenReady = false
                emitState(ctrl)
            }
        }
    }

    @JavascriptInterface
    fun syncQueue(queueJson: String, currentId: String) {
        val items = try {
            parseMediaItems(queueJson)
        } catch (_: Throwable) {
            return
        }
        if (items.isEmpty()) return
        withController(tag = "syncQueue", replaceSameTag = true) { ctrl ->
            val curId = ctrl.currentMediaItem?.mediaId ?: ""
            if (ctrl.mediaItemCount == 0) {
                val idx = items.indexOfFirst { it.mediaId == currentId }.coerceAtLeast(0)
                ctrl.setMediaItems(items, idx, 0L)
                ctrl.prepare()
                return@withController
            }
            // If same track IDs order matches, skip churn
            if (ctrl.mediaItemCount == items.size) {
                var same = true
                for (i in items.indices) {
                    if (ctrl.getMediaItemAt(i).mediaId != items[i].mediaId) {
                        same = false
                        break
                    }
                }
                if (same) return@withController
            }
            // Update items around current playing item without interrupting playback
            val activeIdxInNew = items.indexOfFirst { it.mediaId == curId }
            if (activeIdxInNew >= 0 && ctrl.currentMediaItemIndex in 0 until ctrl.mediaItemCount) {
                val curIdx = ctrl.currentMediaItemIndex
                if (curIdx + 1 < ctrl.mediaItemCount) {
                    ctrl.removeMediaItems(curIdx + 1, ctrl.mediaItemCount)
                }
                if (activeIdxInNew + 1 < items.size) {
                    ctrl.addMediaItems(items.subList(activeIdxInNew + 1, items.size))
                }
                if (curIdx > 0) {
                    ctrl.removeMediaItems(0, curIdx)
                }
                if (activeIdxInNew > 0) {
                    ctrl.addMediaItems(0, items.subList(0, activeIdxInNew))
                }
            }
        }
    }

    @JavascriptInterface
    fun play() {
        withController { ensurePlaying(it) }
    }

    @JavascriptInterface
    fun pause() {
        withController { it.pause(); stopTicker() }
    }

    @JavascriptInterface
    fun seekTo(positionMs: Long) {
        withController {
            it.seekTo(max(0L, positionMs))
            emitState(it)
        }
    }

    @JavascriptInterface
    fun skipToNext() {
        withController(tag = "skip", replaceSameTag = true) {
            if (it.hasNextMediaItem()) {
                it.seekToNextMediaItem()
            } else if (it.mediaItemCount > 0) {
                it.seekTo(0, 0L)
            }
            it.playWhenReady = true
            if (it.playbackState == Player.STATE_IDLE || it.playbackState == Player.STATE_ENDED) {
                it.prepare()
            }
            it.play()
            startTicker()
            emitState(it)
        }
    }

    @JavascriptInterface
    fun skipToPrevious() {
        withController(tag = "skip", replaceSameTag = true) {
            if (it.hasPreviousMediaItem()) {
                it.seekToPreviousMediaItem()
            } else if (it.mediaItemCount > 0) {
                it.seekTo(it.mediaItemCount - 1, 0L)
            }
            it.playWhenReady = true
            if (it.playbackState == Player.STATE_IDLE || it.playbackState == Player.STATE_ENDED) {
                it.prepare()
            }
            it.play()
            startTicker()
            emitState(it)
        }
    }

    @JavascriptInterface
    fun setVolume(volume: Double) {
        val v = volume.toFloat().coerceIn(0f, 1f)
        PlaybackService.userVolume = v
        withController(tag = "setVolume", replaceSameTag = true) {
            it.volume = PlaybackService.computeEffectiveVolume(
                v,
                PlaybackService.activeReplayGainDb
            )
        }
    }

    @JavascriptInterface
    fun setRepeatMode(mode: String) {
        withController(tag = "setRepeatMode", replaceSameTag = true) { ctrl ->
            when (mode) {
                "single_loop" -> {
                    ctrl.shuffleModeEnabled = false
                    ctrl.repeatMode = Player.REPEAT_MODE_ONE
                }
                "shuffle" -> {
                    ctrl.repeatMode = Player.REPEAT_MODE_ALL
                    ctrl.shuffleModeEnabled = true
                }
                "sequence" -> {
                    ctrl.shuffleModeEnabled = false
                    ctrl.repeatMode = Player.REPEAT_MODE_OFF
                }
                else -> {
                    // list_loop or roam
                    ctrl.shuffleModeEnabled = false
                    ctrl.repeatMode = Player.REPEAT_MODE_ALL
                }
            }
        }
    }

    @JavascriptInterface
    fun reloadWeb() {
        mainHandler.post {
            onReloadRequested()
        }
    }

    @SuppressLint("BatteryLife")
    @JavascriptInterface
    fun openBatterySettings() {
        mainHandler.post {
            try {
                val pm = context.getSystemService(Context.POWER_SERVICE) as? PowerManager
                if (pm != null && !pm.isIgnoringBatteryOptimizations(context.packageName)) {
                    val intent = Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS).apply {
                        data = Uri.parse("package:${context.packageName}")
                        addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                    }
                    context.startActivity(intent)
                    return@post
                }
            } catch (_: Throwable) {
                // fallback below
            }
            try {
                val intent = Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS).apply {
                    data = Uri.parse("package:${context.packageName}")
                    addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                }
                context.startActivity(intent)
            } catch (_: Throwable) {
                // ignore
            }
        }
    }

    @JavascriptInterface
    fun downloadAndInstallApk(apkUrl: String) {
        updater.downloadAndInstall(apkUrl, null)
    }

    @JavascriptInterface
    fun downloadAndInstallApkWithHash(apkUrl: String, sha256: String) {
        updater.downloadAndInstall(apkUrl, sha256)
    }

    @JavascriptInterface
    fun castDiscover() {
        dlnaCaster.discoverAsync()
    }

    @JavascriptInterface
    fun castGetDevices(): String {
        return dlnaCaster.getCachedDevicesJson()
    }

    @JavascriptInterface
    fun castGetStatus(): String {
        return dlnaCaster.getStatusJson()
    }

    @JavascriptInterface
    fun castPlay(deviceId: String, trackJson: String, queueJson: String) {
        dlnaCaster.playAsync(deviceId, trackJson, queueJson)
    }

    @JavascriptInterface
    fun castControl(action: String, value: Int) {
        dlnaCaster.controlAsync(action, value)
    }

    fun resumePendingInstall() {
        mainHandler.post {
            updater.resumePendingInstallIfReady()
        }
    }
}

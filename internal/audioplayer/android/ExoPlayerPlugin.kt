package dev.mygo

import android.net.Uri
import android.os.Handler
import android.os.Looper
import androidx.annotation.OptIn
import androidx.media3.common.AudioAttributes
import androidx.media3.common.C
import androidx.media3.common.MediaItem
import androidx.media3.common.PlaybackException
import androidx.media3.common.Player
import androidx.media3.common.util.UnstableApi
import androidx.media3.datasource.DefaultDataSource
import androidx.media3.datasource.DefaultHttpDataSource
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.source.DefaultMediaSourceFactory
import org.json.JSONObject
import java.io.File

/**
 * Pure-native Android audio backend powered by Media3 ExoPlayer.
 * Supports local cached files, HTTP/HTTPS streams with custom headers (e.g. Bilibili Referer),
 * clip boundaries (start_ms/end_ms), audio focus, wake lock, and real-time event emission to Go.
 */
@OptIn(UnstableApi::class)
class ExoPlayerPlugin : MyGoPlugin {
    private var player: ExoPlayer? = null
    private var currentTrackId: String = ""
    private var volume: Float = 1.0f
    private var muted: Boolean = false
    private var inBackground: Boolean = false
    private val mainHandler = Handler(Looper.getMainLooper())
    private var progressTickRunning = false

    private val progressTicker = object : Runnable {
        override fun run() {
            val p = player
            if (!inBackground && p != null && p.isPlaying) {
                emitState(p)
                mainHandler.postDelayed(this, 250L)
            } else {
                progressTickRunning = false
            }
        }
    }

    private fun startTicker() {
        if (!inBackground && !progressTickRunning) {
            progressTickRunning = true
            mainHandler.postDelayed(progressTicker, 250L)
        }
    }

    private fun stopTicker() {
        progressTickRunning = false
        mainHandler.removeCallbacks(progressTicker)
    }

    private fun emitState(p: ExoPlayer) {
        val dur = if (p.duration == C.TIME_UNSET || p.duration < 0L) 0L else p.duration
        val pos = p.currentPosition.coerceAtLeast(0L)
        PluginHost.emit("exoplayer", "state", JSONObject().apply {
            put("track_id", currentTrackId)
            put("playing", p.isPlaying)
            put("buffering", p.playbackState == Player.STATE_BUFFERING)
            put("position_ms", pos)
            put("duration_ms", dur)
        })
    }

    private fun ensurePlayer(): ExoPlayer {
        player?.let { return it }
        val attrs = AudioAttributes.Builder()
            .setUsage(C.USAGE_MEDIA)
            .setContentType(C.AUDIO_CONTENT_TYPE_MUSIC)
            .build()
        val p = ExoPlayer.Builder(PluginHost.context)
            .setAudioAttributes(attrs, /* handleAudioFocus = */ true)
            .setWakeMode(C.WAKE_MODE_LOCAL)
            .setHandleAudioBecomingNoisy(true)
            .build()
        p.volume = if (muted) 0f else volume
        p.addListener(object : Player.Listener {
            override fun onPlaybackStateChanged(state: Int) {
                when (state) {
                    Player.STATE_BUFFERING -> {
                        PluginHost.emit("exoplayer", "buffering", JSONObject().apply {
                            put("track_id", currentTrackId)
                            put("buffering", true)
                        })
                    }
                    Player.STATE_READY -> {
                        PluginHost.emit("exoplayer", "buffering", JSONObject().apply {
                            put("track_id", currentTrackId)
                            put("buffering", false)
                        })
                        emitState(p)
                    }
                    Player.STATE_ENDED -> {
                        stopTicker()
                        PluginHost.emit("exoplayer", "ended", JSONObject().apply {
                            put("track_id", currentTrackId)
                        })
                    }
                    Player.STATE_IDLE -> {
                        stopTicker()
                    }
                }
            }

            override fun onIsPlayingChanged(isPlaying: Boolean) {
                emitState(p)
                if (isPlaying) startTicker() else stopTicker()
            }

            override fun onPlayerError(error: PlaybackException) {
                stopTicker()
                PluginHost.emit("exoplayer", "error", JSONObject().apply {
                    put("track_id", currentTrackId)
                    put("message", error.message ?: error.errorCodeName)
                })
            }
        })
        player = p
        return p
    }

    override fun call(method: String, args: JSONObject, reply: PluginReply) {
        try {
            when (method) {
                "play" -> {
                    val trackId = args.optString("track_id", "")
                    val filePath = args.optString("file_path", "")
                    val streamUrl = args.optString("stream_url", "")
                    val startMs = args.optLong("start_ms", 0L).coerceAtLeast(0L)
                    val endMs = args.optLong("end_ms", 0L).coerceAtLeast(0L)
                    val seekMs = args.optLong("seek_ms", 0L).coerceAtLeast(0L)

                    val uri = when {
                        filePath.isNotEmpty() -> Uri.fromFile(File(filePath))
                        streamUrl.isNotEmpty() -> Uri.parse(streamUrl)
                        else -> {
                            reply.failure(PluginFailure("bad_source", "empty file_path and stream_url"))
                            return
                        }
                    }

                    val httpFactory = DefaultHttpDataSource.Factory()
                        .setAllowCrossProtocolRedirects(true)
                        .setConnectTimeoutMs(15_000)
                        .setReadTimeoutMs(20_000)
                        .setUserAgent("Mozilla/5.0 (Linux; Android 14) AppleWebKit/537.36 Chrome/131.0.0.0 Mobile Safari/537.36")

                    val headersObj = args.optJSONObject("headers")
                    if (headersObj != null && headersObj.length() > 0) {
                        val map = HashMap<String, String>()
                        val keys = headersObj.keys()
                        while (keys.hasNext()) {
                            val k = keys.next()
                            val v = headersObj.optString(k, "")
                            if (v.isNotEmpty()) map[k] = v
                        }
                        if (map.isNotEmpty()) {
                            httpFactory.setDefaultRequestProperties(map)
                        }
                    }

                    val itemBuilder = MediaItem.Builder().setUri(uri)
                    if (endMs > startMs) {
                        itemBuilder.setClippingConfiguration(
                            MediaItem.ClippingConfiguration.Builder()
                                .setStartPositionMs(startMs)
                                .setEndPositionMs(endMs)
                                .build()
                        )
                    }

                    val p = ensurePlayer()
                    currentTrackId = trackId
                    val dataSourceFactory = DefaultDataSource.Factory(PluginHost.context, httpFactory)
                    val mediaSource = DefaultMediaSourceFactory(dataSourceFactory).createMediaSource(itemBuilder.build())
                    p.setMediaSource(mediaSource, if (seekMs > 0L) seekMs else 0L)
                    p.volume = if (muted) 0f else volume
                    p.prepare()
                    p.playWhenReady = true
                    emitState(p)
                    reply.success(JSONObject().put("ok", true))
                }
                "pause" -> {
                    player?.let {
                        it.playWhenReady = false
                        emitState(it)
                    }
                    stopTicker()
                    reply.success(JSONObject().put("ok", true))
                }
                "resume" -> {
                    player?.let {
                        it.playWhenReady = true
                        emitState(it)
                        startTicker()
                    }
                    reply.success(JSONObject().put("ok", true))
                }
                "stop" -> {
                    stopTicker()
                    currentTrackId = ""
                    player?.let {
                        it.stop()
                        it.clearMediaItems()
                    }
                    reply.success(JSONObject().put("ok", true))
                }
                "seek" -> {
                    val posMs = args.optLong("pos_ms", 0L).coerceAtLeast(0L)
                    player?.let {
                        it.seekTo(posMs)
                        emitState(it)
                    }
                    reply.success(JSONObject().put("ok", true))
                }
                "set_volume" -> {
                    volume = args.optDouble("volume", 1.0).toFloat().coerceIn(0f, 1f)
                    player?.volume = if (muted) 0f else volume
                    reply.success(JSONObject().put("ok", true))
                }
                "set_muted" -> {
                    muted = args.optBoolean("muted", false)
                    player?.volume = if (muted) 0f else volume
                    reply.success(JSONObject().put("ok", true))
                }
                "set_background" -> {
                    inBackground = args.optBoolean("background", false)
                    if (inBackground) {
                        stopTicker()
                    } else {
                        player?.let {
                            emitState(it)
                            if (it.isPlaying) startTicker()
                        }
                    }
                    reply.success(JSONObject().put("ok", true))
                }
                "state" -> {
                    val p = player
                    val dur = if (p == null || p.duration == C.TIME_UNSET || p.duration < 0L) 0L else p.duration
                    val pos = p?.currentPosition?.coerceAtLeast(0L) ?: 0L
                    reply.success(JSONObject().apply {
                        put("track_id", currentTrackId)
                        put("playing", p?.isPlaying == true)
                        put("buffering", p?.playbackState == Player.STATE_BUFFERING)
                        put("position_ms", pos)
                        put("duration_ms", dur)
                    })
                }
                "close" -> {
                    stopTicker()
                    currentTrackId = ""
                    player?.release()
                    player = null
                    reply.success(JSONObject().put("ok", true))
                }
                else -> {
                    reply.failure(PluginFailure("unknown_method", "unsupported method: $method"))
                }
            }
        } catch (t: Throwable) {
            reply.failure(PluginFailure("exoplayer_error", t.message ?: t.javaClass.simpleName))
        }
    }
}

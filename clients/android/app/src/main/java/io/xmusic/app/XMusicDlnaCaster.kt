package io.xmusic.app

import android.content.Context
import android.net.Uri
import android.net.wifi.WifiManager
import android.os.Handler
import android.os.Looper
import android.webkit.CookieManager
import androidx.annotation.OptIn
import androidx.media3.common.C
import androidx.media3.common.util.UnstableApi
import androidx.media3.datasource.DataSpec
import androidx.media3.datasource.cache.CacheDataSource
import androidx.media3.datasource.cache.CacheWriter
import androidx.media3.datasource.cache.ContentMetadata
import androidx.media3.datasource.cache.SimpleCache
import androidx.media3.datasource.okhttp.OkHttpDataSource
import okhttp3.ConnectionPool
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import org.json.JSONArray
import org.json.JSONObject
import org.xmlpull.v1.XmlPullParser
import org.xmlpull.v1.XmlPullParserFactory
import java.io.BufferedReader
import java.io.InputStreamReader
import java.io.StringReader
import java.net.DatagramPacket
import java.net.DatagramSocket
import java.net.Inet4Address
import java.net.InetAddress
import java.net.InetSocketAddress
import java.net.NetworkInterface
import java.net.ServerSocket
import java.net.Socket
import java.net.URI
import java.security.MessageDigest
import java.util.Locale
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicLong

class XMusicDlnaCaster(
    private val context: Context,
    private val emitEvent: (JSONObject) -> Unit,
) {
    data class DlnaDevice(
        val id: String,
        val name: String,
        val manufacturer: String,
        val model: String,
        val host: String,
        val location: String,
        val avTransportUrl: String,
        val renderingUrl: String,
        val lastSeenAt: Long,
    ) {
        fun toJson(): JSONObject = JSONObject()
            .put("id", id)
            .put("name", name)
            .put("manufacturer", manufacturer)
            .put("model", model)
            .put("host", host)
            .put("location", location)
            .put("last_seen_at", lastSeenAt)
            .put("via", "phone")
    }

    private val httpClient = OkHttpClient.Builder()
        .connectTimeout(6, TimeUnit.SECONDS)
        .readTimeout(10, TimeUnit.SECONDS)
        .build()

    private val streamClient = OkHttpClient.Builder()
        .connectionPool(ConnectionPool(8, 5, TimeUnit.MINUTES))
        .connectTimeout(10, TimeUnit.SECONDS)
        .readTimeout(0, TimeUnit.SECONDS)
        .retryOnConnectionFailure(true)
        .followRedirects(true)
        .followSslRedirects(true)
        .addInterceptor { chain ->
            val req = chain.request()
            val builder = req.newBuilder()
                .header("User-Agent", "XMusic-Android/1.3.2")
            val cookie = try {
                CookieManager.getInstance().getCookie(req.url.toString())
            } catch (_: Throwable) {
                null
            }
            if (!cookie.isNullOrBlank()) {
                builder.header("Cookie", cookie)
            }
            chain.proceed(builder.build())
        }
        .build()

    @OptIn(UnstableApi::class)
    private fun getMediaCache(): SimpleCache = PlaybackService.getSharedCache(context)

    @OptIn(UnstableApi::class)
    private val cacheDataSourceFactory: CacheDataSource.Factory by lazy {
        CacheDataSource.Factory()
            .setCache(getMediaCache())
            .setUpstreamDataSourceFactory(OkHttpDataSource.Factory(streamClient))
            .setFlags(CacheDataSource.FLAG_IGNORE_CACHE_ON_ERROR)
    }

    private val executor = Executors.newCachedThreadPool()
    private val castSerialExecutor = Executors.newSingleThreadExecutor()
    private val switchHandler = Handler(Looper.getMainLooper())
    private val castSwitchSeq = AtomicLong(0L)
    private var pendingSwitchRunnable: Runnable? = null
    @Volatile private var activeWarmWriter: CacheWriter? = null
    private val devices = ConcurrentHashMap<String, DlnaDevice>()
    private val discovering = AtomicBoolean(false)

    @Volatile private var active = false
    @Volatile private var activeDevice: DlnaDevice? = null
    @Volatile private var activeTrack: JSONObject? = null
    @Volatile private var queueItems: List<JSONObject> = emptyList()
    @Volatile private var queueIndex = 0
    @Volatile private var state = "STOPPED"
    @Volatile private var positionSec = 0
    @Volatile private var durationSec = 0
    @Volatile private var volume = 50
    @Volatile private var lastError = ""
    @Volatile private var startedAtSec = 0L
    @Volatile private var pollGeneration = 0L

    private val proxyLock = Any()
    private var proxyServer: ServerSocket? = null
    private var proxyPort: Int = 0
    private val proxyTargets = LinkedHashMap<String, String>()

    private fun registerProxyTarget(path: String, upstreamUrl: String) {
        synchronized(proxyLock) {
            proxyTargets.remove(path)
            proxyTargets[path] = upstreamUrl
            while (proxyTargets.size > 8) {
                val oldestKey = proxyTargets.entries.firstOrNull()?.key ?: break
                proxyTargets.remove(oldestKey)
            }
        }
    }

    private fun lookupProxyTarget(path: String): String? {
        synchronized(proxyLock) {
            return proxyTargets[path]
        }
    }

    private fun cancelActiveWarm() {
        try {
            activeWarmWriter?.cancel()
        } catch (_: Throwable) {
            // ignore cancellation race
        } finally {
            activeWarmWriter = null
        }
    }

    private fun cancelPendingSwitch() {
        pendingSwitchRunnable?.let { switchHandler.removeCallbacks(it) }
        pendingSwitchRunnable = null
    }

    fun shutdown() {
        castSwitchSeq.incrementAndGet()
        pollGeneration++
        active = false
        switchHandler.post { cancelPendingSwitch() }
        cancelActiveWarm()
        stopProxyLocked()
        castSerialExecutor.shutdownNow()
        executor.shutdownNow()
    }

    fun getCachedDevicesJson(): String {
        val arr = JSONArray()
        devices.values.sortedBy { it.name }.forEach { arr.put(it.toJson()) }
        return arr.toString()
    }

    fun getStatusJson(): String = buildStatusJson().toString()

    private fun buildStatusJson(): JSONObject {
        val obj = JSONObject()
            .put("active", active)
            .put("state", state)
            .put("queue_index", queueIndex)
            .put("queue_length", queueItems.size)
            .put("position_sec", positionSec)
            .put("duration_sec", durationSec)
            .put("volume", volume)
            .put("via", "phone")
        activeDevice?.let { obj.put("device", it.toJson()) }
        activeTrack?.let { obj.put("track", it) }
        if (lastError.isNotEmpty()) obj.put("last_error", lastError)
        return obj
    }

    private fun emitStatus(err: String? = null) {
        val obj = JSONObject()
            .put("type", "castStatus")
            .put("status", buildStatusJson())
        if (!err.isNullOrBlank()) obj.put("error", err)
        emitEvent(obj)
    }

    fun discoverAsync() {
        if (!discovering.compareAndSet(false, true)) return
        executor.execute {
            val wifiMgr = context.applicationContext.getSystemService(Context.WIFI_SERVICE) as? WifiManager
            val multicastLock = try {
                wifiMgr?.createMulticastLock("xmusic-ssdp")?.apply {
                    setReferenceCounted(false)
                    acquire()
                }
            } catch (_: Throwable) {
                null
            }
            try {
                val foundLocations = discoverSSDP(2600L)
                val parsed = ArrayList<DlnaDevice>()
                for (loc in foundLocations) {
                    val dev = fetchAndParseDeviceXml(loc) ?: continue
                    devices[dev.id] = dev
                    parsed.add(dev)
                }
                val arr = JSONArray()
                devices.values.sortedBy { it.name }.forEach { arr.put(it.toJson()) }
                emitEvent(
                    JSONObject()
                        .put("type", "castDevices")
                        .put("devices", arr)
                )
            } catch (t: Throwable) {
                emitEvent(
                    JSONObject()
                        .put("type", "castDevices")
                        .put("devices", JSONArray(getCachedDevicesJson()))
                        .put("error", t.localizedMessage ?: "扫描局域网设备失败")
                )
            } finally {
                try {
                    if (multicastLock?.isHeld == true) multicastLock.release()
                } catch (_: Throwable) {
                    // ignore
                }
                discovering.set(false)
            }
        }
    }

    private fun localLanIpv4s(): List<Inet4Address> {
        val out = ArrayList<Inet4Address>()
        try {
            val ifaces = NetworkInterface.getNetworkInterfaces() ?: return out
            for (iface in ifaces) {
                if (!iface.isUp || iface.isLoopback) continue
                val addrs = iface.inetAddresses
                for (addr in addrs) {
                    if (addr is Inet4Address && !addr.isLoopbackAddress && !addr.isLinkLocalAddress) {
                        out.add(addr)
                    }
                }
            }
        } catch (_: Throwable) {
            // ignore
        }
        return out
    }

    private fun discoverSSDP(timeoutMs: Long): Set<String> {
        val locations = ConcurrentHashMap.newKeySet<String>()
        val targetGroup = InetAddress.getByName("239.255.255.250")
        val searchTargets = listOf(
            "urn:schemas-upnp-org:device:MediaRenderer:1",
            "ssdp:all"
        )
        val bindAddrs = ArrayList<InetAddress?>()
        bindAddrs.add(null) // default OS socket
        bindAddrs.addAll(localLanIpv4s())

        val threads = bindAddrs.map { bindIp ->
            Thread {
                var sock: DatagramSocket? = null
                try {
                    sock = if (bindIp != null) {
                        DatagramSocket(InetSocketAddress(bindIp, 0))
                    } else {
                        DatagramSocket()
                    }
                    sock.soTimeout = 600
                    for (st in searchTargets) {
                        val msg = "M-SEARCH * HTTP/1.1\r\n" +
                            "HOST: 239.255.255.250:1900\r\n" +
                            "MAN: \"ssdp:discover\"\r\n" +
                            "MX: 2\r\n" +
                            "ST: $st\r\n\r\n"
                        val bytes = msg.toByteArray(Charsets.UTF_8)
                        sock.send(DatagramPacket(bytes, bytes.size, targetGroup, 1900))
                    }
                    val buf = ByteArray(8192)
                    val endAt = System.currentTimeMillis() + timeoutMs
                    while (System.currentTimeMillis() < endAt) {
                        try {
                            val pkt = DatagramPacket(buf, buf.size)
                            sock.receive(pkt)
                            val txt = String(pkt.data, pkt.offset, pkt.length, Charsets.UTF_8)
                            val loc = parseSsdpHeader(txt, "location")
                            if (loc.isNotEmpty()) locations.add(loc)
                        } catch (_: java.net.SocketTimeoutException) {
                            // continue until endAt
                        }
                    }
                } catch (_: Throwable) {
                    // ignore per-interface errors
                } finally {
                    try { sock?.close() } catch (_: Throwable) {}
                }
            }.also { it.start() }
        }
        threads.forEach {
            try { it.join(timeoutMs + 800L) } catch (_: Throwable) {}
        }
        return locations
    }

    private fun parseSsdpHeader(raw: String, key: String): String {
        val prefix = key.lowercase(Locale.ROOT) + ":"
        for (line in raw.replace("\r\n", "\n").split('\n')) {
            val trim = line.trim()
            if (trim.lowercase(Locale.ROOT).startsWith(prefix)) {
                return trim.substring(prefix.length).trim()
            }
        }
        return ""
    }

    private fun fetchAndParseDeviceXml(location: String): DlnaDevice? {
        return try {
            val req = Request.Builder().url(location).get().build()
            httpClient.newCall(req).execute().use { resp ->
                if (!resp.isSuccessful) return null
                val xmlStr = resp.body?.string() ?: return null
                parseDeviceXml(location, xmlStr)
            }
        } catch (_: Throwable) {
            null
        }
    }

    private fun parseDeviceXml(location: String, xmlStr: String): DlnaDevice? {
        val baseUri = URI(location)
        val factory = XmlPullParserFactory.newInstance()
        factory.isNamespaceAware = false
        val parser = factory.newPullParser()
        parser.setInput(StringReader(xmlStr))

        var friendlyName = ""
        var manufacturer = ""
        var modelName = ""
        var udn = ""
        var avTransportUrl = ""
        var renderingUrl = ""

        var curServiceType = ""
        var curControlUrl = ""
        var inService = false
        var curTag = ""

        var event = parser.eventType
        while (event != XmlPullParser.END_DOCUMENT) {
            when (event) {
                XmlPullParser.START_TAG -> {
                    val t = parser.name.substringAfterLast(':')
                    curTag = t
                    if (t == "service") {
                        inService = true
                        curServiceType = ""
                        curControlUrl = ""
                    }
                }
                XmlPullParser.TEXT -> {
                    val txt = parser.text?.trim().orEmpty()
                    if (txt.isNotEmpty()) {
                        if (inService) {
                            when (curTag) {
                                "serviceType" -> curServiceType = txt
                                "controlURL" -> curControlUrl = txt
                            }
                        } else {
                            when (curTag) {
                                "friendlyName" -> if (friendlyName.isEmpty()) friendlyName = txt
                                "manufacturer" -> if (manufacturer.isEmpty()) manufacturer = txt
                                "modelName" -> if (modelName.isEmpty()) modelName = txt
                                "UDN" -> if (udn.isEmpty()) udn = txt
                            }
                        }
                    }
                }
                XmlPullParser.END_TAG -> {
                    val t = parser.name.substringAfterLast(':')
                    if (t == "service") {
                        if (curControlUrl.isNotEmpty()) {
                            val absCtrl = try {
                                baseUri.resolve(curControlUrl).toString()
                            } catch (_: Throwable) {
                                ""
                            }
                            if (absCtrl.isNotEmpty()) {
                                if (curServiceType.contains("AVTransport:1") || curServiceType.contains("AVTransport:2")) {
                                    if (avTransportUrl.isEmpty()) avTransportUrl = absCtrl
                                } else if (curServiceType.contains("RenderingControl:1") || curServiceType.contains("RenderingControl:2")) {
                                    if (renderingUrl.isEmpty()) renderingUrl = absCtrl
                                }
                            }
                        }
                        inService = false
                    }
                    curTag = ""
                }
            }
            event = parser.next()
        }

        if (avTransportUrl.isEmpty()) return null
        val id = if (udn.isNotEmpty()) udn else "dlna_" + sha1Short(location)
        val host = baseUri.host ?: location
        val name = if (friendlyName.isNotEmpty()) friendlyName else host
        return DlnaDevice(
            id = id,
            name = name,
            manufacturer = manufacturer,
            model = modelName,
            host = host,
            location = location,
            avTransportUrl = avTransportUrl,
            renderingUrl = renderingUrl,
            lastSeenAt = System.currentTimeMillis(),
        )
    }

    private fun sha1Short(s: String): String {
        val md = MessageDigest.getInstance("SHA-1").digest(s.toByteArray(Charsets.UTF_8))
        return md.take(8).joinToString("") { "%02x".format(it) }
    }

    fun playAsync(deviceId: String, trackJson: String, queueJson: String) {
        val dev = devices[deviceId] ?: run {
            lastError = "未找到目标投屏设备，请重新扫描"
            emitStatus(lastError)
            return
        }
        val trackObj = try { JSONObject(trackJson) } catch (t: Throwable) {
            lastError = t.localizedMessage ?: "投屏参数错误"
            emitStatus(lastError)
            return
        }
        val qArr = try { JSONArray(queueJson) } catch (_: Throwable) { JSONArray() }
        val qList = ArrayList<JSONObject>(qArr.length())
        for (i in 0 until qArr.length()) {
            qArr.optJSONObject(i)?.let { qList.add(it) }
        }
        if (qList.isEmpty()) qList.add(trackObj)
        val targetId = trackObj.optString("id", "")
        val idx = qList.indexOfFirst { it.optString("id", "") == targetId }.coerceAtLeast(0)

        scheduleSerialPlay(dev, trackObj, qList, idx, debounceMs = 0L)
    }

    private fun scheduleSerialPlay(
        dev: DlnaDevice,
        trackObj: JSONObject,
        queue: List<JSONObject>,
        idx: Int,
        debounceMs: Long
    ) {
        val mySeq = castSwitchSeq.incrementAndGet()
        cancelActiveWarm()
        activeDevice = dev
        activeTrack = trackObj
        queueItems = queue
        queueIndex = idx
        positionSec = 0
        durationSec = (trackObj.optLong("duration_ms", trackObj.optLong("durationMs", 0L)) / 1000L).toInt()
        active = true
        state = "TRANSITIONING"
        lastError = ""
        emitStatus()

        val dispatch = Runnable {
            pendingSwitchRunnable = null
            if (castSwitchSeq.get() != mySeq) return@Runnable
            castSerialExecutor.execute {
                if (castSwitchSeq.get() != mySeq) return@execute
                try {
                    playResolved(dev, trackObj, queue, idx, mySeq)
                } catch (t: Throwable) {
                    if (castSwitchSeq.get() == mySeq) {
                        lastError = t.localizedMessage ?: "投屏失败"
                        emitStatus(lastError)
                    }
                }
            }
        }
        switchHandler.post {
            cancelPendingSwitch()
            if (debounceMs > 0L) {
                pendingSwitchRunnable = dispatch
                switchHandler.postDelayed(dispatch, debounceMs)
            } else {
                dispatch.run()
            }
        }
    }

    private fun playResolved(dev: DlnaDevice, rawTrack: JSONObject, queue: List<JSONObject>, idx: Int, mySeq: Long) {
        if (castSwitchSeq.get() != mySeq) return
        var trackObj = JSONObject(rawTrack.toString())
        var trackId = trackObj.optString("id", "")
        var streamUrl = trackObj.optString("streamUrl", "")
        val coverUrl = trackObj.optString("coverUrl", "")

        // JIT materialize catalog tracks before exposing URL to speaker.
        if (trackId.startsWith("cat_") && streamUrl.isNotEmpty()) {
            val uri = URI(streamUrl)
            val origin = "${uri.scheme}://${uri.authority}"
            val reqBody = JSONObject().put("track_id", trackId).toString()
                .toRequestBody("application/json; charset=utf-8".toMediaType())
            val req = Request.Builder().url("$origin/api/v1/cast/prepare").post(reqBody).build()
            httpClient.newCall(req).execute().use { resp ->
                if (!resp.isSuccessful) {
                    throw IllegalStateException("准备曲库音源失败 (HTTP ${resp.code})")
                }
                val resJson = JSONObject(resp.body?.string() ?: "{}")
                val realId = resJson.optString("track_id", "")
                if (realId.isNotEmpty()) {
                    trackId = realId
                    streamUrl = "$origin/api/v1/stream/$realId"
                    trackObj.put("id", realId)
                    trackObj.put("streamUrl", streamUrl)
                }
            }
        }

        if (streamUrl.isEmpty()) {
            throw IllegalStateException("无效的音频流地址")
        }

        val port = ensureProxyStarted()
        val phoneIp = resolveLocalIpForDevice(dev.host)
        val token = sha1Short("$trackId:${System.currentTimeMillis()}")
        val streamPath = "/stream/$token.m4a"
        registerProxyTarget(streamPath, streamUrl)
        val proxyStreamUrl = "http://$phoneIp:$port$streamPath"

        var proxyCoverUrl = ""
        if (coverUrl.startsWith("http")) {
            val coverPath = "/cover/$token.jpg"
            registerProxyTarget(coverPath, coverUrl)
            proxyCoverUrl = "http://$phoneIp:$port$coverPath"
        }

        val title = trackObj.optString("title", "XMusic")
        val artist = trackObj.optString("artist", "")
        val album = trackObj.optString("album", "")
        val durSec = (trackObj.optLong("duration_ms", trackObj.optLong("durationMs", 0L)) / 1000L).toInt()
        val didl = buildDidlMeta(proxyStreamUrl, proxyCoverUrl, title, artist, album, durSec)

        // Try direct SetAVTransportURI first (skip unconditional Stop for instant switch); fallback to Stop on error.
        val setInner = "<InstanceID>0</InstanceID>" +
            "<CurrentURI>${xmlEscape(proxyStreamUrl)}</CurrentURI>" +
            "<CurrentURIMetaData>${xmlEscape(didl)}</CurrentURIMetaData>"
        try {
            sendSoap(dev.avTransportUrl, "urn:schemas-upnp-org:service:AVTransport:1", "SetAVTransportURI", setInner)
        } catch (_: Throwable) {
            try {
                sendSoap(dev.avTransportUrl, "urn:schemas-upnp-org:service:AVTransport:1", "Stop", "<InstanceID>0</InstanceID>")
            } catch (_: Throwable) {}
            sendSoap(dev.avTransportUrl, "urn:schemas-upnp-org:service:AVTransport:1", "SetAVTransportURI", setInner)
        }
        sendSoap(dev.avTransportUrl, "urn:schemas-upnp-org:service:AVTransport:1", "Play", "<InstanceID>0</InstanceID><Speed>1</Speed>")

        active = true
        activeDevice = dev
        activeTrack = trackObj
        queueItems = queue
        queueIndex = idx
        state = "PLAYING"
        positionSec = 0
        durationSec = durSec
        lastError = ""
        startedAtSec = System.currentTimeMillis() / 1000L
        val gen = ++pollGeneration
        emitStatus()

        // Async volume sync (never blocks audio start / track switch).
        if (dev.renderingUrl.isNotEmpty()) {
            executor.execute {
                try {
                    val volXml = sendSoap(dev.renderingUrl, "urn:schemas-upnp-org:service:RenderingControl:1", "GetVolume", "<InstanceID>0</InstanceID><Channel>Master</Channel>")
                    val vStr = extractXmlTag(volXml, "CurrentVolume")
                    vStr.toIntOrNull()?.let {
                        if (it in 0..100) {
                            volume = it
                            if (gen == pollGeneration) emitStatus()
                        }
                    }
                } catch (_: Throwable) {}
            }
        }

        // Async prefetch next 2 tracks (server L2 + phone SimpleCache 512KB) & DLNA SetNextAVTransportURI.
        if (queue.size > 1) {
            val origin = try {
                val u = URI(streamUrl)
                "${u.scheme}://${u.authority}"
            } catch (_: Throwable) { "" }
            val upcoming = ArrayList<JSONObject>(2)
            val seenIds = HashSet<String>()
            seenIds.add(trackId)
            for (step in 1..queue.size) {
                if (upcoming.size >= 2) break
                val cand = queue[(idx + step) % queue.size]
                val cid = cand.optString("id", "")
                if (cid.isNotEmpty() && seenIds.add(cid)) {
                    upcoming.add(cand)
                }
            }
            if (upcoming.isNotEmpty()) {
                executor.execute {
                    if (gen != pollGeneration) return@execute
                    if (origin.isNotEmpty()) {
                        try {
                            val ids = JSONArray()
                            upcoming.forEach { ids.put(it.optString("id", "")) }
                            val body = JSONObject().put("track_ids", ids).toString()
                                .toRequestBody("application/json; charset=utf-8".toMediaType())
                            val preq = Request.Builder().url("$origin/api/v1/playback/prefetch").post(body).build()
                            httpClient.newCall(preq).execute().close()
                        } catch (_: Throwable) {}
                    }
                    val nextTrack = upcoming.first()
                    val nextId = nextTrack.optString("id", "")
                    val nextStream = nextTrack.optString("streamUrl", "")
                    if (nextId.isNotEmpty() && !nextId.startsWith("cat_") && nextStream.startsWith("http")) {
                        // Register next track proxy URL alongside current & send best-effort SetNextAVTransportURI.
                        val nextToken = sha1Short("next:$nextId:${System.currentTimeMillis()}")
                        val nextPath = "/stream/$nextToken.m4a"
                        registerProxyTarget(nextPath, nextStream)
                        val nextProxyStream = "http://$phoneIp:$port$nextPath"
                        val nextCover = nextTrack.optString("coverUrl", "")
                        var nextProxyCover = ""
                        if (nextCover.startsWith("http")) {
                            val ncp = "/cover/$nextToken.jpg"
                            registerProxyTarget(ncp, nextCover)
                            nextProxyCover = "http://$phoneIp:$port$ncp"
                        }
                        val nextDur = (nextTrack.optLong("duration_ms", nextTrack.optLong("durationMs", 0L)) / 1000L).toInt()
                        val nextDidl = buildDidlMeta(
                            nextProxyStream,
                            nextProxyCover,
                            nextTrack.optString("title", "XMusic"),
                            nextTrack.optString("artist", ""),
                            nextTrack.optString("album", ""),
                            nextDur
                        )
                        try {
                            val nextInner = "<InstanceID>0</InstanceID>" +
                                "<NextURI>${xmlEscape(nextProxyStream)}</NextURI>" +
                                "<NextURIMetaData>${xmlEscape(nextDidl)}</NextURIMetaData>"
                            sendSoap(dev.avTransportUrl, "urn:schemas-upnp-org:service:AVTransport:1", "SetNextAVTransportURI", nextInner)
                        } catch (_: Throwable) {}

                        // Pre-warm first 512 KB into phone SimpleCache for zero-latency switch.
                        if (gen == pollGeneration && castSwitchSeq.get() == mySeq) {
                            warmTrackIntoCache(nextStream, mySeq)
                        }
                    }
                }
            }
        }

        executor.execute { pollLoop(gen) }
    }

    @OptIn(UnstableApi::class)
    private fun warmTrackIntoCache(streamUrl: String, mySeq: Long) {
        if (castSwitchSeq.get() != mySeq) return
        var writerRef: CacheWriter? = null
        try {
            val spec = DataSpec.Builder()
                .setUri(Uri.parse(streamUrl))
                .setPosition(0L)
                .setLength(512L * 1024L)
                .build()
            val ds = cacheDataSourceFactory.createDataSource()
            val writer = CacheWriter(
                ds,
                spec,
                null,
                CacheWriter.ProgressListener { _, _, _ ->
                    if (castSwitchSeq.get() != mySeq) {
                        writerRef?.cancel()
                    }
                }
            )
            writerRef = writer
            activeWarmWriter = writer
            if (castSwitchSeq.get() != mySeq) {
                writer.cancel()
                return
            }
            writer.cache()
        } catch (_: Throwable) {
            // ignore warm errors
        } finally {
            if (activeWarmWriter === writerRef) {
                activeWarmWriter = null
            }
        }
    }

    private fun pollLoop(gen: Long) {
        var prevState = "PLAYING"
        while (gen == pollGeneration && active) {
            try {
                Thread.sleep(4000L)
            } catch (_: InterruptedException) {
                return
            }
            if (gen != pollGeneration || !active) return
            val dev = activeDevice ?: return
            try {
                val tXml = sendSoap(dev.avTransportUrl, "urn:schemas-upnp-org:service:AVTransport:1", "GetTransportInfo", "<InstanceID>0</InstanceID>")
                val st = extractXmlTag(tXml, "CurrentTransportState")
                if (st.isNotEmpty()) state = st
            } catch (_: Throwable) {}
            try {
                val pXml = sendSoap(dev.avTransportUrl, "urn:schemas-upnp-org:service:AVTransport:1", "GetPositionInfo", "<InstanceID>0</InstanceID>")
                val rt = extractXmlTag(pXml, "RelTime")
                val td = extractXmlTag(pXml, "TrackDuration")
                if (rt.isNotEmpty()) positionSec = parseDlnaTime(rt)
                val d = parseDlnaTime(td)
                if (d > 0) durationSec = d
            } catch (_: Throwable) {}

            emitStatus()

            val elapsed = System.currentTimeMillis() / 1000L - startedAtSec
            val finished = prevState == "PLAYING" && state == "STOPPED" &&
                ((durationSec > 0 && positionSec >= durationSec - 6) || (elapsed >= 10L && positionSec == 0))
            prevState = state
            if (finished && queueItems.isNotEmpty()) {
                val nextIdx = (queueIndex + 1) % queueItems.size
                scheduleSerialPlay(dev, queueItems[nextIdx], queueItems, nextIdx, debounceMs = 0L)
                return
            }
        }
    }

    fun controlAsync(action: String, value: Int) {
        val dev = activeDevice ?: run {
            emitStatus("当前没有进行中的手机投屏")
            return
        }
        val act = action.lowercase(Locale.ROOT).trim()
        if (act == "next" && queueItems.isNotEmpty()) {
            val nextIdx = (queueIndex + 1) % queueItems.size
            scheduleSerialPlay(dev, queueItems[nextIdx], queueItems, nextIdx, debounceMs = 220L)
            return
        }
        if (act == "prev" && queueItems.isNotEmpty()) {
            val prevIdx = if (queueIndex - 1 < 0) queueItems.lastIndex else queueIndex - 1
            scheduleSerialPlay(dev, queueItems[prevIdx], queueItems, prevIdx, debounceMs = 220L)
            return
        }
        executor.execute {
            try {
                when (act) {
                    "pause" -> {
                        sendSoap(dev.avTransportUrl, "urn:schemas-upnp-org:service:AVTransport:1", "Pause", "<InstanceID>0</InstanceID>")
                        state = "PAUSED_PLAYBACK"
                    }
                    "resume", "play" -> {
                        sendSoap(dev.avTransportUrl, "urn:schemas-upnp-org:service:AVTransport:1", "Play", "<InstanceID>0</InstanceID><Speed>1</Speed>")
                        state = "PLAYING"
                    }
                    "stop" -> {
                        castSwitchSeq.incrementAndGet()
                        pollGeneration++
                        switchHandler.post { cancelPendingSwitch() }
                        cancelActiveWarm()
                        try {
                            sendSoap(dev.avTransportUrl, "urn:schemas-upnp-org:service:AVTransport:1", "Stop", "<InstanceID>0</InstanceID>")
                        } catch (_: Throwable) {}
                        active = false
                        state = "STOPPED"
                        activeTrack = null
                        stopProxyLocked()
                    }
                    "seek" -> {
                        val t = formatDlnaTime(value.coerceAtLeast(0))
                        sendSoap(dev.avTransportUrl, "urn:schemas-upnp-org:service:AVTransport:1", "Seek", "<InstanceID>0</InstanceID><Unit>REL_TIME</Unit><Target>$t</Target>")
                        positionSec = value.coerceAtLeast(0)
                    }
                    "volume" -> {
                        if (dev.renderingUrl.isEmpty()) throw IllegalStateException("该设备不支持远程调节音量")
                        val v = value.coerceIn(0, 100)
                        sendSoap(dev.renderingUrl, "urn:schemas-upnp-org:service:RenderingControl:1", "SetVolume", "<InstanceID>0</InstanceID><Channel>Master</Channel><DesiredVolume>$v</DesiredVolume>")
                        volume = v
                    }
                }
                lastError = ""
                emitStatus()
            } catch (t: Throwable) {
                lastError = t.localizedMessage ?: "设备控制失败"
                emitStatus(lastError)
            }
        }
    }

    private fun resolveLocalIpForDevice(deviceHost: String): String {
        try {
            DatagramSocket().use { sock ->
                sock.connect(InetAddress.getByName(deviceHost), 1900)
                val ip = sock.localAddress
                if (ip is Inet4Address && !ip.isLoopbackAddress) {
                    return ip.hostAddress ?: "127.0.0.1"
                }
            }
        } catch (_: Throwable) {}
        return localLanIpv4s().firstOrNull()?.hostAddress ?: "127.0.0.1"
    }

    private fun ensureProxyStarted(): Int {
        synchronized(proxyLock) {
            proxyServer?.takeIf { !it.isClosed }?.let { return proxyPort }
            val ss = ServerSocket(0, 16, InetAddress.getByName("0.0.0.0"))
            proxyServer = ss
            proxyPort = ss.localPort
            executor.execute {
                while (!ss.isClosed) {
                    val client = try {
                        ss.accept()
                    } catch (_: Throwable) {
                        break
                    }
                    executor.execute { handleProxyClient(client) }
                }
            }
            return proxyPort
        }
    }

    private fun stopProxyLocked() {
        synchronized(proxyLock) {
            proxyTargets.clear()
            try { proxyServer?.close() } catch (_: Throwable) {}
            proxyServer = null
            proxyPort = 0
        }
    }

    private fun handleProxyClient(sock: Socket) {
        sock.use { client ->
            try {
                client.soTimeout = 15000
                val reader = BufferedReader(InputStreamReader(client.getInputStream(), Charsets.ISO_8859_1))
                val reqLine = reader.readLine() ?: return
                val parts = reqLine.split(' ')
                if (parts.size < 2) return
                val method = parts[0].uppercase(Locale.ROOT)
                val reqPath = parts[1].substringBefore('?')

                var rangeHeader: String? = null
                while (true) {
                    val line = reader.readLine() ?: break
                    if (line.isEmpty()) break
                    val idx = line.indexOf(':')
                    if (idx > 0 && line.substring(0, idx).equals("Range", ignoreCase = true)) {
                        rangeHeader = line.substring(idx + 1).trim()
                    }
                }

                val upstreamUrl = lookupProxyTarget(reqPath)
                val out = client.getOutputStream()
                if (upstreamUrl.isNullOrEmpty()) {
                    val msg = "HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"
                    out.write(msg.toByteArray(Charsets.ISO_8859_1))
                    out.flush()
                    return
                }

                if (reqPath.startsWith("/stream/")) {
                    handleCachedAudioProxy(method, upstreamUrl, rangeHeader, out)
                    return
                }

                // Cover image proxy using pooled keep-alive OkHttp client.
                val rb = Request.Builder().url(upstreamUrl)
                if (!rangeHeader.isNullOrEmpty()) rb.header("Range", rangeHeader)
                if (method == "HEAD") rb.head() else rb.get()

                streamClient.newCall(rb.build()).execute().use { resp ->
                    val statusLine = "HTTP/1.1 ${resp.code} ${resp.message.ifEmpty { "OK" }}\r\n"
                    val headers = StringBuilder(statusLine)
                    val ct = resp.header("Content-Type") ?: "image/jpeg"
                    headers.append("Content-Type: ").append(ct).append("\r\n")
                    resp.header("Content-Length")?.let { headers.append("Content-Length: ").append(it).append("\r\n") }
                    resp.header("Content-Range")?.let { headers.append("Content-Range: ").append(it).append("\r\n") }
                    headers.append("Accept-Ranges: ").append(resp.header("Accept-Ranges") ?: "bytes").append("\r\n")
                    headers.append("Connection: close\r\n\r\n")
                    out.write(headers.toString().toByteArray(Charsets.ISO_8859_1))
                    out.flush()
                    if (method != "HEAD") {
                        resp.body?.byteStream()?.use { inp ->
                            val buf = ByteArray(16 * 1024)
                            while (true) {
                                val n = inp.read(buf)
                                if (n <= 0) break
                                out.write(buf, 0, n)
                            }
                            out.flush()
                        }
                    }
                }
            } catch (_: Throwable) {
                // speaker closed connection or seek aborted
            }
        }
    }

    @OptIn(UnstableApi::class)
    private fun handleCachedAudioProxy(
        method: String,
        upstreamUrl: String,
        rangeHeader: String?,
        out: java.io.OutputStream
    ) {
        val cache = getMediaCache()
        val cachedLen = try {
            ContentMetadata.getContentLength(cache.getContentMetadata(upstreamUrl))
        } catch (_: Throwable) {
            C.LENGTH_UNSET.toLong()
        }

        if (method == "HEAD") {
            if (cachedLen > 0L) {
                val headers = "HTTP/1.1 200 OK\r\n" +
                    "Content-Type: audio/mp4\r\n" +
                    "Content-Length: $cachedLen\r\n" +
                    "Accept-Ranges: bytes\r\n" +
                    "Connection: close\r\n\r\n"
                out.write(headers.toByteArray(Charsets.ISO_8859_1))
                out.flush()
                return
            }
            val rb = Request.Builder().url(upstreamUrl).head()
            streamClient.newCall(rb.build()).execute().use { resp ->
                val headers = StringBuilder("HTTP/1.1 ${resp.code} ${resp.message.ifEmpty { "OK" }}\r\n")
                val ct = resp.header("Content-Type")?.takeIf { it != "application/octet-stream" } ?: "audio/mp4"
                headers.append("Content-Type: ").append(ct).append("\r\n")
                resp.header("Content-Length")?.let { headers.append("Content-Length: ").append(it).append("\r\n") }
                headers.append("Accept-Ranges: ").append(resp.header("Accept-Ranges") ?: "bytes").append("\r\n")
                headers.append("Connection: close\r\n\r\n")
                out.write(headers.toString().toByteArray(Charsets.ISO_8859_1))
                out.flush()
            }
            return
        }

        var startPos = 0L
        var reqLen = C.LENGTH_UNSET.toLong()
        var isRange = false
        if (!rangeHeader.isNullOrBlank() && rangeHeader.startsWith("bytes=", ignoreCase = true)) {
            val specStr = rangeHeader.substring(6).substringBefore(',').trim()
            val dash = specStr.indexOf('-')
            if (dash >= 0) {
                val sStr = specStr.substring(0, dash).trim()
                val eStr = specStr.substring(dash + 1).trim()
                val parsedStart = sStr.toLongOrNull()
                if (parsedStart != null && parsedStart >= 0L) {
                    isRange = true
                    startPos = parsedStart
                    val parsedEnd = eStr.toLongOrNull()
                    if (parsedEnd != null && parsedEnd >= parsedStart) {
                        reqLen = parsedEnd - parsedStart + 1L
                    }
                }
            }
        }

        val dataSpec = DataSpec.Builder()
            .setUri(Uri.parse(upstreamUrl))
            .setPosition(startPos)
            .setLength(reqLen)
            .build()
        val ds = cacheDataSourceFactory.createDataSource()
        try {
            val resolvedLen = ds.open(dataSpec)
            val totalLen = try {
                val m = ContentMetadata.getContentLength(cache.getContentMetadata(upstreamUrl))
                if (m > 0L) m else cachedLen
            } catch (_: Throwable) {
                cachedLen
            }

            val headers = StringBuilder()
            if (isRange) {
                headers.append("HTTP/1.1 206 Partial Content\r\n")
            } else {
                headers.append("HTTP/1.1 200 OK\r\n")
            }
            headers.append("Content-Type: audio/mp4\r\n")
            headers.append("Accept-Ranges: bytes\r\n")
            if (resolvedLen > 0L) {
                headers.append("Content-Length: ").append(resolvedLen).append("\r\n")
                if (isRange) {
                    val endPos = startPos + resolvedLen - 1L
                    val totalPart = if (totalLen > 0L) totalLen.toString() else "*"
                    headers.append("Content-Range: bytes ").append(startPos).append("-").append(endPos).append("/").append(totalPart).append("\r\n")
                }
            }
            headers.append("Connection: close\r\n\r\n")
            out.write(headers.toString().toByteArray(Charsets.ISO_8859_1))
            out.flush()

            val buf = ByteArray(32 * 1024)
            while (true) {
                val n = ds.read(buf, 0, buf.size)
                if (n == C.RESULT_END_OF_INPUT || n < 0) break
                if (n > 0) out.write(buf, 0, n)
            }
            out.flush()
        } finally {
            try { ds.close() } catch (_: Throwable) {}
        }
    }

    private fun sendSoap(controlUrl: String, serviceUrn: String, action: String, innerXml: String): String {
        val envelope = "<?xml version=\"1.0\" encoding=\"utf-8\"?>" +
            "<s:Envelope xmlns:s=\"http://schemas.xmlsoap.org/soap/envelope/\" s:encodingStyle=\"http://schemas.xmlsoap.org/soap/encoding/\">" +
            "<s:Body><u:$action xmlns:u=\"$serviceUrn\">$innerXml</u:$action></s:Body></s:Envelope>"
        val body = envelope.toRequestBody("text/xml; charset=\"utf-8\"".toMediaType())
        val req = Request.Builder()
            .url(controlUrl)
            .header("SOAPACTION", "\"$serviceUrn#$action\"")
            .post(body)
            .build()
        httpClient.newCall(req).execute().use { resp ->
            val respText = resp.body?.string().orEmpty()
            if (!resp.isSuccessful) {
                throw IllegalStateException("SOAP $action HTTP ${resp.code}")
            }
            return respText
        }
    }

    private fun buildDidlMeta(streamUrl: String, coverUrl: String, title: String, artist: String, album: String, durSec: Int): String {
        val durAttr = if (durSec > 0) " duration=\"${formatDlnaTime(durSec)}\"" else ""
        val artTag = if (coverUrl.isNotEmpty()) "<upnp:albumArtURI>${xmlEscape(coverUrl)}</upnp:albumArtURI>" else ""
        return "<DIDL-Lite xmlns=\"urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/\" xmlns:dc=\"http://purl.org/dc/elements/1.1/\" xmlns:upnp=\"urn:schemas-upnp-org:metadata-1-0/upnp/\">" +
            "<item id=\"0\" parentID=\"-1\" restricted=\"1\">" +
            "<dc:title>${xmlEscape(title.ifEmpty { "XMusic" })}</dc:title>" +
            "<upnp:artist>${xmlEscape(artist)}</upnp:artist>" +
            "<upnp:album>${xmlEscape(album)}</upnp:album>" +
            artTag +
            "<upnp:class>object.item.audioItem.musicTrack</upnp:class>" +
            "<res protocolInfo=\"http-get:*:audio/mp4:*\"$durAttr>${xmlEscape(streamUrl)}</res>" +
            "</item></DIDL-Lite>"
    }

    private fun xmlEscape(s: String): String = s
        .replace("&", "&amp;")
        .replace("<", "&lt;")
        .replace(">", "&gt;")
        .replace("\"", "&quot;")
        .replace("'", "&apos;")

    private fun extractXmlTag(body: String, tag: String): String {
        val start = "<$tag>"
        val end = "</$tag>"
        val i = body.indexOf(start)
        if (i < 0) return ""
        val j = body.indexOf(end, i + start.length)
        if (j < 0) return ""
        return body.substring(i + start.length, j).trim()
    }

    private fun formatDlnaTime(sec: Int): String {
        val s = sec.coerceAtLeast(0)
        return String.format(Locale.ROOT, "%02d:%02d:%02d", s / 3600, (s % 3600) / 60, s % 60)
    }

    private fun parseDlnaTime(raw: String): Int {
        val t = raw.trim()
        if (t.isEmpty() || t == "NOT_IMPLEMENTED") return 0
        val parts = t.split(':')
        if (parts.size != 3) return 0
        val h = parts[0].toIntOrNull() ?: 0
        val m = parts[1].toIntOrNull() ?: 0
        val s = parts[2].toDoubleOrNull()?.toInt() ?: 0
        return h * 3600 + m * 60 + s
    }
}

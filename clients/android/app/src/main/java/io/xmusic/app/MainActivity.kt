package io.xmusic.app

import android.Manifest
import android.annotation.SuppressLint
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.Color
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import android.net.Uri
import android.net.http.SslError
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.webkit.CookieManager
import android.webkit.RenderProcessGoneDetail
import android.webkit.SslErrorHandler
import android.webkit.WebChromeClient
import android.webkit.WebResourceError
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.FrameLayout
import android.widget.LinearLayout
import android.widget.TextView
import androidx.activity.OnBackPressedCallback
import androidx.activity.result.contract.ActivityResultContracts
import androidx.appcompat.app.AppCompatActivity
import androidx.core.content.ContextCompat
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import androidx.media3.session.MediaController
import androidx.media3.session.SessionToken
import com.google.common.util.concurrent.ListenableFuture
import com.google.common.util.concurrent.MoreExecutors

class MainActivity : AppCompatActivity() {

    private val startUrl = "https://music.example.com"
    private lateinit var webView: WebView
    private lateinit var errorOverlay: LinearLayout
    private lateinit var errorTitleView: TextView
    private lateinit var errorDescView: TextView
    private lateinit var errorCodeView: TextView
    private lateinit var errorStatusView: TextView
    private lateinit var bridge: XMusicBridge
    private var controllerFuture: ListenableFuture<MediaController>? = null

    private val mainHandler = Handler(Looper.getMainLooper())
    private var mainFrameFailed = false
    private var lastIntendedUrl: String = startUrl
    private var retryAttempt = 0
    private var countdownRemaining = 0
    private var isActivityResumed = false
    private var connectivityManager: ConnectivityManager? = null
    private var networkCallback: ConnectivityManager.NetworkCallback? = null

    private val retryBackoffSecs = intArrayOf(3, 6, 12, 20)

    private val countdownRunnable = object : Runnable {
        override fun run() {
            if (!isActivityResumed || errorOverlay.visibility != View.VISIBLE) return
            if (countdownRemaining > 0) {
                errorStatusView.text = "${countdownRemaining} 秒后自动重试…"
                countdownRemaining -= 1
                mainHandler.postDelayed(this, 1000L)
            } else {
                triggerRetry(clearCache = false)
            }
        }
    }

    private val autoReconnectOnNetworkRunnable = Runnable {
        if (isActivityResumed && errorOverlay.visibility == View.VISIBLE) {
            triggerRetry(clearCache = false)
        }
    }

    private val notifPermLauncher = registerForActivityResult(
        ActivityResultContracts.RequestPermission()
    ) { /* Optional notification permission result */ }

    private fun dp(value: Int): Int {
        return TypedValue.applyDimension(
            TypedValue.COMPLEX_UNIT_DIP,
            value.toFloat(),
            resources.displayMetrics
        ).toInt()
    }

    private fun pillDrawable(fillColor: Int, strokeColor: Int = Color.TRANSPARENT, strokeWidthDp: Int = 0): GradientDrawable {
        return GradientDrawable().apply {
            shape = GradientDrawable.RECTANGLE
            cornerRadius = dp(999).toFloat()
            setColor(fillColor)
            if (strokeWidthDp > 0) {
                setStroke(dp(strokeWidthDp), strokeColor)
            }
        }
    }

    private fun cardDrawable(): GradientDrawable {
        return GradientDrawable().apply {
            shape = GradientDrawable.RECTANGLE
            cornerRadius = dp(24).toFloat()
            setColor(Color.parseColor("#16161A"))
            setStroke(dp(1), Color.parseColor("#1FFFFFFF"))
        }
    }

    private fun friendlyReasonFor(errorCode: Int, rawDesc: String?): Triple<String, String, String?> {
        val desc = rawDesc?.trim().orEmpty()
        return when {
            desc.contains("ERR_CONNECTION_ABORTED", ignoreCase = true) ||
                desc.contains("ERR_CONNECTION_RESET", ignoreCase = true) ->
                Triple(
                    "网络连接暂时中断",
                    "弱网或切换基站时容易短暂断流。已缓存的歌曲仍可在后台继续播放。",
                    "ERR_CONNECTION_ABORTED"
                )
            desc.contains("ERR_NETWORK_CHANGED", ignoreCase = true) ->
                Triple(
                    "网络已切换",
                    "正在等待新网络稳定并自动重新连接。",
                    "ERR_NETWORK_CHANGED"
                )
            desc.contains("ERR_INTERNET_DISCONNECTED", ignoreCase = true) ->
                Triple(
                    "当前暂无网络连接",
                    "请检查移动数据或 Wi‑Fi 状态。信号恢复后将自动重连。",
                    "OFFLINE"
                )
            desc.contains("ERR_TIMED_OUT", ignoreCase = true) ||
                errorCode == WebViewClient.ERROR_TIMEOUT ->
                Triple(
                    "连接服务器超时",
                    "当前网络响应较慢，正在自动重试连接。",
                    "ERR_TIMED_OUT"
                )
            desc.contains("ERR_NAME_NOT_RESOLVED", ignoreCase = true) ||
                errorCode == WebViewClient.ERROR_HOST_LOOKUP ->
                Triple(
                    "暂时无法解析服务地址",
                    "请检查网络或 DNS 设置，稍后将自动重试。",
                    "DNS_ERROR"
                )
            else ->
                Triple(
                    "暂时无法连接到 XMusic",
                    "请检查网络后重试，后台已缓存的歌曲播放不受影响。",
                    if (desc.isNotEmpty()) desc else "NET_ERROR_$errorCode"
                )
        }
    }

    private fun cancelCountdown() {
        mainHandler.removeCallbacks(countdownRunnable)
        mainHandler.removeCallbacks(autoReconnectOnNetworkRunnable)
    }

    private fun scheduleAutoRetry() {
        cancelCountdown()
        if (!isActivityResumed) return
        val delaySec = retryBackoffSecs[retryAttempt.coerceAtMost(retryBackoffSecs.lastIndex)]
        retryAttempt += 1
        countdownRemaining = delaySec
        mainHandler.post(countdownRunnable)
    }

    private fun showFriendlyError(title: String, detail: String, codeLabel: String?) {
        mainHandler.post {
            mainFrameFailed = true
            webView.visibility = View.INVISIBLE
            errorTitleView.text = title
            errorDescView.text = detail
            if (!codeLabel.isNullOrBlank()) {
                errorCodeView.text = codeLabel
                errorCodeView.visibility = View.VISIBLE
            } else {
                errorCodeView.visibility = View.GONE
            }
            errorOverlay.visibility = View.VISIBLE
            errorOverlay.bringToFront()
            scheduleAutoRetry()
        }
    }

    private fun triggerRetry(clearCache: Boolean) {
        mainHandler.post {
            cancelCountdown()
            mainFrameFailed = false
            errorStatusView.text = if (clearCache) "正在清理缓存并重新连接…" else "正在重新连接 XMusic…"
            // Keep overlay visible until onPageFinished confirms a real XMusic page
            errorOverlay.visibility = View.VISIBLE
            errorOverlay.bringToFront()
            webView.visibility = View.INVISIBLE
            if (clearCache) {
                webView.clearCache(true)
            }
            val target = if (lastIntendedUrl.startsWith("https://music.example.com")) {
                lastIntendedUrl
            } else {
                startUrl
            }
            webView.loadUrl(target)
        }
    }

    private fun registerNetworkWatcher() {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.N) return
        val cm = getSystemService(Context.CONNECTIVITY_SERVICE) as? ConnectivityManager ?: return
        connectivityManager = cm
        val cb = object : ConnectivityManager.NetworkCallback() {
            override fun onAvailable(network: Network) {
                mainHandler.post {
                    if (isActivityResumed && errorOverlay.visibility == View.VISIBLE) {
                        mainHandler.removeCallbacks(autoReconnectOnNetworkRunnable)
                        errorStatusView.text = "检测到网络恢复，正在重连…"
                        mainHandler.postDelayed(autoReconnectOnNetworkRunnable, 800L)
                    }
                }
            }

            override fun onCapabilitiesChanged(network: Network, caps: NetworkCapabilities) {
                val validated = caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED)
                if (validated) {
                    mainHandler.post {
                        if (isActivityResumed && errorOverlay.visibility == View.VISIBLE) {
                            mainHandler.removeCallbacks(autoReconnectOnNetworkRunnable)
                            errorStatusView.text = "检测到网络恢复，正在重连…"
                            mainHandler.postDelayed(autoReconnectOnNetworkRunnable, 800L)
                        }
                    }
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

    @SuppressLint("SetJavaScriptEnabled")
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)

        window.statusBarColor = Color.parseColor("#0D0D0F")
        window.navigationBarColor = Color.parseColor("#0D0D0F")

        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            if (ContextCompat.checkSelfPermission(this, Manifest.permission.POST_NOTIFICATIONS)
                != PackageManager.PERMISSION_GRANTED
            ) {
                notifPermLauncher.launch(Manifest.permission.POST_NOTIFICATIONS)
            }
        }

        val root = FrameLayout(this).apply {
            setBackgroundColor(Color.parseColor("#0D0D0F"))
            layoutParams = ViewGroup.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.MATCH_PARENT
            )
        }

        webView = WebView(this).apply {
            setBackgroundColor(Color.parseColor("#0D0D0F"))
            layoutParams = FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.MATCH_PARENT,
                FrameLayout.LayoutParams.MATCH_PARENT
            )
            settings.javaScriptEnabled = true
            settings.domStorageEnabled = true
            settings.databaseEnabled = true
            settings.mediaPlaybackRequiresUserGesture = false
            settings.cacheMode = WebSettings.LOAD_DEFAULT
            settings.mixedContentMode = WebSettings.MIXED_CONTENT_NEVER_ALLOW
            settings.useWideViewPort = true
            settings.loadWithOverviewMode = true
            settings.userAgentString = "${settings.userAgentString} XMusicAndroid/1.3.4"
        }

        val cookieManager = CookieManager.getInstance()
        cookieManager.setAcceptCookie(true)
        cookieManager.setAcceptThirdPartyCookies(webView, false)

        bridge = XMusicBridge(
            context = this,
            webView = webView,
            onReloadRequested = {
                retryAttempt = 0
                triggerRetry(clearCache = true)
            }
        )
        webView.addJavascriptInterface(bridge, "XMusicNative")

        webView.webChromeClient = WebChromeClient()
        webView.webViewClient = object : WebViewClient() {
            override fun shouldOverrideUrlLoading(
                view: WebView?,
                request: WebResourceRequest?
            ): Boolean {
                val uri = request?.url ?: return false
                val host = uri.host?.lowercase() ?: ""
                if (host == "music.example.com" || host.endsWith(".music.example.com")) {
                    if (uri.path?.startsWith("/app/") == true && uri.path?.endsWith(".apk") == true) {
                        openExternal(uri)
                        return true
                    }
                    lastIntendedUrl = uri.toString()
                    return false
                }
                openExternal(uri)
                return true
            }

            override fun onPageStarted(view: WebView?, url: String?, favicon: android.graphics.Bitmap?) {
                super.onPageStarted(view, url, favicon)
                if (url != null && url.startsWith("chrome-error://")) {
                    showFriendlyError(
                        "网络连接暂时中断",
                        "弱网或切换基站时容易短暂断流。已缓存的歌曲仍可在后台继续播放。",
                        "ERR_CONNECTION_ABORTED"
                    )
                    return
                }
                if (url != null && url.startsWith("https://music.example.com")) {
                    lastIntendedUrl = url
                }
            }

            override fun onPageFinished(view: WebView?, url: String?) {
                super.onPageFinished(view, url)
                val title = view?.title.orEmpty()
                val isChromiumError = url.isNullOrBlank() ||
                    url.startsWith("chrome-error://") ||
                    url.startsWith("about:blank") ||
                    title.contains("网页无法打开") ||
                    title.contains("Webpage not available", ignoreCase = true)

                if (isChromiumError) {
                    if (!mainFrameFailed) {
                        showFriendlyError(
                            "网络连接暂时中断",
                            "弱网或切换基站时容易短暂断流。已缓存的歌曲仍可在后台继续播放。",
                            "CONNECTION_INTERRUPTED"
                        )
                    } else {
                        webView.visibility = View.INVISIBLE
                        errorOverlay.visibility = View.VISIBLE
                    }
                    return
                }

                if (!mainFrameFailed && url.startsWith("https://music.example.com")) {
                    retryAttempt = 0
                    cancelCountdown()
                    errorOverlay.visibility = View.GONE
                    webView.visibility = View.VISIBLE
                    CookieManager.getInstance().flush()
                    bridge.syncCurrentState()
                }
            }

            override fun onReceivedError(
                view: WebView?,
                request: WebResourceRequest?,
                error: WebResourceError?
            ) {
                super.onReceivedError(view, request, error)
                if (request?.isForMainFrame == true) {
                    val (t, d, c) = friendlyReasonFor(
                        error?.errorCode ?: -1,
                        error?.description?.toString()
                    )
                    showFriendlyError(t, d, c)
                }
            }

            @Deprecated("Legacy WebView error callback")
            override fun onReceivedError(
                view: WebView?,
                errorCode: Int,
                description: String?,
                failingUrl: String?
            ) {
                @Suppress("DEPRECATION")
                super.onReceivedError(view, errorCode, description, failingUrl)
                if (failingUrl == null || failingUrl.contains("music.example.com")) {
                    val (t, d, c) = friendlyReasonFor(errorCode, description)
                    showFriendlyError(t, d, c)
                }
            }

            override fun onReceivedHttpError(
                view: WebView?,
                request: WebResourceRequest?,
                errorResponse: WebResourceResponse?
            ) {
                super.onReceivedHttpError(view, request, errorResponse)
                val code = errorResponse?.statusCode ?: 0
                if (request?.isForMainFrame == true && code >= 500) {
                    showFriendlyError(
                        "服务暂时繁忙",
                        "正在自动重新连接，已缓存的歌曲后台播放不受影响。",
                        "HTTP $code"
                    )
                }
            }

            override fun onReceivedSslError(
                view: WebView?,
                handler: SslErrorHandler?,
                error: SslError?
            ) {
                handler?.cancel()
                showFriendlyError(
                    "安全连接中断",
                    "网络切换导致 TLS 握手未完成，正在自动重试。",
                    "SSL_HANDSHAKE_ERROR"
                )
            }

            override fun onRenderProcessGone(
                view: WebView?,
                detail: RenderProcessGoneDetail?
            ): Boolean {
                showFriendlyError(
                    "页面已自动恢复中",
                    "系统回收了网页渲染进程，后台播放未受影响。",
                    "RENDER_RELOAD"
                )
                return true
            }
        }

        // Sleek dark obsidian friendly retry overlay (respects status & nav bar insets)
        errorOverlay = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER
            setBackgroundColor(Color.parseColor("#0D0D0F"))
            setPadding(dp(24), dp(24), dp(24), dp(24))
            visibility = View.GONE
            layoutParams = FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.MATCH_PARENT,
                FrameLayout.LayoutParams.MATCH_PARENT
            )

            val card = LinearLayout(this@MainActivity).apply {
                orientation = LinearLayout.VERTICAL
                gravity = Gravity.CENTER_HORIZONTAL
                background = cardDrawable()
                setPadding(dp(24), dp(28), dp(24), dp(24))
                layoutParams = LinearLayout.LayoutParams(
                    LinearLayout.LayoutParams.MATCH_PARENT,
                    LinearLayout.LayoutParams.WRAP_CONTENT
                )

                val brandRow = LinearLayout(this@MainActivity).apply {
                    orientation = LinearLayout.HORIZONTAL
                    gravity = Gravity.CENTER
                    setPadding(0, 0, 0, dp(16))

                    addView(TextView(this@MainActivity).apply {
                        text = "XMusic"
                        setTextColor(Color.parseColor("#F5F5F7"))
                        textSize = 20f
                        typeface = Typeface.create("sans-serif", Typeface.BOLD)
                    })
                    addView(View(this@MainActivity).apply {
                        background = pillDrawable(Color.parseColor("#FA2D48"))
                        layoutParams = LinearLayout.LayoutParams(dp(6), dp(6)).apply {
                            leftMargin = dp(5)
                            topMargin = dp(4)
                        }
                    })
                }
                addView(brandRow)

                errorTitleView = TextView(this@MainActivity).apply {
                    text = "网络连接暂时中断"
                    setTextColor(Color.parseColor("#F5F5F7"))
                    textSize = 18f
                    typeface = Typeface.create("sans-serif-medium", Typeface.NORMAL)
                    gravity = Gravity.CENTER
                }
                addView(errorTitleView)

                errorDescView = TextView(this@MainActivity).apply {
                    text = "弱网或切换基站时容易短暂断流。已缓存的歌曲仍可在后台继续播放。"
                    setTextColor(Color.parseColor("#A6FFFFFF"))
                    textSize = 13f
                    gravity = Gravity.CENTER
                    setLineSpacing(dp(3).toFloat(), 1.0f)
                    setPadding(0, dp(10), 0, dp(14))
                }
                addView(errorDescView)

                errorCodeView = TextView(this@MainActivity).apply {
                    text = "ERR_CONNECTION_ABORTED"
                    setTextColor(Color.parseColor("#73FFFFFF"))
                    textSize = 11f
                    background = pillDrawable(Color.parseColor("#14FFFFFF"))
                    setPadding(dp(10), dp(4), dp(10), dp(4))
                    visibility = View.GONE
                }
                addView(errorCodeView)

                errorStatusView = TextView(this@MainActivity).apply {
                    text = "3 秒后自动重试…"
                    setTextColor(Color.parseColor("#FF8A9A"))
                    textSize = 12f
                    gravity = Gravity.CENTER
                    setPadding(0, dp(14), 0, dp(18))
                }
                addView(errorStatusView)

                val retryBtn = TextView(this@MainActivity).apply {
                    text = "立即重试"
                    setTextColor(Color.BLACK)
                    textSize = 14f
                    typeface = Typeface.create("sans-serif-medium", Typeface.NORMAL)
                    gravity = Gravity.CENTER
                    background = pillDrawable(Color.WHITE)
                    layoutParams = LinearLayout.LayoutParams(
                        LinearLayout.LayoutParams.MATCH_PARENT,
                        dp(46)
                    )
                    setOnClickListener {
                        retryAttempt = 0
                        triggerRetry(clearCache = false)
                    }
                }
                addView(retryBtn)

                val clearBtn = TextView(this@MainActivity).apply {
                    text = "清理缓存重连"
                    setTextColor(Color.parseColor("#D9FFFFFF"))
                    textSize = 13f
                    gravity = Gravity.CENTER
                    background = pillDrawable(
                        Color.parseColor("#0FFFFFFF"),
                        Color.parseColor("#1FFFFFFF"),
                        1
                    )
                    layoutParams = LinearLayout.LayoutParams(
                        LinearLayout.LayoutParams.MATCH_PARENT,
                        dp(42)
                    ).apply {
                        topMargin = dp(10)
                    }
                    setOnClickListener {
                        retryAttempt = 0
                        triggerRetry(clearCache = true)
                    }
                }
                addView(clearBtn)
            }
            addView(card)
        }

        ViewCompat.setOnApplyWindowInsetsListener(errorOverlay) { view, insets ->
            val bars = insets.getInsets(WindowInsetsCompat.Type.systemBars())
            view.setPadding(
                dp(24) + bars.left,
                dp(24) + bars.top,
                dp(24) + bars.right,
                dp(24) + bars.bottom
            )
            insets
        }

        root.addView(webView)
        root.addView(errorOverlay)
        setContentView(root)

        onBackPressedDispatcher.addCallback(this, object : OnBackPressedCallback(true) {
            override fun handleOnBackPressed() {
                if (errorOverlay.visibility == View.VISIBLE) {
                    moveTaskToBack(true)
                } else if (webView.canGoBack()) {
                    webView.goBack()
                } else {
                    moveTaskToBack(true)
                }
            }
        })

        registerNetworkWatcher()
        webView.loadUrl(startUrl)
        connectMediaController()
    }

    private fun openExternal(uri: Uri) {
        try {
            startActivity(Intent(Intent.ACTION_VIEW, uri).apply {
                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            })
        } catch (_: Throwable) {
            // Ignore missing handler
        }
    }

    private fun connectMediaController() {
        val token = SessionToken(this, ComponentName(this, PlaybackService::class.java))
        val future = MediaController.Builder(this, token).buildAsync()
        controllerFuture = future
        future.addListener(
            {
                try {
                    bridge.attachController(future.get())
                } catch (_: Throwable) {
                    // Ignore transient controller connect errors
                }
            },
            MoreExecutors.directExecutor()
        )
    }

    override fun onResume() {
        super.onResume()
        isActivityResumed = true
        webView.resumeTimers()
        webView.onResume()
        bridge.setForeground(true)
        bridge.resumePendingInstall()
        if (errorOverlay.visibility == View.VISIBLE) {
            triggerRetry(clearCache = false)
        }
    }

    override fun onPause() {
        isActivityResumed = false
        cancelCountdown()
        bridge.setForeground(false)
        webView.onPause()
        webView.pauseTimers()
        super.onPause()
    }

    override fun onDestroy() {
        cancelCountdown()
        networkCallback?.let { cb ->
            try {
                connectivityManager?.unregisterNetworkCallback(cb)
            } catch (_: Throwable) {
                // ignore
            }
            networkCallback = null
        }
        bridge.detach()
        controllerFuture?.let { MediaController.releaseFuture(it) }
        controllerFuture = null
        webView.destroy()
        super.onDestroy()
    }
}

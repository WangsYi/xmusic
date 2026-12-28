package io.xmusic.app

import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.provider.Settings
import androidx.core.content.FileProvider
import okhttp3.OkHttpClient
import okhttp3.Request
import java.io.File
import java.io.FileOutputStream
import java.security.MessageDigest
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean

class AppUpdater(
    private val context: Context,
    private val onProgress: (status: String, percent: Int, message: String?) -> Unit,
) {
    private val downloading = AtomicBoolean(false)

    @Volatile
    private var pendingApkFile: File? = null

    private val client = OkHttpClient.Builder()
        .connectTimeout(15, TimeUnit.SECONDS)
        .readTimeout(60, TimeUnit.SECONDS)
        .followRedirects(true)
        .followSslRedirects(true)
        .build()

    fun downloadAndInstall(apkUrl: String, expectedSha256: String?) {
        val url = apkUrl.trim()
        if (!url.startsWith("https://") && !url.startsWith("http://")) {
            onProgress("error", 0, "无效的更新地址")
            return
        }
        if (!downloading.compareAndSet(false, true)) {
            return
        }

        Thread {
            try {
                onProgress("downloading", 0, null)
                val updatesDir = File(context.cacheDir, "updates").apply { mkdirs() }
                val tmpFile = File(updatesDir, "xmusic-update.apk.part")
                val outFile = File(updatesDir, "xmusic-update.apk")
                if (tmpFile.exists()) tmpFile.delete()

                val req = Request.Builder()
                    .url(url)
                    .header("User-Agent", "XMusic-Android/1.1.0")
                    .build()

                client.newCall(req).execute().use { resp ->
                    if (!resp.isSuccessful) {
                        onProgress("error", 0, "下载失败：HTTP ${resp.code}")
                        return@Thread
                    }
                    val body = resp.body ?: run {
                        onProgress("error", 0, "安装包响应为空")
                        return@Thread
                    }
                    val total = body.contentLength()
                    var downloaded = 0L
                    var lastPct = -1

                    body.byteStream().use { input ->
                        FileOutputStream(tmpFile).use { output ->
                            val buf = ByteArray(32 * 1024)
                            while (true) {
                                val read = input.read(buf)
                                if (read == -1) break
                                output.write(buf, 0, read)
                                downloaded += read
                                if (total > 0) {
                                    val pct = ((downloaded * 100L) / total).toInt().coerceIn(0, 99)
                                    if (pct != lastPct) {
                                        lastPct = pct
                                        onProgress("downloading", pct, null)
                                    }
                                }
                            }
                            output.flush()
                        }
                    }
                }

                val expected = expectedSha256?.trim()?.lowercase() ?: ""
                if (expected.isNotEmpty()) {
                    onProgress("verifying", 99, null)
                    val actual = sha256Hex(tmpFile)
                    if (actual != expected) {
                        tmpFile.delete()
                        onProgress("error", 0, "安装包 SHA-256 校验失败，请重试")
                        return@Thread
                    }
                }

                if (outFile.exists()) outFile.delete()
                if (!tmpFile.renameTo(outFile)) {
                    tmpFile.copyTo(outFile, overwrite = true)
                    tmpFile.delete()
                }

                pendingApkFile = outFile
                tryLaunchInstaller(outFile)
            } catch (e: Throwable) {
                onProgress("error", 0, "更新失败：${e.localizedMessage ?: "网络异常"}")
            } finally {
                downloading.set(false)
            }
        }.start()
    }

    fun resumePendingInstallIfReady() {
        val file = pendingApkFile ?: return
        if (!file.exists()) {
            pendingApkFile = null
            return
        }
        if (canInstallPackages()) {
            tryLaunchInstaller(file)
        }
    }

    private fun canInstallPackages(): Boolean {
        return if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            context.packageManager.canRequestPackageInstalls()
        } else {
            true
        }
    }

    private fun tryLaunchInstaller(apkFile: File) {
        if (!canInstallPackages()) {
            onProgress("permission_needed", 100, "请在系统设置中允许 XMusic 安装未知应用，返回后将自动继续安装")
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                try {
                    val permIntent = Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES).apply {
                        data = Uri.parse("package:${context.packageName}")
                        addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                    }
                    context.startActivity(permIntent)
                } catch (_: Throwable) {
                    // ignore
                }
            }
            return
        }

        try {
            pendingApkFile = null
            val uri = FileProvider.getUriForFile(
                context,
                "${context.packageName}.fileprovider",
                apkFile
            )
            onProgress("installing", 100, null)
            val installIntent = Intent(Intent.ACTION_VIEW).apply {
                setDataAndType(uri, "application/vnd.android.package-archive")
                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_GRANT_READ_URI_PERMISSION)
            }
            context.startActivity(installIntent)
        } catch (e: Throwable) {
            onProgress("error", 100, "无法调起安装器：${e.localizedMessage ?: "未知错误"}")
        }
    }

    private fun sha256Hex(file: File): String {
        val digest = MessageDigest.getInstance("SHA-256")
        file.inputStream().use { input ->
            val buf = ByteArray(32 * 1024)
            while (true) {
                val read = input.read(buf)
                if (read == -1) break
                digest.update(buf, 0, read)
            }
        }
        return digest.digest().joinToString("") { "%02x".format(it) }
    }
}

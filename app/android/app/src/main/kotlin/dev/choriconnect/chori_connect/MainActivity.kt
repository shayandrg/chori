package dev.choriconnect.chori_connect

import android.Manifest
import android.app.Activity
import android.app.UiModeManager
import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.content.pm.ApplicationInfo
import android.content.pm.PackageManager
import android.net.Uri
import android.content.res.Configuration
import android.net.Uri
import android.net.VpnService
import android.net.ConnectivityManager
import android.graphics.Bitmap
import android.graphics.Canvas
import java.net.InetSocketAddress
import java.io.ByteArrayOutputStream
import android.os.Build
import android.provider.Settings
import android.system.Os
import android.view.View
import androidx.core.content.FileProvider
import io.flutter.embedding.android.FlutterActivity
import io.flutter.embedding.engine.FlutterEngine
import io.flutter.plugin.common.MethodChannel
import java.io.File
import java.util.concurrent.Executors

class MainActivity : FlutterActivity() {
    companion object {
        private const val CHANNEL = "dev.choriconnect/bridge"
        private const val VPN_REQ_CODE = 4201
        private const val NOTIFICATION_REQ_CODE = 4202
    }

    private val bridgeExecutor = Executors.newSingleThreadExecutor()
    private val vpnControlExecutor = Executors.newCachedThreadPool()
    private var pendingVpnResult: MethodChannel.Result? = null
    private var pendingRequestJson: String? = null

    private var tileChannel: MethodChannel? = null
    private var retainedByVpn = false

    /** Whether an app came with the phone and is no player, map, game or the like. */
    private fun isTool(info: ApplicationInfo) =
        info.flags and ApplicationInfo.FLAG_SYSTEM != 0 &&
            (Build.VERSION.SDK_INT < 26 || info.category == ApplicationInfo.CATEGORY_UNDEFINED ||
                info.category == ApplicationInfo.CATEGORY_PRODUCTIVITY ||
                info.category == ApplicationInfo.CATEGORY_ACCESSIBILITY)

    override fun provideFlutterEngine(context: Context): FlutterEngine? =
        ChoriVpnService.takeDetachedEngine()

    override fun shouldDestroyEngineWithHost(): Boolean = !retainedByVpn

    override fun cleanUpFlutterEngine(flutterEngine: FlutterEngine) {
        if (ChoriTileService.channel === tileChannel) ChoriTileService.channel = null
        MethodChannel(flutterEngine.dartExecutor.binaryMessenger, CHANNEL)
            .setMethodCallHandler(null)
        retainedByVpn = ChoriVpnService.retainDetachedEngine(flutterEngine)
        super.cleanUpFlutterEngine(flutterEngine)
    }

    override fun onStart() {
        super.onStart()
        // Android outlines the whole app when a remote or keyboard is used.
        if (Build.VERSION.SDK_INT >= 26) {
            findViewById<View>(FLUTTER_VIEW_ID)?.defaultFocusHighlightEnabled = false
        }
    }

    override fun onResume() {
        super.onResume()
        tileChannel?.invokeMethod("checkPending", null)
        requestVpnNotifications()
    }

    private fun requestVpnNotifications() {
        if (Build.VERSION.SDK_INT < 33 || !ChoriVpnService.isConnected() ||
            !lifecycle.currentState.isAtLeast(androidx.lifecycle.Lifecycle.State.RESUMED) ||
            checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED
        ) return
        val prefs = getPreferences(MODE_PRIVATE)
        if (prefs.getBoolean("askedVpnNotifications", false)) return
        prefs.edit().putBoolean("askedVpnNotifications", true).apply()
        requestPermissions(arrayOf(Manifest.permission.POST_NOTIFICATIONS), NOTIFICATION_REQ_CODE)
    }

    override fun configureFlutterEngine(flutterEngine: FlutterEngine) {
        super.configureFlutterEngine(flutterEngine)
        // Keep receiving status while detached without retaining this activity.
        val tile = MethodChannel(flutterEngine.dartExecutor.binaryMessenger, "dev.choriconnect/tile")
        tileChannel = tile
        tile.setMethodCallHandler { call, result ->
            when (call.method) {
                "consume" -> {
                    ChoriTileService.channel = tile
                    result.success(ChoriTileService.consume())
                }
                "state" -> {
                    ChoriTileService.update(call.argument<Boolean>("connected") == true,
                        call.argument<Boolean>("busy") == true)
                    result.success(null)
                }
                else -> result.notImplemented()
            }
        }
        MethodChannel(flutterEngine.dartExecutor.binaryMessenger, CHANNEL)
            .setMethodCallHandler { call, result ->
                when (call.method) {
                    "listApps" -> bridgeExecutor.execute {
                        // The browser, mail and store come with the phone, but people do use them online.
                        val online = listOf("https://example.com", "mailto:", "market://details?id=a")
                            .flatMap { packageManager.queryIntentActivities(Intent(Intent.ACTION_VIEW, Uri.parse(it)), PackageManager.MATCH_ALL) }
                            .map { it.activityInfo.packageName }.toSet()
                        // Many TV apps only have a TV launcher entry.
                        val apps = listOf(Intent.CATEGORY_LAUNCHER, Intent.CATEGORY_LEANBACK_LAUNCHER)
                            .flatMap {
                                packageManager.queryIntentActivities(
                                    Intent(Intent.ACTION_MAIN).addCategory(it), 0
                                )
                            }
                            .filter { it.activityInfo.packageName != packageName }
                            .distinctBy { it.activityInfo.packageName }
                            .map {
                                val info = it.activityInfo.applicationInfo
                                listOf(
                                    info.packageName,
                                    it.loadLabel(packageManager).toString(),
                                    if (info.packageName !in online && isTool(info)) "system" else "",
                                )
                            }
                            .sortedBy { it[1].lowercase() }
                        runOnUiThread { result.success(apps) }
                    }
                    "appIcon" -> bridgeExecutor.execute {
                        val bytes = runCatching {
                            val icon = packageManager.getApplicationIcon(call.arguments as String)
                            val image = Bitmap.createBitmap(72, 72, Bitmap.Config.ARGB_8888)
                            icon.setBounds(0, 0, 72, 72)
                            icon.draw(Canvas(image))
                            ByteArrayOutputStream().apply {
                                image.compress(Bitmap.CompressFormat.PNG, 100, this)
                            }.toByteArray()
                        }.getOrNull()
                        runOnUiThread { result.success(bytes) }
                    }
                    "startDaemon" -> {
                        val dataDir = File(filesDir, "chori-connect").absolutePath
                        bridgeExecutor.execute {
                            try {
                                Os.setenv("CHORI_DATA_DIR", dataDir, true)
                                val meta = MobileBridge.startDaemon(applicationContext)
                                runOnUiThread { result.success(meta) }
                            } catch (e: Throwable) {
                                runOnUiThread {
                                    result.error(
                                        "DAEMON_ERR",
                                        e.message ?: e.javaClass.simpleName,
                                        null
                                    )
                                }
                            }
                        }
                    }

                    "isTv" -> result.success(isTv())

                    "hasVpnSettings" -> result.success(
                        Intent(Settings.ACTION_VPN_SETTINGS).resolveActivity(packageManager) != null
                    )

                    "getFilesDir" -> result.success(filesDir.absolutePath)

                    "connectVpn" -> {
                        val reqJson = call.argument<String>("requestJson")
                        if (reqJson.isNullOrBlank()) {
                            result.error("ARG_ERR", "Missing requestJson", null)
                            return@setMethodCallHandler
                        }
                        val prepIntent = VpnService.prepare(this)
                        if (prepIntent != null) {
                            pendingVpnResult = result
                            pendingRequestJson = reqJson
                            try {
                                startActivityForResult(prepIntent, VPN_REQ_CODE)
                            } catch (_: ActivityNotFoundException) {
                                // Some TV makers remove the VPN permission screen.
                                pendingVpnResult = null
                                pendingRequestJson = null
                                result.error("VPN_ERR", "This device does not support VPN apps", null)
                            }
                        } else {
                            startVpnServiceAndReply(reqJson, result)
                        }
                    }

                    "disconnectVpn" -> {
                        ChoriVpnService.cancelActiveStart()
                        vpnControlExecutor.execute {
                            try {
                                ChoriVpnService.stopAndWait(applicationContext)
                                runOnUiThread { result.success(true) }
                            } catch (e: Throwable) {
                                runOnUiThread {
                                    result.error(
                                        "VPN_ERR",
                                        e.message ?: e.javaClass.simpleName,
                                        null
                                    )
                                }
                            }
                        }
                    }

                    "rememberVpn" -> {
                        call.argument<String>("requestJson")?.let {
                            ChoriVpnService.remember(applicationContext, it)
                        }
                        result.success(null)
                    }

                    "forgetVpn" -> {
                        ChoriVpnService.forget(applicationContext)
                        result.success(null)
                    }

                    "vpnLockdown" -> result.success(ChoriVpnService.isLockdown())

                    "openVpnSettings" -> result.success(
                        runCatching { startActivity(Intent(Settings.ACTION_VPN_SETTINGS)) }.isSuccess
                    )

                    "installApk" -> {
                        try {
                            val apk = File(call.argument<String>("path")!!)
                            val uri = FileProvider.getUriForFile(this, "$packageName.updates", apk)
                            startActivity(
                                Intent(Intent.ACTION_VIEW)
                                    .setDataAndType(uri, "application/vnd.android.package-archive")
                                    .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                            )
                            result.success(true)
                        } catch (e: Exception) {
                            result.error("INSTALL_ERR", e.message, null)
                        }
                    }

                    else -> result.notImplemented()
                }
            }
    }

    // Cheap TV boxes often leave out the TV flags but still have no touchscreen.
    private fun isTv(): Boolean =
        packageManager.hasSystemFeature(PackageManager.FEATURE_LEANBACK) ||
            getSystemService(UiModeManager::class.java).currentModeType ==
            Configuration.UI_MODE_TYPE_TELEVISION ||
            !packageManager.hasSystemFeature("android.hardware.faketouch")

    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        super.onActivityResult(requestCode, resultCode, data)
        if (requestCode == VPN_REQ_CODE) {
            val res = pendingVpnResult
            val req = pendingRequestJson
            pendingVpnResult = null
            pendingRequestJson = null
            if (res == null || req == null) return
            if (resultCode == Activity.RESULT_OK) {
                startVpnServiceAndReply(req, res)
            } else {
                res.error("VPN_DENIED", "User declined Android VPN permission", null)
            }
        }
    }

    override fun onDestroy() {
        bridgeExecutor.shutdown()
        vpnControlExecutor.shutdown()
        super.onDestroy()
    }

    private fun startVpnServiceAndReply(reqJson: String, result: MethodChannel.Result) {
        vpnControlExecutor.execute {
            try {
                val statusJson = ChoriVpnService.startAndWait(applicationContext, reqJson)
                runOnUiThread {
                    result.success(statusJson)
                    requestVpnNotifications()
                }
            } catch (e: Throwable) {
                runOnUiThread {
                    result.error("VPN_ERR", e.message ?: e.javaClass.simpleName, null)
                }
            }
        }
    }
}

/**
 * Reflection-safe wrapper over gomobile-generated `mobile.Mobile` (packaged in libs/chori_core.aar).
 */
object MobileBridge {
    private val mobileClass: Class<*> by lazy {
        Class.forName("mobile.Mobile")
    }

    private val torAssetsLock = Any()

    private fun extractTorAssets(ctx: android.content.Context, dataDir: String) {
        synchronized(torAssetsLock) {
            val targetDir = File(dataDir, "tor-assets")
            val versionFile = File(targetDir, "VERSION")
            val wantedVersion = runCatching {
                ctx.assets.open("tor/VERSION").bufferedReader().use { it.readText().trim() }
            }.getOrNull() ?: return
            val files = listOf("geoip", "geoip6", "pt_config.json")
            val upToDate = versionFile.exists() &&
                versionFile.readText().trim() == wantedVersion &&
                files.all { File(targetDir, it).let { f -> f.exists() && f.length() > 0L } }
            if (upToDate) return
            targetDir.mkdirs()
            for (name in files) {
                val tmp = File(targetDir, "$name.tmp")
                ctx.assets.open("tor/$name").use { input ->
                    tmp.outputStream().use { output -> input.copyTo(output) }
                }
                val dst = File(targetDir, name)
                if (!tmp.renameTo(dst)) {
                    dst.delete()
                    if (!tmp.renameTo(dst)) {
                        tmp.copyTo(dst, overwrite = true)
                        tmp.delete()
                    }
                }
            }
            versionFile.writeText("$wantedVersion\n")
        }
    }

    /** The core cannot rely on seeing variables set with [Os.setenv]. */
    fun setPaths(ctx: android.content.Context) {
        val dataDir = File(ctx.filesDir, "chori-connect").absolutePath
        runCatching { extractTorAssets(ctx, dataDir) }
        mobileClass.getMethod("setPaths", String::class.java, String::class.java).invoke(
            null,
            dataDir,
            ctx.applicationInfo.nativeLibraryDir
        )
    }

    fun startDaemon(ctx: android.content.Context): String {
        setPaths(ctx)
        val m = mobileClass.getMethod("startDaemon")
        return m.invoke(null) as String
    }

    fun connectWithRequestJson(reqJson: String): String {
        val m = mobileClass.getMethod("connectWithRequestJSON", String::class.java)
        return m.invoke(null, reqJson) as String
    }

    fun cancelConnect() {
        mobileClass.getMethod("cancelConnect").invoke(null)
    }

    fun disconnect() {
        val m = mobileClass.getMethod("disconnect")
        m.invoke(null)
    }

    /** Stops the tunnel but keeps showing apps as blocked, while the interface stays up. */
    fun holdVpn(reason: String) {
        mobileClass.getMethod("holdVPN", String::class.java).invoke(null, reason)
    }

    fun tunnelLost(): Boolean = mobileClass.getMethod("tunnelLost").invoke(null) as Boolean

    fun recoverTunnel(tunFd: Int): String =
        mobileClass.getMethod("recoverTunnel", Long::class.javaPrimitiveType)
            .invoke(null, tunFd.toLong()) as String

    // Before Android 10, socket ownership is available in the kernel tables.
    private fun legacyOwner(protocol: Int, port: Int): Int {
        val table = if (protocol == 6) "tcp" else "udp"
        val owners = mutableSetOf<Int>()
        for (suffix in listOf("", "6")) {
            val file = File("/proc/net/$table$suffix")
            if (!file.canRead()) continue
            file.forEachLine { row ->
                val fields = row.trim().split(Regex("\\s+"))
                if (fields.size > 7 && fields[1].substringAfter(':').toIntOrNull(16) == port) {
                    fields[7].toIntOrNull()?.let { owners.add(it) }
                }
            }
        }
        return owners.singleOrNull() ?: -1
    }

    fun registerProtector(vpnService: ChoriVpnService) {
        val protectorIface = Class.forName("mobile.SocketProtector")
        val proxy = java.lang.reflect.Proxy.newProxyInstance(
            protectorIface.classLoader,
            arrayOf(protectorIface)
        ) { _, method, args ->
            if (method.name == "packages" && args != null) {
                runCatching {
                    val protocol = (args[0] as Number).toInt()
                    val port = (args[2] as Number).toInt()
                    val uid = if (Build.VERSION.SDK_INT >= 29) {
                        vpnService.getSystemService(ConnectivityManager::class.java)
                            .getConnectionOwnerUid(protocol,
                                InetSocketAddress(args[1] as String, port),
                                InetSocketAddress(args[3] as String, (args[4] as Number).toInt()))
                    } else {
                        legacyOwner(protocol, port)
                    }
                    if (uid < 0) "" else vpnService.packageManager.getPackagesForUid(uid)
                        ?.joinToString(",").orEmpty()
                }.getOrDefault("")
            } else if (method.name == "protect" && args != null && args.isNotEmpty()) {
                val fd = (args[0] as Number).toInt()
                vpnService.protect(fd)
            } else if (method.name == "tunnelLost") {
                vpnService.onTunnelLost()
                null
            } else {
                false
            }
        }
        val m = mobileClass.getMethod("setSocketProtector", protectorIface)
        m.invoke(null, proxy)
    }
}

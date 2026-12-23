package dev.choriconnect.chori_connect

import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.net.ProxyInfo
import android.net.VpnService
import io.flutter.embedding.engine.FlutterEngine
import android.os.Build
import android.os.ParcelFileDescriptor
import android.system.Os
import androidx.core.app.NotificationCompat
import org.json.JSONObject
import java.io.File
import java.util.concurrent.CountDownLatch
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicLong

class ChoriVpnService : VpnService() {
    companion object {
        private const val CHANNEL_ID = "chori_vpn"
        private const val NOTIF_ID = 1001
        private const val ACTION_START = "dev.choriconnect.START"
        private const val ACTION_STOP = "dev.choriconnect.STOP"
        private const val EXTRA_REQ = "req_json"
        private const val EXTRA_EPOCH = "session_epoch"

        private val sessionEpoch = AtomicLong(0L)
        private val stateLock = Any()

        @Volatile
        private var activeInstance: ChoriVpnService? = null

        // Activity and service lifecycle callbacks run on the main thread.
        fun retainDetachedEngine(engine: FlutterEngine): Boolean {
            val service = activeInstance ?: return false
            if (service.detachedEngine != null) return false
            service.detachedEngine = engine
            return true
        }

        fun takeDetachedEngine(): FlutterEngine? {
            val service = activeInstance ?: return null
            return service.detachedEngine.also { service.detachedEngine = null }
        }

        @Volatile
        private var pendingStart: PendingStart? = null

        @Volatile
        private var lastStatusJson: String = """{"connected":false,"platform":"android"}"""

        fun isConnected(): Boolean = activeInstance != null &&
            JSONObject(lastStatusJson).optBoolean("connected")

        private class PendingStart(val epoch: Long) {
            val latch = CountDownLatch(1)

            @Volatile
            var statusJson: String? = null

            @Volatile
            var errorMessage: String? = null

            @Volatile
            var cancelled: Boolean = false

            fun complete(status: String) {
                statusJson = status
                latch.countDown()
            }

            fun fail(err: String) {
                errorMessage = err
                latch.countDown()
            }

            fun cancel() {
                cancelled = true
                latch.countDown()
            }
        }

        private fun completePendingIfMatch(epoch: Long, status: String) {
            synchronized(stateLock) {
                val p = pendingStart
                if (p != null && p.epoch == epoch) {
                    pendingStart = null
                    p.complete(status)
                }
            }
        }

        private fun failPendingIfMatch(epoch: Long, error: String) {
            synchronized(stateLock) {
                val p = pendingStart
                if (p != null && p.epoch == epoch) {
                    pendingStart = null
                    p.fail(error)
                }
            }
        }

        private fun cancelPendingIfMatch(epoch: Long) {
            synchronized(stateLock) {
                val p = pendingStart
                if (p != null && p.epoch == epoch) {
                    pendingStart = null
                    p.cancel()
                }
            }
        }

        fun cancelActiveStart(): Long {
            val stopEpoch = sessionEpoch.incrementAndGet()
            synchronized(stateLock) {
                pendingStart?.cancel()
                pendingStart = null
            }
            // A WARP, Psiphon or VPN Gate start can take minutes and holds vpnExecutor.
            runCatching { MobileBridge.cancelConnect() }
            return stopEpoch
        }

        fun startAndWait(context: Context, reqJson: String): String {
            val epoch = sessionEpoch.incrementAndGet()
            val pending = PendingStart(epoch)
            synchronized(stateLock) {
                pendingStart?.cancel()
                pendingStart = pending
            }

            val intent = Intent(context, ChoriVpnService::class.java).apply {
                action = ACTION_START
                putExtra(EXTRA_REQ, reqJson)
                putExtra(EXTRA_EPOCH, epoch)
            }
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                context.startForegroundService(intent)
            } else {
                context.startService(intent)
            }

            val limit = when (JSONObject(reqJson).optString("chainId")) {
                "managed-vpngate" -> 300L
                "managed-warp", "managed-psiphon" -> 150L
                else -> 25L
            }
            val finished = pending.latch.await(limit, TimeUnit.SECONDS)
            if (!finished) {
                sessionEpoch.compareAndSet(epoch, epoch + 1)
                cancelPendingIfMatch(epoch)
                throw IllegalStateException("Timed out starting Android VPN")
            }
            if (pending.cancelled || sessionEpoch.get() != epoch) {
                throw IllegalStateException("VPN connection cancelled")
            }
            pending.errorMessage?.let { err ->
                throw IllegalStateException(err)
            }
            return pending.statusJson ?: lastStatusJson
        }

        fun stopAndWait(context: Context) {
            val stopEpoch = cancelActiveStart()
            val inst = activeInstance
            if (inst != null) {
                inst.stopAndAwait(stopEpoch)
                return
            }
            try {
                MobileBridge.disconnect()
            } catch (_: Throwable) {}
            lastStatusJson = """{"connected":false,"platform":"android"}"""
        }
    }

    private val vpnExecutor = Executors.newSingleThreadExecutor()
    private val fdLock = Any()

    @Volatile
    private var tunPfd: ParcelFileDescriptor? = null
    private var detachedEngine: FlutterEngine? = null

    override fun onCreate() {
        super.onCreate()
        activeInstance = this
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        when (intent?.action) {
            ACTION_STOP -> {
                val stopEpoch = cancelActiveStart()
                executeStop(stopEpoch, null)
                return START_NOT_STICKY
            }

            ACTION_START -> {
                startForegroundNotification()
                val reqJson = intent.getStringExtra(EXTRA_REQ)
                val myEpoch = intent.getLongExtra(EXTRA_EPOCH, sessionEpoch.get())
                if (reqJson == null || sessionEpoch.get() != myEpoch) {
                    cancelPendingIfMatch(myEpoch)
                    if (sessionEpoch.get() != myEpoch) {
                        val hasNewerStart = synchronized(stateLock) { pendingStart != null }
                        if (!hasNewerStart && tunPfd == null) {
                            stopForegroundCompat()
                            stopSelf()
                        }
                    } else {
                        teardown(disconnectCore = false)
                        stopSelf()
                    }
                    return START_NOT_STICKY
                }
                val dataDir = File(filesDir, "chori-connect").absolutePath
                try {
                    vpnExecutor.execute {
                        handleStart(dataDir, reqJson, myEpoch)
                    }
                } catch (t: Throwable) {
                    teardown(disconnectCore = false)
                    stopSelf()
                    failPendingIfMatch(myEpoch, t.message ?: t.javaClass.simpleName)
                }
                return START_NOT_STICKY
            }
        }
        return START_NOT_STICKY
    }

    private fun handleStart(dataDir: String, reqJson: String, myEpoch: Long, retry: Boolean = true) {
        try {
            if (sessionEpoch.get() != myEpoch) {
                cancelPendingIfMatch(myEpoch)
                return
            }

            Os.setenv("CHORI_DATA_DIR", dataDir, true)
            MobileBridge.setPaths(this)
            MobileBridge.registerProtector(this)
            val req = JSONObject(reqJson)
            val mode = req.optString("mode", "tun")
            val socksPort = req.optInt("socksPort", 10808)
            val dnsServer = req.optString("dnsServer", "1.1.1.1").ifBlank { "1.1.1.1" }

            // Stop the reader before Android can recycle the descriptor.
            if (tunPfd != null) MobileBridge.disconnect()
            closeTunPfdOnly()

            val builder = Builder()
                .setSession("Chori Connect")
                .setMtu(1500)
                .addDisallowedApplication(packageName)

            if (mode == "tun") {
                builder
                    .addAddress("172.19.0.1", 30)
                    .addRoute("0.0.0.0", 0)
                    .addDnsServer(dnsServer)
                    .addDnsServer("8.8.8.8")
                val established = builder.establish()
                    ?: throw IllegalStateException("VpnService.establish() returned null")
                synchronized(fdLock) {
                    tunPfd = established
                }
                req.put("tunFd", established.fd)
            } else if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                // System Proxy mode on Android 10+: expose local mixed proxy + bind HTTP proxy on VPN profile
                builder
                    .addAddress("172.19.0.1", 30)
                    .setHttpProxy(ProxyInfo.buildDirectProxy("127.0.0.1", socksPort))
                val established = builder.establish()
                synchronized(fdLock) {
                    tunPfd = established
                }
            }

            if (sessionEpoch.get() != myEpoch) {
                cancelPendingIfMatch(myEpoch)
                teardown(disconnectCore = false)
                stopSelf()
                return
            }

            val status = try {
                MobileBridge.connectWithRequestJson(req.toString())
            } catch (e: java.lang.reflect.InvocationTargetException) {
                val cause = e.targetException
                // A cold start can race network recovery after force-stop. Drop the
                // failed interface and retry once, unless the user cancelled.
                if (retry && mode == "tun" && sessionEpoch.get() == myEpoch &&
                    cause.message?.contains("local VPN listener unavailable") == true
                ) {
                    MobileBridge.disconnect()
                    closeTunPfdOnly()
                    Thread.sleep(1000)
                    if (sessionEpoch.get() == myEpoch) {
                        return handleStart(dataDir, reqJson, myEpoch, retry = false)
                    }
                }
                throw cause
            }
            lastStatusJson = status

            if (sessionEpoch.get() != myEpoch) {
                cancelPendingIfMatch(myEpoch)
                teardown(disconnectCore = true)
                stopSelf()
                return
            }

            if (isConnected()) startForegroundNotification(connected = true)
            completePendingIfMatch(myEpoch, status)
        } catch (t: Throwable) {
            teardown(disconnectCore = true)
            stopSelf()
            failPendingIfMatch(myEpoch, t.message ?: t.javaClass.simpleName)
        }
    }

    private fun stopAndAwait(stopEpoch: Long) {
        val latch = CountDownLatch(1)
        executeStop(stopEpoch, latch)
        val completed = latch.await(5, TimeUnit.SECONDS)
        if (!completed && sessionEpoch.get() == stopEpoch) {
            // Even if Go disconnect is still unwinding, immediately drop the OS TUN interface.
            closeTunPfdOnly()
            stopForegroundCompat()
            stopSelf()
        }
    }

    private fun executeStop(stopEpoch: Long, latch: CountDownLatch?) {
        val task = Runnable {
            try {
                if (sessionEpoch.get() == stopEpoch) {
                    teardown(disconnectCore = true)
                    stopSelf()
                }
            } finally {
                latch?.countDown()
            }
        }
        try {
            vpnExecutor.execute(task)
        } catch (_: Throwable) {
            try {
                if (sessionEpoch.get() == stopEpoch) {
                    teardown(disconnectCore = true)
                    stopSelf()
                }
            } finally {
                latch?.countDown()
            }
        }
    }

    override fun onRevoke() {
        cancelActiveStart()
        closeTunPfdOnly()
        stopForegroundCompat()
        try {
            vpnExecutor.execute {
                try {
                    MobileBridge.disconnect()
                } catch (_: Throwable) {}
                stopSelf()
            }
        } catch (_: Throwable) {
            stopSelf()
        }
        super.onRevoke()
    }

    override fun onDestroy() {
        if (activeInstance === this) {
            activeInstance = null
        }
        val hadTun = synchronized(fdLock) { tunPfd != null }
        closeTunPfdOnly()
        stopForegroundCompat()
        if (hadTun) {
            try {
                MobileBridge.disconnect()
            } catch (_: Throwable) {}
        }
        vpnExecutor.shutdown()
        detachedEngine?.destroy()
        detachedEngine = null
        super.onDestroy()
    }

    private fun closeTunPfdOnly() {
        val pfd = synchronized(fdLock) {
            val existing = tunPfd
            tunPfd = null
            existing
        }
        try {
            pfd?.close()
        } catch (_: Throwable) {}
    }

    private fun stopForegroundCompat() {
        try {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.N) {
                stopForeground(STOP_FOREGROUND_REMOVE)
            } else {
                @Suppress("DEPRECATION")
                stopForeground(true)
            }
        } catch (_: Throwable) {}
    }

    private fun teardown(disconnectCore: Boolean) {
        if (disconnectCore) {
            try {
                MobileBridge.disconnect()
            } catch (_: Throwable) {}
        }
        closeTunPfdOnly()
        stopForegroundCompat()
        lastStatusJson = """{"connected":false,"platform":"android"}"""
    }

    private fun startForegroundNotification(connected: Boolean = false) {
        val nm = getSystemService(NotificationManager::class.java)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            val ch = NotificationChannel(
                CHANNEL_ID,
                "Chori Connect Tunnel",
                NotificationManager.IMPORTANCE_LOW
            )
            nm.createNotificationChannel(ch)
        }
        val openApp = PendingIntent.getActivity(
            this, 0, Intent(this, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP),
            PendingIntent.FLAG_IMMUTABLE
        )
        val notif = NotificationCompat.Builder(this, CHANNEL_ID)
            .setContentTitle("Chori Connect")
            .setContentText(if (connected) "VPN connected" else "Connecting to VPN…")
            .setSmallIcon(if (connected) R.drawable.ic_chori_tile else android.R.drawable.stat_notify_sync)
            .setContentIntent(openApp)
            .setOnlyAlertOnce(true)
            .setPriority(NotificationCompat.PRIORITY_LOW)
            .setForegroundServiceBehavior(
                if (connected) NotificationCompat.FOREGROUND_SERVICE_IMMEDIATE
                else NotificationCompat.FOREGROUND_SERVICE_DEFAULT
            )
            .setOngoing(true)
            .build()
        startForeground(NOTIF_ID, notif)
    }
}

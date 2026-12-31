package dev.choriconnect.chori_connect

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.ServiceConnection
import android.net.ProxyInfo
import android.net.VpnService
import io.flutter.embedding.engine.FlutterEngine
import android.os.Build
import android.os.IBinder
import android.os.ParcelFileDescriptor
import android.os.SystemClock
import android.system.ErrnoException
import android.system.Os
import android.system.OsConstants
import android.system.StructPollfd
import androidx.core.app.NotificationCompat
import androidx.core.content.ContextCompat
import org.json.JSONObject
import java.io.File
import java.net.InetAddress
import java.net.NetworkInterface
import java.util.concurrent.CountDownLatch
import java.util.concurrent.Executors
import java.util.concurrent.RejectedExecutionException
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
        private const val DISCONNECTED = """{"connected":false,"platform":"android"}"""
        private const val ACTION_RESUME = "dev.choriconnect.RESUME"
        private const val QUICK_RECOVERIES = 6
        private const val FIRST_RETRY_S = 5L
        private const val SLOW_RETRY_S = 60L
        private const val STABLE_MS = 60_000L
        private const val SAVED_REQUEST = "request"
        private const val SAVED_ON = "on"
        private const val DEFAULT_DNS = "1.1.1.1"
        private const val TUN_ADDRESS = "172.19.0.1"
        private const val KEEPER_WAIT_S = 3L

        // The app shows no warning for a planned reconnect.
        private const val RECONNECTING = "Reconnecting the VPN"
        private const val INTERRUPTED = "The VPN was interrupted"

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
        private var lastStatusJson: String = DISCONNECTED
            set(value) {
                field = value
                ChoriTileService.refresh()
            }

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
            // A retry that is under way would hold vpnExecutor.
            runCatching { MobileBridge.cancelConnect() }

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

            val reqObj = JSONObject(reqJson)
            val limit = when (reqObj.optString("chainId")) {
                "managed-vpngate" -> 300L
                "managed-warp", "managed-psiphon" -> 150L
                "managed-tor" -> {
                    val scanLimit = reqObj.optInt("torScanLimit", 0)
                    if (scanLimit > 0) 210L + 35L * scanLimit else 180L
                }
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

        /** The last VPN request, and whether that session should still be on. */
        private fun saved(context: Context) = context.getSharedPreferences("vpn", Context.MODE_PRIVATE)

        /** Brings back a session that ended with the process, after an update or a crash. */
        fun resumeSaved(context: Context) {
            if (!saved(context).getBoolean(SAVED_ON, false)) return
            ContextCompat.startForegroundService(
                context,
                Intent(context, ChoriVpnService::class.java).setAction(ACTION_RESUME)
            )
        }

        /** Keeps the request that Android restarts the VPN with. */
        fun remember(context: Context, reqJson: String) {
            saved(context).edit().putString(SAVED_REQUEST, reqJson).apply()
        }

        /** The account is gone, so Android must not start the VPN with it again. */
        fun forget(context: Context) {
            saved(context).edit().clear().commit()
        }

        /** Whether Android itself blocks apps without this VPN, or null if unknown. */
        fun isLockdown(): Boolean? = activeInstance?.let {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) it.isLockdownEnabled else null
        }

        fun stopAndWait(context: Context) {
            val stopEpoch = cancelActiveStart()
            val inst = activeInstance
            if (inst != null) {
                inst.stopAndAwait(stopEpoch)
                return
            }
            saved(context).edit().putBoolean(SAVED_ON, false).apply()
            TunKeeper.release(context)
            try {
                MobileBridge.disconnect()
            } catch (_: Throwable) {}
            lastStatusJson = DISCONNECTED
        }

        /** Updates the notification without starting the foreground service again. */
        private fun showNotice(context: Context, notice: Notice) {
            runCatching {
                context.getSystemService(NotificationManager::class.java)
                    .notify(NOTIF_ID, notification(context, notice))
            }
        }

        fun showBlocked(context: Context) = showNotice(context, Notice.DROPPED)

        fun hideNotice(context: Context) =
            context.getSystemService(NotificationManager::class.java).cancel(NOTIF_ID)

        private fun notification(context: Context, notice: Notice): Notification {
            val connected = notice == Notice.CONNECTED
            val nm = context.getSystemService(NotificationManager::class.java)
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                val ch = NotificationChannel(
                    CHANNEL_ID,
                    "Chori Connect Tunnel",
                    NotificationManager.IMPORTANCE_LOW
                )
                nm.createNotificationChannel(ch)
            }
            val openApp = PendingIntent.getActivity(
                context, 0, Intent(context, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP),
                PendingIntent.FLAG_IMMUTABLE
            )
            return NotificationCompat.Builder(context, CHANNEL_ID)
                .setContentTitle("Chori Connect")
                .setContentText(
                    when (notice) {
                        Notice.CONNECTED -> "VPN connected"
                        Notice.CONNECTING -> "Connecting to VPN…"
                        Notice.DROPPED -> "VPN dropped. Apps stay blocked until it is back."
                    }
                )
                .setSmallIcon(
                    when (notice) {
                        Notice.CONNECTED -> R.drawable.ic_chori_tile
                        Notice.CONNECTING -> android.R.drawable.stat_notify_sync
                        Notice.DROPPED -> android.R.drawable.stat_notify_error
                    }
                )
                .setContentIntent(openApp)
                .setOnlyAlertOnce(true)
                .setPriority(NotificationCompat.PRIORITY_LOW)
                .setForegroundServiceBehavior(
                    if (connected) NotificationCompat.FOREGROUND_SERVICE_IMMEDIATE
                    else NotificationCompat.FOREGROUND_SERVICE_DEFAULT
                )
                .setOngoing(true)
                .build()
        }
    }

    private enum class Notice { CONNECTING, CONNECTED, DROPPED }

    private val vpnExecutor = Executors.newSingleThreadScheduledExecutor()
    private val fdLock = Any()

    @Volatile
    private var tunPfd: ParcelFileDescriptor? = null

    // Android removes the interface, and lets apps go direct, once every copy is closed.
    private var spareTun: ParcelFileDescriptor? = null

    @Volatile
    private var keeper: IBinder? = null
    private val keeperReady = CountDownLatch(1)
    private val keeperLink = object : ServiceConnection {
        override fun onServiceConnected(name: ComponentName, service: IBinder) {
            keeper = service
            // After a crash the keeper has the only copy, and handleStart takes it back.
            val holdsLast = saved(this@ChoriVpnService).getBoolean(SAVED_ON, false)
            if (!holdsLast || synchronized(fdLock) { spareTun != null }) updateKeeper()
            keeperReady.countDown()
        }

        override fun onServiceDisconnected(name: ComponentName) {
            keeper = null
        }
    }
    private var detachedEngine: FlutterEngine? = null

    // From the moment the VPN connects until it is turned off, apps may not go direct.
    @Volatile
    private var vpnOn = false

    // After an update, Android and UpdateReceiver can both start the service.
    @Volatile
    private var resuming = false

    // Only vpnExecutor uses these.
    private var tunDns = DEFAULT_DNS
    private var builtDns: String? = null
    private var recoveries = 0
    private var recoveredAtMs = 0L
    private var retryDelay = FIRST_RETRY_S

    override fun onCreate() {
        super.onCreate()
        activeInstance = this
        val link = Intent(this, TunKeeper::class.java)
        runCatching { bindService(link, keeperLink, BIND_AUTO_CREATE or BIND_ABOVE_CLIENT) }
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
                        } else if (tunPfd != null) {
                            showNotice(if (isConnected()) Notice.CONNECTED else Notice.DROPPED)
                        }
                    } else {
                        teardown(disconnectCore = false)
                        stopSelf()
                    }
                    return if (vpnOn) START_STICKY else START_NOT_STICKY
                }
                try {
                    vpnExecutor.execute { handleStart(reqJson, myEpoch) }
                } catch (t: Throwable) {
                    teardown(disconnectCore = false)
                    stopSelf()
                    failPendingIfMatch(myEpoch, t.message ?: t.javaClass.simpleName)
                    return START_NOT_STICKY
                }
                return START_STICKY
            }
        }
        // Android restarts the service after a crash, and starts an always-on VPN.
        return resume(alwaysOn = intent?.action == SERVICE_INTERFACE)
    }

    private fun resume(alwaysOn: Boolean): Int {
        if (resuming || tunPfd != null || synchronized(stateLock) { pendingStart != null }) return START_STICKY
        startForegroundNotification()
        val reqJson = saved(this).getString(SAVED_REQUEST, null)
        if (alwaysOn) markSaved(on = true)
        if (reqJson == null || prepare(this) != null || !saved(this).getBoolean(SAVED_ON, false)) {
            stopForegroundCompat()
            stopSelf()
            return START_NOT_STICKY
        }
        val epoch = sessionEpoch.incrementAndGet()
        resuming = true
        vpnExecutor.execute {
            try {
                handleStart(reqJson, epoch)
            } finally {
                resuming = false
            }
        }
        return START_STICKY
    }

    private fun handleStart(reqJson: String, myEpoch: Long, retry: Boolean = true) {
        try {
            if (sessionEpoch.get() != myEpoch) {
                cancelPendingIfMatch(myEpoch)
                if (!isConnected()) giveUp(myEpoch)
                return
            }

            Os.setenv("CHORI_DATA_DIR", File(filesDir, "chori-connect").absolutePath, true)
            MobileBridge.registerProtector(this)
            val req = JSONObject(reqJson)
            val mode = req.optString("mode", "tun")
            val socksPort = req.optInt("socksPort", 10808)

            takeBackTun()
            // The core must stop reading before the descriptor number is used again.
            if (vpnOn && mode == "tun") MobileBridge.holdVpn(RECONNECTING)
            else if (tunPfd != null) MobileBridge.disconnect()

            if (mode == "tun") {
                tunDns = req.optString("dnsServer").ifBlank { DEFAULT_DNS }
                recoveries = 0
                val established = replaceTun()
                if (established == null) {
                    // Another VPN took over, or the user withdrew the permission.
                    closeTunPfdOnly()
                    throw IllegalStateException("VpnService.establish() returned null")
                }
                // The last session never ended, so this is a reconnect.
                if (saved(this).getBoolean(SAVED_ON, false)) vpnOn = true
                req.put("tunFd", established.fd)
            } else {
                vpnOn = false
                // System Proxy mode on Android 10+: expose local mixed proxy + bind HTTP proxy on VPN profile
                val established = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                    baseBuilder()
                        .setHttpProxy(ProxyInfo.buildDirectProxy("127.0.0.1", socksPort))
                        .establish()
                } else null
                closeTunPfdOnly()
                synchronized(fdLock) {
                    tunPfd = established
                }
            }

            if (sessionEpoch.get() != myEpoch) {
                cancelPendingIfMatch(myEpoch)
                giveUp(myEpoch)
                return
            }

            // The service can run without the app, after a crash or a restart of the phone.
            MobileBridge.startDaemon(this)
            val status = try {
                MobileBridge.connectWithRequestJson(req.toString())
            } catch (e: java.lang.reflect.InvocationTargetException) {
                val cause = e.targetException
                // A cold start can race network recovery after force-stop.
                // Retry once, unless the user cancelled.
                if (retry && mode == "tun" && sessionEpoch.get() == myEpoch &&
                    cause.message?.contains("local VPN listener unavailable") == true
                ) {
                    if (!vpnOn) {
                        MobileBridge.disconnect()
                        closeTunPfdOnly()
                    }
                    Thread.sleep(1000)
                    if (sessionEpoch.get() == myEpoch) {
                        handleStart(reqJson, myEpoch, retry = false)
                        return
                    }
                }
                throw cause
            }
            lastStatusJson = status

            if (sessionEpoch.get() != myEpoch) {
                cancelPendingIfMatch(myEpoch)
                giveUp(myEpoch)
                return
            }

            if (isConnected()) startForegroundNotification(connected = true)
            vpnOn = mode == "tun"
            retryDelay = FIRST_RETRY_S
            if (vpnOn) {
                val savedReq = if (req.optString("chainId") == "managed-tor") {
                    val method = runCatching {
                        JSONObject(status).optJSONObject("torResult")?.optString("method").orEmpty()
                    }.getOrDefault("")
                    if (method.isNotEmpty()) {
                        JSONObject(reqJson).apply {
                            put("torMethod", method)
                            put("torScanLimit", 0)
                        }.toString()
                    } else reqJson
                } else reqJson
                remember(this, savedReq)
            }
            markSaved(on = vpnOn)
            completePendingIfMatch(myEpoch, status)
        } catch (t: Throwable) {
            giveUp(myEpoch)
            failPendingIfMatch(myEpoch, t.message ?: t.javaClass.simpleName)
        }
    }

    /**
     * Ends a failed or cancelled start. A VPN that was on keeps apps blocked and
     * goes back to the last request that worked, until the user turns it off.
     */
    private fun giveUp(epoch: Long) {
        // A newer start is waiting for its turn and takes the interface over.
        if (synchronized(stateLock) { pendingStart?.let { it.epoch != epoch } } == true) return
        if (!vpnOn || tunPfd == null) {
            teardown(disconnectCore = true)
            stopSelf()
            return
        }
        runCatching { MobileBridge.holdVpn(INTERRUPTED) }
        lastStatusJson = DISCONNECTED
        showNotice(Notice.DROPPED)

        val current = sessionEpoch.get()
        val delay = retryDelay
        retryDelay = minOf(delay * 2, SLOW_RETRY_S)
        try {
            vpnExecutor.schedule({
                val last = saved(this).getString(SAVED_REQUEST, null)
                if (vpnOn && !isConnected() && sessionEpoch.get() == current && last != null) handleStart(last, current)
            }, delay, TimeUnit.SECONDS)
        } catch (_: RejectedExecutionException) {}
    }

    private fun markSaved(on: Boolean) = saved(this).edit().putBoolean(SAVED_ON, on).apply()

    private fun baseBuilder(): Builder = Builder()
        .setSession("Chori Connect")
        .setMtu(1500)
        .addDisallowedApplication(packageName)
        .addAddress(TUN_ADDRESS, 30)
        // Otherwise Android treats every network as metered while the VPN is on.
        .apply { if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) setMetered(false) }

    private fun tunBuilder(): Builder = baseBuilder()
        .addRoute("0.0.0.0", 0)
        .addDnsServer(tunDns)
        .addDnsServer("8.8.8.8")

    /** The core calls this from its own thread after it blocks a dropped VPN. */
    fun onTunnelLost() {
        val epoch = sessionEpoch.get()
        try {
            vpnExecutor.execute {
                if (SystemClock.elapsedRealtime() - recoveredAtMs > STABLE_MS) recoveries = 0
                scheduleRecovery(epoch)
            }
        } catch (_: RejectedExecutionException) {}
    }

    private fun canRecover(epoch: Long) = sessionEpoch.get() == epoch &&
        activeInstance === this && MobileBridge.tunnelLost()

    private fun scheduleRecovery(epoch: Long) {
        if (!canRecover(epoch)) return
        lastStatusJson = DISCONNECTED
        // The interface left by the last try stays up and keeps traffic blocked.
        val quick = recoveries < QUICK_RECOVERIES
        showNotice(if (quick) Notice.CONNECTING else Notice.DROPPED)
        val delay = if (quick) recoveries++.toLong() else SLOW_RETRY_S
        try {
            vpnExecutor.schedule({ recoverTunnel(epoch) }, delay, TimeUnit.SECONDS)
        } catch (_: RejectedExecutionException) {}
    }

    private fun recoverTunnel(epoch: Long) {
        if (!canRecover(epoch)) return
        try {
            val tun = replaceTun()
            if (tun == null) {
                // Another VPN took over, or the user withdrew the permission.
                teardown(disconnectCore = true)
                stopSelf()
                return
            }
            val status = MobileBridge.recoverTunnel(tun.fd)
            lastStatusJson = status
            recoveredAtMs = SystemClock.elapsedRealtime()
            showNotice(Notice.CONNECTED)
        } catch (_: Throwable) {
            scheduleRecovery(epoch)
        }
        // A stop or start that came in meanwhile is next in line and ends this
        // session itself, unless it could not wait.
        if (!vpnOn) {
            runCatching { MobileBridge.disconnect() }
            closeTunPfdOnly()
            lastStatusJson = DISCONNECTED
        }
    }

    /** Readies the interface for a new session of the core. */
    private fun replaceTun(): ParcelFileDescriptor? {
        forgetLostTun()
        reuseTun()?.let { return it }
        val next = tunBuilder().establish() ?: return null
        closeTunPfdOnly()
        synchronized(fdLock) {
            tunPfd = next
            spareTun = runCatching { next.dup() }.getOrNull()
        }
        builtDns = tunDns
        // Started as well as bound, so that it outlives a crash of this process.
        runCatching { startService(Intent(this, TunKeeper::class.java)) }
        updateKeeper()
        return next
    }

    /** Gives the keeper the current interface, or nothing once the VPN is off. */
    private fun updateKeeper() = synchronized(fdLock) {
        val link = keeper
        if (link != null) runCatching { TunKeeper.keep(link, spareTun) }
    }

    /** After a crash, picks up the interface that has been blocking apps since. */
    private fun takeBackTun() {
        if (tunPfd != null || !saved(this).getBoolean(SAVED_ON, false)) return
        keeperReady.await(KEEPER_WAIT_S, TimeUnit.SECONDS)
        val kept = keeper?.let { runCatching { TunKeeper.take(it) }.getOrNull() } ?: return
        if (!isUp(kept)) {
            kept.close()
            return
        }
        synchronized(fdLock) {
            spareTun = kept
            tunPfd = runCatching { kept.dup() }.getOrNull()
        }
        vpnOn = true
    }

    // Apps go direct while Android swaps interfaces, so a VPN that is on keeps its own.
    // A new DNS server does not need a swap: the core answers the lookups.
    private fun reuseTun(): ParcelFileDescriptor? = synchronized(fdLock) {
        val spare = spareTun ?: return null
        if (!isUp(spare) || (!vpnOn && builtDns != tunDns)) return null
        val next = runCatching { spare.dup() }.getOrNull() ?: return null
        val old = tunPfd
        tunPfd = next
        runCatching { old?.close() }
        next
    }

    private fun isUp(tun: ParcelFileDescriptor): Boolean = runCatching {
        val poll = StructPollfd().apply { fd = tun.fileDescriptor }
        Os.poll(arrayOf(poll), 0)
        val broken = OsConstants.POLLERR or OsConstants.POLLHUP or OsConstants.POLLNVAL
        // Android turns the interface off when another VPN replaces this one.
        poll.revents.toInt() and broken == 0 &&
            NetworkInterface.getByInetAddress(InetAddress.getByName(TUN_ADDRESS))?.isUp == true
    }.getOrDefault(false)

    /** Lets go of a number that was closed elsewhere, as the next interface can get it. */
    private fun forgetLostTun() = synchronized(fdLock) {
        val pfd = tunPfd
        if (pfd != null && !isTun(pfd)) {
            tunPfd = null
            runCatching { pfd.detachFd() }
        }
    }

    private fun isTun(pfd: ParcelFileDescriptor): Boolean = try {
        Os.readlink("/proc/self/fd/${pfd.fd}").endsWith("tun")
    } catch (e: ErrnoException) {
        e.errno != OsConstants.ENOENT
    }

    private fun stopAndAwait(stopEpoch: Long) {
        val latch = CountDownLatch(1)
        executeStop(stopEpoch, latch)
        val completed = latch.await(5, TimeUnit.SECONDS)
        if (!completed && sessionEpoch.get() == stopEpoch) {
            // Even if Go disconnect is still unwinding, immediately drop the OS TUN interface.
            vpnOn = false
            closeTunPfdOnly()
            stopForegroundCompat()
            stopSelf()
        }
    }

    private fun executeStop(stopEpoch: Long, latch: CountDownLatch?) {
        markSaved(on = false)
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
        markSaved(on = false)
        vpnOn = false
        cancelActiveStart()
        closeTunPfdOnly()
        stopForegroundCompat()
        try {
            vpnExecutor.execute {
                try {
                    MobileBridge.disconnect()
                } catch (_: Throwable) {}
                stopForegroundCompat()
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
            lastStatusJson = DISCONNECTED
        }
        // This also ends the app's engine, which can no longer correct the tile.
        if (detachedEngine != null) ChoriTileService.update(active = false, working = false)
        val hadTun = synchronized(fdLock) { tunPfd != null }
        closeTunPfdOnly()
        if (keeper == null) TunKeeper.release(this)
        else stopService(Intent(this, TunKeeper::class.java))
        runCatching { unbindService(keeperLink) }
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
        val (pfd, spare) = synchronized(fdLock) {
            val existing = tunPfd to spareTun
            tunPfd = null
            spareTun = null
            existing
        }
        runCatching { spare?.close() }
        updateKeeper()
        try {
            if (pfd == null) return
            // Android aborts the app for closing a descriptor it no longer owns.
            if (isTun(pfd)) pfd.close() else pfd.detachFd()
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
        vpnOn = false
        markSaved(on = false)
        closeTunPfdOnly()
        stopForegroundCompat()
        lastStatusJson = DISCONNECTED
    }

    private fun startForegroundNotification(connected: Boolean = false) {
        startForeground(NOTIF_ID, notification(this, if (connected) Notice.CONNECTED else Notice.CONNECTING))
    }

    private fun showNotice(notice: Notice) = showNotice(this, notice)
}

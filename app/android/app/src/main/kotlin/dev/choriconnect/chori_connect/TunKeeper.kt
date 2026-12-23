package dev.choriconnect.chori_connect

import android.app.Service
import android.content.Context
import android.content.Intent
import android.os.Binder
import android.os.Handler
import android.os.IBinder
import android.os.Looper
import android.os.Parcel
import android.os.ParcelFileDescriptor

/**
 * Holds a copy of the VPN interface in a process of its own. If chori crashes, the
 * interface stays up with nothing reading it, so apps are blocked instead of direct.
 */
class TunKeeper : Service() {
    companion object {
        private const val ACTION_RELEASE = "dev.choriconnect.RELEASE"
        private const val KEEP = IBinder.FIRST_CALL_TRANSACTION
        private const val TAKE = KEEP + 1
        private const val FIRST_TRY_MS = 5_000L
        private const val RETRY_MS = 60_000L

        // Static, as Android can end the service while its process lives on.
        private var held: ParcelFileDescriptor? = null
        private val retries = Handler(Looper.getMainLooper())

        /** Replaces the copy. Null lets the interface go. */
        fun keep(keeper: IBinder, tun: ParcelFileDescriptor?) {
            call(keeper, KEEP, { it.writeTypedObject(tun, 0) }) {}
        }

        fun take(keeper: IBinder): ParcelFileDescriptor? =
            call(keeper, TAKE, {}) { it.readTypedObject(ParcelFileDescriptor.CREATOR) }

        /** Lets the interface go when the VPN service has no link to the keeper. */
        fun release(context: Context) {
            runCatching {
                context.startService(Intent(context, TunKeeper::class.java).setAction(ACTION_RELEASE))
            }
        }

        private fun <T> call(keeper: IBinder, code: Int, write: (Parcel) -> Unit, read: (Parcel) -> T): T {
            val data = Parcel.obtain()
            val reply = Parcel.obtain()
            try {
                write(data)
                keeper.transact(code, data, reply, 0)
                reply.readException()
                return read(reply)
            } finally {
                data.recycle()
                reply.recycle()
            }
        }

        @Synchronized
        private fun hold(tun: ParcelFileDescriptor?) {
            runCatching { held?.close() }
            held = tun
        }

        @Synchronized
        private fun isHolding() = held != null

        @Synchronized
        private fun answer(reply: Parcel) = reply.writeTypedObject(held, 0)
    }

    // Android stops restarting an app that crashed twice, but not one started from here.
    private val bringBack = object : Runnable {
        override fun run() {
            if (!isHolding()) return
            ChoriVpnService.showBlocked(this@TunKeeper)
            runCatching { ChoriVpnService.resumeSaved(this@TunKeeper) }
            retries.postDelayed(this, RETRY_MS)
        }
    }

    override fun onUnbind(intent: Intent): Boolean {
        retries.postDelayed(bringBack, FIRST_TRY_MS)
        return true
    }

    override fun onRebind(intent: Intent) = retries.removeCallbacksAndMessages(null)

    override fun onBind(intent: Intent): IBinder {
        retries.removeCallbacksAndMessages(null)
        return link
    }

    private val link = object : Binder() {
        override fun onTransact(code: Int, data: Parcel, reply: Parcel?, flags: Int): Boolean {
            if (code != KEEP && code != TAKE) return super.onTransact(code, data, reply, flags)
            if (code == KEEP) hold(data.readTypedObject(ParcelFileDescriptor.CREATOR))
            reply?.writeNoException()
            if (code == TAKE) reply?.let(::answer)
            return true
        }
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action == ACTION_RELEASE) {
            if (isHolding()) ChoriVpnService.hideNotice(this)
            hold(null)
            stopSelf()
        }
        return START_NOT_STICKY
    }
}

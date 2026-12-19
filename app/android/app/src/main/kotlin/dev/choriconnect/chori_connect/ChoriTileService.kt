package dev.choriconnect.chori_connect

import android.app.PendingIntent
import android.content.Intent
import android.net.VpnService
import android.os.Build
import android.service.quicksettings.Tile
import android.service.quicksettings.TileService
import io.flutter.plugin.common.MethodChannel

class ChoriTileService : TileService() {
    companion object {
        private var listening: ChoriTileService? = null
        private var connected = false
        private var busy = false
        private var pending = false
        var channel: MethodChannel? = null

        fun update(active: Boolean, working: Boolean) {
            connected = active
            busy = working
            listening?.render()
        }

        fun consume(): Boolean = pending.also { pending = false }
    }

    override fun onStartListening() {
        super.onStartListening()
        listening = this
        render()
    }

    override fun onStopListening() {
        if (listening === this) listening = null
        super.onStopListening()
    }

    private fun render() {
        qsTile?.apply {
            state = when {
                busy -> Tile.STATE_UNAVAILABLE
                connected -> Tile.STATE_ACTIVE
                else -> Tile.STATE_INACTIVE
            }
            updateTile()
        }
    }

    override fun onClick() {
        if (isLocked) unlockAndRun { toggle() } else toggle()
    }

    @Suppress("DEPRECATION")
    private fun toggle() {
        if (busy) return
        val bridge = channel
        if (bridge != null && (connected || VpnService.prepare(this) == null)) {
            bridge.invokeMethod("toggle", null)
            return
        }

        // Only a tile click can queue a toggle, never an exported activity intent.
        pending = true
        val launch = Intent(this, MainActivity::class.java)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP)
        if (Build.VERSION.SDK_INT >= 34) {
            startActivityAndCollapse(PendingIntent.getActivity(this, 0, launch, PendingIntent.FLAG_IMMUTABLE))
        } else {
            startActivityAndCollapse(launch)
        }
    }
}

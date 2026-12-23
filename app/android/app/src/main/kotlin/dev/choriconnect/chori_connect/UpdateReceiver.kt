package dev.choriconnect.chori_connect

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent

/** Installing an update stops the app, which would leave the VPN off until it is opened. */
class UpdateReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action == Intent.ACTION_MY_PACKAGE_REPLACED) ChoriVpnService.resumeSaved(context)
    }
}

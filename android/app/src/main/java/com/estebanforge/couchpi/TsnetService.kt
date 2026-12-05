package com.estebanforge.couchpi

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.os.Build
import android.os.IBinder
import tsbridge.Tsbridge

// ADR-0015 decision 8: the tunnel outlives the activity. A foreground
// dataSync service holds the process so SSE streams keep flowing while
// the app is backgrounded; the notification is the honest UI for that.
class TsnetService : Service() {

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action == ACTION_STOP) {
            Tsbridge.stop()
            stopForeground(STOP_FOREGROUND_REMOVE)
            stopSelf()
            return START_NOT_STICKY
        }
        val nm = getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
        nm.createNotificationChannel(
            NotificationChannel(CHANNEL, "Pi Couch tunnel", NotificationManager.IMPORTANCE_LOW).apply {
                description = "Keeps the embedded tailnet connection alive"
            },
        )
        val n: Notification = Notification.Builder(this, CHANNEL)
            .setSmallIcon(android.R.drawable.stat_notify_sync)
            .setContentTitle("Pi Couch")
            .setContentText("Tailnet tunnel active")
            .setOngoing(true)
            .build()
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            startForeground(NOTIF_ID, n, ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC)
        } else {
            startForeground(NOTIF_ID, n)
        }
        return START_STICKY
    }

    companion object {
        const val ACTION_STOP = "com.estebanforge.couchpi.TSNET_STOP"
        private const val CHANNEL = "tsnet"
        private const val NOTIF_ID = 41

        fun start(context: Context) {
            context.startForegroundService(Intent(context, TsnetService::class.java))
        }

        fun stop(context: Context) {
            val i = Intent(context, TsnetService::class.java).setAction(ACTION_STOP)
            context.startService(i)
        }
    }
}

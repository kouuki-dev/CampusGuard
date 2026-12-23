package sztu.campusguard

import android.app.Application
import android.app.NotificationChannel
import android.app.NotificationManager
import android.os.Build

class CampusGuardApp : Application() {
    override fun onCreate() {
        super.onCreate()
        if (Build.VERSION.SDK_INT >= 26) {
            val channel = NotificationChannel(
                GuardService.CHANNEL_ID,
                "校园网守护",
                NotificationManager.IMPORTANCE_LOW
            )
            channel.description = "后台检测校园网并在掉线时自动登录"
            channel.setShowBadge(false)
            val nm = getSystemService(NotificationManager::class.java)
            nm.createNotificationChannel(channel)
        }
    }
}

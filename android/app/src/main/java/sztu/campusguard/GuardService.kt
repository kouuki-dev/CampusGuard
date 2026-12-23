package sztu.campusguard

import android.app.Notification
import android.app.PendingIntent
import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.os.Build
import android.os.Handler
import android.os.HandlerThread
import android.os.IBinder
import android.os.SystemClock

class GuardService : Service() {
    private lateinit var workerThread: HandlerThread
    private lateinit var worker: Handler
    private lateinit var binder: WifiBinder
    private lateinit var store: CredentialStore
    private var busy = false
    private var failures = 0
    private var nextAllowed = 0L

    private val tick = object : Runnable {
        override fun run() {
            check(manual = false)
            worker.postDelayed(this, INTERVAL_MS)
        }
    }

    override fun onCreate() {
        super.onCreate()
        workerThread = HandlerThread("campusguard-worker").also { it.start() }
        worker = Handler(workerThread.looper)
        binder = WifiBinder(this)
        store = CredentialStore(this)
        binder.start {
            worker.post { check(manual = false) }
        }
        GuardRuntime.running = true
        val notification = buildNotification("正在守护校园网")
        if (Build.VERSION.SDK_INT >= 34) {
            startForeground(NOTIF_ID, notification, ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE)
        } else {
            startForeground(NOTIF_ID, notification)
        }
        worker.post(tick)
        GuardRuntime.report("自动守护已启动")
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        when (intent?.action) {
            ACTION_STOP -> {
                GuardRuntime.report("已停止自动守护")
                stopSelf()
                return START_NOT_STICKY
            }
            ACTION_CHECK -> worker.post { check(manual = true) }
        }
        return START_STICKY
    }

    override fun onDestroy() {
        worker.removeCallbacksAndMessages(null)
        binder.stop()
        workerThread.quitSafely()
        GuardRuntime.running = false
        super.onDestroy()
    }

    override fun onBind(intent: Intent?): IBinder? = null

    private fun check(manual: Boolean) {
        if (busy) return
        val cfg = store.load()
        if (cfg == null) {
            GuardRuntime.report("尚未保存账号，自动守护待机")
            return
        }
        if (!manual && !cfg.autoGuard) return
        val now = SystemClock.elapsedRealtime()
        if (!manual && (now < nextAllowed || failures >= 3)) return
        busy = true
        try {
            val link = binder.snapshot()
            if (link == null) {
                GuardRuntime.report("未连接 Wi-Fi")
                return
            }
            val engineHttp = BoundPortalHttp(link.network)
            if (!binder.hasLocationPermission()) {
                GuardRuntime.report("需要定位权限才能读取 Wi-Fi 名称")
                return
            }
            val engine = GuardEngine(
                portalHttp = engineHttp,
                internetHttp = engineHttp,
                log = { GuardRuntime.append(it) },
                deviceName = Build.MODEL ?: "Android"
            )
            val outcome = engine.run(
                GuardEngine.Request(
                    wifiBound = true,
                    ssid = link.ssid,
                    targetSsid = cfg.ssid,
                    ipv4 = link.ipv4,
                    username = cfg.username,
                    password = cfg.password,
                    manual = manual
                )
            )
            GuardRuntime.report(outcome.message)
            updateNotification(outcome.message)
            if (outcome.online) {
                failures = 0
                nextAllowed = 0L
            } else if (outcome.attemptedLogin) {
                failures++
                nextAllowed = SystemClock.elapsedRealtime() + 120_000L
                if (failures >= 3) GuardRuntime.report("连续失败 3 次，已暂停自动登录，请核对账号后重新保存")
            }
        } catch (e: Exception) {
            GuardRuntime.report("检测异常 " + e.javaClass.simpleName)
        } finally {
            busy = false
        }
    }

    private fun buildNotification(text: String): Notification {
        val open = PendingIntent.getActivity(
            this, 0, Intent(this, MainActivity::class.java),
            pendingFlags()
        )
        val stop = PendingIntent.getService(
            this, 1, Intent(this, GuardService::class.java).setAction(ACTION_STOP),
            pendingFlags()
        )
        val builder = if (Build.VERSION.SDK_INT >= 26) {
            Notification.Builder(this, CHANNEL_ID)
        } else {
            @Suppress("DEPRECATION")
            Notification.Builder(this)
        }
        return builder
            .setContentTitle("校园网守护")
            .setContentText(text)
            .setSmallIcon(android.R.drawable.stat_notify_sync)
            .setContentIntent(open)
            .setOngoing(true)
            .setOnlyAlertOnce(true)
            .addAction(
                Notification.Action.Builder(
                    android.graphics.drawable.Icon.createWithResource(this, android.R.drawable.ic_menu_close_clear_cancel),
                    "停止",
                    stop
                ).build()
            )
            .build()
    }

    private fun updateNotification(text: String) {
        val nm = getSystemService(NOTIFICATION_SERVICE) as android.app.NotificationManager
        nm.notify(NOTIF_ID, buildNotification(text))
    }

    private fun pendingFlags(): Int {
        return if (Build.VERSION.SDK_INT >= 23) {
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
        } else {
            PendingIntent.FLAG_UPDATE_CURRENT
        }
    }

    companion object {
        const val CHANNEL_ID = "campusguard_guard"
        const val ACTION_STOP = "sztu.campusguard.STOP"
        const val ACTION_CHECK = "sztu.campusguard.CHECK"
        private const val NOTIF_ID = 17
        private const val INTERVAL_MS = 30_000L

        fun start(context: Context) {
            val intent = Intent(context, GuardService::class.java)
            if (Build.VERSION.SDK_INT >= 26) {
                context.startForegroundService(intent)
            } else {
                context.startService(intent)
            }
        }

        fun stop(context: Context) {
            context.stopService(Intent(context, GuardService::class.java))
        }

        fun checkNow(context: Context) {
            val intent = Intent(context, GuardService::class.java).setAction(ACTION_CHECK)
            if (GuardRuntime.running) {
                context.startService(intent)
            }
        }
    }
}

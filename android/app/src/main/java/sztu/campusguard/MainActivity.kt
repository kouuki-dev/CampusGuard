package sztu.campusguard

import android.Manifest
import android.app.Activity
import android.app.AlertDialog
import android.content.pm.PackageManager
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.HandlerThread
import android.widget.ArrayAdapter
import android.widget.Button
import android.widget.EditText
import android.widget.ScrollView
import android.widget.Spinner
import android.widget.Switch
import android.widget.TextView
import android.widget.Toast

class MainActivity : Activity() {
    private lateinit var store: CredentialStore
    private lateinit var binder: WifiBinder
    private lateinit var spinner: Spinner
    private lateinit var user: EditText
    private lateinit var pass: EditText
    private lateinit var auto: Switch
    private lateinit var status: TextView
    private lateinit var logView: TextView
    private lateinit var logScroll: ScrollView
    private lateinit var permHint: TextView
    private lateinit var workerThread: HandlerThread
    private lateinit var worker: Handler

    private val listener: (String, String) -> Unit = { st, log ->
        status.text = st
        logView.text = log
        logScroll.post { logScroll.fullScroll(ScrollView.FOCUS_DOWN) }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_main)
        store = CredentialStore(this)
        binder = WifiBinder(this)
        workerThread = HandlerThread("campusguard-ui").also { it.start() }
        worker = Handler(workerThread.looper)

        spinner = findViewById(R.id.ssidSpinner)
        user = findViewById(R.id.userInput)
        pass = findViewById(R.id.passInput)
        auto = findViewById(R.id.autoSwitch)
        status = findViewById(R.id.statusText)
        logView = findViewById(R.id.logText)
        logScroll = findViewById(R.id.logScroll)
        permHint = findViewById(R.id.permHint)

        spinner.adapter = ArrayAdapter(this, android.R.layout.simple_spinner_dropdown_item, WifiBinder.TARGETS)

        val cfg = store.load()
        if (cfg != null) {
            user.setText(cfg.username)
            pass.setText("")
            pass.hint = "已保存密码，留空沿用"
            auto.isChecked = cfg.autoGuard
            val idx = WifiBinder.TARGETS.indexOf(cfg.ssid)
            if (idx >= 0) spinner.setSelection(idx)
            GuardRuntime.report("已保存密码，留空可沿用")
        } else {
            auto.isChecked = true
        }

        findViewById<Button>(R.id.loginButton).setOnClickListener { saveAndCheck() }
        findViewById<Button>(R.id.clearButton).setOnClickListener { confirmClear() }
        findViewById<Button>(R.id.stopButton).setOnClickListener { stopGuard() }
        findViewById<Button>(R.id.permButton).setOnClickListener { requestNeededPermissions() }

        auto.setOnCheckedChangeListener { _, checked ->
            val current = store.load() ?: return@setOnCheckedChangeListener
            store.save(current.copy(autoGuard = checked))
            if (checked) startGuardIfReady() else GuardService.stop(this)
        }

        GuardRuntime.addListener(listener)
        binder.start { runOnUiThread { refreshSsidHint() } }
        refreshPermissionHint()
        if (cfg?.autoGuard == true) startGuardIfReady()
    }

    override fun onResume() {
        super.onResume()
        refreshPermissionHint()
        refreshSsidHint()
    }

    override fun onDestroy() {
        GuardRuntime.removeListener(listener)
        binder.stop()
        workerThread.quitSafely()
        super.onDestroy()
    }

    private fun saveAndCheck() {
        val username = SrunCrypto.normalizeAccount(user.text.toString())
        if (username.isEmpty() || username.contains("@")) {
            toast("请填写北区联通账号，无需输入 @cucc")
            return
        }
        val typed = pass.text.toString()
        val existing = store.load()
        val password = when {
            typed.isNotEmpty() -> typed
            existing != null && existing.username == username -> existing.password
            else -> ""
        }
        if (password.isEmpty()) {
            toast("请填写密码")
            return
        }
        val ssid = spinner.selectedItem?.toString() ?: "SZTU"
        val autoOn = auto.isChecked
        store.save(CredentialStore.Config(username, password, ssid, autoOn))
        pass.setText("")
        pass.hint = "已保存密码，留空沿用"
        GuardRuntime.report("配置已保存")
        if (autoOn) startGuardIfReady()
        runCheck(username, password, ssid)
    }

    private fun runCheck(username: String, password: String, ssid: String) {
        if (!binder.hasLocationPermission()) {
            GuardRuntime.report("需要定位权限才能读取 Wi-Fi 名称")
            requestNeededPermissions()
            return
        }
        worker.post {
            val link = binder.snapshot()
            if (link == null) {
                GuardRuntime.report("未连接 Wi-Fi")
                return@post
            }
            val http = BoundPortalHttp(link.network)
            val engine = GuardEngine(http, http, { GuardRuntime.append(it) }, Build.MODEL ?: "Android")
            val outcome = engine.run(
                GuardEngine.Request(
                    wifiBound = true,
                    ssid = link.ssid,
                    targetSsid = ssid,
                    ipv4 = link.ipv4,
                    username = username,
                    password = password,
                    manual = true
                )
            )
            GuardRuntime.report(outcome.message)
        }
        if (GuardRuntime.running) GuardService.checkNow(this)
    }

    private fun confirmClear() {
        AlertDialog.Builder(this)
            .setTitle("清除配置")
            .setMessage("删除本机账号、密码和日志？")
            .setNegativeButton("取消", null)
            .setPositiveButton("清除") { _, _ ->
                GuardService.stop(this)
                store.clear()
                user.setText("")
                pass.setText("")
                pass.hint = "密码"
                GuardRuntime.clearLog()
                GuardRuntime.report("配置已清除")
            }
            .show()
    }

    private fun stopGuard() {
        GuardService.stop(this)
        auto.isChecked = false
        val cfg = store.load()
        if (cfg != null) store.save(cfg.copy(autoGuard = false))
        GuardRuntime.report("已停止守护")
    }

    private fun startGuardIfReady() {
        if (store.load()?.autoGuard != true) return
        if (Build.VERSION.SDK_INT >= 33 &&
            checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED
        ) {
            requestNeededPermissions()
        }
        GuardService.start(this)
    }

    private fun requestNeededPermissions() {
        val need = ArrayList<String>()
        if (checkSelfPermission(Manifest.permission.ACCESS_FINE_LOCATION) != PackageManager.PERMISSION_GRANTED) {
            need.add(Manifest.permission.ACCESS_FINE_LOCATION)
            need.add(Manifest.permission.ACCESS_COARSE_LOCATION)
        }
        if (Build.VERSION.SDK_INT >= 33 &&
            checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED
        ) {
            need.add(Manifest.permission.POST_NOTIFICATIONS)
        }
        if (need.isNotEmpty()) requestPermissions(need.toTypedArray(), 42)
        else toast("权限已就绪")
    }

    override fun onRequestPermissionsResult(requestCode: Int, permissions: Array<out String>, grantResults: IntArray) {
        super.onRequestPermissionsResult(requestCode, permissions, grantResults)
        refreshPermissionHint()
        refreshSsidHint()
        if (binder.hasLocationPermission()) {
            GuardRuntime.report("已获得定位权限，可读取 Wi-Fi 名称")
            if (store.load()?.autoGuard == true) startGuardIfReady()
        } else {
            GuardRuntime.report("未授予定位权限，无法读取 Wi-Fi SSID")
        }
    }

    private fun refreshPermissionHint() {
        permHint.text = if (binder.hasLocationPermission()) {
            "已获得定位权限。Android 读取 Wi-Fi 名称需要该权限，应用不会收集位置。"
        } else {
            "Android 要求授予定位权限后才能读取当前 Wi-Fi 名称（SSID）。请点击下方按钮授权，否则无法确认已连接 SZTU / SZTU-student。"
        }
    }

    private fun refreshSsidHint() {
        val link = binder.snapshot()
        val ssid = link?.ssid
        if (!binder.hasLocationPermission()) {
            status.text = "需要定位权限才能读取 Wi-Fi 名称"
        } else if (ssid == null) {
            status.text = "未读取到 Wi-Fi 名称，请确认已连接校园网"
        } else {
            val selected = spinner.selectedItem?.toString() ?: ""
            if (ssid != selected) {
                status.text = "当前 Wi-Fi：$ssid，所选：$selected"
            }
        }
    }

    private fun toast(msg: String) {
        Toast.makeText(this, msg, Toast.LENGTH_SHORT).show()
    }
}

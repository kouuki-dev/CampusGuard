package sztu.campusguard

class GuardEngine(
    private val portalHttp: PortalHttp,
    private val internetHttp: PortalHttp,
    private val log: (String) -> Unit,
    private val deviceName: String = "Android"
) {
    data class Request(
        val wifiBound: Boolean,
        val ssid: String?,
        val targetSsid: String,
        val ipv4: String?,
        val username: String,
        val password: String,
        val manual: Boolean
    )

    data class Outcome(val online: Boolean, val message: String, val attemptedLogin: Boolean)

    fun run(req: Request): Outcome {
        val ssidMatches = !req.ssid.isNullOrBlank() && req.ssid == req.targetSsid
        val internetUp = if (req.wifiBound && ssidMatches) probeInternet() else false
        val decision = GuardPolicy.decide(req.wifiBound, ssidMatches, internetUp)
        when (decision.action) {
            GuardPolicy.Action.SKIP_NO_WIFI -> return Outcome(false, "未连接 Wi-Fi，请先接入校园网", false)
            GuardPolicy.Action.SKIP_SSID -> {
                val current = req.ssid ?: "未知"
                return Outcome(false, "当前 Wi-Fi 为 $current，与所选 ${req.targetSsid} 不一致", false)
            }
            GuardPolicy.Action.REPORT_ONLINE -> {
                log("外网探测成功，判定已在线")
                return Outcome(true, "${req.targetSsid} 已在线", false)
            }
            GuardPolicy.Action.VERIFY_PORTAL_AND_LOGIN -> Unit
        }

        log("外网不可用，开始校验 SZTU 门户")
        val client = PortalClient(portalHttp)
        val probe = client.probePortal()
        if (!probe.ok) {
            log(probe.reason)
            return Outcome(false, probe.reason, false)
        }
        log("已确认北区联通门户，ac_id=${probe.acId}")

        val rad = client.radUserInfo()
        log(GuardPolicy.radNote(rad.kind, rad.raw))
        if (GuardPolicy.radBlocksLogin(rad.kind)) {
            return Outcome(false, "在线状态接口阻止登录", false)
        }
        if (rad.kind == PortalSignature.RadKind.ONLINE && rad.userName.isNotBlank()) {
            val onlineUser = SrunCrypto.normalizeAccount(rad.userName)
            val want = SrunCrypto.normalizeAccount(req.username)
            if (onlineUser.isNotBlank() && want.isNotBlank() && !onlineUser.equals(want, ignoreCase = true)) {
                log("门户显示其他账号在线，仍因外网不可用继续登录")
            }
        }

        val ip = req.ipv4
        if (ip.isNullOrBlank()) return Outcome(false, "Wi-Fi 尚未获取 IPv4 地址", false)
        if (req.username.isBlank() || req.password.isBlank()) {
            return Outcome(false, "请先保存北区联通账号和密码", false)
        }

        log("正在通过 SRun4000 登录校园网")
        val result = client.login(req.username, req.password, ip, probe.acId, deviceName)
        log(result.message)
        if (!result.success) return Outcome(false, result.message, true)

        val nowOnline = probeInternet()
        return if (nowOnline) {
            Outcome(true, "校园网认证成功", true)
        } else {
            Outcome(false, "认证已提交，外网仍不可用", true)
        }
    }

    private fun probeInternet(): Boolean {
        val ms = safeGet(internetHttp, "http://www.msftconnecttest.com/connecttest.txt")
        if (ms != null && GuardPolicy.microsoftOnline(ms.status, ms.body)) return true
        val ff = safeGet(internetHttp, "http://detectportal.firefox.com/canonical.html")
        return ff != null && GuardPolicy.firefoxOnline(ff.status, ff.body)
    }

    private fun safeGet(http: PortalHttp, url: String): HttpReply? = try {
        http.get(url)
    } catch (_: Exception) {
        null
    }
}

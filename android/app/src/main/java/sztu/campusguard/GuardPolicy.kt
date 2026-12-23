package sztu.campusguard

/**
 * Online detection policy for SZTU:
 * 1. Probe internet over the bound Wi-Fi first.
 * 2. If internet is up, report online and do not call rad_user_info.
 * 3. If internet is down, verify the portal and proceed with login.
 * 4. rad_user_info speed_limit_error is a soft fallback, never a hard block.
 */
object GuardPolicy {
    enum class Action { REPORT_ONLINE, VERIFY_PORTAL_AND_LOGIN, SKIP_NO_WIFI, SKIP_SSID }

    data class Decision(
        val action: Action,
        val reason: String,
        val treatRadAsSoft: Boolean = false
    )

    fun decide(
        wifiBound: Boolean,
        ssidMatches: Boolean,
        internetUp: Boolean
    ): Decision {
        if (!wifiBound) return Decision(Action.SKIP_NO_WIFI, "未连接 Wi-Fi")
        if (!ssidMatches) return Decision(Action.SKIP_SSID, "当前 Wi-Fi 与所选网络不一致")
        if (internetUp) return Decision(Action.REPORT_ONLINE, "外网可用，判定已在线")
        return Decision(Action.VERIFY_PORTAL_AND_LOGIN, "外网不可用，准备校验门户并登录", treatRadAsSoft = true)
    }

    fun radBlocksLogin(kind: PortalSignature.RadKind): Boolean {
        // Never block solely on rad_user_info. speed_limit_error and unknown
        // replies are soft fallbacks once internet is confirmed down.
        return when (kind) {
            PortalSignature.RadKind.ONLINE,
            PortalSignature.RadKind.OFFLINE,
            PortalSignature.RadKind.SPEED_LIMIT,
            PortalSignature.RadKind.UNKNOWN -> false
        }
    }

    fun radNote(kind: PortalSignature.RadKind, raw: String): String = when (kind) {
        PortalSignature.RadKind.ONLINE -> "门户显示已认证，但外网仍不可用，继续尝试登录"
        PortalSignature.RadKind.OFFLINE -> "门户显示离线"
        PortalSignature.RadKind.SPEED_LIMIT -> "rad_user_info 返回 speed_limit_error，按软失败继续登录"
        PortalSignature.RadKind.UNKNOWN -> if (raw.isBlank()) {
            "未能读取 rad_user_info，按软失败继续登录"
        } else {
            "rad_user_info 状态 $raw，按软失败继续登录"
        }
    }

    fun microsoftOnline(status: Int, body: String): Boolean =
        status == 200 && body.trim() == "Microsoft Connect Test"

    fun firefoxOnline(status: Int, body: String): Boolean =
        status == 200 && body.contains(
            "<meta http-equiv=\"refresh\" content=\"0;url=https://support.mozilla.org/kb/captive-portal\""
        )
}

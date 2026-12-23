package sztu.campusguard

import java.net.URLEncoder
import java.nio.charset.StandardCharsets

class PortalClient(
    private val http: PortalHttp,
    private val portalBase: String = PortalSignature.PORTAL_BASE,
    private val clock: () -> Long = { System.currentTimeMillis() }
) {
    data class Probe(
        val ok: Boolean,
        val acId: String = "1",
        val reason: String = "",
        val html: String = ""
    )

    data class RadInfo(
        val kind: PortalSignature.RadKind,
        val raw: String,
        val userName: String = "",
        val clientIp: String = ""
    )

    data class LoginResult(
        val success: Boolean,
        val message: String,
        val code: String = ""
    )

    fun probePortal(): Probe {
        val first = followPortal("$portalBase/")
            ?: return Probe(false, reason = "门户不可达或重定向离开 172.19.0.5")
        if (!first.signed) {
            return Probe(false, reason = "门户未返回 SRun 特征头")
        }
        var html = first.body
        var path = pathOf(first.url)
        var signed = first.signed
        val loginPath = PortalSignature.extractPortalLoginPath(html)
        if (!PortalSignature.hasCuccMarkers(html) && loginPath != null) {
            val page = followPortal(portalBase + loginPath)
                ?: return Probe(false, reason = "无法打开北区联通登录页")
            signed = signed || page.signed
            html = page.body
            path = pathOf(page.url)
        } else if (!PortalSignature.hasCuccMarkers(html)) {
            val index = followPortal("$portalBase/index_1.html")
            if (index != null) {
                signed = signed || index.signed
                html = index.body
                path = pathOf(index.url)
                val nested = PortalSignature.extractPortalLoginPath(html)
                if (!PortalSignature.hasCuccMarkers(html) && nested != null) {
                    val page = followPortal(portalBase + nested)
                    if (page != null) {
                        signed = signed || page.signed
                        html += page.body
                        path = pathOf(page.url)
                    }
                }
            }
        }
        if (!signed) return Probe(false, reason = "门户未返回 SRun 特征头")
        if (!PortalSignature.hasCuccMarkers(html) && !html.contains("@cucc") && !html.contains("theme=cucc")) {
            return Probe(false, reason = "未确认北区联通 @cucc 页面")
        }
        val acId = PortalSignature.extractAcId(html, path)
        return Probe(true, acId = acId, html = html)
    }

    fun radUserInfo(): RadInfo {
        val ts = clock()
        val url = "$portalBase/cgi-bin/rad_user_info?callback=cb&_=$ts"
        val reply = followPortal(url) ?: return RadInfo(PortalSignature.RadKind.UNKNOWN, "")
        return try {
            val obj = Jsonp.parse(reply.body)
            val error = Jsonp.asString(obj["error"])
            val res = Jsonp.asString(obj["res"])
            val user = Jsonp.asString(obj["user_name"])
            val ip = firstNonEmpty(
                Jsonp.asString(obj["online_ip"]),
                Jsonp.asString(obj["user_ip"]),
                Jsonp.asString(obj["client_ip"]),
                Jsonp.asString(obj["ip"])
            )
            RadInfo(PortalSignature.classifyRad(error, res), firstNonEmpty(error, res), user, ip)
        } catch (_: Exception) {
            RadInfo(PortalSignature.RadKind.UNKNOWN, "parse_error")
        }
    }

    fun login(username: String, password: String, ip: String, acId: String, deviceName: String): LoginResult {
        val fullUser = SrunCrypto.fullUsername(username)
        val ts = clock()
        val callback = "jQuery$ts"
        val challengeUrl = portalBase + "/cgi-bin/get_challenge?" + query(
            "callback" to callback,
            "username" to fullUser,
            "ip" to ip,
            "double_stack" to "0",
            "_" to ts.toString()
        )
        val challengeReply = followPortal(challengeUrl)
            ?: return LoginResult(false, "无法获取挑战码")
        val challengeObj = try {
            Jsonp.parse(challengeReply.body)
        } catch (_: Exception) {
            return LoginResult(false, "挑战码响应无法解析")
        }
        val challenge = Jsonp.asString(challengeObj["challenge"])
        if (challenge.isBlank()) return LoginResult(false, "学校未返回挑战码")
        val clientIp = firstNonEmpty(
            Jsonp.asString(challengeObj["client_ip"]),
            Jsonp.asString(challengeObj["online_ip"]),
            Jsonp.asString(challengeObj["ip"]),
            ip
        )
        val hmac = SrunCrypto.hmacMd5(challenge, password)
        val info = SrunCrypto.infoValue(fullUser, password, clientIp, acId, challenge)
        val chksum = SrunCrypto.checksum(challenge, fullUser, hmac, clientIp, acId, info)
        val name = deviceName.take(64).ifBlank { "Android" }
        val loginTs = clock()
        val loginUrl = portalBase + "/cgi-bin/srun_portal?" + query(
            "callback" to "jQuery$loginTs",
            "action" to "login",
            "username" to fullUser,
            "password" to "{MD5}$hmac",
            "ac_id" to acId,
            "ip" to clientIp,
            "chksum" to chksum,
            "info" to info,
            "n" to "200",
            "type" to "1",
            "os" to "Android",
            "name" to name,
            "double_stack" to "0",
            "_" to loginTs.toString()
        )
        val loginReply = followPortal(loginUrl) ?: return LoginResult(false, "登录请求失败")
        val obj = try {
            Jsonp.parse(loginReply.body)
        } catch (_: Exception) {
            return LoginResult(false, "认证回执无法解析")
        }
        return decodeLogin(obj)
    }

    fun internetAvailable(microsoft: HttpReply?, firefox: HttpReply?): Boolean {
        if (microsoft != null && GuardPolicy.microsoftOnline(microsoft.status, microsoft.body)) return true
        if (firefox != null && GuardPolicy.firefoxOnline(firefox.status, firefox.body)) return true
        return false
    }

    private data class Followed(val url: String, val body: String, val signed: Boolean)

    private val allowedHost: String =
        PortalSignature.hostOf(portalBase) ?: PortalSignature.PORTAL_HOST

    private fun followPortal(startUrl: String): Followed? {
        var url = startUrl
        var signed = false
        repeat(6) {
            val host = PortalSignature.hostOf(url)
            if (host == null || !host.equals(allowedHost, ignoreCase = true)) return null
            val reply = try {
                http.get(url)
            } catch (_: Exception) {
                return null
            }
            if (PortalSignature.hasSrunSignature(reply.headers)) signed = true
            if (reply.status in 300..399) {
                val location = header(reply.headers, "Location")
                val next = PortalSignature.resolvePortalRedirect(url, location, allowedHost) ?: return null
                url = next
                return@repeat
            }
            if (reply.status != 200) return null
            return Followed(url, reply.body, signed)
        }
        return null
    }

    private fun decodeLogin(obj: Map<String, Any?>): LoginResult {
        val error = Jsonp.asString(obj["error"])
        val res = Jsonp.asString(obj["res"])
        val ecode = Jsonp.asString(obj["ecode"])
        val errMsg = firstNonEmpty(Jsonp.asString(obj["error_msg"]), Jsonp.asString(obj["msg"]))
        val fields = listOf(error, res, ecode, errMsg, Jsonp.asString(obj["ploy_msg"]), Jsonp.asString(obj["suc_msg"]))
            .joinToString(" ")
        val lower = fields.lowercase()
        if (lower.contains("e2553") || lower.contains("ldapbinderror") || lower.contains("密码错误") ||
            lower.contains("password_error")
        ) {
            return LoginResult(false, "学校拒绝：账号或密码错误", error.ifBlank { ecode })
        }
        if (fields.contains("E2531") || lower.contains("user_not_found")) {
            return LoginResult(false, "学校拒绝：用户不存在", "E2531")
        }
        if (fields.contains("E2620") || lower.contains("online_count")) {
            return LoginResult(false, "学校拒绝：在线设备已满", "E2620")
        }
        if (fields.contains("E2532")) return LoginResult(false, "认证间隔过短 E2532", "E2532")
        if (lower.contains("user_must_modify_password")) {
            return LoginResult(false, "学校拒绝：需要先修改密码", "user_must_modify_password")
        }
        if (lower.contains("ip_already_online_error")) {
            return LoginResult(true, "学校提示此 IP 已在线", "ip_already_online_error")
        }
        val ok = (error.equals("ok", true) || res.equals("ok", true)) &&
            (ecode.isBlank() || ecode == "0" || ecode.equals("ok", true))
        if (ok) return LoginResult(true, "学校已接受登录")
        val code = firstNonEmpty(error, res, ecode, "unknown")
        return LoginResult(false, "登录失败：$code", code)
    }

    private fun query(vararg pairs: Pair<String, String>): String =
        pairs.joinToString("&") { (k, v) ->
            k + "=" + URLEncoder.encode(v, StandardCharsets.UTF_8.name()).replace("+", "%20")
        }

    private fun header(headers: Map<String, List<String>>, name: String): String? {
        for ((k, v) in headers) {
            if (k.equals(name, ignoreCase = true) && v.isNotEmpty()) return v[0]
        }
        return null
    }

    private fun pathOf(url: String): String = try {
        java.net.URI(url).path ?: ""
    } catch (_: Exception) {
        ""
    }

    private fun firstNonEmpty(vararg values: String): String {
        for (v in values) if (v.isNotBlank()) return v.trim()
        return ""
    }
}

package sztu.campusguard

import java.net.URI
import java.util.Locale

object PortalSignature {
    const val PORTAL_HOST = "172.19.0.5"
    const val PORTAL_BASE = "http://172.19.0.5"

    fun headerContainsSrun(value: String?): Boolean {
        if (value.isNullOrBlank()) return false
        return value.lowercase(Locale.US).contains("srun")
    }

    fun hasSrunSignature(headers: Map<String, List<String>>): Boolean {
        for ((name, values) in headers) {
            val key = name.lowercase(Locale.US)
            if (key == "srunflag" || key == "srun-server") {
                if (values.any { headerContainsSrun(it) }) return true
            }
        }
        return false
    }

    fun hostOf(url: String): String? {
        return try {
            val uri = URI(url)
            uri.host
        } catch (_: Exception) {
            null
        }
    }

    fun isPortalHost(host: String?): Boolean =
        host != null && host.equals(PORTAL_HOST, ignoreCase = true)

    /**
     * Resolve a Location header against the current URL and accept only 172.19.0.5.
     */
    fun resolvePortalRedirect(currentUrl: String, location: String?, allowedHost: String = PORTAL_HOST): String? {
        if (location.isNullOrBlank()) return null
        return try {
            val resolved = URI(currentUrl).resolve(location.trim())
            if (resolved.host == null || !resolved.host.equals(allowedHost, ignoreCase = true)) return null
            if (resolved.scheme != null && !resolved.scheme.equals("http", ignoreCase = true)) return null
            resolved.toString()
        } catch (_: Exception) {
            null
        }
    }

    fun hasCuccMarkers(html: String): Boolean {
        val lower = html.lowercase(Locale.US)
        val cucc = html.contains("@cucc") || lower.contains("theme=cucc") || lower.contains("theme=cucc".lowercase())
        val srunPage = lower.contains("srun_portal") ||
            lower.contains("login-account") ||
            lower.contains("srun") ||
            lower.contains("id=\"username\"")
        return cucc && srunPage
    }

    fun extractAcId(html: String, path: String): String {
        val patterns = listOf(
            Regex("""(?i)name\s*=\s*["']ac_id["'][^>]*?value\s*=\s*["']([^"']+)["']"""),
            Regex("""(?i)value\s*=\s*["']([^"']+)["'][^>]*?name\s*=\s*["']ac_id["']"""),
            Regex("""(?i)[?&]ac_id=(\d+)"""),
            Regex("""(?i)\bac_id\s*[:=]\s*["']?([A-Za-z0-9_-]+)""")
        )
        for (re in patterns) {
            val m = re.find(html)
            if (m != null && m.groupValues[1].isNotBlank()) return m.groupValues[1].trim()
        }
        val fromPath = Regex("""index_(\d+)\.html""").find(path)
        if (fromPath != null) return fromPath.groupValues[1]
        return "1"
    }

    fun extractPortalLoginPath(html: String): String? {
        val m = Regex("""/srun_portal_pc\?ac_id=\d+(?:&amp;|&)theme=cucc""").find(html) ?: return null
        return m.value.replace("&amp;", "&")
    }

    fun classifyRad(error: String, res: String): RadKind {
        val e = error.trim().lowercase(Locale.US)
        val r = res.trim().lowercase(Locale.US)
        return when {
            e == "ok" || r == "ok" -> RadKind.ONLINE
            isOffline(e) || isOffline(r) -> RadKind.OFFLINE
            e == "speed_limit_error" || r == "speed_limit_error" -> RadKind.SPEED_LIMIT
            else -> RadKind.UNKNOWN
        }
    }

    private fun isOffline(v: String): Boolean =
        v.contains("not_online") || v.contains("not_login") || v == "offline"

    enum class RadKind { ONLINE, OFFLINE, SPEED_LIMIT, UNKNOWN }
}

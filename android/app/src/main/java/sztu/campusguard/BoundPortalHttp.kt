package sztu.campusguard

import android.net.Network
import java.net.HttpURLConnection
import java.net.URL

/** Sends every request through [Network.openConnection] so traffic stays on Wi-Fi. */
class BoundPortalHttp(
    private val network: Network,
    private val timeoutMs: Int = 5000
) : PortalHttp {
    override fun get(url: String): HttpReply {
        val conn = network.openConnection(URL(url)) as HttpURLConnection
        conn.instanceFollowRedirects = false
        conn.connectTimeout = timeoutMs
        conn.readTimeout = timeoutMs
        conn.useCaches = false
        conn.requestMethod = "GET"
        conn.setRequestProperty("User-Agent", "CampusGuard-Android/1.0")
        conn.setRequestProperty("Cache-Control", "no-cache")
        try {
            val status = conn.responseCode
            val stream = if (status in 200..399) conn.inputStream else (conn.errorStream ?: conn.inputStream)
            val body = JdkPortalHttp.readLimited(stream)
            val headers = LinkedHashMap<String, List<String>>()
            for ((k, v) in conn.headerFields) {
                if (k != null && v != null) headers[k] = v
            }
            return HttpReply(status, headers, body, url)
        } finally {
            conn.disconnect()
        }
    }
}

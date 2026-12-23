package sztu.campusguard

import java.io.ByteArrayOutputStream
import java.net.HttpURLConnection
import java.net.URL
import java.nio.charset.StandardCharsets

/**
 * JVM/default HTTP used by unit tests. Android production traffic uses
 * [BoundPortalHttp] so requests stay on the Wi-Fi [android.net.Network].
 */
class JdkPortalHttp(
    private val timeoutMs: Int = 5000,
    private val opener: (URL) -> HttpURLConnection = { it.openConnection() as HttpURLConnection }
) : PortalHttp {
    override fun get(url: String): HttpReply {
        val conn = opener(URL(url))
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
            val body = readLimited(stream)
            val headers = LinkedHashMap<String, List<String>>()
            for ((k, v) in conn.headerFields) {
                if (k != null && v != null) headers[k] = v
            }
            return HttpReply(status, headers, body, url)
        } finally {
            conn.disconnect()
        }
    }

    companion object {
        const val MAX_BODY = 256 * 1024

        fun readLimited(stream: java.io.InputStream?): String {
            if (stream == null) return ""
            val out = ByteArrayOutputStream()
            val buf = ByteArray(4096)
            var total = 0
            stream.use { input ->
                while (true) {
                    val n = input.read(buf)
                    if (n <= 0) break
                    val keep = minOf(n, MAX_BODY - total)
                    if (keep > 0) out.write(buf, 0, keep)
                    total += n
                    if (total >= MAX_BODY) break
                }
            }
            return out.toString(StandardCharsets.UTF_8.name())
        }
    }
}

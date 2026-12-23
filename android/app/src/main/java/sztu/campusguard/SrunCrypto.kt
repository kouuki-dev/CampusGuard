package sztu.campusguard

import java.nio.charset.StandardCharsets
import javax.crypto.Mac
import javax.crypto.spec.SecretKeySpec
import java.security.MessageDigest

/**
 * SRun BX1 / SRun4000 primitives used by the SZTU portal.
 * Pure JVM so unit tests can run without the Android runtime.
 */
object SrunCrypto {
    const val OPERATOR_SUFFIX = "@cucc"
    const val SRUN_ALPHABET = "LVoJPiCN2R8G90yg+hmFHuacZ1OWMnrsSTXkYpUq/3dlbfKwv6xztjI7DeBE45QA"

    fun normalizeAccount(raw: String): String {
        var u = raw.trim()
        if (u.endsWith(OPERATOR_SUFFIX, ignoreCase = true)) {
            u = u.substring(0, u.length - OPERATOR_SUFFIX.length)
        }
        return u.trim()
    }

    fun fullUsername(username: String): String {
        val u = normalizeAccount(username)
        if (u.isEmpty() || u.contains("@")) return u
        return u + OPERATOR_SUFFIX
    }

    fun hmacMd5(challenge: String, password: String): String {
        val mac = Mac.getInstance("HmacMD5")
        mac.init(SecretKeySpec(challenge.toByteArray(StandardCharsets.UTF_8), "HmacMD5"))
        return toHex(mac.doFinal(password.toByteArray(StandardCharsets.UTF_8)))
    }

    fun sha1Hex(text: String): String {
        val md = MessageDigest.getInstance("SHA-1")
        return toHex(md.digest(text.toByteArray(StandardCharsets.UTF_8)))
    }

    fun checksum(challenge: String, username: String, hmacMd5: String, ip: String, acId: String, info: String): String {
        val s = challenge + username + hmacMd5 + challenge + ip + challenge + acId + challenge + info + challenge
        return sha1Hex(s)
    }

    fun loginInfoJson(username: String, password: String, ip: String, acId: String): String {
        val acid = if (acId.isEmpty()) "1" else acId
        return buildString {
            append("{\"username\":\"").append(jsonEscape(username))
            append("\",\"password\":\"").append(jsonEscape(password))
            append("\",\"ip\":\"").append(jsonEscape(ip))
            append("\",\"acid\":\"").append(jsonEscape(acid))
            append("\",\"enc_ver\":\"srun_bx1\"}")
        }
    }

    fun infoValue(username: String, password: String, ip: String, acId: String, challenge: String): String {
        val json = loginInfoJson(username, password, ip, acId)
        return "{SRBX1}" + customBase64(xEncode(json, challenge))
    }

    fun xEncode(msg: String, key: String): ByteArray {
        if (msg.isEmpty()) return ByteArray(0)
        val pwd = sencode(msg.toByteArray(StandardCharsets.UTF_8), true)
        var pwdk = sencode(key.toByteArray(StandardCharsets.UTF_8), false)
        if (pwdk.size < 4) {
            pwdk = pwdk + IntArray(4 - pwdk.size)
        }
        val n = pwd.size - 1
        var z = pwd[n]
        var y: Int
        val c = 0x86014019.toInt() or 0x183639A0
        var d = 0
        var q = 6 + 52 / (n + 1)
        while (q > 0) {
            d += c
            val e = (d ushr 2) and 3
            var p = 0
            while (p < n) {
                y = pwd[p + 1]
                var m = (z ushr 5) xor (y shl 2)
                m += ((y ushr 3) xor (z shl 4)) xor (d xor y)
                m += pwdk[(p and 3) xor e] xor z
                pwd[p] += m
                z = pwd[p]
                p++
            }
            y = pwd[0]
            var m = (z ushr 5) xor (y shl 2)
            m += ((y ushr 3) xor (z shl 4)) xor (d xor y)
            m += pwdk[(n and 3) xor e] xor z
            pwd[n] += m
            z = pwd[n]
            q--
        }
        return lencode(pwd, false)
    }

    fun customBase64(data: ByteArray): String {
        if (data.isEmpty()) return ""
        val out = StringBuilder(((data.size + 2) / 3) * 4)
        val imax = data.size - data.size % 3
        var i = 0
        while (i < imax) {
            val b10 = ((data[i].toInt() and 0xff) shl 16) or
                ((data[i + 1].toInt() and 0xff) shl 8) or
                (data[i + 2].toInt() and 0xff)
            out.append(SRUN_ALPHABET[(b10 ushr 18) and 63])
            out.append(SRUN_ALPHABET[(b10 ushr 12) and 63])
            out.append(SRUN_ALPHABET[(b10 ushr 6) and 63])
            out.append(SRUN_ALPHABET[b10 and 63])
            i += 3
        }
        when (data.size - imax) {
            1 -> {
                val b10 = (data[imax].toInt() and 0xff) shl 16
                out.append(SRUN_ALPHABET[(b10 ushr 18) and 63])
                out.append(SRUN_ALPHABET[(b10 ushr 12) and 63])
                out.append("==")
            }
            2 -> {
                val b10 = ((data[imax].toInt() and 0xff) shl 16) or
                    ((data[imax + 1].toInt() and 0xff) shl 8)
                out.append(SRUN_ALPHABET[(b10 ushr 18) and 63])
                out.append(SRUN_ALPHABET[(b10 ushr 12) and 63])
                out.append(SRUN_ALPHABET[(b10 ushr 6) and 63])
                out.append('=')
            }
        }
        return out.toString()
    }

    fun jsonEscape(s: String): String {
        val out = StringBuilder(s.length + 8)
        for (ch in s) {
            when (ch) {
                '\\' -> out.append("\\\\")
                '"' -> out.append("\\\"")
                '\b' -> out.append("\\b")
                '\u000c' -> out.append("\\f")
                '\n' -> out.append("\\n")
                '\r' -> out.append("\\r")
                '\t' -> out.append("\\t")
                else -> if (ch.code < 0x20) {
                    out.append("\\u%04x".format(ch.code))
                } else {
                    out.append(ch)
                }
            }
        }
        return out.toString()
    }

    private fun sencode(msg: ByteArray, key: Boolean): IntArray {
        val l = msg.size
        val words = ArrayList<Int>(l / 4 + 2)
        var i = 0
        while (i < l) {
            var w = 0
            for (j in 0 until 4) {
                if (i + j < l) {
                    w = w or ((msg[i + j].toInt() and 0xff) shl (8 * j))
                }
            }
            words.add(w)
            i += 4
        }
        if (key) words.add(l)
        return words.toIntArray()
    }

    private fun lencode(pwd: IntArray, key: Boolean): ByteArray {
        val l = pwd.size
        var ll = (l - 1) shl 2
        if (key) {
            val m = pwd[l - 1]
            if (m < ll - 3 || m > ll) return ByteArray(0)
            ll = m
        }
        val out = ByteArray(l * 4)
        for (i in pwd.indices) {
            val w = pwd[i]
            out[i * 4] = (w and 0xff).toByte()
            out[i * 4 + 1] = ((w ushr 8) and 0xff).toByte()
            out[i * 4 + 2] = ((w ushr 16) and 0xff).toByte()
            out[i * 4 + 3] = ((w ushr 24) and 0xff).toByte()
        }
        return if (key) out.copyOf(ll) else out
    }

    private fun toHex(bytes: ByteArray): String {
        val hex = "0123456789abcdef"
        val out = CharArray(bytes.size * 2)
        for (i in bytes.indices) {
            val v = bytes[i].toInt() and 0xff
            out[i * 2] = hex[v ushr 4]
            out[i * 2 + 1] = hex[v and 0x0f]
        }
        return String(out)
    }
}

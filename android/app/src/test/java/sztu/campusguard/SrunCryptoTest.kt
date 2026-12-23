package sztu.campusguard

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import java.util.Base64
import javax.crypto.Mac
import javax.crypto.spec.SecretKeySpec
import java.security.MessageDigest

class SrunCryptoTest {
    @Test
    fun hmacMd5MatchesJdk() {
        val challenge = "chal-1"
        val password = "pw-1"
        assertEquals(refHmac(challenge, password), SrunCrypto.hmacMd5(challenge, password))
        assertEquals("61738353d06e736e0b8b2693aaa61866", SrunCrypto.hmacMd5("challenge-xyz", "secret-password"))
    }

    @Test
    fun sha1ChecksumMatchesKnownVector() {
        val ch = "challenge-xyz"
        val user = "20230001@cucc"
        val hm = SrunCrypto.hmacMd5(ch, "secret-password")
        val info = SrunCrypto.infoValue(user, "secret-password", "172.19.3.21", "1", ch)
        val chk = SrunCrypto.checksum(ch, user, hm, "172.19.3.21", "1", info)
        assertEquals(refSha1(ch + user + hm + ch + "172.19.3.21" + ch + "1" + ch + info + ch), chk)
        assertEquals("889b3dcac785822420917fa9f0e04b4ca3b0dc53", chk)
    }

    @Test
    fun customBase64UsesSrunAlphabet() {
        assertEquals("Z+==", SrunCrypto.customBase64("a".toByteArray()))
        assertEquals("Za2=", SrunCrypto.customBase64("ab".toByteArray()))
        assertEquals("ZaRk", SrunCrypto.customBase64("abc".toByteArray()))
        assertEquals("OCubWC4=", SrunCrypto.customBase64("hello".toByteArray()))
        assertEquals("", SrunCrypto.customBase64(ByteArray(0)))
        for (sample in listOf("a", "ab", "abc", "1234", "hello", "hello world!")) {
            assertEquals(refSrunBase64(sample.toByteArray()), SrunCrypto.customBase64(sample.toByteArray()))
        }
    }

    @Test
    fun xEncodeIsDeterministicAndKeySensitive() {
        assertEquals(0, SrunCrypto.xEncode("", "key").size)
        assertEquals("463e57d27bf92f4a", SrunCrypto.xEncode("a", "key").toHex())
        assertEquals("d9633e137e3d21f7a20fb62259a1a794", SrunCrypto.xEncode("hello world!", "token").toHex())
        for (n in listOf(1, 4, 5, 8, 9, 12, 16)) {
            val msg = "a".repeat(n)
            val out = SrunCrypto.xEncode(msg, "key")
            val words = (n + 3) / 4 + 1
            assertEquals(words * 4, out.size)
            assertTrue(out.contentEquals(SrunCrypto.xEncode(msg, "key")))
            assertFalse(out.contentEquals(SrunCrypto.xEncode(msg, "other-key")))
        }
    }

    @Test
    fun infoValueUsesSrbx1PrefixAndKnownVector() {
        val info = SrunCrypto.infoValue("20230001@cucc", "secret-password", "172.19.3.21", "1", "challenge-xyz")
        assertTrue(info.startsWith("{SRBX1}"))
        assertEquals(
            "{SRBX1}icO2XKpIARqbrcnszC8CvMWtUOWtXh+oYqA7a5IpP2ZRFjpl2PMRzIDWoJk4kPYVHW/AFdBfkCF259Xe5BA78smFy/lInYrb6+RJlIzp4eppymUwutCmX3xla2+P1FXs07Gyd+aHo3kH4JiLupOYSL==",
            info
        )
        assertNotEquals(info, SrunCrypto.infoValue("20230001@cucc", "secret-password", "172.19.3.21", "1", "other"))
        assertFalse(info.contains("secret-password"))
    }

    @Test
    fun accountNormalizationAddsCuccOnce() {
        assertEquals("20230001", SrunCrypto.normalizeAccount(" 20230001@cucc "))
        assertEquals("20230001", SrunCrypto.normalizeAccount("20230001@CUCC"))
        assertEquals("20230001@cucc", SrunCrypto.fullUsername("20230001"))
        assertEquals("20230001@cucc", SrunCrypto.fullUsername("20230001@cucc"))
        assertEquals("", SrunCrypto.fullUsername(""))
    }

    private fun refHmac(challenge: String, password: String): String {
        val mac = Mac.getInstance("HmacMD5")
        mac.init(SecretKeySpec(challenge.toByteArray(), "HmacMD5"))
        return mac.doFinal(password.toByteArray()).toHex()
    }

    private fun refSha1(text: String): String =
        MessageDigest.getInstance("SHA-1").digest(text.toByteArray()).toHex()

    private fun refSrunBase64(data: ByteArray): String {
        val std = Base64.getEncoder().encodeToString(data)
        val stdAlph = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
        val out = StringBuilder()
        for (c in std) {
            if (c == '=') out.append('=')
            else out.append(SrunCrypto.SRUN_ALPHABET[stdAlph.indexOf(c)])
        }
        return out.toString()
    }

    private fun ByteArray.toHex(): String = joinToString("") { "%02x".format(it) }
}

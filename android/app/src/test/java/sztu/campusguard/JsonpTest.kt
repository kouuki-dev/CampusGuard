package sztu.campusguard

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test

class JsonpTest {
    @Test
    fun parseJsonpChallenge() {
        val m = Jsonp.parse("""jQuery123({"challenge":"abc","ecode":0,"ok":true})""")
        assertEquals("abc", Jsonp.asString(m["challenge"]))
        assertEquals("0", Jsonp.asString(m["ecode"]))
        assertEquals("true", Jsonp.asString(m["ok"]))
    }

    @Test
    fun parsePlainObjectAndSpeedLimit() {
        val m = Jsonp.parse("""cb({"error":"speed_limit_error","ecode":1});""")
        assertEquals("speed_limit_error", Jsonp.asString(m["error"]))
        assertEquals(PortalSignature.RadKind.SPEED_LIMIT, PortalSignature.classifyRad("speed_limit_error", ""))
    }

    @Test
    fun parseEscapedStrings() {
        val m = Jsonp.parse("""{"error_msg":"say \"hi\"","path":"a\\b"}""")
        assertEquals("say \"hi\"", Jsonp.asString(m["error_msg"]))
        assertEquals("a\\b", Jsonp.asString(m["path"]))
    }

    @Test
    fun rejectInvalidPayloads() {
        try {
            Jsonp.parse("plain not json")
            fail("expected error")
        } catch (_: Exception) {
        }
        try {
            Jsonp.parse("")
            fail("expected error")
        } catch (_: Exception) {
        }
        assertEquals("", Jsonp.asString(null))
        assertTrue(true)
    }
}

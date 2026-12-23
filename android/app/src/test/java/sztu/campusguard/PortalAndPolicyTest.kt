package sztu.campusguard

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.util.concurrent.atomic.AtomicInteger

class PortalAndPolicyTest {
    @Test
    fun signatureAcceptsSrunFlagOrSrunServer() {
        assertTrue(PortalSignature.hasSrunSignature(mapOf("SRunFlag" to listOf("SRun portal server golang version"))))
        assertTrue(PortalSignature.hasSrunSignature(mapOf("Srun-Server" to listOf("SRunCGIAuthIntfSvr V1.18 B20231026"))))
        assertTrue(PortalSignature.hasSrunSignature(mapOf("srun-server" to listOf("srun3k"))))
        assertFalse(PortalSignature.hasSrunSignature(mapOf("Server" to listOf("nginx"))))
        assertFalse(PortalSignature.hasSrunSignature(emptyMap()))
        assertTrue(PortalSignature.headerContainsSrun("SRun portal server golang version"))
        assertFalse(PortalSignature.headerContainsSrun("nginx"))
    }

    @Test
    fun redirectsStayOnPortalHostOnly() {
        val next = PortalSignature.resolvePortalRedirect(
            "http://172.19.0.5/",
            "http://172.19.0.5/index_1.html"
        )
        assertEquals("http://172.19.0.5/index_1.html", next)
        assertEquals(
            "http://172.19.0.5/index_1.html",
            PortalSignature.resolvePortalRedirect("http://172.19.0.5/", "/index_1.html")
        )
        assertNull(PortalSignature.resolvePortalRedirect("http://172.19.0.5/", "http://evil.example/index_1.html"))
        assertNull(PortalSignature.resolvePortalRedirect("http://172.19.0.5/", "https://172.19.0.5/index_1.html"))
        assertNotNull(PortalSignature.resolvePortalRedirect("http://172.19.0.5/", "/index_1.html"))
        assertTrue(PortalSignature.isPortalHost("172.19.0.5"))
        assertFalse(PortalSignature.isPortalHost("172.19.0.6"))
    }

    @Test
    fun cuccMarkersAndAcIdExtraction() {
        val html = """<a href="/srun_portal_pc?ac_id=1&amp;theme=cucc">login</a> @cucc login-account"""
        assertTrue(PortalSignature.hasCuccMarkers(html))
        assertEquals("/srun_portal_pc?ac_id=1&theme=cucc", PortalSignature.extractPortalLoginPath(html))
        assertEquals("1", PortalSignature.extractAcId(html, "/index_1.html"))
        assertEquals("1", PortalSignature.extractAcId("<html></html>", "/index_1.html"))
        assertEquals("7", PortalSignature.extractAcId("""<input name="ac_id" value="7">""", "/"))
        assertFalse(PortalSignature.hasCuccMarkers("<html>hello</html>"))
    }

    @Test
    fun sztu302SignatureFollowedOnMockPortal() {
        val http = FakePortal { url ->
            when {
                url == "http://172.19.0.5/" || url.endsWith("172.19.0.5/") -> HttpReply(
                    302,
                    mapOf(
                        "Server" to listOf("nginx"),
                        "SRunFlag" to listOf("SRun portal server golang version"),
                        "Location" to listOf("http://172.19.0.5/index_1.html")
                    ),
                    "",
                    url
                )
                url.contains("/index_1.html") -> HttpReply(
                    200,
                    mapOf("Server" to listOf("nginx")),
                    """<html><a href="/srun_portal_pc?ac_id=1&amp;theme=cucc">x</a> login-account value="@cucc"</html>""",
                    url
                )
                else -> HttpReply(404, emptyMap(), "no", url)
            }
        }
        val probe = PortalClient(http).probePortal()
        assertTrue(probe.reason, probe.ok)
        assertEquals("1", probe.acId)
    }

    @Test
    fun radUserInfoHeaderAloneIsAcceptedOnCgi() {
        val headers = mapOf("Srun-Server" to listOf("SRunCGIAuthIntfSvr V1.18 B20231026"))
        assertTrue(PortalSignature.hasSrunSignature(headers))
        assertFalse(headers.containsKey("SRunFlag"))
    }

    @Test
    fun crossHostRedirectIsRejected() {
        val http = FakePortal { url ->
            HttpReply(
                302,
                mapOf(
                    "SRunFlag" to listOf("SRun portal server golang version"),
                    "Location" to listOf("http://198.51.100.1/evil")
                ),
                "",
                url
            )
        }
        val probe = PortalClient(http).probePortal()
        assertFalse(probe.ok)
    }

    @Test
    fun internetFirstSkipsRadAndSpeedLimitDoesNotBlockLogin() {
        val online = GuardPolicy.decide(wifiBound = true, ssidMatches = true, internetUp = true)
        assertEquals(GuardPolicy.Action.REPORT_ONLINE, online.action)

        val offline = GuardPolicy.decide(wifiBound = true, ssidMatches = true, internetUp = false)
        assertEquals(GuardPolicy.Action.VERIFY_PORTAL_AND_LOGIN, offline.action)
        assertTrue(offline.treatRadAsSoft)
        assertFalse(GuardPolicy.radBlocksLogin(PortalSignature.RadKind.SPEED_LIMIT))
        assertFalse(GuardPolicy.radBlocksLogin(PortalSignature.RadKind.UNKNOWN))
        assertTrue(GuardPolicy.radNote(PortalSignature.RadKind.SPEED_LIMIT, "speed_limit_error").contains("speed_limit_error"))

        assertTrue(GuardPolicy.microsoftOnline(200, "Microsoft Connect Test"))
        assertFalse(GuardPolicy.microsoftOnline(200, "Login"))
        assertTrue(
            GuardPolicy.firefoxOnline(
                200,
                """<meta http-equiv="refresh" content="0;url=https://support.mozilla.org/kb/captive-portal"/>"""
            )
        )
        assertEquals(
            PortalSignature.RadKind.SPEED_LIMIT,
            PortalSignature.classifyRad("speed_limit_error", "")
        )
    }

    @Test
    fun engineReportsOnlineWithoutCallingRadWhenInternetUp() {
        val radHits = AtomicInteger(0)
        val portal = FakePortal { url ->
            if (url.contains("rad_user_info")) radHits.incrementAndGet()
            HttpReply(500, emptyMap(), "no", url)
        }
        val internet = FakePortal { url ->
            if (url.contains("msftconnecttest")) {
                HttpReply(200, emptyMap(), "Microsoft Connect Test", url)
            } else {
                HttpReply(200, emptyMap(), "no", url)
            }
        }
        val logs = ArrayList<String>()
        val engine = GuardEngine(portal, internet, { logs.add(it) })
        val outcome = engine.run(
            GuardEngine.Request(true, "SZTU", "SZTU", "172.19.3.21", "20230001", "secret", true)
        )
        assertTrue(outcome.online)
        assertFalse(outcome.attemptedLogin)
        assertEquals(0, radHits.get())
        assertTrue(outcome.message.contains("已在线"))
    }

    @Test
    fun engineProceedsToLoginWhenInternetDownAndRadSpeedLimited() {
        val loginHits = AtomicInteger(0)
        val portal = FakePortal { url ->
            when {
                url == "http://172.19.0.5/" || url.endsWith("://172.19.0.5/") -> HttpReply(
                    302,
                    mapOf(
                        "SRunFlag" to listOf("SRun portal server golang version"),
                        "Location" to listOf("/index_1.html")
                    ),
                    "",
                    url
                )
                url.contains("/index_1.html") -> HttpReply(
                    200,
                    mapOf("Srun-Server" to listOf("SRunCGIAuthIntfSvr V1.18 B20231026")),
                    """<html><a href="/srun_portal_pc?ac_id=1&amp;theme=cucc">x</a> @cucc login-account</html>""",
                    url
                )
                url.contains("/cgi-bin/rad_user_info") -> HttpReply(
                    200,
                    mapOf("Srun-Server" to listOf("SRunCGIAuthIntfSvr V1.18 B20231026")),
                    """cb({"error":"speed_limit_error"});""",
                    url
                )
                url.contains("/cgi-bin/get_challenge") -> HttpReply(
                    200,
                    emptyMap(),
                    """jQuery1({"challenge":"challenge-xyz","client_ip":"172.19.3.21","ecode":0})""",
                    url
                )
                url.contains("/cgi-bin/srun_portal") -> {
                    loginHits.incrementAndGet()
                    assertFalse(url.contains("secret-password"))
                    HttpReply(200, emptyMap(), """jQuery1({"error":"ok","res":"ok","ecode":0})""", url)
                }
                else -> HttpReply(404, emptyMap(), "no", url)
            }
        }
        val internet = FakePortal { url -> HttpReply(503, emptyMap(), "down", url) }
        val logs = ArrayList<String>()
        val engine = GuardEngine(portal, internet, { logs.add(it) })
        val outcome = engine.run(
            GuardEngine.Request(true, "SZTU", "SZTU", "172.19.3.21", "20230001", "secret-password", true)
        )
        assertTrue(logs.joinToString("\n"), logs.any { it.contains("speed_limit_error") })
        assertEquals(1, loginHits.get())
        assertTrue(outcome.attemptedLogin)
        assertFalse(logs.any { it.contains("secret-password") })
    }

    @Test
    fun ssidMismatchBlocksCredentialSend() {
        val hits = AtomicInteger(0)
        val http = FakePortal { url ->
            hits.incrementAndGet()
            HttpReply(200, emptyMap(), "x", url)
        }
        val engine = GuardEngine(http, http, {})
        val outcome = engine.run(
            GuardEngine.Request(true, "OtherWiFi", "SZTU", "172.19.3.21", "20230001", "secret", true)
        )
        assertFalse(outcome.online)
        assertEquals(0, hits.get())
        assertTrue(outcome.message.contains("不一致"))
    }

    private class FakePortal(private val handler: (String) -> HttpReply) : PortalHttp {
        override fun get(url: String): HttpReply = handler(url)
    }
}

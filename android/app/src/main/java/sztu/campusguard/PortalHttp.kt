package sztu.campusguard

data class HttpReply(
    val status: Int,
    val headers: Map<String, List<String>>,
    val body: String,
    val url: String
)

fun interface PortalHttp {
    fun get(url: String): HttpReply
}

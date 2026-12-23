package sztu.campusguard

import android.Manifest
import android.content.Context
import android.content.pm.PackageManager
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import android.net.NetworkRequest
import android.net.wifi.WifiInfo
import android.net.wifi.WifiManager
import android.os.Build
import java.net.Inet4Address

class WifiBinder(private val context: Context) {
    data class WifiLink(
        val network: Network,
        val ssid: String?,
        val ipv4: String?
    )

    private val app = context.applicationContext
    private val cm = app.getSystemService(Context.CONNECTIVITY_SERVICE) as ConnectivityManager
    private val wifi = app.getSystemService(Context.WIFI_SERVICE) as WifiManager

    @Volatile
    var current: Network? = findWifiNetwork()
        private set

    private var callback: ConnectivityManager.NetworkCallback? = null

    fun start(onChange: () -> Unit) {
        if (callback != null) return
        val request = NetworkRequest.Builder()
            .addTransportType(NetworkCapabilities.TRANSPORT_WIFI)
            .build()
        val cb = object : ConnectivityManager.NetworkCallback() {
            override fun onAvailable(network: Network) {
                current = network
                onChange()
            }

            override fun onLost(network: Network) {
                if (current == network) current = findWifiNetwork()
                onChange()
            }

            override fun onCapabilitiesChanged(network: Network, caps: NetworkCapabilities) {
                if (caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI)) {
                    current = network
                    onChange()
                }
            }
        }
        callback = cb
        cm.registerNetworkCallback(request, cb)
        current = findWifiNetwork()
    }

    fun stop() {
        callback?.let {
            try {
                cm.unregisterNetworkCallback(it)
            } catch (_: Exception) {
            }
        }
        callback = null
    }

    fun snapshot(): WifiLink? {
        val network = current ?: findWifiNetwork() ?: return null
        current = network
        return WifiLink(network, readSsid(network), readIpv4(network))
    }

    fun hasLocationPermission(): Boolean {
        val fine = app.checkSelfPermission(Manifest.permission.ACCESS_FINE_LOCATION) ==
            PackageManager.PERMISSION_GRANTED
        val coarse = app.checkSelfPermission(Manifest.permission.ACCESS_COARSE_LOCATION) ==
            PackageManager.PERMISSION_GRANTED
        return fine || coarse
    }

    private fun findWifiNetwork(): Network? {
        for (network in cm.allNetworks) {
            val caps = cm.getNetworkCapabilities(network) ?: continue
            if (caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI)) return network
        }
        return null
    }

    private fun readIpv4(network: Network): String? {
        val props = cm.getLinkProperties(network) ?: return null
        for (addr in props.linkAddresses) {
            val inet = addr.address
            if (inet is Inet4Address && !inet.isLoopbackAddress) return inet.hostAddress
        }
        return null
    }

    @Suppress("DEPRECATION")
    private fun readSsid(network: Network): String? {
        var raw: String? = null
        if (Build.VERSION.SDK_INT >= 29) {
            val caps = cm.getNetworkCapabilities(network)
            val info = caps?.transportInfo
            if (info is WifiInfo) raw = info.ssid
        }
        if (raw.isNullOrBlank() || raw == WifiManager.UNKNOWN_SSID) {
            raw = wifi.connectionInfo?.ssid
        }
        return normalizeSsid(raw)
    }

    companion object {
        val TARGETS = arrayOf("SZTU", "SZTU-student")

        fun normalizeSsid(raw: String?): String? {
            if (raw.isNullOrBlank()) return null
            var s = raw.trim()
            if (s == WifiManager.UNKNOWN_SSID || s == "<unknown ssid>" || s == "0x") return null
            if (s.length >= 2 && s.startsWith("\"") && s.endsWith("\"")) {
                s = s.substring(1, s.length - 1)
            }
            return s.ifBlank { null }
        }
    }
}

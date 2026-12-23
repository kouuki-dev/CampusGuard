package sztu.campusguard

import android.os.Handler
import android.os.Looper
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import java.util.concurrent.CopyOnWriteArrayList

object GuardRuntime {
    private val main = Handler(Looper.getMainLooper())
    private val listeners = CopyOnWriteArrayList<(String, String) -> Unit>()
    private val logBuf = StringBuilder()
    private val timeFmt = SimpleDateFormat("HH:mm:ss", Locale.CHINA)

    @Volatile
    var lastStatus: String = "请先连接 SZTU 或 SZTU-student"
        private set

    @Volatile
    var running: Boolean = false

    fun addListener(listener: (String, String) -> Unit) {
        listeners.add(listener)
        listener(lastStatus, logText())
    }

    fun removeListener(listener: (String, String) -> Unit) {
        listeners.remove(listener)
    }

    @Synchronized
    fun logText(): String = logBuf.toString()

    fun report(status: String) {
        lastStatus = status
        append(status)
    }

    @Synchronized
    fun append(line: String) {
        val safe = redact(line)
        val stamped = timeFmt.format(Date()) + "  " + safe
        if (logBuf.isNotEmpty()) logBuf.append('\n')
        logBuf.append(stamped)
        if (logBuf.length > 12000) {
            logBuf.delete(0, logBuf.length - 8000)
        }
        val status = lastStatus
        val text = logBuf.toString()
        main.post {
            for (l in listeners) l(status, text)
        }
    }

    @Synchronized
    fun clearLog() {
        logBuf.setLength(0)
    }

    fun redact(line: String): String {
        var s = line
        s = s.replace(Regex("(?i)(password|passwd|pwd)=([^&\\s]+)"), "$1=*")
        s = s.replace(Regex("(?i)\\{MD5\\}[0-9a-f]{32}"), "{MD5}*")
        s = s.replace(Regex("(?i)chksum=[0-9a-f]+"), "chksum=*")
        s = s.replace(Regex("(?i)info=[^&\\s]+"), "info=*")
        s = s.replace(Regex("(?i)challenge=[^&\\s]+"), "challenge=*")
        return s
    }
}

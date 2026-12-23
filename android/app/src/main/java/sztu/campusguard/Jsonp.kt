package sztu.campusguard

/**
 * Minimal JSON/JSONP decoder for SRun portal replies.
 * Supports objects, arrays, strings, numbers, booleans and null.
 */
object Jsonp {
    fun parse(body: String): Map<String, Any?> {
        val s = body.trim().removePrefix("\uFEFF")
        val start = s.indexOf('{')
        val end = s.lastIndexOf('}')
        if (start < 0 || end < start) {
            throw IllegalArgumentException("响应不是有效的 JSON/JSONP")
        }
        val parser = Parser(s.substring(start, end + 1))
        val value = parser.parseValue()
        parser.skipWs()
        if (!parser.eof()) {
            throw IllegalArgumentException("JSON 末尾有多余内容")
        }
        @Suppress("UNCHECKED_CAST")
        return value as? Map<String, Any?>
            ?: throw IllegalArgumentException("JSON 根节点不是对象")
    }

    fun asString(v: Any?): String = when (v) {
        null -> ""
        is String -> v
        is Number -> {
            val d = v.toDouble()
            if (d % 1.0 == 0.0 && d in Long.MIN_VALUE.toDouble()..Long.MAX_VALUE.toDouble()) {
                v.toLong().toString()
            } else {
                v.toString()
            }
        }
        is Boolean -> v.toString()
        else -> v.toString()
    }

    private class Parser(private val s: String) {
        private var i = 0

        fun eof(): Boolean = i >= s.length

        fun skipWs() {
            while (i < s.length && s[i].isWhitespace()) i++
        }

        fun parseValue(): Any? {
            skipWs()
            if (eof()) throw IllegalArgumentException("JSON 意外结束")
            return when (s[i]) {
                '{' -> parseObject()
                '[' -> parseArray()
                '"' -> parseString()
                't' -> parseLiteral("true", true)
                'f' -> parseLiteral("false", false)
                'n' -> parseLiteral("null", null)
                '-', in '0'..'9' -> parseNumber()
                else -> throw IllegalArgumentException("无法解析 JSON")
            }
        }

        private fun parseObject(): Map<String, Any?> {
            expect('{')
            val map = LinkedHashMap<String, Any?>()
            skipWs()
            if (peek('}')) {
                i++
                return map
            }
            while (true) {
                skipWs()
                val key = parseString()
                skipWs()
                expect(':')
                map[key] = parseValue()
                skipWs()
                when {
                    peek(',') -> i++
                    peek('}') -> {
                        i++
                        return map
                    }
                    else -> throw IllegalArgumentException("JSON 对象格式错误")
                }
            }
        }

        private fun parseArray(): List<Any?> {
            expect('[')
            val list = ArrayList<Any?>()
            skipWs()
            if (peek(']')) {
                i++
                return list
            }
            while (true) {
                list.add(parseValue())
                skipWs()
                when {
                    peek(',') -> i++
                    peek(']') -> {
                        i++
                        return list
                    }
                    else -> throw IllegalArgumentException("JSON 数组格式错误")
                }
            }
        }

        private fun parseString(): String {
            expect('"')
            val out = StringBuilder()
            while (!eof()) {
                val c = s[i++]
                when (c) {
                    '"' -> return out.toString()
                    '\\' -> {
                        if (eof()) throw IllegalArgumentException("JSON 字符串转义不完整")
                        when (val e = s[i++]) {
                            '"', '\\', '/' -> out.append(e)
                            'b' -> out.append('\b')
                            'f' -> out.append('\u000c')
                            'n' -> out.append('\n')
                            'r' -> out.append('\r')
                            't' -> out.append('\t')
                            'u' -> {
                                if (i + 4 > s.length) throw IllegalArgumentException("JSON unicode 转义不完整")
                                val hex = s.substring(i, i + 4)
                                out.append(hex.toInt(16).toChar())
                                i += 4
                            }
                            else -> throw IllegalArgumentException("JSON 非法转义")
                        }
                    }
                    else -> out.append(c)
                }
            }
            throw IllegalArgumentException("JSON 字符串未闭合")
        }

        private fun parseNumber(): Number {
            val start = i
            if (peek('-')) i++
            while (i < s.length && s[i].isDigit()) i++
            var isFloat = false
            if (peek('.')) {
                isFloat = true
                i++
                while (i < s.length && s[i].isDigit()) i++
            }
            if (i < s.length && (s[i] == 'e' || s[i] == 'E')) {
                isFloat = true
                i++
                if (i < s.length && (s[i] == '+' || s[i] == '-')) i++
                while (i < s.length && s[i].isDigit()) i++
            }
            val raw = s.substring(start, i)
            return if (isFloat) raw.toDouble() else raw.toLong()
        }

        private fun parseLiteral(lit: String, value: Any?): Any? {
            if (!s.startsWith(lit, i)) throw IllegalArgumentException("JSON 字面量错误")
            i += lit.length
            return value
        }

        private fun expect(c: Char) {
            skipWs()
            if (eof() || s[i] != c) throw IllegalArgumentException("JSON 期望 '$c'")
            i++
        }

        private fun peek(c: Char): Boolean = i < s.length && s[i] == c
    }
}

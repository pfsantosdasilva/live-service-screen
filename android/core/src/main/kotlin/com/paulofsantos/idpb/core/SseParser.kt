package com.paulofsantos.idpb.core

import java.io.IOException

data class SseEvent(val name: String, val data: String)

/** Builds Server-Sent Events from the lines of a stream. */
class SseParser(private val maxData: Int = MAX_DATA) {
    private var name = ""
    private val data = StringBuilder()
    private var hasData = false

    /** Takes one line without its end and returns the event it completes, if any. */
    fun feed(line: String): SseEvent? {
        if (line.isEmpty()) {
            val event = if (hasData) SseEvent(name.ifEmpty { "message" }, data.toString()) else null
            name = ""
            data.setLength(0)
            hasData = false
            return event
        }
        val colon = line.indexOf(':')
        if (colon == 0) return null
        val field = if (colon < 0) line else line.substring(0, colon)
        val value = if (colon < 0) "" else line.substring(colon + 1).removePrefix(" ")
        when (field) {
            "event" -> name = value
            "data" -> {
                if (data.length + value.length >= maxData) throw IOException("event too large")
                if (hasData) data.append('\n')
                data.append(value)
                hasData = true
            }
        }
        return null
    }

    companion object {
        const val MAX_DATA = 16 * 1024
    }
}

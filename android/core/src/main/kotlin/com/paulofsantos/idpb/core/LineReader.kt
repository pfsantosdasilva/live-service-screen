package com.paulofsantos.idpb.core

import java.io.ByteArrayOutputStream
import java.io.IOException
import java.io.InputStream

/**
 * Reads lines of a limited length. [afterRead] runs after every read from the
 * stream, also in the middle of a line.
 */
internal class LineReader(
    private val input: InputStream,
    private val maxLine: Int,
    private val afterRead: () -> Unit,
) {
    private val buffer = ByteArray(4096)
    private var start = 0
    private var end = 0
    private val line = ByteArrayOutputStream()

    /** Returns null at the end of the stream. */
    fun readLine(): String? {
        line.reset()
        while (true) {
            if (start == end) {
                val n = input.read(buffer)
                if (n < 0) return null
                start = 0
                end = n
                afterRead()
            }
            var i = start
            while (i < end && buffer[i] != '\n'.code.toByte()) i++
            if (line.size() + (i - start) > maxLine) throw IOException("line too long")
            line.write(buffer, start, i - start)
            val complete = i < end
            start = if (complete) i + 1 else i
            if (complete) return line.toString("UTF-8").removeSuffix("\r")
        }
    }
}

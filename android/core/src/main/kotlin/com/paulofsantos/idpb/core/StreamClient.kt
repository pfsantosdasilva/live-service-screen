package com.paulofsantos.idpb.core

import java.io.IOException
import java.net.HttpURLConnection
import java.net.URL

/** Called on the stream's thread. Implementations must return quickly. */
interface StreamListener {
    fun onState(state: SlideState)

    fun onConnection(connected: Boolean)
}

data class StreamTiming(
    val connectTimeoutMs: Int = 10_000,
    // The server pings every 15 s.
    val silenceLimitMs: Int = 40_000,
    val firstDelayMs: Long = 1_000,
    val maxDelayMs: Long = 10_000,
)

/**
 * Follows GET /v1/live/stream on its own thread and connects again until
 * stopped. It behaves like assets/stream.js in the web pages.
 */
class StreamClient(
    baseUrl: String,
    private val listener: StreamListener,
    private val timing: StreamTiming = StreamTiming(),
    initialVersion: Long = -1,
) {
    private val url = URL(baseUrl.trimEnd('/') + "/v1/live/stream")
    private val gate = VersionGate(initialVersion)
    private val lock = Object()
    private var session: Session? = null

    fun start() = synchronized(lock) {
        if (session == null) session = Session().also { it.thread.start() }
    }

    /** Does not block. Returns the thread that is ending, if there was one. */
    fun stop(): Thread? = synchronized(lock) {
        val old = session ?: return null
        session = null
        old.connection?.let(::closeAside)
        lock.notifyAll()
        old.thread
    }

    /** Connects again at once, for when the network comes back. */
    fun reconnect() = synchronized(lock) {
        val current = session ?: return
        current.now = true
        current.connection?.let(::closeAside)
        lock.notifyAll()
    }

    // Closing a TLS connection may write to it, which Android forbids on the main
    // thread, and may wait, which must not happen with the lock held.
    private fun closeAside(connection: HttpURLConnection) {
        Thread({ connection.disconnect() }, "slide-stream-close").apply { isDaemon = true }.start()
    }

    private inner class Session : Runnable {
        val thread = Thread(this, "slide-stream").apply { isDaemon = true }
        var connection: HttpURLConnection? = null
        var now = false
        private val backoff = Backoff(timing.firstDelayMs, timing.maxDelayMs)

        private val alive: Boolean get() = session === this

        override fun run() {
            while (synchronized(lock) { now = false; alive }) {
                try {
                    follow()
                } catch (e: Exception) {
                    // Every failure ends in another attempt.
                }
                synchronized(lock) {
                    connection = null
                    if (alive && !now) {
                        listener.onConnection(false)
                        pause(backoff.next())
                    }
                }
            }
        }

        // Waits with the lock released, until the time passes, stop or reconnect.
        private fun pause(ms: Long) {
            val until = System.nanoTime() + ms * 1_000_000
            while (alive && !now) {
                val left = (until - System.nanoTime()) / 1_000_000
                if (left <= 0) return
                lock.wait(left)
            }
        }

        private fun follow() {
            val c = url.openConnection() as HttpURLConnection
            try {
                c.connectTimeout = timing.connectTimeoutMs
                c.readTimeout = timing.silenceLimitMs
                // A redirect is a login page in front of the server, not the stream.
                c.instanceFollowRedirects = false
                c.useCaches = false
                c.setRequestProperty("Accept", "text/event-stream")
                synchronized(lock) {
                    if (!alive) return
                    connection = c
                }
                if (c.responseCode != HttpURLConnection.HTTP_OK) throw IOException("not available")
                val type = c.contentType?.substringBefore(';')?.trim()
                if (!"text/event-stream".equals(type, ignoreCase = true)) throw IOException("not a stream")
                deliver { listener.onConnection(true) }
                read(c)
            } finally {
                c.disconnect()
            }
        }

        private fun read(c: HttpURLConnection) {
            var heard = System.nanoTime()
            val parser = SseParser()
            // The read timeout does not catch a server that only trickles bytes.
            val reader = LineReader(c.inputStream, SseParser.MAX_DATA) {
                if (System.nanoTime() - heard > timing.silenceLimitMs * 1_000_000L) {
                    throw IOException("silent")
                }
            }
            while (synchronized(lock) { alive && !now }) {
                val line = reader.readLine() ?: return
                val event = parser.feed(line) ?: continue
                when (event.name) {
                    "ping" -> {
                        // Only a stream that lasted resets the delay: one that opens and
                        // drops at once must not be retried at full speed for ever.
                        backoff.reset()
                        heard = System.nanoTime()
                        deliver { listener.onConnection(true) }
                    }
                    "state" -> {
                        heard = System.nanoTime()
                        val state = SlideState.parse(event.data)
                        deliver {
                            listener.onConnection(true)
                            if (state != null && gate.accept(state.version)) listener.onState(state)
                        }
                    }
                }
            }
        }

        // Nothing reaches the listener once stop has returned.
        private inline fun deliver(call: () -> Unit) = synchronized(lock) {
            if (alive) call()
        }
    }
}

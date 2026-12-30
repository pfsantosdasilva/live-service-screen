package com.paulofsantos.idpb.core

import java.io.Closeable
import java.io.OutputStream
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

private const val STREAM_HEAD =
    "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nConnection: close\r\n\r\n"
private const val PING = "event: ping\ndata: {}\n\n"

private fun state(version: Int) =
    "event: state\ndata: {\"text\":\"slide $version\",\"blank\":false,\"version\":$version}\n\n"

private fun OutputStream.send(text: String) {
    write(text.toByteArray())
    flush()
}

/** Answers the n-th connection with the given script, then closes it. */
private class FakeServer(private val script: (Int, OutputStream, Socket) -> Unit) : Closeable {
    private val server = ServerSocket(0, 50, InetAddress.getByName("127.0.0.1"))
    private val sockets = CopyOnWriteArrayList<Socket>()
    val times = CopyOnWriteArrayList<Long>()
    val requests = CopyOnWriteArrayList<String>()
    val url = "http://127.0.0.1:${server.localPort}"

    init {
        Thread {
            var n = 0
            while (!server.isClosed) {
                val socket = runCatching { server.accept() }.getOrNull() ?: break
                sockets += socket
                times += System.nanoTime()
                val index = n++
                Thread {
                    runCatching {
                        socket.use {
                            val request = it.getInputStream().bufferedReader()
                            requests += request.readLine()
                            while (!request.readLine().isNullOrEmpty()) Unit
                            script(index, it.getOutputStream(), it)
                        }
                    }
                }.start()
            }
        }.start()
    }

    override fun close() {
        server.close()
        sockets.forEach { it.close() }
    }
}

// Keeps a connection open until the other side closes it.
private fun Socket.hold() {
    while (getInputStream().read() >= 0) Unit
}

private class Recorder : StreamListener {
    val states = LinkedBlockingQueue<SlideState>()
    val connections = LinkedBlockingQueue<Boolean>()

    override fun onState(state: SlideState) {
        states += state
    }

    override fun onConnection(connected: Boolean) {
        connections += connected
    }

    fun version(): Long? = states.poll(5, TimeUnit.SECONDS)?.version

    fun connection(): Boolean? = connections.poll(5, TimeUnit.SECONDS)
}

class StreamClientTest {
    private val closeables = mutableListOf<() -> Unit>()
    private val fast = StreamTiming(
        connectTimeoutMs = 2_000, silenceLimitMs = 2_000, firstDelayMs = 50, maxDelayMs = 2_000,
    )

    @After
    fun tearDown() = closeables.asReversed().forEach { it() }

    private fun server(script: (Int, OutputStream, Socket) -> Unit) =
        FakeServer(script).also { closeables += it::close }

    private fun client(server: FakeServer, out: Recorder, timing: StreamTiming = fast) =
        StreamClient(server.url, out, timing).also {
            closeables += { it.stop()?.join(5_000) }
            it.start()
        }

    @Test
    fun followsTheStream() {
        val server = server { _, out, socket ->
            out.send(STREAM_HEAD + "retry: 1500\n\n" + state(1) + PING + state(2))
            socket.hold()
        }
        val out = Recorder()
        client(server, out)
        assertEquals(1L, out.version())
        assertEquals(2L, out.version())
        assertEquals(true, out.connection())
        assertEquals("GET /v1/live/stream HTTP/1.1", server.requests[0])
    }

    @Test
    fun connectsAgainAndIgnoresOlderVersions() {
        val server = server { n, out, socket ->
            if (n == 0) {
                out.send(STREAM_HEAD + state(5))
            } else {
                out.send(STREAM_HEAD + state(4) + state(6))
                socket.hold()
            }
        }
        val out = Recorder()
        client(server, out)
        assertEquals(5L, out.version())
        assertEquals(6L, out.version())
        assertTrue(out.connections.contains(false))
    }

    @Test
    fun delayGrowsWhenTheStreamOpensAndDrops() {
        val server = server { _, out, _ -> out.send(STREAM_HEAD + state(1)) }
        client(server, Recorder(), fast.copy(firstDelayMs = 100))
        waitFor { server.times.size >= 4 }
        // 100, 200 and 400 ms plus jitter.
        assertTrue(gapMs(server, 3) >= 390)
    }

    @Test
    fun aPingResetsTheDelay() {
        val server = server { n, out, _ -> out.send(STREAM_HEAD + if (n == 2) PING else "") }
        client(server, Recorder(), fast.copy(firstDelayMs = 300, maxDelayMs = 10_000))
        waitFor { server.times.size >= 4 }
        // Without the reset this wait would be at least 1200 ms.
        assertTrue(gapMs(server, 3) < 900)
    }

    @Test
    fun aRedirectIsNotAConnection() {
        val server = server { _, out, _ ->
            out.send("HTTP/1.1 302 Found\r\nLocation: /login\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
        }
        val out = Recorder()
        client(server, out)
        assertEquals(false, out.connection())
        assertEquals(false, out.connection())
        assertFalse(out.connections.contains(true))
        assertTrue(server.requests.all { it.startsWith("GET /v1/live/stream ") })
    }

    @Test
    fun anotherContentTypeIsNotAConnection() {
        val server = server { _, out, _ ->
            out.send("HTTP/1.1 200 OK\r\nContent-Type: text/html\r\nConnection: close\r\n\r\n" + state(1))
        }
        val out = Recorder()
        client(server, out)
        assertEquals(false, out.connection())
        assertNull(out.states.poll())
    }

    @Test
    fun anOversizedLineEndsTheConnection() {
        val server = server { n, out, socket ->
            if (n == 0) {
                out.send(STREAM_HEAD + "data: " + "x".repeat(SseParser.MAX_DATA + 1))
            } else {
                out.send(STREAM_HEAD + state(1))
            }
            socket.hold()
        }
        val out = Recorder()
        // A silence limit this long shows that the size ended the connection.
        client(server, out, fast.copy(silenceLimitMs = 60_000))
        assertEquals(1L, out.version())
    }

    @Test
    fun aSilentStreamIsReplaced() {
        val server = server { n, out, socket ->
            out.send(STREAM_HEAD + state(n + 1))
            socket.hold()
        }
        val out = Recorder()
        client(server, out, fast.copy(silenceLimitMs = 300))
        assertEquals(1L, out.version())
        assertEquals(2L, out.version())
    }

    @Test
    fun reconnectSkipsTheWait() {
        // An answer, as the platform asks again by itself when it gets none.
        val server = server { n, out, socket ->
            if (n == 0) {
                out.send("HTTP/1.1 503 Busy\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
            } else {
                out.send(STREAM_HEAD + state(n))
                socket.hold()
            }
        }
        val out = Recorder()
        val client = client(server, out, fast.copy(firstDelayMs = 60_000, maxDelayMs = 60_000))
        assertEquals(false, out.connection())
        client.reconnect()
        assertEquals(1L, out.version())
        // Also while connected.
        client.reconnect()
        assertEquals(2L, out.version())
    }

    @Test
    fun stopEndsTheThreadWhileReading() {
        val closed = LinkedBlockingQueue<Boolean>()
        val server = server { _, out, socket ->
            out.send(STREAM_HEAD + state(1))
            socket.hold()
            closed += true
        }
        val out = Recorder()
        val client = client(server, out, fast.copy(silenceLimitMs = 60_000))
        assertEquals(1L, out.version())
        out.connections.clear()
        assertEnds(client.stop())
        assertNotNull(closed.poll(5, TimeUnit.SECONDS))
        assertTrue(out.connections.isEmpty())
    }

    @Test
    fun stopEndsTheThreadWhileWaiting() {
        val server = server { _, _, _ -> }
        val out = Recorder()
        val client = client(server, out, fast.copy(firstDelayMs = 60_000, maxDelayMs = 60_000))
        assertEquals(false, out.connection())
        assertEnds(client.stop())
    }

    @Test
    fun startsAgainAfterStop() {
        val server = server { n, out, socket ->
            out.send(STREAM_HEAD + state(n + 1))
            socket.hold()
        }
        val out = Recorder()
        val client = client(server, out)
        assertEquals(1L, out.version())
        assertEnds(client.stop())
        client.start()
        assertEquals(2L, out.version())
    }

    private fun assertEnds(thread: Thread?) {
        assertNotNull(thread)
        thread!!.join(5_000)
        assertFalse(thread.isAlive)
    }

    private fun gapMs(server: FakeServer, i: Int) = (server.times[i] - server.times[i - 1]) / 1_000_000

    private fun waitFor(done: () -> Boolean) {
        val until = System.nanoTime() + 10_000_000_000
        while (!done()) {
            assertTrue("timed out", System.nanoTime() < until)
            Thread.sleep(10)
        }
    }
}

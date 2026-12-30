package com.paulofsantos.idpb.controle

import java.io.Closeable
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.util.concurrent.CopyOnWriteArrayList

class Request(val line: String, val headers: Map<String, String>, val body: String)

/** A raw answer, or null to close without one. */
fun answer(
    status: Int,
    body: String = "",
    type: String = "application/json",
    headers: String = "",
) = "HTTP/1.1 $status X\r\nContent-Type: $type\r\nContent-Length: ${body.toByteArray().size}\r\n" +
    "Connection: close\r\n$headers\r\n$body"

/** Answers each request with what [script] returns for it. */
class FakeServer(private val script: (Request, Socket) -> String?) : Closeable {
    private val server = ServerSocket(0, 50, InetAddress.getByName("127.0.0.1"))
    private val sockets = CopyOnWriteArrayList<Socket>()
    val requests = CopyOnWriteArrayList<Request>()
    val url = "http://127.0.0.1:${server.localPort}"

    init {
        Thread {
            while (!server.isClosed) {
                val socket = runCatching { server.accept() }.getOrNull() ?: break
                sockets += socket
                Thread {
                    runCatching {
                        socket.use {
                            val request = read(it)
                            requests += request
                            script(request, it)?.let { text ->
                                it.getOutputStream().write(text.toByteArray())
                                it.getOutputStream().flush()
                            }
                        }
                    }
                }.start()
            }
        }.start()
    }

    private fun read(socket: Socket): Request {
        // One byte per char, so that lengths count bytes.
        val input = socket.getInputStream().bufferedReader(Charsets.ISO_8859_1)
        val line = input.readLine()
        val headers = generateSequence { input.readLine()?.ifEmpty { null } }
            .associate { it.substringBefore(':').lowercase() to it.substringAfter(':').trim() }
        val body = CharArray(headers["content-length"]?.toInt() ?: 0)
        var n = 0
        while (n < body.size) n += input.read(body, n, body.size - n)
        return Request(line, headers, String(body))
    }

    override fun close() {
        server.close()
        sockets.forEach { it.close() }
    }
}

class MemoryStore(override var cookie: String? = null) : CookieStore

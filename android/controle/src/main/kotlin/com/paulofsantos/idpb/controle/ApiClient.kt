package com.paulofsantos.idpb.controle

import java.io.ByteArrayOutputStream
import java.io.IOException
import java.net.HttpURLConnection
import java.net.URL
import org.json.JSONException
import org.json.JSONObject

/** Keeps the session cookie, as "name=value". */
interface CookieStore {
    var cookie: String?
}

data class ApiLimits(
    val connectTimeoutMs: Int = 5_000,
    val readTimeoutMs: Int = 8_000,
    // The read timeout does not catch a server that only trickles bytes.
    val totalMs: Long = 12_000,
    // The order holds the lyrics of every song of a service.
    val maxBytes: Int = 4 * 1024 * 1024,
)

/** Status 0 means that no usable answer came. */
data class Reply(val status: Int, val body: JSONObject? = null, val retryAfterSeconds: Long = 0)

// The server drops the prefix when it serves plain HTTP.
private val COOKIE_NAMES = setOf("__Host-session", "session")

/** The server's API. Every call blocks, never throws and is sent only once. */
class ApiClient(
    baseUrl: String,
    private val store: CookieStore,
    private val limits: ApiLimits = ApiLimits(),
) {
    private val base = baseUrl.trimEnd('/')

    val hasSession: Boolean get() = store.cookie != null

    fun login(name: String, password: String): Reply =
        send("POST", "/v1/session", JSONObject().put("name", name).put("password", password), login = true)

    fun session(): Reply = send("GET", "/v1/session")

    fun logout(): Reply = send("DELETE", "/v1/session")

    fun control(): Reply = send("GET", "/v1/control")

    /** [action] is next, previous, goto or blank. */
    fun change(action: String, body: JSONObject): Reply = send("POST", "/v1/control/$action", body)

    private fun send(method: String, path: String, body: JSONObject? = null, login: Boolean = false): Reply {
        val cookie = if (login) null else store.cookie
        var connection: HttpURLConnection? = null
        var done = false
        try {
            val start = System.nanoTime()
            val c = URL(base + path).openConnection() as HttpURLConnection
            connection = c
            c.requestMethod = method
            c.connectTimeout = limits.connectTimeoutMs
            c.readTimeout = limits.readTimeoutMs
            // A redirect is a login page in front of the server, and must not get the cookie.
            c.instanceFollowRedirects = false
            c.useCaches = false
            c.setRequestProperty("Accept", "application/json")
            cookie?.let { c.setRequestProperty("Cookie", it) }
            if (body != null) {
                val bytes = body.toString().toByteArray()
                c.doOutput = true
                c.setRequestProperty("Content-Type", "application/json")
                // A streamed body cannot be sent again by the platform behind our back.
                c.setFixedLengthStreamingMode(bytes.size)
                c.outputStream.use { it.write(bytes) }
            }
            val status = c.responseCode
            val json = read(c, status, start)
            done = true
            if (status == HttpURLConnection.HTTP_OK && login) {
                // A login that gives no session is no login.
                store.cookie = sessionCookie(c) ?: return Reply(0)
            }
            val ended = status == HttpURLConnection.HTTP_UNAUTHORIZED ||
                (method == "DELETE" && status == HttpURLConnection.HTTP_NO_CONTENT)
            if (ended) forget(cookie)
            return Reply(status, json, c.getHeaderField("Retry-After")?.toLongOrNull() ?: 0)
        } catch (e: IOException) {
            return Reply(0)
        } catch (e: RuntimeException) {
            return Reply(0)
        } finally {
            // Kept open after a whole answer, so that the next tap is quick.
            if (!done) connection?.disconnect()
        }
    }

    // A late answer must not remove the cookie of a newer login.
    @Synchronized
    private fun forget(sent: String?) {
        if (sent != null && store.cookie == sent) store.cookie = null
    }

    private fun sessionCookie(c: HttpURLConnection): String? = c.headerFields.entries
        .filter { "Set-Cookie".equals(it.key, ignoreCase = true) }
        .flatMap { it.value }
        .map { it.substringBefore(';').trim() }
        .firstOrNull { it.substringBefore('=') in COOKIE_NAMES && it.substringAfter('=', "").isNotEmpty() }

    /** Returns the JSON object of the answer, or null if it has none. */
    private fun read(c: HttpURLConnection, status: Int, start: Long): JSONObject? {
        val stream = (if (status < 400) c.inputStream else c.errorStream) ?: return null
        val bytes = stream.use {
            val out = ByteArrayOutputStream()
            val buffer = ByteArray(8192)
            while (true) {
                val n = it.read(buffer)
                if (n < 0) break
                if (out.size() + n > limits.maxBytes) throw IOException("answer too large")
                if (System.nanoTime() - start > limits.totalMs * 1_000_000) throw IOException("too slow")
                out.write(buffer, 0, n)
            }
            out.toString("UTF-8")
        }
        val type = c.contentType?.substringBefore(';')?.trim()
        if (!"application/json".equals(type, ignoreCase = true)) return null
        return try {
            JSONObject(bytes)
        } catch (e: JSONException) {
            null
        } catch (e: StackOverflowError) {
            // Very deep nesting from a bad server.
            null
        }
    }
}

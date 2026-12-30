package com.paulofsantos.idpb.controle

import org.json.JSONObject
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

private val SESSION = "session=" + "x".repeat(8)

class ApiClientTest {
    private val servers = mutableListOf<FakeServer>()
    private val fast = ApiLimits(connectTimeoutMs = 2_000, readTimeoutMs = 2_000, totalMs = 4_000, maxBytes = 1_000)

    @After
    fun tearDown() = servers.forEach { it.close() }

    private fun server(text: String?) = FakeServer { _, _ -> text }.also { servers += it }

    private fun client(server: FakeServer, store: CookieStore = MemoryStore(SESSION), limits: ApiLimits = fast) =
        ApiClient(server.url, store, limits)

    @Test
    fun loginKeepsOnlyTheSessionCookie() {
        for (name in listOf("session", "__Host-session")) {
            val server = server(
                answer(200, """{"name":"lider"}""", headers = "Set-Cookie: other=1\r\nSet-Cookie: $name=xxxx; Path=/; HttpOnly\r\n"),
            )
            val store = MemoryStore("session=old")
            assertEquals(200, client(server, store).login("lider", "x".repeat(8)).status)
            assertEquals("$name=xxxx", store.cookie)
            val request = server.requests.single()
            assertEquals("POST /v1/session HTTP/1.1", request.line)
            assertEquals("application/json", request.headers["content-type"])
            assertNull(request.headers["cookie"])
            assertNull(request.headers["origin"])
            val body = JSONObject(request.body)
            assertEquals(setOf("name", "password"), body.keys().asSequence().toSet())
        }
    }

    @Test
    fun aLoginWithoutACookieFails() {
        val store = MemoryStore()
        assertEquals(0, client(server(answer(200, "{}")), store).login("lider", "x".repeat(8)).status)
        assertNull(store.cookie)
    }

    @Test
    fun wrongAndLimitedLogins() {
        val store = MemoryStore()
        assertEquals(401, client(server(answer(401, "{}")), store).login("lider", "x".repeat(8)).status)
        val limited = client(server(answer(429, "{}", headers = "Retry-After: 90\r\n")), store)
            .login("lider", "x".repeat(8))
        assertEquals(429, limited.status)
        assertEquals(90L, limited.retryAfterSeconds)
        assertNull(store.cookie)
    }

    @Test
    fun theCookieIsSentAndRemovedWhenTheSessionEnds() {
        val server = server(answer(401, "{}"))
        val store = MemoryStore(SESSION)
        assertEquals(401, client(server, store).session().status)
        assertEquals(SESSION, server.requests.single().headers["cookie"])
        assertEquals("GET /v1/session HTTP/1.1", server.requests.single().line)
        assertNull(store.cookie)

        store.cookie = SESSION
        assertEquals(401, client(server, store).change("next", JSONObject().put("version", 1)).status)
        assertNull(store.cookie)
    }

    @Test
    fun logoutRemovesTheCookieOnlyWhenItWorked() {
        val store = MemoryStore(SESSION)
        assertEquals(500, client(server(answer(500, "{}")), store).logout().status)
        assertEquals(SESSION, store.cookie)
        val server = server(answer(204))
        assertEquals(204, client(server, store).logout().status)
        assertEquals("DELETE /v1/session HTTP/1.1", server.requests.single().line)
        assertNull(store.cookie)
    }

    @Test
    fun aConflictCarriesTheirState() {
        val server = server(answer(409, """{"state":{"version":7}}""", "application/json; charset=utf-8"))
        val reply = client(server).change("goto", JSONObject().put("version", 6).put("item", "a").put("slide", 0))
        assertEquals(409, reply.status)
        assertEquals(7, reply.body!!.getJSONObject("state").getInt("version"))
        assertEquals("POST /v1/control/goto HTTP/1.1", server.requests.single().line)
    }

    @Test
    fun otherStatusesComeThrough() {
        assertEquals(422, client(server(answer(422, "{}"))).change("goto", JSONObject()).status)
        val control = client(server(answer(200, """{"a":1}"""))).control()
        assertNotNull(control.body)
    }

    @Test
    fun aRedirectIsNotFollowed() {
        val server = server(answer(302, headers = "Location: /login\r\n", type = "text/html"))
        val store = MemoryStore(SESSION)
        assertEquals(302, client(server, store).control().status)
        assertEquals(1, server.requests.size)
        assertEquals(SESSION, store.cookie)
    }

    @Test
    fun anotherContentTypeHasNoBody() {
        assertNull(client(server(answer(200, "{}", "text/html"))).control().body)
    }

    @Test
    fun anOversizedAnswerIsNoAnswer() {
        val server = server(answer(200, """{"a":"${"x".repeat(2_000)}"}"""))
        assertEquals(0, client(server).control().status)
    }

    @Test
    fun aSilentServerTimesOut() {
        val server = FakeServer { _, socket ->
            while (socket.getInputStream().read() >= 0) Unit
            null
        }.also { servers += it }
        val start = System.nanoTime()
        val reply = client(server, limits = fast.copy(readTimeoutMs = 200)).change("next", JSONObject())
        assertEquals(0, reply.status)
        assertTrue(System.nanoTime() - start < 2_000_000_000)
        assertEquals(1, server.requests.size)
    }

    @Test
    fun aChangeWithoutAnAnswerIsNotSentAgain() {
        val server = server(null)
        assertEquals(0, client(server).change("next", JSONObject().put("version", 1)).status)
        Thread.sleep(200)
        assertEquals(1, server.requests.size)
    }

    @Test
    fun noServerIsNoAnswer() {
        val server = server(null)
        server.close()
        val store = MemoryStore(SESSION)
        assertEquals(0, client(server, store).control().status)
        assertFalse(store.cookie == null)
    }
}

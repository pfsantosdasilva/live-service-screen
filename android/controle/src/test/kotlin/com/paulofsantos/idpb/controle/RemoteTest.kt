package com.paulofsantos.idpb.controle

import com.paulofsantos.idpb.core.SlideState
import java.util.concurrent.Executor
import org.json.JSONObject
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

private val ORDER = Order(
    "s1",
    listOf(
        Item("a", "First", listOf(Slide("a0", ""), Slide("a1", "ref"))),
        Item("b", "Second", listOf(Slide("b0", ""))),
    ),
)

private const val ORDER_JSON =
    """{"service":"s1","items":[{"id":"a","title":"First","slides":[{"text":"a0","label":""},{"text":"a1","label":""}]}]}"""

private fun state(item: String = "a", slide: Int = 0, version: Long = 5, service: String = "s1", blank: Boolean = false) =
    SlideState(service, item, slide, "text", "", blank, version)

private fun control(version: Long = 5, order: String = ORDER_JSON) =
    answer(200, """{"state":${state(version = version).toJson()},"order":$order}""")

private fun changed(status: Int, version: Long) = answer(status, """{"state":${state(slide = 1, version = version).toJson()}}""")

class RemoteTest {
    private var server: FakeServer? = null

    // Requests wait here until the test lets them run.
    private val queue = ArrayDeque<Runnable>()
    private var onChange = answer(200, "{}")
    private var onControl = control()

    @After
    fun tearDown() {
        server?.close()
    }

    private fun run() {
        while (queue.isNotEmpty()) queue.removeFirst().run()
    }

    private fun remote(store: CookieStore = MemoryStore("session=xxxx")): Remote {
        val fake = FakeServer { request, _ -> if (request.line.startsWith("GET ")) onControl else onChange }
        server = fake
        return Remote(ApiClient(fake.url, store), { queue.addLast(it) }, Executor { it.run() })
    }

    private fun loaded(store: CookieStore = MemoryStore("session=xxxx")) = remote(store).also {
        it.loadOrder()
        run()
    }

    private fun changes() = server!!.requests.filter { it.line.startsWith("POST /v1/control/") }

    private fun gets() = server!!.requests.count { it.line.startsWith("GET /v1/control ") }

    @Test
    fun neighboursFollowTheServersRule() {
        assertEquals(Neighbours(0, 1, -1, true), neighbours(ORDER, state("a", 0)))
        assertEquals(Neighbours(2, 3, 1, true), neighbours(ORDER, state("b", 0)))
        // The item lost slides.
        assertEquals(Neighbours(-1, 2, 1, true), neighbours(ORDER, state("a", 9)))
        assertEquals(Neighbours(-1, 0, 2, false), neighbours(ORDER, state("z", 0)))
        assertEquals(Neighbours(-1, 0, 2, false), neighbours(ORDER, state("a", 0, service = "other")))
        assertEquals(Neighbours(-1, 0, -1, false), neighbours(null, state()))
    }

    @Test
    fun screenOfASlide() {
        val screen = Screen.of(state("a", 1), ORDER, busy = false)
        assertEquals(Title.At("First", 2, 3), screen.title)
        assertEquals(Preview.Coming(Slide("b0", "")), screen.preview)
        assertEquals("a" to 1, screen.marked)
        assertTrue(screen.canNext && screen.canPrevious && screen.canBlank)
        assertFalse(screen.blanked)
    }

    @Test
    fun screenAtTheEndsAndWhenBusy() {
        val last = Screen.of(state("b", 0, blank = true), ORDER, busy = false)
        assertEquals(Preview.End, last.preview)
        assertFalse(last.canNext)
        assertTrue(last.blanked)
        val busy = Screen.of(state(), ORDER, busy = true)
        assertFalse(busy.canNext || busy.canPrevious || busy.canBlank || busy.canPick)
    }

    @Test
    fun emptyScreens() {
        val nothing = SlideState()
        val none = Screen.of(nothing, Order("", emptyList()), busy = false)
        assertEquals(Empty.NO_SERVICE, none.empty)
        assertEquals(Preview.Nothing, none.preview)
        assertNull(none.current)
        assertEquals(Title.Idle, none.title)
        assertEquals(Empty.NO_SONGS, Screen.of(nothing, Order("s1", emptyList()), busy = false).empty)
        assertEquals(Preview.Loading, Screen.of(null, null, busy = false).preview)
        assertEquals(Title.Outside, Screen.of(state("z"), ORDER, busy = false).title)
    }

    @Test
    fun olderStatesAreIgnored() {
        val remote = loaded()
        remote.onState(state(slide = 1, version = 6))
        remote.onState(state(slide = 0, version = 4))
        assertEquals(6L, remote.version)
    }

    @Test
    fun aDoubleTapSendsOneChange() {
        val remote = loaded()
        onChange = changed(200, 6)
        remote.next()
        remote.next()
        remote.previous()
        assertFalse(remote.screen().canNext)
        run()
        assertEquals(1, changes().size)
        assertEquals(5, JSONObject(changes()[0].body).getInt("version"))
        assertEquals(6L, remote.version)
        assertNull(remote.message)
    }

    @Test
    fun theBodiesSent() {
        val remote = loaded()
        remote.toggleBlank()
        run()
        remote.goTo("a", 1)
        run()
        val (blank, goTo) = changes().map { JSONObject(it.body) }
        assertEquals(true, blank.getBoolean("blank"))
        assertEquals(2, blank.length())
        assertEquals("a", goTo.getString("item"))
        assertEquals(1, goTo.getInt("slide"))
        assertEquals(3, goTo.length())
    }

    @Test
    fun aConflictAdoptsTheirStateEvenWhenLower() {
        for (theirs in listOf(9L, 2L)) {
            val remote = loaded()
            onChange = changed(409, theirs)
            remote.next()
            run()
            assertEquals(theirs, remote.version)
            assertEquals(Notice.CONFLICT, remote.message!!.notice)
            server!!.close()
        }
    }

    @Test
    fun aLateConflictDoesNotUndoSomethingNewer() {
        val remote = loaded()
        onChange = changed(409, 6)
        remote.next()
        remote.onState(state(version = 8))
        run()
        assertEquals(8L, remote.version)
    }

    @Test
    fun anUnknownSlideReloadsTheOrder() {
        val remote = loaded()
        onChange = answer(422, "{}")
        remote.goTo("a", 1)
        run()
        assertEquals(Notice.ORDER_CHANGED, remote.message!!.notice)
        assertEquals(2, gets())
    }

    @Test
    fun anExpiredSessionGoesBackToTheLogin() {
        val store = MemoryStore("session=xxxx")
        val remote = loaded(store)
        onChange = answer(401, "{}")
        remote.next()
        run()
        assertFalse(remote.loggedIn)
        assertEquals(LoginMessage.Ended, remote.loginMessage)
        assertNull(store.cookie)
    }

    @Test
    fun noAnswerKeepsTheScreen() {
        val remote = loaded()
        onChange = answer(503, "{}")
        remote.next()
        run()
        assertEquals(Notice.OFFLINE, remote.message!!.notice)
        assertEquals(5L, remote.version)
        assertTrue(remote.screen().canNext)
        remote.clearMessage(remote.message!!.id)
        assertNull(remote.message)
    }

    @Test
    fun aQuietLoadWaitsForTheFinger() {
        val remote = loaded()
        val before = remote.order
        onControl = control(order = """{"service":"s1","items":[]}""")
        remote.touching = true
        remote.loadOrder(quiet = true)
        run()
        assertEquals(before, remote.order)
        remote.touching = false
        remote.loadOrder(quiet = true)
        run()
        assertTrue(remote.order!!.items.isEmpty())
    }

    @Test
    fun anUnknownItemLoadsTheOrderOnce() {
        val remote = loaded()
        remote.onState(state("new", version = 6))
        run()
        remote.onState(state("new", version = 7))
        run()
        assertEquals(2, gets())
    }

    @Test
    fun aReconnectReloadsTheOrder() {
        val remote = loaded()
        remote.onConnection(false)
        assertFalse(remote.connected)
        remote.onConnection(true)
        run()
        assertEquals(2, gets())
    }

    @Test
    fun loginMessagesAndLogout() {
        val store = MemoryStore()
        val remote = remote(store)
        assertFalse(remote.loggedIn)
        onChange = answer(429, "{}", headers = "Retry-After: 61\r\n")
        remote.login("lider", "x".repeat(8))
        remote.login("lider", "x".repeat(8))
        run()
        assertEquals(1, server!!.requests.size)
        assertEquals(LoginMessage.Limited(2), remote.loginMessage)

        onChange = answer(401, "{}")
        remote.login("lider", "x".repeat(8))
        run()
        assertEquals(LoginMessage.WrongCredentials, remote.loginMessage)

        onChange = answer(200, "{}", headers = "Set-Cookie: session=xxxx\r\n")
        remote.login("lider", "x".repeat(8))
        run()
        assertTrue(remote.loggedIn)
        assertEquals(5L, remote.version)

        onChange = answer(204)
        remote.logout()
        run()
        assertFalse(remote.loggedIn)
        assertNull(remote.loginMessage)
        assertNull(store.cookie)
    }

    @Test
    fun answersOfAnEndedSessionAreDropped() {
        val remote = loaded()
        onChange = answer(204)
        remote.loadOrder()
        remote.logout()
        // The logout answers first.
        queue.removeLast().run()
        run()
        assertFalse(remote.loggedIn)
        assertNull(remote.order)
    }
}

package com.paulofsantos.idpb.controle

import com.paulofsantos.idpb.core.SlideState
import java.util.concurrent.Executor
import org.json.JSONObject

enum class Notice { OFFLINE, CONFLICT, ORDER_CHANGED }

data class Message(val id: Int, val notice: Notice)

sealed interface LoginMessage {
    data object Entering : LoginMessage
    data object WrongCredentials : LoginMessage
    data class Limited(val minutes: Int) : LoginMessage
    data object Busy : LoginMessage
    data object Offline : LoginMessage
    data object Failed : LoginMessage
    data object Ended : LoginMessage
}

// What belongs to one login. A new one drops the late answers of the old.
private class Board {
    var state: SlideState? = null
    var order: Order? = null
    var busy = false
    var loading = false
    var leaving = false

    // The unknown item the order was last loaded for.
    var askedFor = ""

    fun adopt(newer: SlideState) {
        if (newer.version >= (state?.version ?: -1)) state = newer
    }
}

/**
 * The logic of the app, behaving like assets/controle.js. All methods are
 * called on the [main] thread; requests run on [io].
 */
class Remote(private val api: ApiClient, private val io: Executor, private val main: Executor) {
    var onChange: () -> Unit = {}

    /** A finger is down, so the list must not be rebuilt under it. */
    var touching = false

    var loggedIn = api.hasSession
        private set
    var loggingIn = false
        private set
    var loginMessage: LoginMessage? = null
        private set
    var message: Message? = null
        private set
    var connected = true
        private set

    private var board = Board()
    private var messages = 0

    val order: Order? get() = board.order
    val version: Long get() = board.state?.version ?: -1
    val leaving: Boolean get() = board.leaving

    fun screen(): Screen = Screen.of(board.state, board.order, board.busy)

    private fun <T> call(request: () -> T, then: (T) -> Unit) = io.execute {
        val result = request()
        main.execute { then(result) }
    }

    fun login(name: String, password: String) {
        if (loggingIn || loggedIn) return
        loggingIn = true
        loginMessage = LoginMessage.Entering
        onChange()
        call({ api.login(name, password) }) { reply ->
            loggingIn = false
            if (reply.status == 200) {
                board = Board()
                loggedIn = true
                loginMessage = null
                message = null
                onChange()
                loadOrder()
            } else {
                loginMessage = when (reply.status) {
                    401 -> LoginMessage.WrongCredentials
                    429 -> LoginMessage.Limited(maxOf(1, (reply.retryAfterSeconds + 59) / 60).toInt())
                    503 -> LoginMessage.Busy
                    0 -> LoginMessage.Offline
                    else -> LoginMessage.Failed
                }
                onChange()
            }
        }
    }

    fun logout() {
        val at = board
        if (!loggedIn || at.leaving) return
        at.leaving = true
        onChange()
        call({ api.logout() }) { reply ->
            if (at !== board) return@call
            at.leaving = false
            if (reply.status == 204 || reply.status == 401) {
                end(null)
            } else {
                say(Notice.OFFLINE)
                onChange()
            }
        }
    }

    private fun end(why: LoginMessage?) {
        board = Board()
        loggedIn = false
        loginMessage = why
        message = null
        onChange()
    }

    /** A [quiet] load was not asked for: it says nothing when it fails. */
    fun loadOrder(quiet: Boolean = false) {
        val at = board
        if (!loggedIn || at.loading) return
        at.loading = true
        call({
            val reply = api.control()
            val data = reply.body.takeIf { reply.status == 200 }
            val state = data?.optJSONObject("state")?.let { SlideState.parse(it.toString()) }
            val order = data?.optJSONObject("order")?.let(Order::from)
            Triple(reply.status, state, order)
        }) { (status, state, order) ->
            if (at !== board) return@call
            at.loading = false
            if (status == 401) {
                end(LoginMessage.Ended)
                return@call
            }
            if (state != null && order != null) {
                if (!(quiet && (touching || at.busy))) at.order = order
                at.adopt(state)
            } else if (!quiet) {
                say(Notice.OFFLINE)
            }
            onChange()
            loadUnknown()
        }
    }

    // Once for each unknown item, so that one that stays unknown does not loop.
    private fun loadUnknown() {
        val state = board.state ?: return
        val order = board.order ?: return
        val key = "${state.service}/${state.item}"
        if (state.item.isEmpty() || board.askedFor == key || board.loading) return
        if (neighbours(order, state).known) return
        board.askedFor = key
        loadOrder()
    }

    fun onState(state: SlideState) {
        if (!loggedIn) return
        board.adopt(state)
        onChange()
        loadUnknown()
    }

    fun onConnection(now: Boolean) {
        if (now == connected) return
        connected = now
        onChange()
        if (now) refresh()
    }

    fun refresh() = loadOrder(quiet = board.order != null)

    fun next() = change("next", JSONObject())

    fun previous() = change("previous", JSONObject())

    fun toggleBlank() {
        val state = board.state ?: return
        change("blank", JSONObject().put("blank", !state.blank))
    }

    fun goTo(item: String, slide: Int) = change("goto", JSONObject().put("item", item).put("slide", slide))

    // One change at a time, and never sent again by itself.
    private fun change(action: String, body: JSONObject) {
        val at = board
        val sent = at.state?.version ?: return
        if (!loggedIn || at.busy) return
        at.busy = true
        message = null
        onChange()
        call({ api.change(action, body.put("version", sent)) }) { reply ->
            at.busy = false
            if (at !== board) return@call
            val theirs = reply.body?.optJSONObject("state")?.let { SlideState.parse(it.toString()) }
            when {
                reply.status == 401 -> end(LoginMessage.Ended)
                reply.status == 200 && theirs != null -> at.adopt(theirs)
                reply.status == 409 && theirs != null -> {
                    // A restarted server may hold a lower version than this phone. Take it
                    // unless something newer arrived meanwhile, or every change would fail.
                    if (at.state?.version == sent) at.state = theirs else at.adopt(theirs)
                    say(Notice.CONFLICT)
                }
                reply.status == 422 -> {
                    say(Notice.ORDER_CHANGED)
                    loadOrder()
                }
                else -> say(Notice.OFFLINE)
            }
            onChange()
        }
    }

    private fun say(notice: Notice) {
        message = Message(++messages, notice)
    }

    fun clearMessage(id: Int) {
        if (message?.id != id) return
        message = null
        onChange()
    }
}

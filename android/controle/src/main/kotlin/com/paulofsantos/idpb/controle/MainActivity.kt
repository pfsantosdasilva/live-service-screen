package com.paulofsantos.idpb.controle

import android.app.Activity
import android.app.AlertDialog
import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.text.InputType
import android.view.MotionEvent
import android.view.View
import android.view.WindowInsets
import android.view.WindowManager
import android.view.inputmethod.EditorInfo
import android.view.inputmethod.InputMethodManager
import android.widget.Button
import android.widget.EditText
import android.widget.LinearLayout
import android.widget.RadioButton
import android.widget.TextView
import com.paulofsantos.idpb.core.NetworkWatcher
import com.paulofsantos.idpb.core.SlideState
import com.paulofsantos.idpb.core.StreamClient
import com.paulofsantos.idpb.core.StreamListener
import java.util.concurrent.Executor
import java.util.concurrent.Executors

private const val REFRESH_MS = 15_000L
private const val RETRY_MS = 3_000L
private const val MESSAGE_MS = 6_000L

private class PreferencesStore(context: Context) : CookieStore {
    private val preferences = context.getSharedPreferences("session", Context.MODE_PRIVATE)

    override var cookie: String?
        get() = preferences.getString("cookie", null)
        set(value) = preferences.edit().putString("cookie", value).apply()
}

/** Moves the slides on the church screens. */
class MainActivity : Activity() {
    private val handler = Handler(Looper.getMainLooper())
    private lateinit var remote: Remote
    private lateinit var network: NetworkWatcher
    private var stream: StreamClient? = null
    private var started = false
    private var dialog: AlertDialog? = null
    private var shownOrder: Order? = null
    private var shownMessage = 0
    private val slideButtons = mutableListOf<Pair<Pair<String, Int>, Button>>()

    private lateinit var login: View
    private lateinit var control: View
    private lateinit var password: EditText
    private lateinit var reveal: Button

    private val tick = object : Runnable {
        override fun run() {
            remote.refresh()
            handler.postDelayed(this, if (remote.order == null) RETRY_MS else REFRESH_MS)
        }
    }

    private val forget = Runnable { remote.clearMessage(shownMessage) }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        setContentView(R.layout.activity_main)
        keepClearOfSystemBars(findViewById(R.id.root))
        login = findViewById(R.id.login)
        control = findViewById(R.id.control)
        password = findViewById(R.id.password)
        reveal = findViewById(R.id.reveal)

        // Kept over a rotation, so that a change under way is not forgotten.
        remote = lastNonConfigurationInstance as? Remote ?: newRemote()
        remote.touching = false

        findViewById<Button>(R.id.login_button).setOnClickListener { submit() }
        password.setOnEditorActionListener { _, action, _ ->
            (action == EditorInfo.IME_ACTION_DONE).also { if (it) submit() }
        }
        reveal.setOnClickListener { showPassword(!reveal.isSelected) }
        findViewById<View>(R.id.logout).setOnClickListener { confirmLogout() }
        findViewById<View>(R.id.next).setOnClickListener { remote.next() }
        findViewById<View>(R.id.previous).setOnClickListener { remote.previous() }
        findViewById<View>(R.id.blank).setOnClickListener { remote.toggleBlank() }
        findViewById<View>(R.id.open_browser).setOnClickListener { openBrowser() }
        findViewById<TextView>(R.id.empty_hint).text = getString(R.string.empty_hint, cultosUrl())

        network = NetworkWatcher(this) {
            runOnUiThread {
                stream?.reconnect()
                remote.refresh()
            }
        }
    }

    private fun newRemote(): Remote {
        val main = Handler(Looper.getMainLooper())
        return Remote(
            ApiClient(BuildConfig.SERVER_URL, PreferencesStore(applicationContext)),
            Executors.newCachedThreadPool(),
            Executor { main.post(it) },
        )
    }

    @Deprecated("Deprecated in Java")
    override fun onRetainNonConfigurationInstance(): Any = remote

    override fun onStart() {
        super.onStart()
        started = true
        remote.onChange = ::render
        network.start()
        // Also starts the stream when logged in.
        render()
    }

    override fun onStop() {
        started = false
        network.stop()
        unfollow()
        super.onStop()
    }

    override fun onDestroy() {
        remote.onChange = {}
        dialog?.dismiss()
        super.onDestroy()
    }

    override fun dispatchTouchEvent(event: MotionEvent): Boolean {
        when (event.actionMasked) {
            MotionEvent.ACTION_DOWN -> remote.touching = true
            MotionEvent.ACTION_UP, MotionEvent.ACTION_CANCEL -> remote.touching = false
        }
        return super.dispatchTouchEvent(event)
    }

    private fun follow() {
        if (stream != null) return
        val listener = object : StreamListener {
            // Answers of a stream already stopped are dropped.
            var own: StreamClient? = null

            override fun onState(state: SlideState) = runOnUiThread {
                if (stream === own) remote.onState(state)
            }

            override fun onConnection(connected: Boolean) = runOnUiThread {
                if (stream === own) remote.onConnection(connected)
            }
        }
        val client = StreamClient(BuildConfig.SERVER_URL, listener, initialVersion = remote.version)
        listener.own = client
        stream = client
        client.start()
        handler.post(tick)
    }

    private fun unfollow() {
        handler.removeCallbacks(tick)
        stream?.stop()
        stream = null
    }

    private fun submit() {
        if (remote.loggingIn || password.text.isEmpty()) return
        val name = if (findViewById<RadioButton>(R.id.reserve).isChecked) "reserva" else "lider"
        val typed = password.text.toString()
        password.text.clear()
        showPassword(false)
        getSystemService(InputMethodManager::class.java).hideSoftInputFromWindow(password.windowToken, 0)
        remote.login(name, typed)
    }

    private fun showPassword(visible: Boolean) {
        val variation =
            if (visible) InputType.TYPE_TEXT_VARIATION_VISIBLE_PASSWORD else InputType.TYPE_TEXT_VARIATION_PASSWORD
        password.inputType = InputType.TYPE_CLASS_TEXT or variation
        password.setSelection(password.text.length)
        reveal.isSelected = visible
        reveal.setText(if (visible) R.string.hide_password else R.string.show_password)
    }

    private fun confirmLogout() {
        dialog = AlertDialog.Builder(this)
            .setMessage(R.string.logout_question)
            .setPositiveButton(R.string.logout) { _, _ -> remote.logout() }
            .setNegativeButton(R.string.cancel, null)
            .show()
    }

    private fun cultosUrl() = BuildConfig.SERVER_URL + "/cultos"

    private fun openBrowser() {
        try {
            startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(cultosUrl())))
        } catch (e: ActivityNotFoundException) {
            // No browser: the address is written above the button.
        }
    }

    private fun render() {
        val loggedIn = remote.loggedIn
        login.visibility = if (loggedIn) View.GONE else View.VISIBLE
        control.visibility = if (loggedIn) View.VISIBLE else View.GONE
        if (!loggedIn) {
            unfollow()
            dialog?.dismiss()
            renderLogin()
            return
        }
        if (started) follow()
        renderControl()
    }

    private fun renderLogin() {
        findViewById<View>(R.id.login_button).isEnabled = !remote.loggingIn
        reveal.isEnabled = !remote.loggingIn
        val text = when (val m = remote.loginMessage) {
            null -> ""
            LoginMessage.Entering -> getString(R.string.entering)
            LoginMessage.WrongCredentials -> getString(R.string.wrong_login)
            is LoginMessage.Limited -> resources.getQuantityString(R.plurals.too_many_attempts, m.minutes, m.minutes)
            LoginMessage.Busy -> getString(R.string.server_busy)
            LoginMessage.Offline -> getString(R.string.offline)
            LoginMessage.Failed -> getString(R.string.login_failed)
            LoginMessage.Ended -> getString(R.string.session_ended)
        }
        setText(R.id.login_message, text)
    }

    private fun renderControl() {
        val screen = remote.screen()
        setText(
            R.id.title,
            when (val title = screen.title) {
                Title.Idle -> getString(R.string.title_idle)
                Title.Outside -> getString(R.string.title_outside)
                is Title.At -> getString(R.string.title_at, title.song, title.number, title.total)
            },
        )
        findViewById<View>(R.id.logout).isEnabled = !remote.leaving
        findViewById<View>(R.id.notice).visibility = if (remote.connected) View.GONE else View.VISIBLE
        findViewById<View>(R.id.blank_mark).visibility = if (screen.blanked) View.VISIBLE else View.GONE
        setOptional(R.id.current_text, screen.current?.text ?: getString(R.string.nothing_yet))
        setOptional(R.id.current_label, screen.current?.label.orEmpty())

        val preview = screen.preview
        setOptional(
            R.id.next_text,
            when (preview) {
                Preview.Loading -> getString(R.string.loading)
                Preview.Nothing -> getString(R.string.no_next)
                Preview.End -> getString(R.string.end_of_order)
                is Preview.Coming -> preview.slide.text
            },
        )
        setOptional(R.id.next_label, (preview as? Preview.Coming)?.slide?.label.orEmpty())

        findViewById<View>(R.id.empty).visibility = if (screen.empty == null) View.GONE else View.VISIBLE
        screen.empty?.let {
            setText(R.id.empty_text, getString(if (it == Empty.NO_SERVICE) R.string.no_service else R.string.no_songs))
        }

        findViewById<View>(R.id.next).isEnabled = screen.canNext
        findViewById<View>(R.id.previous).isEnabled = screen.canPrevious
        findViewById<Button>(R.id.blank).apply {
            isEnabled = screen.canBlank
            setText(if (screen.blanked) R.string.show_screen else R.string.blank_screen)
        }

        if (remote.order != shownOrder) buildList(remote.order)
        for ((place, button) in slideButtons) {
            button.isEnabled = screen.canPick
            button.isSelected = place == screen.marked
        }
        renderMessage()
    }

    private fun renderMessage() {
        val message = remote.message
        setText(
            R.id.message,
            when (message?.notice) {
                null -> ""
                Notice.OFFLINE -> getString(R.string.offline)
                Notice.CONFLICT -> getString(R.string.conflict)
                Notice.ORDER_CHANGED -> getString(R.string.order_changed)
            },
        )
        findViewById<View>(R.id.message).visibility = if (message == null) View.GONE else View.VISIBLE
        if (message != null && message.id != shownMessage) {
            shownMessage = message.id
            handler.removeCallbacks(forget)
            handler.postDelayed(forget, MESSAGE_MS)
        }
    }

    private fun buildList(order: Order?) {
        shownOrder = order
        slideButtons.clear()
        val list = findViewById<LinearLayout>(R.id.order)
        list.removeAllViews()
        for (item in order?.items.orEmpty()) {
            val heading = layoutInflater.inflate(R.layout.item_heading, list, false) as TextView
            heading.text = item.title
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) heading.isAccessibilityHeading = true
            list.addView(heading)
            item.slides.forEachIndexed { index, slide ->
                val button = layoutInflater.inflate(R.layout.item_slide, list, false) as Button
                button.text = if (slide.label.isEmpty()) slide.text else slide.label + "\n" + slide.text
                button.setOnClickListener { remote.goTo(item.id, index) }
                list.addView(button)
                slideButtons += (item.id to index) to button
            }
        }
    }

    // Unchanged text is left alone, so that it is not read aloud again.
    private fun setText(id: Int, text: String) {
        val view = findViewById<TextView>(id)
        if (view.text.toString() != text) view.text = text
    }

    private fun setOptional(id: Int, text: String) {
        setText(id, text)
        findViewById<View>(id).visibility = if (text.isEmpty()) View.GONE else View.VISIBLE
    }

    // Android 15 draws apps behind the system bars and the keyboard.
    private fun keepClearOfSystemBars(root: View) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.R) return
        root.setOnApplyWindowInsetsListener { view, insets ->
            val bars = insets.getInsets(
                WindowInsets.Type.systemBars() or WindowInsets.Type.displayCutout() or WindowInsets.Type.ime(),
            )
            view.setPadding(bars.left, bars.top, bars.right, bars.bottom)
            WindowInsets.CONSUMED
        }
    }
}

package com.paulofsantos.idpb.culto

import android.app.Activity
import android.os.Build
import android.os.Bundle
import android.view.View
import android.view.WindowInsets
import android.view.WindowManager
import android.widget.ScrollView
import android.widget.TextView
import com.paulofsantos.idpb.core.NetworkWatcher
import com.paulofsantos.idpb.core.SlideState
import com.paulofsantos.idpb.core.StreamClient
import com.paulofsantos.idpb.core.StreamListener

/** Shows the slide that is on the church screens. */
class MainActivity : Activity(), StreamListener {
    private lateinit var label: TextView
    private lateinit var slide: TextView
    private lateinit var waiting: TextView
    private lateinit var notice: TextView
    private lateinit var client: StreamClient
    private lateinit var network: NetworkWatcher
    private var state: SlideState? = null
    private var started = false

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        setContentView(R.layout.activity_main)
        keepClearOfSystemBars(findViewById(R.id.root))
        label = findViewById(R.id.label)
        slide = findViewById(R.id.slide)
        waiting = findViewById(R.id.waiting)
        notice = findViewById(R.id.notice)

        savedInstanceState?.getString(SAVED_STATE)?.let(SlideState::parse)?.let(::show)
        // Set after restoring, so that a rotation is not read aloud again.
        label.accessibilityLiveRegion = View.ACCESSIBILITY_LIVE_REGION_POLITE
        slide.accessibilityLiveRegion = View.ACCESSIBILITY_LIVE_REGION_POLITE

        client = StreamClient(BuildConfig.SERVER_URL, this, initialVersion = state?.version ?: -1)
        network = NetworkWatcher(this, client::reconnect)
    }

    override fun onStart() {
        super.onStart()
        started = true
        client.start()
        network.start()
    }

    override fun onStop() {
        started = false
        network.stop()
        client.stop()
        super.onStop()
    }

    override fun onSaveInstanceState(outState: Bundle) {
        super.onSaveInstanceState(outState)
        state?.let { outState.putString(SAVED_STATE, it.toJson()) }
    }

    override fun onState(state: SlideState) = runOnUiThread {
        if (started) show(state)
    }

    override fun onConnection(connected: Boolean) = runOnUiThread {
        val visibility = if (connected) View.GONE else View.VISIBLE
        if (started && notice.visibility != visibility) notice.visibility = visibility
    }

    private fun show(next: SlideState) {
        state = next
        // Unchanged text is left alone, so that it is not read aloud again.
        val changed = setText(label, if (next.shown) next.label else "") or
            setText(slide, if (next.shown) next.text else "")
        // Version 0 means that nothing was shown yet.
        waiting.visibility = if (next.version == 0L) View.VISIBLE else View.GONE
        if (changed) (slide.parent.parent as ScrollView).scrollTo(0, 0)
    }

    private fun setText(view: TextView, text: String): Boolean {
        view.visibility = if (text.isEmpty()) View.GONE else View.VISIBLE
        if (view.text.toString() == text) return false
        view.text = text
        return true
    }

    // Android 15 draws apps behind the system bars.
    private fun keepClearOfSystemBars(root: View) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.R) return
        root.setOnApplyWindowInsetsListener { view, insets ->
            val bars = insets.getInsets(WindowInsets.Type.systemBars() or WindowInsets.Type.displayCutout())
            view.setPadding(bars.left, bars.top, bars.right, bars.bottom)
            WindowInsets.CONSUMED
        }
    }

    private companion object {
        const val SAVED_STATE = "state"
    }
}

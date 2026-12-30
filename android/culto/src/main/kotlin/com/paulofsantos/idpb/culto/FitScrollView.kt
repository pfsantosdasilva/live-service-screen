package com.paulofsantos.idpb.culto

import android.content.Context
import android.util.AttributeSet
import android.util.TypedValue
import android.widget.ScrollView
import android.widget.TextView

private const val MIN_SP = 22
private const val MAX_SP = 56

// Below this size, long lines are wrapped instead of kept whole.
private const val SMALLEST_WHOLE_SP = 26

/**
 * Gives the slide the largest text size that fits without scrolling. A slide
 * too long even at the smallest size scrolls. Autosizing TextViews cannot do
 * this, as they need a fixed height.
 */
class FitScrollView(context: Context, attrs: AttributeSet?) : ScrollView(context, attrs) {
    override fun onMeasure(widthMeasureSpec: Int, heightMeasureSpec: Int) {
        val slide = findViewById<TextView>(R.id.slide)
        val content = getChildAt(0)
        val available = MeasureSpec.getSize(heightMeasureSpec) - paddingTop - paddingBottom
        if (slide != null && slide.visibility != GONE && available > 0) {
            val width = MeasureSpec.getSize(widthMeasureSpec) - paddingLeft - paddingRight
            fun fits(sp: Int, whole: Boolean): Boolean {
                slide.setTextSize(TypedValue.COMPLEX_UNIT_SP, sp.toFloat())
                content.measure(
                    MeasureSpec.makeMeasureSpec(width, MeasureSpec.EXACTLY),
                    MeasureSpec.makeMeasureSpec(0, MeasureSpec.UNSPECIFIED),
                )
                return content.measuredHeight <= available &&
                    (!whole || slide.lineCount <= slide.text.count { it == '\n' } + 1)
            }
            // The author's lines are kept whole unless that makes the letters too small.
            val size = largest(SMALLEST_WHOLE_SP) { fits(it, whole = true) }
                ?: largest(MIN_SP) { fits(it, whole = false) }
                ?: MIN_SP
            slide.setTextSize(TypedValue.COMPLEX_UNIT_SP, size.toFloat())
        }
        super.onMeasure(widthMeasureSpec, heightMeasureSpec)
    }

    /** Returns the largest size from [smallest] to MAX_SP that fits, or null. */
    private inline fun largest(smallest: Int, fits: (Int) -> Boolean): Int? {
        var best: Int? = null
        var low = smallest
        var high = MAX_SP
        while (low <= high) {
            val middle = (low + high) / 2
            if (fits(middle)) {
                best = middle
                low = middle + 1
            } else {
                high = middle - 1
            }
        }
        return best
    }
}

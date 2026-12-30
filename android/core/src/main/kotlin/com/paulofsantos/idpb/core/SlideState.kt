package com.paulofsantos.idpb.core

import org.json.JSONException
import org.json.JSONObject

/** What the screens show, as sent by GET /v1/live/stream. */
data class SlideState(
    val service: String = "",
    val item: String = "",
    val slide: Int = 0,
    val text: String = "",
    val label: String = "",
    val blank: Boolean = true,
    val version: Long = 0,
) {
    /** True when there is something to read on the screen. */
    val shown: Boolean get() = !blank && (text.isNotEmpty() || label.isNotEmpty())

    fun toJson(): String = JSONObject()
        .put("service", service)
        .put("item", item)
        .put("slide", slide)
        .put("text", text)
        .put("label", label)
        .put("blank", blank)
        .put("version", version)
        .toString()

    companion object {
        /** Returns null if the data is not a state. */
        fun parse(json: String): SlideState? = try {
            val o = JSONObject(json)
            SlideState(
                service = o.optString("service"),
                item = o.optString("item"),
                slide = o.optInt("slide"),
                text = o.optString("text"),
                label = o.optString("label"),
                blank = o.optBoolean("blank"),
                version = o.getLong("version"),
            )
        } catch (e: JSONException) {
            null
        } catch (e: StackOverflowError) {
            // Very deep nesting from a bad server.
            null
        }
    }
}

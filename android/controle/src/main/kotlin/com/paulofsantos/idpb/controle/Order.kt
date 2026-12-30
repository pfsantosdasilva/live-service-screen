package com.paulofsantos.idpb.controle

import com.paulofsantos.idpb.core.SlideState
import org.json.JSONObject

data class Slide(val text: String, val label: String)

data class Item(val id: String, val title: String, val slides: List<Slide>)

data class Order(val service: String, val items: List<Item>) {
    /** Every slide in sequence. */
    fun flatten(): List<Place> = items.flatMap { item ->
        item.slides.mapIndexed { index, slide -> Place(item.id, item.title, index, slide) }
    }

    companion object {
        fun from(o: JSONObject): Order {
            val items = o.optJSONArray("items")
            return Order(
                o.optString("service"),
                List(items?.length() ?: 0) { i ->
                    val item = items!!.optJSONObject(i) ?: JSONObject()
                    val slides = item.optJSONArray("slides")
                    Item(
                        item.optString("id"),
                        item.optString("title"),
                        List(slides?.length() ?: 0) { j ->
                            val slide = slides!!.optJSONObject(j) ?: JSONObject()
                            Slide(slide.optString("text"), slide.optString("label"))
                        },
                    )
                },
            )
        }
    }
}

data class Place(val item: String, val title: String, val index: Int, val slide: Slide)

/**
 * Positions in the flattened order: of the slide on the screens, and of the
 * ones that next and previous would show. They may lie outside the list.
 */
data class Neighbours(val at: Int, val forward: Int, val back: Int, val known: Boolean)

// The same rule as the server's: an item and slide count only within the same
// service; from anywhere else, forward enters at the start and back at the end.
fun neighbours(order: Order?, state: SlideState): Neighbours {
    val all = order?.flatten().orEmpty()
    var first = 0
    var count = 0
    if (order != null && order.service == state.service) {
        all.forEachIndexed { i, place ->
            if (place.item == state.item) {
                if (count == 0) first = i
                count++
            }
        }
    }
    return Neighbours(
        at = if (count > 0 && state.slide < count) first + state.slide else -1,
        forward = if (count > 0) first + minOf(state.slide, count - 1) + 1 else 0,
        back = if (count > 0) first + minOf(state.slide, count) - 1 else all.size - 1,
        known = count > 0,
    )
}

package com.paulofsantos.idpb.controle

import com.paulofsantos.idpb.core.SlideState

sealed interface Title {
    data object Idle : Title
    data object Outside : Title
    data class At(val song: String, val number: Int, val total: Int) : Title
}

enum class Empty { NO_SERVICE, NO_SONGS }

sealed interface Preview {
    data object Loading : Preview
    data object Nothing : Preview
    data object End : Preview
    data class Coming(val slide: Slide) : Preview
}

/** What the control view shows. */
data class Screen(
    val title: Title,
    /** Null when nothing was put on the screens yet. */
    val current: Slide?,
    val blanked: Boolean,
    val preview: Preview,
    val empty: Empty?,
    val canNext: Boolean,
    val canPrevious: Boolean,
    val canBlank: Boolean,
    val canPick: Boolean,
    /** The item and slide to mark in the order. */
    val marked: Pair<String, Int>?,
) {
    companion object {
        fun of(state: SlideState?, order: Order?, busy: Boolean): Screen {
            val all = order?.flatten().orEmpty()
            val nothing = order != null && all.isEmpty()
            val empty = when {
                !nothing -> null
                order!!.service.isEmpty() -> Empty.NO_SERVICE
                else -> Empty.NO_SONGS
            }
            val near = state?.let { neighbours(order, it) }
            val chosen = state != null && (state.item.isNotEmpty() || state.text.isNotEmpty() || state.label.isNotEmpty())
            val here = near?.let { all.getOrNull(it.at) }
            val following = near?.let { all.getOrNull(it.forward) }
            return Screen(
                title = when {
                    here != null -> Title.At(here.title, near.at + 1, all.size)
                    chosen -> Title.Outside
                    else -> Title.Idle
                },
                current = if (chosen) Slide(state!!.text, state.label) else null,
                blanked = chosen && state!!.blank,
                preview = when {
                    following != null -> Preview.Coming(following.slide)
                    order == null || state == null -> Preview.Loading
                    nothing -> Preview.Nothing
                    else -> Preview.End
                },
                empty = empty,
                canNext = !busy && following != null,
                canPrevious = !busy && near != null && all.getOrNull(near.back) != null,
                canBlank = !busy && chosen,
                canPick = !busy && state != null,
                marked = here?.let { it.item to it.index },
            )
        }
    }
}

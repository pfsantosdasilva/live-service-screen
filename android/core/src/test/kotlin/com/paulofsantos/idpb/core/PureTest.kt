package com.paulofsantos.idpb.core

import java.io.ByteArrayInputStream
import java.io.IOException
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Test

class PureTest {
    @Test
    fun parsesState() {
        val state = SlideState.parse(
            """{"service":"s","item":"i","slide":2,"text":"a\nb","label":"l","blank":false,"version":7}""",
        )
        assertEquals(SlideState("s", "i", 2, "a\nb", "l", false, 7), state)
        assertTrue(state!!.shown)
    }

    @Test
    fun stateSurvivesJson() {
        val state = SlideState("s", "i", 1, "a\nb", "l", false, 3)
        assertEquals(state, SlideState.parse(state.toJson()))
    }

    @Test
    fun refusesWhatIsNotAState() {
        for (bad in listOf("", "{", "[]", "{}", """{"version":"x"}""")) {
            assertNull(bad, SlideState.parse(bad))
        }
    }

    @Test
    fun blankOrEmptyIsNotShown() {
        assertFalse(SlideState(text = "a", blank = true).shown)
        assertFalse(SlideState(blank = false).shown)
        assertTrue(SlideState(label = "l", blank = false).shown)
    }

    @Test
    fun parsesEvents() {
        val parser = SseParser()
        val lines = listOf(
            "retry: 1500", "", ": comment", "event: state", "id: 3", "data: a", "data:b", "",
            "event: ping", "data: {}", "", "event: empty", "",
        )
        assertEquals(
            listOf(SseEvent("state", "a\nb"), SseEvent("ping", "{}")),
            lines.mapNotNull(parser::feed),
        )
    }

    @Test
    fun limitsEventSize() {
        val parser = SseParser(maxData = 10)
        parser.feed("data: 12345")
        assertThrows(IOException::class.java) { parser.feed("data: 12345") }
    }

    @Test
    fun readsLimitedLines() {
        val reader = LineReader(ByteArrayInputStream("ab\r\n\ncd".toByteArray()), 10) {}
        assertEquals("ab", reader.readLine())
        assertEquals("", reader.readLine())
        assertNull(reader.readLine())
        val long = LineReader(ByteArrayInputStream("x".repeat(10_000).toByteArray()), 100) {}
        assertThrows(IOException::class.java) { long.readLine() }
    }

    @Test
    fun backoffDoublesUpToTheLimit() {
        val backoff = Backoff(1_000, 10_000) { 0.0 }
        assertEquals(listOf(1_000L, 2_000L, 4_000L, 8_000L, 10_000L, 10_000L), List(6) { backoff.next() })
        backoff.reset()
        assertEquals(1_000L, backoff.next())
    }

    @Test
    fun backoffJitterStaysUnderTheLimit() {
        val backoff = Backoff(1_000, 10_000) { 0.5 }
        assertEquals(listOf(1_250L, 2_500L, 5_000L, 10_000L, 10_000L), List(5) { backoff.next() })
    }

    @Test
    fun olderVersionsAreIgnored() {
        val gate = VersionGate()
        assertTrue(gate.accept(0))
        assertTrue(gate.accept(5))
        assertTrue(gate.accept(5))
        assertFalse(gate.accept(4))
        assertFalse(VersionGate(9).accept(8))
    }
}

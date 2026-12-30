package com.paulofsantos.idpb.core

import kotlin.random.Random

/** Delays between connection attempts, doubling up to a limit, with jitter. */
class Backoff(
    private val firstMs: Long = 1_000,
    private val maxMs: Long = 10_000,
    private val random: () -> Double = { Random.nextDouble() },
) {
    private var delay = firstMs

    fun next(): Long {
        val wait = minOf(maxMs, (delay * (1 + random() / 2)).toLong())
        delay = minOf(maxMs, delay * 2)
        return wait
    }

    fun reset() {
        delay = firstMs
    }
}

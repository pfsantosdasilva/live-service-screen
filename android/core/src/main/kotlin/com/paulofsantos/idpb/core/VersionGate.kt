package com.paulofsantos.idpb.core

/** Refuses states older than one already seen. */
class VersionGate(initial: Long = -1) {
    private var latest = initial

    @Synchronized
    fun accept(version: Long): Boolean {
        if (version < latest) return false
        latest = version
        return true
    }
}

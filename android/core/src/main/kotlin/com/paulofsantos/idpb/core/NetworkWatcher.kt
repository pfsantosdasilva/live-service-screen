package com.paulofsantos.idpb.core

import android.content.Context
import android.net.ConnectivityManager
import android.net.Network

/**
 * Calls [onBack] when a network appears or replaces the one in use. The app
 * needs ACCESS_NETWORK_STATE.
 */
class NetworkWatcher(context: Context, private val onBack: () -> Unit) {
    private val manager = context.getSystemService(ConnectivityManager::class.java)
    private var callback: ConnectivityManager.NetworkCallback? = null

    fun start() {
        if (callback != null) return
        // Registering reports the network already in use, which is not news.
        var last: Network? = manager.activeNetwork
        val registered = object : ConnectivityManager.NetworkCallback() {
            override fun onAvailable(network: Network) {
                if (network != last) onBack()
                last = network
            }

            override fun onLost(network: Network) {
                last = null
            }
        }
        manager.registerDefaultNetworkCallback(registered)
        callback = registered
    }

    fun stop() {
        callback?.let(manager::unregisterNetworkCallback)
        callback = null
    }
}

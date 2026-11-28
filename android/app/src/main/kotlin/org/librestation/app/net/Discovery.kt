package org.librestation.app.net

import android.content.Context
import android.net.nsd.NsdManager
import android.net.nsd.NsdServiceInfo
import android.net.wifi.WifiManager
import java.net.Inet6Address
import kotlinx.coroutines.channels.awaitClose
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.callbackFlow

data class FoundStation(val name: String, val host: String, val port: Int) {
    val base: String get() = "http://${if (':' in host) "[$host]" else host}:$port"
}

/**
 * Finds speakers announcing `_librestation._tcp` over mDNS. Emits the full list each time it
 * changes. Networks that cut multicast find nothing: the UI always offers a manual address.
 */
@Suppress("DEPRECATION") // resolveService: the callback form is API 34+, the speaker list is tiny.
fun discoverStations(context: Context): Flow<List<FoundStation>> = callbackFlow {
    val nsd = context.getSystemService(NsdManager::class.java)
    val wifi = context.applicationContext.getSystemService(WifiManager::class.java)
    val lock = wifi?.createMulticastLock("librestation-mdns")?.apply { setReferenceCounted(false); acquire() }
    val found = linkedMapOf<String, FoundStation>()
    val pending = ArrayDeque<NsdServiceInfo>()
    var resolving = false

    fun publish() {
        trySend(found.values.toList())
    }

    fun next() {
        if (resolving) return
        val info = pending.removeFirstOrNull() ?: return
        resolving = true
        nsd.resolveService(info, object : NsdManager.ResolveListener {
            override fun onResolveFailed(serviceInfo: NsdServiceInfo, errorCode: Int) {
                resolving = false
                next()
            }

            override fun onServiceResolved(serviceInfo: NsdServiceInfo) {
                resolving = false
                val addr = serviceInfo.host
                if (addr != null) {
                    val host = addr.hostAddress.orEmpty().substringBefore('%')
                    // Prefer IPv4: a link-local IPv6 address needs a scope id the URL can't carry.
                    if (addr !is Inet6Address || found[serviceInfo.serviceName] == null) {
                        found[serviceInfo.serviceName] = FoundStation(serviceInfo.serviceName, host, serviceInfo.port)
                        publish()
                    }
                }
                next()
            }
        })
    }

    val listener = object : NsdManager.DiscoveryListener {
        override fun onDiscoveryStarted(serviceType: String) = Unit
        override fun onDiscoveryStopped(serviceType: String) = Unit
        override fun onStartDiscoveryFailed(serviceType: String, errorCode: Int) {
            close()
        }

        override fun onStopDiscoveryFailed(serviceType: String, errorCode: Int) = Unit

        override fun onServiceFound(serviceInfo: NsdServiceInfo) {
            pending.addLast(serviceInfo)
            next()
        }

        override fun onServiceLost(serviceInfo: NsdServiceInfo) {
            if (found.remove(serviceInfo.serviceName) != null) publish()
        }
    }

    publish()
    nsd.discoverServices("_librestation._tcp", NsdManager.PROTOCOL_DNS_SD, listener)
    awaitClose {
        runCatching { nsd.stopServiceDiscovery(listener) }
        lock?.release()
    }
}

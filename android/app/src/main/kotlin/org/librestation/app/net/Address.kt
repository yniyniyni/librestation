package org.librestation.app.net

import okhttp3.HttpUrl.Companion.toHttpUrlOrNull

/** The speaker's default port (README, «Веб-панель»). */
const val DEFAULT_PORT = 8780

/**
 * Turns what a person types ("192.168.1.40", "station.local:8780", "http://10.0.0.5") into a
 * base URL, or null when it can't be one.
 */
fun normalizeAddress(input: String): String? {
    val raw = input.trim().trimEnd('/')
    if (raw.isEmpty() || raw.any { it.isWhitespace() }) return null
    val withScheme = if ("://" in raw) raw else "http://$raw"
    val url = withScheme.toHttpUrlOrNull() ?: return null
    if (url.scheme != "http" && url.scheme != "https") return null
    val explicitPort = Regex("^[a-z]+://(\\[[^]]+]|[^/:]+):(\\d+)", RegexOption.IGNORE_CASE).containsMatchIn(withScheme)
    val port = if (explicitPort) url.port else DEFAULT_PORT
    val host = if (':' in url.host) "[${url.host}]" else url.host
    return "${url.scheme}://$host:$port"
}

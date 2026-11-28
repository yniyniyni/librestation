package org.librestation.app.net

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class AddressTest {
    @Test fun bareIpGetsDefaultPort() = assertEquals("http://192.168.1.40:8780", normalizeAddress("192.168.1.40"))
    @Test fun explicitPortKept() = assertEquals("http://station.local:9000", normalizeAddress("station.local:9000"))
    @Test fun schemeAndSlashTolerated() = assertEquals("http://10.0.0.5:8780", normalizeAddress(" http://10.0.0.5/ "))
    @Test fun ipv6Bracketed() = assertEquals("http://[fe80::1]:8780", normalizeAddress("[fe80::1]"))
    @Test fun garbageRejected() {
        assertNull(normalizeAddress(""))
        assertNull(normalizeAddress("two words"))
        assertNull(normalizeAddress("ftp://x"))
    }
}

package org.librestation.app.net

import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.take
import kotlinx.coroutines.flow.toList
import kotlinx.coroutines.runBlocking
import mockwebserver3.MockResponse
import mockwebserver3.MockWebServer
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Before
import org.junit.Test

class StationApiTest {
    private val server = MockWebServer()
    private lateinit var api: StationApi

    @Before fun start() {
        server.start()
        api = StationApi(server.url("/").toString())
    }

    @After fun stop() = server.close()

    @Test fun patchVolumeSendsStepWithoutOrigin() = runBlocking {
        server.enqueue(MockResponse.Builder().body("""{"volume":36,"knob_step":1}""").build())
        val v = api.volumeStep(5)
        assertEquals(36, v.volume)
        val req = server.takeRequest()
        assertEquals("PATCH", req.method)
        assertEquals("/api/v1/volume", req.url.encodedPath)
        assertEquals("""{"step":5}""", req.body?.utf8())
        assertNull(req.headers["Origin"])
    }

    @Test fun errorsCarryCodeAndMessage() = runBlocking {
        server.enqueue(MockResponse.Builder().code(409).body("""{"error":{"code":"conflict","message":"идёт запись"}}""").build())
        try {
            api.ringSnooze()
            fail()
        } catch (e: StationException) {
            assertEquals(409, e.status)
            assertEquals("conflict", e.code)
            assertEquals("идёт запись", e.message)
        }
    }

    @Test fun eventStreamParsesNamedEvents() = runBlocking {
        server.enqueue(
            MockResponse.Builder()
                .setHeader("Content-Type", "text/event-stream")
                .body(
                    ": ping\n\n" +
                        "event: state\ndata: {\"station\":\"kitchen\",\"volume\":{\"volume\":20}}\n\n" +
                        "event: hits\ndata: {\"hits\":[{\"id\":1,\"word\":\"a\"}]}\n\n" +
                        "event: live\ndata: {\"level\":-40,\"audio_ok\":true,\"scores\":{}}\n\n",
                )
                .build(),
        )
        val events = api.events(live = true).take(3).toList()
        assertEquals("kitchen", (events[0] as StationEvent.State).state.station)
        assertEquals(1, (events[1] as StationEvent.HitsChanged).hits.single().id)
        assertTrue(events[2] is StationEvent.LiveTick)
        assertEquals("live=1", server.takeRequest().url.encodedQuery)
    }

    @Test fun emptyPostBodyIsAccepted() = runBlocking {
        server.enqueue(MockResponse.Builder().body("""{"ok":true}""").build())
        api.player("next")
        val req = server.takeRequest()
        assertEquals("POST", req.method)
        assertEquals("/api/v1/player/next", req.url.encodedPath)
    }

    @Test fun airplayPatchAndDisconnect() = runBlocking {
        server.enqueue(MockResponse.Builder().body("""{"on":false,"name":"LibreStation"}""").build())
        server.enqueue(MockResponse.Builder().body("""{"on":true,"name":"Кухня"}""").build())
        server.enqueue(MockResponse.Builder().body("""{"on":true,"name":"Кухня","active":false}""").build())

        val off = api.airplayOn(false)
        assertEquals(false, off.on)
        val r1 = server.takeRequest()
        assertEquals("PATCH", r1.method)
        assertEquals("/api/v1/airplay", r1.url.encodedPath)
        assertEquals("""{"on":false}""", r1.body?.utf8())

        val renamed = api.airplayName("Кухня")
        assertEquals("Кухня", renamed.name)
        val r2 = server.takeRequest()
        assertEquals("""{"name":"Кухня"}""", r2.body?.utf8())

        val disc = api.airplayDisconnect()
        assertEquals(false, disc.active)
        val r3 = server.takeRequest()
        assertEquals("POST", r3.method)
        assertEquals("/api/v1/airplay/disconnect", r3.url.encodedPath)
    }

    @Suppress("unused") private suspend fun unused() = api.events(false).first()
}

package org.librestation.app.net

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/** The examples from docs/api.md must decode, and unknown fields must not break decoding. */
class ModelsTest {
    @Test fun stateFromDocs() {
        val json = """
        {"station":"localhost","audio":{"ok":true,"level":-46.3},"player":{"state":"paused"},
         "volume":{"volume":31,"knob_step":1},
         "words":[{"id":"alexa","name":"Alexa","enabled":true,"sensitivity":0,"action":"assistant","threshold":0.8,
           "recall":0.81,"false_per_h":0,"takes":16,"false_clips":89,"new_falses":6,"created":"2026-11-01T16:54:17Z",
           "score":0.02,"notes":[]}],
         "enroll":null,"train":{"active":false,"frac":0},
         "judge":{"available":true,"on":false,"model":"gemini-3.5-flash-lite","models":[{"id":"gemini-3.5-flash-lite","note":"…"}],"pending":0},
         "settings":{"judge":false,"auto_false_undo":false},
         "assistant":{"available":true,"status":{"state":"idle"},"spotify_linked":true,"piper_missing":false,
           "settings":{"tts":"gemini","voice":"Kore","city":"Москва"},"default_model":"gemini-3.5-flash-lite"},
         "alarms":{"alarms":[],"timers":[],"ring":{}},
         "quick":{"available":true,"off":false,"groups":[{"id":"pause","words":"стоп, пауза","on":true}]},
         "stock_wake":{"words":[{"id":"alice","name":"Алиса","on":true}]},
         "bluetooth":null,
         "something_new":{"x":1}}
        """
        val s = StationJson.decodeFromString(StationState.serializer(), json)
        assertEquals(31, s.volume?.volume)
        assertEquals("assistant", s.words.single().action)
        assertEquals(6, s.words.single().newFalses)
        assertNull(s.enroll)
        assertNull(s.bluetooth)
        assertEquals(true, s.assistant.spotifyLinked)
        assertEquals("Москва", s.assistant.settings.city)
        assertEquals("", s.alarms?.ring?.ring)
        assertEquals("Алиса", s.stockWake.words.single().name)
    }

    @Test fun nullVolumeMeansNoControl() {
        val s = StationJson.decodeFromString(StationState.serializer(), """{"volume":null}""")
        assertNull(s.volume)
    }

    @Test fun alarmsFromDocs() {
        val json = """
        {"alarms":[{"id":"1a2b3c4d","hour":7,"minute":30,"days":[1,2,3,4,5],"title":"работа","sound":"birds",
           "next":"2026-11-09T07:30:00+03:00","music_item":{"kind":"track","uri":"spotify:track:x","name":"Song","artist":"A"}}],
         "timers":[{"id":"5e6f7a8b","title":"чай","seconds":600,"left":0,"ends_at":"2026-11-04T12:10:00+03:00"}],
         "ring":{"ring":"alarm","title":"работа","since":"2026-11-04T07:30:00+03:00"}}
        """
        val a = StationJson.decodeFromString(Alarms.serializer(), json)
        assertEquals(listOf(1, 2, 3, 4, 5), a.alarms.single().days)
        assertEquals("Song", a.alarms.single().musicItem?.name)
        assertEquals(600, a.timers.single().seconds)
        assertEquals("alarm", a.ring.ring)
    }

    @Test fun liveAndHits() {
        val live = StationJson.decodeFromString(Live.serializer(),
            """{"level":-46.3,"audio_ok":true,"scores":{"alexa":0.02},"assistant":"idle","volume":31}""")
        assertEquals(0.02f, live.scores["alexa"])
        val hits = StationJson.decodeFromString(Hits.serializer(), """{"hits":[{"id":41,"word":"alexa","name":"Alexa","score":0.91,
            "at":"2026-11-02T22:57:01+03:00","action":"assistant","fired":true,"playback":false,"source":"","verdict":"","undone":0,
            "judge":{"probability":0.9,"heard":"алекса","reason":"r"}}]}""")
        assertTrue(hits.hits.single().fired)
        assertEquals(0.9, hits.hits.single().judge!!.probability, 1e-9)
    }

    @Test fun bluetoothFromDocs() {
        val bt = StationJson.decodeFromString(Bluetooth.serializer(), """{"on":true,"visible":true,
            "visible_until":"2026-11-05T12:10:00+03:00","name":"LibreStation",
            "devices":[{"addr":"AA:BB:CC:DD:EE:FF","name":"Телефон","connected":true,"playing":false}],"error":""}""")
        assertEquals("Телефон", bt.devices.single().name)
    }

    @Test fun airplayFromDocs() {
        val ap = StationJson.decodeFromString(AirPlay.serializer(), """{"on":true,"name":"LibreStation",
            "active":true,"playing":true,"client":"iPhone","track":"Artist — Track","error":""}""")
        assertTrue(ap.on)
        assertTrue(ap.active)
        assertTrue(ap.playing)
        assertEquals("iPhone", ap.client)
        assertEquals("Artist — Track", ap.track)
        val s = StationJson.decodeFromString(StationState.serializer(), """{"airplay":null}""")
        assertNull(s.airplay)
    }
}

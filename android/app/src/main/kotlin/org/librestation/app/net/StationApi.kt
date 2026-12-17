package org.librestation.app.net

import java.io.IOException
import java.util.concurrent.TimeUnit
import kotlin.coroutines.resumeWithException
import kotlinx.coroutines.CancellableContinuation
import kotlinx.coroutines.channels.awaitClose
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.callbackFlow
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.serialization.KSerializer
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonObjectBuilder
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import kotlinx.serialization.serializer
import okhttp3.Call
import okhttp3.Callback
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import okhttp3.sse.EventSource
import okhttp3.sse.EventSourceListener
import okhttp3.sse.EventSources

/** A refusal from the speaker: [code] is for the program, [message] can be shown to a person. */
class StationException(val status: Int, val code: String, override val message: String) : IOException(message)

/** What `GET /events` sends. */
sealed interface StationEvent {
    data class State(val state: StationState) : StationEvent
    data class HitsChanged(val hits: List<Hit>) : StationEvent
    data class LiveTick(val live: Live) : StationEvent
}

val StationJson = Json {
    ignoreUnknownKeys = true
    explicitNulls = false
    coerceInputValues = true
}

/**
 * The speaker's REST API (docs/api.md). [base] is `http://host:port`; everything lives under
 * `/api/v1`. A native client sends no `Origin`, so the cross-site guard never trips.
 */
class StationApi(base: String, client: OkHttpClient = defaultClient) {
    val root: HttpUrl = base.trimEnd('/').toHttpUrl()
    private val api: HttpUrl = root.newBuilder().addPathSegments("api/v1").build()

    // Recording a word answers only once the recording ends: keep the timeout at 30 s or more.
    private val http = client
    private val events = client.newBuilder().readTimeout(0, TimeUnit.SECONDS).build()

    fun url(path: String): String = api.newBuilder().addPathSegments(path.trimStart('/')).build().toString()

    suspend fun info(): Info = get("info")
    suspend fun state(): StationState = get("state")

    // Volume and music
    suspend fun volumeStep(step: Int): Volume = send("PATCH", "volume", body { put("step", step) })
    suspend fun knobStep(step: Int): Volume = send("PATCH", "volume", body { put("knob_step", step) })
    suspend fun player(command: String) = sendUnit("POST", "player/$command")

    // Alarms and timers
    suspend fun sounds(): Sounds = get("alarms/sounds")
    suspend fun createAlarm(alarm: JsonObject): AlarmCreated = send("POST", "alarms", alarm)
    suspend fun patchAlarm(id: String, alarm: JsonObject): AlarmCreated = send("PATCH", "alarms/$id", alarm)
    suspend fun deleteAlarm(id: String) = sendUnit("DELETE", "alarms/$id")
    suspend fun createTimer(seconds: Int, title: String) =
        sendUnit("POST", "timers", body { put("seconds", seconds); put("title", title) })
    suspend fun pauseTimer(id: String, paused: Boolean) = sendUnit("PATCH", "timers/$id", body { put("paused", paused) })
    suspend fun deleteTimer(id: String) = sendUnit("DELETE", "timers/$id")
    suspend fun ringStop() = sendUnit("POST", "ring/stop")
    suspend fun ringSnooze() = sendUnit("POST", "ring/snooze")
    suspend fun ringTest() = sendUnit("POST", "ring/test")

    // Bluetooth
    suspend fun bluetoothOn(on: Boolean): Bluetooth = send("PATCH", "bluetooth", body { put("on", on) })
    suspend fun bluetoothName(name: String): Bluetooth = send("PATCH", "bluetooth", body { put("name", name) })
    suspend fun bluetoothVisible(): Bluetooth = send("POST", "bluetooth/visible")
    suspend fun bluetoothForget(addr: String): Bluetooth = send("DELETE", "bluetooth/devices/$addr")

    // AirPlay
    suspend fun airplayOn(on: Boolean): AirPlay = send("PATCH", "airplay", body { put("on", on) })
    suspend fun airplayName(name: String): AirPlay = send("PATCH", "airplay", body { put("name", name) })
    suspend fun airplayDisconnect(): AirPlay = send("POST", "airplay/disconnect")

    // Hits
    fun hitAudioUrl(id: Int) = url("hits/$id/audio")
    suspend fun verdict(id: Int, verdict: String) = sendUnit("PUT", "hits/$id/verdict", body { put("verdict", verdict) })
    suspend fun rejudge(id: Int) = sendUnit("POST", "hits/$id/judge")

    // Words
    suspend fun patchWord(id: String, patch: JsonObject) = sendUnit("PATCH", "words/$id", patch)
    suspend fun deleteWord(id: String) = sendUnit("DELETE", "words/$id")
    suspend fun retrain(id: String) = sendUnit("POST", "words/$id/retrain")

    // Enrolment
    suspend fun enrollStart(name: String): Enroll = send("POST", "enroll", body { put("name", name) })
    suspend fun enrollCancel() = sendUnit("DELETE", "enroll")
    suspend fun enrollAmbient(): LevelResult = send("POST", "enroll/ambient")
    suspend fun enrollTake(): TakeResult = send("POST", "enroll/takes")
    suspend fun enrollDeleteTake(i: Int): Enroll = send("DELETE", "enroll/takes/$i")
    fun enrollTakeUrl(i: Int?) = url("enroll/takes/${i ?: "last"}")
    suspend fun enrollSpeech(seconds: Int): LevelResult = send("POST", "enroll/speech", body { put("seconds", seconds) })
    suspend fun enrollTrain(action: String) = sendUnit("POST", "enroll/train", body { put("action", action) })

    // Settings and LED
    suspend fun patchSettings(patch: JsonObject) = sendUnit("PATCH", "settings", patch)
    suspend fun led(): Led = get("led")
    suspend fun putLed(settings: LedSettings): Led =
        send("PUT", "led/settings", StationJson.encodeToJsonElement(LedSettings.serializer(), settings) as JsonObject)
    suspend fun ledAi(on: Boolean): Led = send("PUT", "led/ai", body { put("on", on) })

    /**
     * The event stream. Collect it only while something is on screen: with no subscribers the
     * speaker does nothing for the API. [live] asks for 4 Hz meters; only while they are shown.
     */
    fun events(live: Boolean): Flow<StationEvent> = callbackFlow {
        val url = api.newBuilder().addPathSegment("events").apply { if (live) addQueryParameter("live", "1") }.build()
        val request = Request.Builder().url(url).header("Accept", "text/event-stream").build()
        val source = EventSources.createFactory(events).newEventSource(request, object : EventSourceListener() {
            override fun onEvent(eventSource: EventSource, id: String?, type: String?, data: String) {
                val event = runCatching {
                    when (type) {
                        "state" -> StationEvent.State(StationJson.decodeFromString(StationState.serializer(), data))
                        "hits" -> StationEvent.HitsChanged(StationJson.decodeFromString(Hits.serializer(), data).hits)
                        "live" -> StationEvent.LiveTick(StationJson.decodeFromString(Live.serializer(), data))
                        else -> null
                    }
                }.getOrNull() ?: return
                trySend(event)
            }

            override fun onClosed(eventSource: EventSource) {
                close(IOException("поток событий закрыт"))
            }

            override fun onFailure(eventSource: EventSource, t: Throwable?, response: Response?) {
                val err = response?.let { errorOf(it) } ?: t ?: IOException("нет связи")
                response?.close()
                close(err)
            }
        })
        awaitClose { source.cancel() }
    }

    private suspend inline fun <reified T> get(path: String): T = call("GET", path, null, serializer())

    private suspend inline fun <reified T> send(method: String, path: String, body: JsonObject? = null): T =
        call(method, path, body, serializer())

    private suspend fun sendUnit(method: String, path: String, body: JsonObject? = null) {
        call(method, path, body, JsonObject.serializer())
    }

    private suspend fun <T> call(method: String, path: String, body: JsonObject?, de: KSerializer<T>): T {
        val rb = when {
            body != null -> body.toString().toRequestBody(jsonType)
            method == "GET" -> null
            else -> ByteArray(0).toRequestBody(null)
        }
        val request = Request.Builder().url(url(path)).method(method, rb).build()
        http.newCall(request).await().use { res ->
            if (!res.isSuccessful) throw errorOf(res)
            val text = res.body.string()
            return StationJson.decodeFromString(de, text.ifBlank { "{}" })
        }
    }

    companion object {
        private val jsonType = "application/json; charset=utf-8".toMediaType()

        val defaultClient: OkHttpClient = OkHttpClient.Builder()
            .connectTimeout(5, TimeUnit.SECONDS)
            .readTimeout(45, TimeUnit.SECONDS)
            .build()

        fun body(build: JsonObjectBuilder.() -> Unit): JsonObject = buildJsonObject(build)

        private fun errorOf(res: Response): StationException {
            val text = runCatching { res.body.string() }.getOrDefault("")
            val parsed = runCatching { StationJson.decodeFromString(ApiError.serializer(), text).error }.getOrNull()
            return StationException(
                res.code,
                parsed?.code.orEmpty(),
                parsed?.message?.takeIf { it.isNotBlank() } ?: "Ошибка ${res.code}",
            )
        }
    }
}

private suspend fun Call.await(): Response = suspendCancellableCoroutine { cont: CancellableContinuation<Response> ->
    cont.invokeOnCancellation { cancel() }
    enqueue(object : Callback {
        override fun onResponse(call: Call, response: Response) {
            cont.resume(response) { _, value, _ -> value.close() }
        }

        override fun onFailure(call: Call, e: IOException) {
            cont.resumeWithException(e)
        }
    })
}

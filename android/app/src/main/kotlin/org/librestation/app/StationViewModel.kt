package org.librestation.app

import android.app.Application
import android.content.Context
import android.media.AudioAttributes
import android.media.MediaPlayer
import androidx.core.content.edit
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.ProcessLifecycleOwner
import androidx.lifecycle.viewModelScope
import java.io.IOException
import kotlin.math.min
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.channels.BufferOverflow
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import kotlinx.serialization.json.putJsonObject
import org.librestation.app.net.Hit
import org.librestation.app.net.Info
import org.librestation.app.net.Led
import org.librestation.app.net.LedSettings
import org.librestation.app.net.Live
import org.librestation.app.net.Sound
import org.librestation.app.net.StationApi
import org.librestation.app.net.StationEvent
import org.librestation.app.net.StationException
import org.librestation.app.net.StationState

sealed interface Link {
    data object NoAddress : Link
    data object Connecting : Link
    data object Online : Link
    data class Offline(val reason: String) : Link
}

/** One running enrolment step: the speaker answers only when the recording ends. */
enum class EnrollStep { Ambient, Take, Speech, Train }

data class EnrollUi(
    val running: EnrollStep? = null,
    val ambientLevel: Double? = null,
    val takeMessage: String = "",
    val takeOk: Boolean = true,
    val speechLevel: Double? = null,
    val trainStarted: Boolean = false,
)

class StationViewModel(app: Application) : AndroidViewModel(app) {
    private val prefs = app.getSharedPreferences("station", Context.MODE_PRIVATE)

    private val _address = MutableStateFlow(prefs.getString(KEY_ADDRESS, null))
    val address: StateFlow<String?> = _address.asStateFlow()

    private val _link = MutableStateFlow<Link>(if (_address.value == null) Link.NoAddress else Link.Connecting)
    val link: StateFlow<Link> = _link.asStateFlow()

    private val _info = MutableStateFlow<Info?>(null)
    val info: StateFlow<Info?> = _info.asStateFlow()

    private val _state = MutableStateFlow<StationState?>(null)
    val state: StateFlow<StationState?> = _state.asStateFlow()

    private val _hits = MutableStateFlow<List<Hit>>(emptyList())
    val hits: StateFlow<List<Hit>> = _hits.asStateFlow()

    private val _live = MutableStateFlow<Live?>(null)
    val live: StateFlow<Live?> = _live.asStateFlow()

    private val _led = MutableStateFlow<Led?>(null)
    val led: StateFlow<Led?> = _led.asStateFlow()
    private val _ledError = MutableStateFlow(false)
    val ledError: StateFlow<Boolean> = _ledError.asStateFlow()

    private val _sounds = MutableStateFlow<List<Sound>>(emptyList())
    val sounds: StateFlow<List<Sound>> = _sounds.asStateFlow()

    private val _enroll = MutableStateFlow(EnrollUi())
    val enroll: StateFlow<EnrollUi> = _enroll.asStateFlow()

    private val _playing = MutableStateFlow<String?>(null)
    val playing: StateFlow<String?> = _playing.asStateFlow()

    private val _messages = MutableSharedFlow<String>(extraBufferCapacity = 8, onBufferOverflow = BufferOverflow.DROP_OLDEST)
    val messages: SharedFlow<String> = _messages

    /** Screens that show meters raise this while visible; the stream then asks for `live=1`. */
    private val liveWanted = MutableStateFlow(0)
    private val foreground = MutableStateFlow(false)

    var api: StationApi? = _address.value?.let { StationApi(it) }
        private set

    private var player: MediaPlayer? = null

    init {
        ProcessLifecycleOwner.get().lifecycle.addObserver(
            androidx.lifecycle.LifecycleEventObserver { _, event ->
                when (event) {
                    Lifecycle.Event.ON_START -> foreground.value = true
                    Lifecycle.Event.ON_STOP -> foreground.value = false
                    else -> Unit
                }
            },
        )
        viewModelScope.launch { stream() }
    }

    @OptIn(ExperimentalCoroutinesApi::class)
    private suspend fun stream() {
        combine(_address, foreground, liveWanted) { addr, fg, live -> Triple(addr, fg, live > 0) }
            .distinctUntilChanged()
            .collectLatest { (addr, fg, live) ->
                if (addr == null) {
                    _link.value = Link.NoAddress
                    return@collectLatest
                }
                // Close the stream in the background: without subscribers the speaker spends nothing.
                if (!fg) return@collectLatest
                val api = this.api ?: return@collectLatest
                if (!live) _live.value = null
                var backoff = 1_000L
                while (true) {
                    try {
                        if (_state.value == null) _link.value = Link.Connecting
                        if (_info.value == null) _info.value = api.info()
                        if (_led.value == null && _info.value?.features?.get("led") == true) loadLed()
                        if (_sounds.value.isEmpty() && _info.value?.features?.get("alarms") == true) {
                            runCatching { _sounds.value = api.sounds().sounds }
                        }
                        api.events(live).collect { event ->
                            backoff = 1_000L
                            _link.value = Link.Online
                            when (event) {
                                is StationEvent.State -> _state.value = event.state
                                is StationEvent.HitsChanged -> _hits.value = event.hits
                                is StationEvent.LiveTick -> _live.value = event.live
                            }
                        }
                    } catch (e: CancellationException) {
                        throw e
                    } catch (e: Exception) {
                        _link.value = Link.Offline(describe(e))
                    }
                    delay(backoff)
                    backoff = min(backoff * 2, 15_000L)
                }
            }
    }

    fun connect(base: String) {
        if (base == _address.value) return
        prefs.edit { putString(KEY_ADDRESS, base) }
        api = StationApi(base)
        _info.value = null
        _state.value = null
        _hits.value = emptyList()
        _led.value = null
        _sounds.value = emptyList()
        _link.value = Link.Connecting
        _address.value = base
    }

    fun forget() {
        prefs.edit { remove(KEY_ADDRESS) }
        api = null
        _address.value = null
        _state.value = null
        _info.value = null
    }

    fun wantLive(on: Boolean) = liveWanted.update { if (on) it + 1 else maxOf(0, it - 1) }

    private fun act(block: suspend StationApi.() -> Unit) {
        val api = api ?: return
        viewModelScope.launch {
            try {
                api.block()
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                _messages.tryEmit(describe(e))
            }
        }
    }

    fun toast(text: String) {
        _messages.tryEmit(text)
    }

    // Home
    fun volume(step: Int) = act {
        val v = volumeStep(step)
        _state.update { it?.copy(volume = v) }
    }

    fun player(command: String) = act { player(command) }
    fun knobStep(step: Int) = act { knobStep(step) }

    // Alarms
    fun saveAlarm(id: String?, body: JsonObject) = act {
        val r = if (id == null) createAlarm(body) else patchAlarm(id, body)
        if (r.musicNote.isNotBlank()) toast(r.musicNote)
    }

    fun alarmEnabled(id: String, on: Boolean) = act { patchAlarm(id, buildJsonObject { put("disabled", !on) }) }
    fun deleteAlarm(id: String) = act { deleteAlarm(id) }
    fun startTimer(seconds: Int, title: String) = act { createTimer(seconds, title) }
    fun pauseTimer(id: String, paused: Boolean) = act { pauseTimer(id, paused) }
    fun deleteTimer(id: String) = act { deleteTimer(id) }
    fun ringStop() = act { ringStop() }
    fun ringSnooze() = act { ringSnooze(); toast("Отложено на 10 минут") }
    fun ringTest() = act { ringTest() }

    // Bluetooth
    fun bluetoothOn(on: Boolean) = act { bluetoothOn(on) }
    fun bluetoothVisible() = act { bluetoothVisible() }
    fun bluetoothName(name: String) = act { bluetoothName(name); toast("Имя сохранено") }
    fun bluetoothForget(addr: String) = act { bluetoothForget(addr) }

    // AirPlay
    fun airplayOn(on: Boolean) = act { airplayOn(on) }
    fun airplayName(name: String) = act { airplayName(name); toast("Имя сохранено") }
    fun airplayDisconnect() = act { airplayDisconnect() }

    // Hits
    fun verdict(id: Int, verdict: String) = act { verdict(id, verdict) }
    fun rejudge(id: Int) = act { rejudge(id); toast("Отправлено на проверку") }

    // Words
    fun wordEnabled(id: String, on: Boolean) = act { patchWord(id, buildJsonObject { put("enabled", on) }) }
    fun wordSensitivity(id: String, value: Float) = act { patchWord(id, buildJsonObject { put("sensitivity", value) }) }
    fun wordAction(id: String, action: String) = act { patchWord(id, buildJsonObject { put("action", action) }) }
    fun deleteWord(id: String) = act { deleteWord(id) }
    fun retrain(id: String) = act { retrain(id) }

    // Enrolment
    fun enrollStart(name: String) = act {
        _enroll.value = EnrollUi()
        enrollStart(name)
    }

    fun enrollCancel() = act {
        enrollCancel()
        _enroll.value = EnrollUi()
    }

    private fun enrollStep(step: EnrollStep, block: suspend StationApi.() -> Unit) {
        if (_enroll.value.running != null) return
        _enroll.update { it.copy(running = step) }
        val api = api ?: return
        viewModelScope.launch {
            try {
                api.block()
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                _messages.tryEmit(describe(e))
            } finally {
                _enroll.update { it.copy(running = null) }
            }
        }
    }

    fun enrollAmbient() = enrollStep(EnrollStep.Ambient) {
        val r = enrollAmbient()
        _enroll.update { it.copy(ambientLevel = r.level) }
    }

    fun enrollTake() = enrollStep(EnrollStep.Take) {
        val r = enrollTake()
        _enroll.update {
            it.copy(
                takeOk = r.ok,
                takeMessage = if (r.ok) "Записано: %.1f с, %.0f dB".format(r.duration, r.level) else r.message,
            )
        }
    }

    fun enrollDeleteTake(i: Int) = act { enrollDeleteTake(i) }

    fun enrollSpeech() = enrollStep(EnrollStep.Speech) {
        val r = enrollSpeech(20)
        _enroll.update { it.copy(speechLevel = r.level) }
    }

    fun enrollTrain(action: String) = enrollStep(EnrollStep.Train) {
        enrollTrain(action)
        _enroll.update { it.copy(trainStarted = true) }
    }

    // Settings
    fun settings(patch: JsonObject) = act { patchSettings(patch) }
    fun judge(on: Boolean) = settings(buildJsonObject { put("judge", on) })
    fun judgeModel(model: String) = settings(buildJsonObject { put("judge_model", model) })
    fun autoFalseUndo(on: Boolean) = settings(buildJsonObject { put("auto_false_undo", on) })
    fun quickOff(off: Boolean) = settings(buildJsonObject { putJsonObject("quick") { put("off", off) } })
    fun quickGroup(group: String, on: Boolean) =
        settings(buildJsonObject { putJsonObject("quick") { put("group", group); put("on", on) } })

    fun stockWake(id: String, on: Boolean) = settings(buildJsonObject { putJsonObject("stock_wake") { put(id, on) } })
    fun assistant(field: String, value: String) =
        settings(buildJsonObject { putJsonObject("assistant") { put(field, value) } })

    // LED
    private suspend fun loadLed() {
        val api = api ?: return
        try {
            _led.value = api.led()
            _ledError.value = false
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            _ledError.value = true
        }
    }

    fun refreshLed() {
        viewModelScope.launch { loadLed() }
    }

    fun ledSettings(settings: LedSettings) {
        _led.update { it?.copy(settings = settings) }
        act {
            _led.value = putLed(settings)
            _ledError.value = false
        }
    }

    fun ledAi(on: Boolean) = act { _led.value = ledAi(on) }

    // Playback of hit and take recordings
    fun play(url: String) {
        val again = _playing.value == url
        stopPlayback()
        if (again) {
            _playing.value = null
            return
        }
        val mp = MediaPlayer()
        player = mp
        _playing.value = url
        mp.setAudioAttributes(AudioAttributes.Builder().setUsage(AudioAttributes.USAGE_MEDIA).build())
        mp.setOnPreparedListener { it.start() }
        mp.setOnCompletionListener { stopPlayback(); _playing.value = null }
        mp.setOnErrorListener { _, _, _ ->
            stopPlayback(); _playing.value = null
            toast("Не удалось воспроизвести запись")
            true
        }
        try {
            mp.setDataSource(url)
            mp.prepareAsync()
        } catch (e: IOException) {
            stopPlayback(); _playing.value = null
            toast(describe(e))
        }
    }

    private fun stopPlayback() {
        player?.runCatching { stop() }
        player?.release()
        player = null
    }

    override fun onCleared() {
        stopPlayback()
    }

    private fun describe(e: Exception): String = when (e) {
        is StationException -> e.message
        is java.net.SocketTimeoutException -> "Станция не отвечает"
        is java.net.ConnectException, is java.net.UnknownHostException, is java.net.NoRouteToHostException ->
            "Нет связи со станцией"
        else -> e.message ?: "Ошибка"
    }

    private companion object {
        const val KEY_ADDRESS = "address"
    }
}

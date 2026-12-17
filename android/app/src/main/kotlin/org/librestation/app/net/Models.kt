package org.librestation.app.net

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

// Shapes of docs/api.md, version 1. New fields appear without a version bump, so the
// JSON reader ignores unknown keys and every field here has a default.

@Serializable
data class ApiError(val error: Body = Body()) {
    @Serializable
    data class Body(val code: String = "", val message: String = "")
}

@Serializable
data class Info(
    @SerialName("api_version") val apiVersion: Int = 0,
    val name: String = "",
    val features: Map<String, Boolean> = emptyMap(),
)

@Serializable
data class StationState(
    val station: String = "",
    val audio: Audio = Audio(),
    val player: Player = Player(),
    val volume: Volume? = null,
    val words: List<Word> = emptyList(),
    val enroll: Enroll? = null,
    val train: Train = Train(),
    val judge: Judge = Judge(),
    val settings: Settings = Settings(),
    val assistant: Assistant = Assistant(),
    val alarms: Alarms? = null,
    val quick: Quick = Quick(),
    @SerialName("stock_wake") val stockWake: StockWake = StockWake(),
    val bluetooth: Bluetooth? = null,
    val airplay: AirPlay? = null,
)

@Serializable
data class Audio(val ok: Boolean = false, val level: Double = -90.0, val error: String = "")

@Serializable
data class Player(val state: String = "") {
    val playing get() = state == "playing"
}

@Serializable
data class Volume(val volume: Int = 0, @SerialName("knob_step") val knobStep: Int = 1)

@Serializable
data class Word(
    val id: String = "",
    val name: String = "",
    val enabled: Boolean = false,
    val sensitivity: Float = 0f,
    val action: String = "",
    val threshold: Float = 0.8f,
    val recall: Double = 0.0,
    @SerialName("false_per_h") val falsePerHour: Double = 0.0,
    val takes: Int = 0,
    @SerialName("false_clips") val falseClips: Int = 0,
    @SerialName("new_falses") val newFalses: Int = 0,
    val created: String = "",
    val score: Float = 0f,
    val notes: List<String> = emptyList(),
)

@Serializable
data class Enroll(
    val name: String = "",
    val takes: List<Double> = emptyList(),
    @SerialName("has_ambient") val hasAmbient: Boolean = false,
    @SerialName("speech_secs") val speechSecs: Double = 0.0,
    @SerialName("min_takes") val minTakes: Int = 6,
)

@Serializable
data class Train(
    val active: Boolean = false,
    val word: String = "",
    val name: String = "",
    val stage: String = "",
    val frac: Double = 0.0,
    val error: String = "",
)

@Serializable
data class Judge(
    val available: Boolean = false,
    val on: Boolean = false,
    val model: String = "",
    val models: List<ModelChoice> = emptyList(),
    val pending: Int = 0,
)

@Serializable
data class ModelChoice(val id: String = "", val note: String = "")

@Serializable
data class Settings(
    val judge: Boolean = false,
    @SerialName("auto_false_undo") val autoFalseUndo: Boolean = false,
)

@Serializable
data class Assistant(
    val available: Boolean = false,
    val status: AssistantStatus? = null,
    @SerialName("spotify_linked") val spotifyLinked: Boolean? = null,
    @SerialName("piper_missing") val piperMissing: Boolean = false,
    val settings: AssistantSettings = AssistantSettings(),
    @SerialName("live_model") val liveModel: String = "",
    @SerialName("default_model") val defaultModel: String = "",
)

@Serializable
data class AssistantStatus(
    val state: String = "idle",
    @SerialName("last_heard") val lastHeard: String = "",
    @SerialName("last_reply") val lastReply: String = "",
    @SerialName("last_error") val lastError: String = "",
    val at: String = "",
)

@Serializable
data class AssistantSettings(
    val model: String = "",
    val tts: String = "gemini",
    val voice: String = "",
    val city: String = "",
)

@Serializable
data class Quick(
    val available: Boolean = false,
    val error: String = "",
    val off: Boolean = false,
    val groups: List<QuickGroup> = emptyList(),
)

@Serializable
data class QuickGroup(val id: String = "", val words: String = "", val on: Boolean = false)

@Serializable
data class StockWake(val error: String = "", val words: List<StockWord> = emptyList())

@Serializable
data class StockWord(val id: String = "", val name: String = "", val on: Boolean = false)

@Serializable
data class Alarms(
    val alarms: List<Alarm> = emptyList(),
    val timers: List<Timer> = emptyList(),
    val ring: RingStatus = RingStatus(),
)

@Serializable
data class Alarm(
    val id: String = "",
    val hour: Int = 0,
    val minute: Int = 0,
    val days: List<Int> = emptyList(),
    val date: String = "",
    val title: String = "",
    val disabled: Boolean = false,
    val sound: String = "",
    val music: String = "",
    @SerialName("music_item") val musicItem: MusicItem? = null,
    val next: String = "",
)

@Serializable
data class MusicItem(
    val kind: String = "",
    val uri: String = "",
    val name: String = "",
    val artist: String = "",
    val album: String = "",
)

@Serializable
data class Timer(
    val id: String = "",
    val title: String = "",
    val seconds: Int = 0,
    val left: Int = 0,
    @SerialName("ends_at") val endsAt: String = "",
    val paused: Boolean = false,
)

@Serializable
data class RingStatus(
    val ring: String = "",
    val title: String = "",
    val since: String = "",
    val error: String = "",
)

@Serializable
data class Sounds(val sounds: List<Sound> = emptyList())

@Serializable
data class Sound(val name: String = "", val title: String = "")

@Serializable
data class AlarmCreated(@SerialName("music_note") val musicNote: String = "")

@Serializable
data class Bluetooth(
    val on: Boolean = false,
    val visible: Boolean = false,
    @SerialName("visible_until") val visibleUntil: String = "",
    val name: String = "",
    val devices: List<BtDevice> = emptyList(),
    val error: String = "",
)

@Serializable
data class BtDevice(
    val addr: String = "",
    val name: String = "",
    val connected: Boolean = false,
    val playing: Boolean = false,
)

@Serializable
data class AirPlay(
    val on: Boolean = false,
    val name: String = "",
    val active: Boolean = false,
    val playing: Boolean = false,
    val client: String = "",
    val track: String = "",
    val error: String = "",
)

@Serializable
data class Hits(val hits: List<Hit> = emptyList())

@Serializable
data class Hit(
    val id: Int = 0,
    val word: String = "",
    val name: String = "",
    val score: Float = 0f,
    val at: String = "",
    val action: String = "",
    val fired: Boolean = false,
    val playback: Boolean = false,
    val source: String = "",
    val verdict: String = "",
    val auto: Boolean = false,
    val undone: Double = 0.0,
    val debounced: Boolean = false,
    val error: String = "",
    val judge: HitJudge? = null,
    @SerialName("judge_error") val judgeError: String = "",
)

@Serializable
data class HitJudge(val probability: Double = 0.0, val heard: String = "", val reason: String = "")

@Serializable
data class Live(
    val level: Double = -90.0,
    @SerialName("audio_ok") val audioOk: Boolean = false,
    val scores: Map<String, Float> = emptyMap(),
    val assistant: String? = null,
    val volume: Int? = null,
)

@Serializable
data class Led(val settings: LedSettings = LedSettings(), val ai: Boolean = false)

@Serializable
data class LedSettings(
    @SerialName("volume_screen") val volumeScreen: String = "number",
    @SerialName("ai_ring") val aiRing: String = "carousel",
    @SerialName("ai_screen") val aiScreen: String = "dots",
    val flash: String = "sweep",
    val music: String = "spectrum",
    val brightness: Int = 0,
)

@Serializable
data class TakeResult(
    val ok: Boolean = false,
    val message: String = "",
    val duration: Double = 0.0,
    val level: Double = 0.0,
    val takes: Int = 0,
)

@Serializable
data class LevelResult(val level: Double = 0.0)

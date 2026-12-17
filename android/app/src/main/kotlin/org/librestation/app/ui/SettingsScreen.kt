package org.librestation.app.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.BluetoothConnected
import androidx.compose.material.icons.outlined.Bluetooth
import androidx.compose.material.icons.outlined.Delete
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.ButtonGroupDefaults
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Slider
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.ToggleButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import org.librestation.app.StationViewModel
import org.librestation.app.net.Bluetooth
import org.librestation.app.net.LedSettings
import org.librestation.app.net.StationState

private val LED_FIELDS: List<Triple<String, String, List<Pair<String, String>>>> = listOf(
    Triple("volume_screen", "Громкость на экране", listOf("pulse" to "пульс, как в стоке", "number" to "число")),
    Triple("ai_ring", "Кольцо ИИ", listOf("carousel" to "карусель", "flow" to "перелив", "stock" to "как в стоке")),
    Triple("ai_screen", "Экран ИИ", listOf("dots" to "четыре точки", "eq" to "эквалайзер")),
    Triple("flash", "Вспышка команд", listOf("sweep" to "пробег", "white" to "белая", "color" to "цвет команды")),
    Triple("music", "Музыка на экране", listOf("spectrum" to "спектр", "scope" to "осциллограф", "clockbar" to "часы и полоска")),
)

private fun LedSettings.get(key: String) = when (key) {
    "volume_screen" -> volumeScreen
    "ai_ring" -> aiRing
    "ai_screen" -> aiScreen
    "flash" -> flash
    else -> music
}

private fun LedSettings.with(key: String, v: String) = when (key) {
    "volume_screen" -> copy(volumeScreen = v)
    "ai_ring" -> copy(aiRing = v)
    "ai_screen" -> copy(aiScreen = v)
    "flash" -> copy(flash = v)
    else -> copy(music = v)
}

@Composable
fun SettingsScreen(vm: StationViewModel, s: StationState, onSwitch: () -> Unit) {
    val info by vm.info.collectAsStateWithLifecycle()
    val address by vm.address.collectAsStateWithLifecycle()
    LazyColumn(Modifier.fillMaxSize(), contentPadding = ScreenPadding) {
        s.volume?.let { v ->
            section("Звук")
            item(key = "sound") {
                Group {
                    GroupItem {
                        Text("Шаг колёсика", style = MaterialTheme.typography.bodyLarge)
                        Row(
                            horizontalArrangement = Arrangement.spacedBy(ButtonGroupDefaults.ConnectedSpaceBetween),
                            modifier = Modifier.fillMaxWidth().padding(top = 8.dp),
                        ) {
                            (1..5).forEach { n ->
                                ToggleButton(
                                    checked = v.knobStep == n,
                                    onCheckedChange = { vm.knobStep(n) },
                                    shapes = when (n) {
                                        1 -> ButtonGroupDefaults.connectedLeadingButtonShapes()
                                        5 -> ButtonGroupDefaults.connectedTrailingButtonShapes()
                                        else -> ButtonGroupDefaults.connectedMiddleButtonShapes()
                                    },
                                    modifier = Modifier.weight(1f),
                                ) { Text("$n") }
                            }
                        }
                    }
                }
            }
        }

        section("Ассистент")
        item(key = "assistant") { AssistantGroup(vm, s) }

        section("Быстрые команды")
        item(key = "quick") {
            Group {
                val q = s.quick
                if (!q.available) {
                    GroupItem { Muted("Недоступны: " + q.error.ifBlank { "модель Яндекса не загружена" }) }
                } else {
                    SwitchRow("Включены", !q.off, { vm.quickOff(!it) }, note = "работают без слова-пробуждения и без сети")
                    q.groups.forEach { g -> SwitchRow(g.words, g.on, { vm.quickGroup(g.id, it) }, enabled = !q.off) }
                }
            }
        }

        s.bluetooth?.let { bt ->
            section("Bluetooth")
            item(key = "bt") { BluetoothGroup(vm, bt) }
        }

        s.airplay?.let { ap ->
            section("AirPlay")
            item(key = "airplay") { AirPlayGroup(vm, ap) }
        }

        section("Проверка срабатываний")
        item(key = "judge") {
            val j = s.judge
            Group {
                SwitchRow(
                    "Проверять через Gemini",
                    s.settings.judge,
                    vm::judge,
                    note = when {
                        !j.available -> "Нет ключа, запустите ./setup"
                        !j.on -> "выключено"
                        j.pending > 0 -> "в очереди ${j.pending}"
                        else -> null
                    },
                    enabled = j.available,
                )
                if (j.available) {
                    val ids = j.models.map { it.id to (it.id + if (it.note.isNotBlank()) " — ${it.note}" else "") }
                        .let { if (j.model.isNotBlank() && it.none { p -> p.first == j.model }) it + (j.model to j.model) else it }
                    ChoiceRow("Модель проверки", j.model, ids, vm::judgeModel)
                }
                SwitchRow("Отменённую вами команду сразу считать ложной", s.settings.autoFalseUndo, vm::autoFalseUndo)
            }
        }

        if (info?.features?.get("led") == true) {
            section("Экран и кольцо")
            item(key = "led") { LedGroup(vm) }
        }

        section("Станция")
        item(key = "station") {
            Group {
                FieldRow(s.station.ifBlank { "Станция" }, note = address?.removePrefix("http://")) {
                    TextButton(onClick = onSwitch) { Text("Сменить") }
                }
                FieldRow("API", note = "версия ${info?.apiVersion ?: "?"}")
            }
        }
    }
}

@Composable
private fun AssistantGroup(vm: StationViewModel, s: StationState) {
    val a = s.assistant
    Group {
        if (!a.available) {
            GroupItem { Muted("Нет ключа Gemini. Запустите ./setup, он спросит ключ.") }
            return@Group
        }
        FieldRow(
            "Spotify",
            note = when (a.spotifyLinked) {
                null -> "проверяю"
                true -> "привязан"
                false -> "не привязан, запустите ./setup"
            },
        )
        if (a.piperMissing) {
            GroupItem { Text("Piper не запустился, ответы идут голосом Gemini.", color = MaterialTheme.colorScheme.tertiary) }
        }
        if (a.liveModel.isNotBlank()) FieldRow("Модель разговора", note = a.liveModel)
        val models = listOf("" to "как у проверки (${a.defaultModel})") +
            s.judge.models.map { it.id to it.id } +
            (if (a.settings.model.isNotBlank() && s.judge.models.none { it.id == a.settings.model }) listOf(a.settings.model to a.settings.model) else emptyList())
        ChoiceRow("Запасная модель", a.settings.model, models, { vm.assistant("model", it) }, note = "если Live недоступен")
        ChoiceRow(
            "Озвучка запасной модели",
            a.settings.tts,
            listOf("gemini" to "Gemini: живее, через интернет", "piper" to "Piper: на колонке, без интернета"),
            { vm.assistant("tts", it) },
        )
        if (a.settings.tts != "piper") {
            TextSetting("Голос", a.settings.voice, "Kore") { vm.assistant("voice", it) }
        }
        TextSetting("Город для погоды", a.settings.city, "Москва") { vm.assistant("city", it) }
    }
}

/** A text field that saves on Done or the save button, not on every key. */
@Composable
private fun TextSetting(label: String, value: String, placeholder: String, onSave: (String) -> Unit) {
    var text by remember(value) { mutableStateOf(value) }
    val dirty = text.trim() != value
    GroupItem {
        OutlinedTextField(
            text, { text = it.take(64) },
            label = { Text(label) }, placeholder = { Text(placeholder) },
            singleLine = true, shape = RoundedCornerShape(16.dp),
            keyboardOptions = KeyboardOptions(imeAction = ImeAction.Done),
            keyboardActions = KeyboardActions(onDone = { if (dirty) onSave(text.trim()) }),
            trailingIcon = if (dirty) ({ TextButton(onClick = { onSave(text.trim()) }) { Text("Сохранить") } }) else null,
            modifier = Modifier.fillMaxWidth(),
        )
    }
}

@Composable
private fun BluetoothGroup(vm: StationViewModel, bt: Bluetooth) {
    Group {
        if (bt.error.isNotBlank()) GroupItem { Text(bt.error, color = MaterialTheme.colorScheme.error) }
        SwitchRow("Bluetooth", bt.on, vm::bluetoothOn, note = "колонка как приёмник звука для телефона")
        FieldRow(
            "Видимость",
            note = if (bt.visible) "видна до ${clockOrDate(bt.visibleUntil)}" else "найдите «${bt.name}» в настройках Bluetooth телефона",
        ) {
            FilledTonalButton(onClick = vm::bluetoothVisible, shapes = ButtonDefaults.shapes()) {
                Text(if (bt.visible) "Продлить" else "Сделать видимой")
            }
        }
        if (bt.on) TextSetting("Имя", bt.name, "LibreStation") { vm.bluetoothName(it) }
        bt.devices.forEach { d ->
            FieldRow(
                d.name.ifBlank { d.addr },
                note = when {
                    d.playing -> "играет"
                    d.connected -> "подключено"
                    else -> d.addr
                },
                noteColor = if (d.connected) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurfaceVariant,
            ) {
                Icon(
                    if (d.connected) Icons.Outlined.BluetoothConnected else Icons.Outlined.Bluetooth,
                    null,
                    tint = if (d.connected) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurfaceVariant,
                )
                IconButton(onClick = { vm.bluetoothForget(d.addr) }) { Icon(Icons.Outlined.Delete, "Забыть ${d.name}") }
            }
        }
    }
}

@Composable
private fun AirPlayGroup(vm: StationViewModel, ap: org.librestation.app.net.AirPlay) {
    Group {
        if (ap.error.isNotBlank()) GroupItem { Text(ap.error, color = MaterialTheme.colorScheme.error) }
        SwitchRow("AirPlay 2", ap.on, vm::airplayOn, note = "приём звука с iPhone, iPad и Mac")
        if (ap.on) TextSetting("Имя", ap.name, "LibreStation") { vm.airplayName(it) }
        val statusText = when {
            ap.active -> listOf(
                ap.client.ifBlank { "Подключён" },
                if (ap.playing) "играет" else "пауза",
                ap.track,
            ).filter { it.isNotBlank() }.joinToString(" · ")
            ap.on -> "Не подключён"
            else -> "Выключен"
        }
        FieldRow(
            "Сессия",
            note = statusText,
            noteColor = if (ap.active) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurfaceVariant,
        ) {
            FilledTonalButton(
                onClick = vm::airplayDisconnect,
                enabled = ap.active,
                shapes = ButtonDefaults.shapes(),
            ) {
                Text("Отключить")
            }
        }
    }
}

@Composable
private fun LedGroup(vm: StationViewModel) {
    val led by vm.led.collectAsStateWithLifecycle()
    val ledError by vm.ledError.collectAsStateWithLifecycle()
    LaunchedEffect(Unit) { vm.refreshLed() }
    Group {
        val l = led
        if (ledError || l == null) {
            GroupItem {
                Muted(if (ledError) "Сервис экрана не отвечает, настройки сейчас недоступны." else "Загружаю…")
            }
            return@Group
        }
        LED_FIELDS.forEach { (key, label, opts) ->
            ChoiceRow(label, l.settings.get(key), opts, { vm.ledSettings(l.settings.with(key, it)) })
        }
        val auto = l.settings.brightness == 0
        SwitchRow("Яркость подбирается сама", auto, { vm.ledSettings(l.settings.copy(brightness = if (it) 0 else 30)) })
        if (!auto) {
            var b by remember(l.settings.brightness) { mutableFloatStateOf(l.settings.brightness.toFloat()) }
            GroupItem {
                Text("Яркость экрана: ${b.toInt()}%", style = MaterialTheme.typography.bodyLarge)
                Slider(
                    value = b,
                    onValueChange = { b = it },
                    onValueChangeFinished = { vm.ledSettings(l.settings.copy(brightness = b.toInt().coerceIn(1, 100))) },
                    valueRange = 1f..100f,
                )
            }
        }
        FieldRow("Режим ИИ", note = "показать, как выглядит ассистент за работой") {
            FilledTonalButton(onClick = { vm.ledAi(!l.ai) }, shapes = ButtonDefaults.shapes()) {
                Text(if (l.ai) "Скрыть" else "Показать")
            }
        }
    }
}


package org.librestation.app.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Add
import androidx.compose.material.icons.filled.Pause
import androidx.compose.material.icons.filled.PlayArrow
import androidx.compose.material.icons.outlined.Close
import androidx.compose.material.icons.outlined.Delete
import androidx.compose.material.icons.outlined.NotificationsActive
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.ButtonGroupDefaults
import androidx.compose.material3.ExtendedFloatingActionButton
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.FilledTonalIconButton
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.IconButtonDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TimePicker
import androidx.compose.material3.ToggleButton
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.material3.rememberTimePickerState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import kotlinx.coroutines.delay
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import kotlinx.serialization.json.putJsonArray
import org.librestation.app.StationViewModel
import org.librestation.app.net.Alarm
import org.librestation.app.net.StationState
import org.librestation.app.net.Timer

private val DAYS = listOf("Пн", "Вт", "Ср", "Чт", "Пт", "Сб", "Вс")

private val MUSIC_KINDS = listOf(
    "any" to "Что найдётся",
    "track" to "Трек",
    "artist" to "Артист",
    "album" to "Альбом",
    "playlist" to "Плейлист",
    "my_playlist" to "Мой плейлист",
    "liked" to "Любимые треки",
)

@Composable
fun AlarmsScreen(vm: StationViewModel, s: StationState) {
    val alarms = s.alarms
    var editing by remember { mutableStateOf<Alarm?>(null) }
    var creating by rememberSaveable { mutableStateOf(false) }

    Box(Modifier.fillMaxSize()) {
        LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(start = 16.dp, end = 16.dp, top = 8.dp, bottom = 96.dp)) {
            if (alarms?.ring?.error?.isNotBlank() == true) {
                item { Banner("Не удалось прочитать или сохранить будильники: ${alarms.ring.error}", error = true) }
            }
            section("Таймеры")
            item(key = "timers") {
                Group {
                    alarms?.timers.orEmpty().forEach { TimerRow(vm, it) }
                    NewTimer(vm)
                }
            }
            section("Будильники")
            item(key = "alarms") {
                Group {
                    val list = alarms?.alarms.orEmpty()
                    if (list.isEmpty()) GroupItem { Muted("Будильников нет.") }
                    list.forEach { a -> AlarmRow(vm, a, onEdit = { editing = a }) }
                }
            }
            item(key = "test") {
                Spacer(Modifier.height(12.dp))
                OutlinedButton(onClick = vm::ringTest, modifier = Modifier.fillMaxWidth()) {
                    Icon(Icons.Outlined.NotificationsActive, null, Modifier.padding(end = 8.dp))
                    Text("Проверить звонок")
                }
            }
        }
        ExtendedFloatingActionButton(
            onClick = { creating = true },
            icon = { Icon(Icons.Filled.Add, null) },
            text = { Text("Будильник") },
            modifier = Modifier.align(Alignment.BottomEnd).padding(16.dp),
        )
    }

    if (creating || editing != null) {
        AlarmSheet(
            vm = vm,
            alarm = editing,
            onDismiss = { creating = false; editing = null },
        )
    }
}

@Composable
private fun TimerRow(vm: StationViewModel, t: Timer) {
    var now by remember { mutableLongStateOf(System.currentTimeMillis()) }
    LaunchedEffect(t.endsAt, t.paused) {
        while (!t.paused) {
            now = System.currentTimeMillis()
            delay(1000 - now % 1000)
        }
    }
    val left = if (t.paused || t.endsAt.isBlank()) t.left.toLong()
    else (parseTime(t.endsAt)?.toInstant()?.toEpochMilli()?.minus(now)?.div(1000) ?: t.left.toLong())
    val frac = if (t.seconds > 0) (left.toFloat() / t.seconds).coerceIn(0f, 1f) else 0f

    GroupItem {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Column(Modifier.weight(1f)) {
                Text(mmss(left), style = MaterialTheme.typography.displaySmall.copy(fontWeight = FontWeight.Medium))
                Muted(listOf(t.title, if (t.paused) "на паузе" else null).filter { !it.isNullOrBlank() }.joinToString(" · ").ifBlank { "таймер на ${mmss(t.seconds.toLong())}" })
            }
            FilledTonalIconButton(onClick = { vm.pauseTimer(t.id, !t.paused) }, shapes = IconButtonDefaults.shapes()) {
                Icon(if (t.paused) Icons.Filled.PlayArrow else Icons.Filled.Pause, if (t.paused) "Продолжить" else "Пауза")
            }
            IconButton(onClick = { vm.deleteTimer(t.id) }) { Icon(Icons.Outlined.Close, "Отменить") }
        }
        androidx.compose.material3.LinearWavyProgressIndicator(
            progress = { frac },
            modifier = Modifier.fillMaxWidth().padding(top = 12.dp),
        )
    }
}

@Composable
private fun NewTimer(vm: StationViewModel) {
    var minutes by rememberSaveable { mutableStateOf("10") }
    var seconds by rememberSaveable { mutableStateOf("0") }
    var title by rememberSaveable { mutableStateOf("") }
    GroupItem {
        Text("Новый таймер", style = MaterialTheme.typography.titleMedium)
        FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), modifier = Modifier.padding(top = 8.dp)) {
            listOf(1, 3, 5, 10, 15, 30).forEach { m ->
                FilledTonalButton(onClick = { vm.startTimer(m * 60, title.trim()) }, shapes = ButtonDefaults.shapes()) { Text("$m мин") }
            }
        }
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically,
            modifier = Modifier.padding(top = 8.dp)) {
            NumberField(minutes, { minutes = it }, "мин", Modifier.weight(1f))
            NumberField(seconds, { seconds = it }, "с", Modifier.weight(1f))
        }
        OutlinedTextField(
            title, { title = it.take(60) }, label = { Text("Название") }, placeholder = { Text("необязательно") },
            singleLine = true, shape = RoundedCornerShape(16.dp), modifier = Modifier.fillMaxWidth().padding(top = 8.dp),
        )
        val total = (minutes.toIntOrNull() ?: 0) * 60 + (seconds.toIntOrNull() ?: 0)
        Button(
            onClick = { vm.startTimer(total, title.trim()) },
            enabled = total > 0,
            shapes = ButtonDefaults.shapes(),
            modifier = Modifier.fillMaxWidth().padding(top = 12.dp),
        ) { Text("Запустить") }
    }
}

@Composable
private fun NumberField(value: String, onChange: (String) -> Unit, label: String, modifier: Modifier = Modifier) {
    OutlinedTextField(
        value, { v -> onChange(v.filter(Char::isDigit).take(4)) },
        label = { Text(label) }, singleLine = true, shape = RoundedCornerShape(16.dp),
        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number), modifier = modifier,
    )
}

private fun daysLabel(a: Alarm): String = when {
    a.days.size == 7 -> "каждый день"
    a.days.sorted() == listOf(1, 2, 3, 4, 5) -> "по будням"
    a.days.sorted() == listOf(6, 7) -> "по выходным"
    a.days.isNotEmpty() -> a.days.sorted().joinToString(", ") { DAYS.getOrElse(it - 1) { "?" } }
    a.date.isNotBlank() -> a.date
    else -> "один раз"
}

@Composable
private fun AlarmRow(vm: StationViewModel, a: Alarm, onEdit: () -> Unit) {
    val music = a.musicItem?.let { listOf(it.name, it.artist).filter(String::isNotBlank).joinToString(", ") } ?: a.music
    GroupItem(onClick = onEdit) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Column(Modifier.weight(1f)) {
                Text(
                    "%d:%02d".format(a.hour, a.minute),
                    style = MaterialTheme.typography.displayMedium.copy(fontWeight = FontWeight.Medium),
                    color = if (a.next.isBlank()) MaterialTheme.colorScheme.onSurfaceVariant else MaterialTheme.colorScheme.onSurface,
                )
                Muted(listOf(daysLabel(a), a.title, music.takeIf { it.isNotBlank() }?.let { "музыка: $it" }).filter { !it.isNullOrBlank() }.joinToString(" · "))
                Muted(if (a.next.isBlank()) "выключен" else "зазвонит ${whenNext(a.next)}")
            }
            Switch(checked = !a.disabled, onCheckedChange = { vm.alarmEnabled(a.id, it) })
        }
    }
}

@Composable
private fun AlarmSheet(vm: StationViewModel, alarm: Alarm?, onDismiss: () -> Unit) {
    val sounds by vm.sounds.collectAsStateWithLifecycle()
    val sheet = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    val time = rememberTimePickerState(alarm?.hour ?: 7, alarm?.minute ?: 0, is24Hour = true)
    var days by remember { mutableStateOf(alarm?.days?.toSet() ?: emptySet()) }
    var sound by remember { mutableStateOf(alarm?.sound?.ifBlank { null } ?: sounds.firstOrNull()?.name.orEmpty()) }
    var kind by remember { mutableStateOf(alarm?.musicItem?.kind?.ifBlank { null } ?: "any") }
    var music by remember { mutableStateOf(alarm?.music.orEmpty()) }
    var title by remember { mutableStateOf(alarm?.title.orEmpty()) }

    ModalBottomSheet(onDismissRequest = onDismiss, sheetState = sheet) {
        Column(
            Modifier.verticalScroll(rememberScrollState()).padding(horizontal = 24.dp).navigationBarsPadding(),
        ) {
            Text(if (alarm == null) "Новый будильник" else "Будильник", style = MaterialTheme.typography.headlineSmall)
            Spacer(Modifier.height(16.dp))
            Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) { TimePicker(time) }

            Text("Дни недели", style = MaterialTheme.typography.titleSmall, modifier = Modifier.padding(top = 8.dp))
            Muted("без дней прозвенит один раз")
            Row(
                horizontalArrangement = Arrangement.spacedBy(ButtonGroupDefaults.ConnectedSpaceBetween),
                modifier = Modifier.fillMaxWidth().padding(top = 8.dp),
            ) {
                DAYS.forEachIndexed { i, label ->
                    val d = i + 1
                    ToggleButton(
                        checked = d in days,
                        onCheckedChange = { days = if (it) days + d else days - d },
                        shapes = when (i) {
                            0 -> ButtonGroupDefaults.connectedLeadingButtonShapes()
                            DAYS.lastIndex -> ButtonGroupDefaults.connectedTrailingButtonShapes()
                            else -> ButtonGroupDefaults.connectedMiddleButtonShapes()
                        },
                        contentPadding = PaddingValues(0.dp),
                        modifier = Modifier.weight(1f),
                    ) { Text(label, maxLines = 1) }
                }
            }

            Spacer(Modifier.height(16.dp))
            if (sounds.isNotEmpty()) {
                Choice("Мелодия", sound, sounds.map { it.name to it.title.ifBlank { it.name } }, { sound = it })
                Spacer(Modifier.height(8.dp))
            }
            Choice("Музыка вместо мелодии", kind, MUSIC_KINDS, { kind = it })
            if (kind != "liked") {
                OutlinedTextField(
                    music, { music = it.take(300) },
                    label = { Text("Название или ссылка Spotify") },
                    supportingText = { Text("пусто — мелодия") },
                    singleLine = true, shape = RoundedCornerShape(16.dp),
                    modifier = Modifier.fillMaxWidth().padding(top = 8.dp),
                )
            }
            OutlinedTextField(
                title, { title = it.take(60) },
                label = { Text("Название") }, placeholder = { Text("необязательно") },
                singleLine = true, shape = RoundedCornerShape(16.dp),
                modifier = Modifier.fillMaxWidth().padding(top = 8.dp),
            )

            Row(Modifier.fillMaxWidth().padding(vertical = 20.dp), verticalAlignment = Alignment.CenterVertically) {
                if (alarm != null) {
                    TextButton(onClick = { vm.deleteAlarm(alarm.id); onDismiss() }) {
                        Icon(Icons.Outlined.Delete, null, Modifier.padding(end = 6.dp))
                        Text("Удалить")
                    }
                }
                Spacer(Modifier.weight(1f))
                TextButton(onClick = onDismiss) { Text("Отмена") }
                Spacer(Modifier.width(8.dp))
                Button(
                    onClick = {
                        val body = buildJsonObject {
                            put("hour", time.hour)
                            put("minute", time.minute)
                            putJsonArray("days") { days.sorted().forEach { add(JsonPrimitive(it)) } }
                            put("title", title.trim())
                            put("music", if (kind == "liked") "" else music.trim())
                            put("music_kind", kind)
                            if (sound.isNotBlank()) put("sound", sound)
                            put("disabled", false)
                        }
                        vm.saveAlarm(alarm?.id, body)
                        onDismiss()
                    },
                    shapes = ButtonDefaults.shapes(),
                ) { Text(if (alarm == null) "Поставить" else "Сохранить") }
            }
        }
    }
}

package org.librestation.app.ui

import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Add
import androidx.compose.material.icons.filled.Mic
import androidx.compose.material.icons.filled.PlayArrow
import androidx.compose.material.icons.outlined.Close
import androidx.compose.material.icons.outlined.Delete
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.InputChip
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.LinearWavyProgressIndicator
import androidx.compose.material3.LoadingIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Slider
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import org.librestation.app.EnrollStep
import org.librestation.app.StationViewModel
import org.librestation.app.net.Enroll
import org.librestation.app.net.StationState
import org.librestation.app.net.Train
import org.librestation.app.net.Word

@Composable
fun WordsScreen(vm: StationViewModel, s: StationState) {
    val live by vm.live.collectAsStateWithLifecycle()
    var naming by rememberSaveable { mutableStateOf(false) }
    DisposableEffect(Unit) {
        vm.wantLive(true)
        onDispose { vm.wantLive(false) }
    }

    LazyColumn(Modifier.fillMaxSize(), contentPadding = ScreenPadding, verticalArrangement = Arrangement.spacedBy(12.dp)) {
        if (s.train.active || s.train.error.isNotBlank()) {
            item(key = "train") { TrainingCard(s.train) }
        }
        val enroll = s.enroll
        if (enroll != null) {
            item(key = "wizard") { EnrollWizard(vm, enroll) }
        } else {
            item(key = "add") {
                Button(
                    onClick = { naming = true },
                    enabled = !s.train.active,
                    shapes = ButtonDefaults.shapes(),
                    modifier = Modifier.fillMaxWidth().height(ButtonDefaults.MediumContainerHeight),
                    contentPadding = ButtonDefaults.contentPaddingFor(ButtonDefaults.MediumContainerHeight),
                ) {
                    Icon(Icons.Filled.Add, null, Modifier.padding(end = 8.dp))
                    Text("Добавить слово", style = ButtonDefaults.textStyleFor(ButtonDefaults.MediumContainerHeight))
                }
            }
        }

        if (s.stockWake.words.isNotEmpty()) {
            item(key = "stock") {
                Group {
                    s.stockWake.words.forEach { w ->
                        SwitchRow(w.name, w.on, { vm.stockWake(w.id, it) }, note = "Готовое слово Яндекса, запись не нужна")
                    }
                }
            }
        }

        if (s.words.isEmpty() && enroll == null) {
            item { Centered { Muted("Своих слов пока нет. Запишите слово, и станция будет на него откликаться.") } }
        }
        items(s.words, key = { "w:" + it.id }) { w ->
            WordCard(vm, w, live?.scores?.get(w.id) ?: w.score, trainBusy = s.train.active)
        }
    }

    if (naming) {
        var name by rememberSaveable { mutableStateOf("") }
        AlertDialog(
            onDismissRequest = { naming = false },
            title = { Text("Новое слово") },
            text = {
                Column {
                    Muted("Имя слова. Если такое уже есть, станция его дозапишет.")
                    OutlinedTextField(
                        name, { name = it.take(40) }, singleLine = true, label = { Text("Например, Джарвис") },
                        shape = RoundedCornerShape(16.dp), modifier = Modifier.padding(top = 12.dp).fillMaxWidth(),
                    )
                }
            },
            confirmButton = {
                Button(onClick = { vm.enrollStart(name.trim()); naming = false }, enabled = name.isNotBlank()) { Text("Начать запись") }
            },
            dismissButton = { TextButton(onClick = { naming = false }) { Text("Отмена") } },
        )
    }
}

private fun stageLabel(stage: String) = when (stage) {
    "load" -> "загрузка записей"
    "embed" -> "признаки"
    "train" -> "обучение"
    "calibrate" -> "калибровка"
    else -> stage
}

@Composable
private fun TrainingCard(t: Train) {
    Surface(color = MaterialTheme.colorScheme.primaryContainer, shape = RoundedCornerShape(28.dp), modifier = Modifier.fillMaxWidth()) {
        Column(Modifier.padding(20.dp)) {
            if (t.active) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Text("Обучение «${t.name.ifBlank { t.word }}»", style = MaterialTheme.typography.titleMedium, modifier = Modifier.weight(1f))
                    Text(stageLabel(t.stage), style = MaterialTheme.typography.labelLarge)
                }
                val frac by animateFloatAsState(t.frac.toFloat(), label = "train")
                LinearWavyProgressIndicator(progress = { frac }, modifier = Modifier.fillMaxWidth().padding(vertical = 12.dp))
                Text("Идёт на станции, приложение можно закрыть.", style = MaterialTheme.typography.bodySmall)
            } else {
                Text("Обучение не удалось: ${t.error}", color = MaterialTheme.colorScheme.error)
            }
        }
    }
}

@Composable
private fun WordCard(vm: StationViewModel, w: Word, score: Float, trainBusy: Boolean) {
    var confirmDelete by remember { mutableStateOf(false) }
    var sens by remember(w.sensitivity) { mutableFloatStateOf(w.sensitivity) }
    val threshold = (w.threshold - sens).coerceIn(0.05f, 0.99f)
    val scoreAnim by animateFloatAsState(score.coerceIn(0f, 1f), label = "score")

    Group {
        GroupItem {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f)) {
                    Text(w.name, style = MaterialTheme.typography.headlineSmall.copy(fontWeight = FontWeight.Medium))
                    Muted("действие: ${actionLabel(w.action)}")
                }
                Switch(checked = w.enabled, onCheckedChange = { vm.wordEnabled(w.id, it) })
            }
            if (w.enabled) {
                // Live confidence against the firing threshold.
                LinearProgressIndicator(
                    progress = { scoreAnim },
                    color = if (score >= threshold) MaterialTheme.colorScheme.tertiary else MaterialTheme.colorScheme.primary,
                    modifier = Modifier.fillMaxWidth().padding(top = 12.dp).height(8.dp),
                    drawStopIndicator = {},
                )
                Muted("сейчас ${(score * 100).toInt()}%, порог ${(threshold * 100).toInt()}%", Modifier.padding(top = 4.dp))
            }
            FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(6.dp),
                modifier = Modifier.padding(top = 10.dp)) {
                Tag("узнаёт ${(w.recall * 100).toInt()}%")
                Tag("ложных %.1f в час".format(w.falsePerHour))
                Tag("записей ${w.takes}")
                Tag("ложных записей ${w.falseClips}")
                if (w.newFalses > 0) Tag("новых ${w.newFalses} из 10", MaterialTheme.colorScheme.tertiaryContainer)
            }
            w.notes.forEach { n ->
                Text(n, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.tertiary, modifier = Modifier.padding(top = 6.dp))
            }
        }
        GroupItem {
            Text("Чувствительность", style = MaterialTheme.typography.titleSmall)
            Row(verticalAlignment = Alignment.CenterVertically) {
                Muted("реже")
                Slider(
                    value = sens,
                    onValueChange = { sens = (Math.round(it * 20) / 20f) },
                    onValueChangeFinished = { vm.wordSensitivity(w.id, sens) },
                    valueRange = -0.3f..0.3f,
                    steps = 11,
                    modifier = Modifier.weight(1f).padding(horizontal = 12.dp),
                )
                Muted("чаще")
            }
            Spacer(Modifier.height(8.dp))
            Choice("Действие", w.action.ifBlank { "none" }, ACTIONS, { vm.wordAction(w.id, it) })
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp), modifier = Modifier.padding(top = 12.dp)) {
                FilledTonalButton(onClick = { vm.enrollStart(w.name) }, enabled = !trainBusy, shapes = ButtonDefaults.shapes()) {
                    Icon(Icons.Filled.Mic, null, Modifier.padding(end = 6.dp)); Text("Дозаписать")
                }
                OutlinedButton(onClick = { vm.retrain(w.id) }, enabled = !trainBusy, shapes = ButtonDefaults.shapes()) {
                    Icon(Icons.Outlined.Refresh, null, Modifier.padding(end = 6.dp)); Text("Переобучить")
                }
                Spacer(Modifier.weight(1f))
                IconButton(onClick = { confirmDelete = true }) { Icon(Icons.Outlined.Delete, "Удалить слово") }
            }
        }
    }

    if (confirmDelete) {
        AlertDialog(
            onDismissRequest = { confirmDelete = false },
            title = { Text("Удалить «${w.name}»?") },
            text = { Text("Слово удалится со всеми записями. Это нельзя отменить.") },
            confirmButton = {
                Button(
                    onClick = { vm.deleteWord(w.id); confirmDelete = false },
                    colors = ButtonDefaults.buttonColors(containerColor = MaterialTheme.colorScheme.error),
                ) { Text("Удалить") }
            },
            dismissButton = { TextButton(onClick = { confirmDelete = false }) { Text("Отмена") } },
        )
    }
}

@Composable
private fun EnrollWizard(vm: StationViewModel, e: Enroll) {
    val ui by vm.enroll.collectAsStateWithLifecycle()
    val playing by vm.playing.collectAsStateWithLifecycle()
    var action by rememberSaveable { mutableStateOf("assistant") }
    val busy = ui.running != null

    Group {
        GroupItem(color = MaterialTheme.colorScheme.secondaryContainer) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text("Новая запись «${e.name}»", style = MaterialTheme.typography.titleLarge, modifier = Modifier.weight(1f))
                TextButton(onClick = vm::enrollCancel, enabled = !busy) {
                    Icon(Icons.Outlined.Close, null, Modifier.padding(end = 4.dp)); Text("Бросить")
                }
            }
        }

        Step(1, "Шум комнаты", done = e.hasAmbient) {
            Muted("8 секунд станция слушает обычный фон. Молчите; телевизор и музыку оставьте, если они обычно играют.")
            StepAction(
                label = if (e.hasAmbient) "Записать фон заново" else "Записать фон",
                running = ui.running == EnrollStep.Ambient,
                runningLabel = "Слушаю фон…",
                enabled = !busy,
                primary = !e.hasAmbient,
                onClick = vm::enrollAmbient,
            )
            ui.ambientLevel?.let { Muted("Фон: %.0f dB".format(it)) }
        }

        Step(2, "Произнесите слово", done = e.takes.size >= e.minTakes) {
            Muted("Нажмите «Записать» и после «Говорите!» скажите слово один раз. Нужно минимум ${e.minTakes}, лучше 10–15: из разных мест комнаты, громче и тише, разными людьми.")
            val takeRunning = ui.running == EnrollStep.Take
            if (takeRunning) {
                Surface(color = MaterialTheme.colorScheme.tertiary, contentColor = MaterialTheme.colorScheme.onTertiary,
                    shape = RoundedCornerShape(20.dp), modifier = Modifier.fillMaxWidth().padding(top = 12.dp)) {
                    Row(Modifier.padding(16.dp), verticalAlignment = Alignment.CenterVertically) {
                        LoadingIndicator(Modifier.size(40.dp), color = MaterialTheme.colorScheme.onTertiary)
                        Text("Говорите!", style = MaterialTheme.typography.headlineSmall, modifier = Modifier.padding(start = 12.dp))
                    }
                }
            } else {
                StepAction("Записать", false, "", enabled = !busy && e.hasAmbient, primary = true, onClick = vm::enrollTake)
            }
            if (ui.takeMessage.isNotBlank()) {
                Text(ui.takeMessage, style = MaterialTheme.typography.bodyMedium,
                    color = if (ui.takeOk) MaterialTheme.colorScheme.onSurfaceVariant else MaterialTheme.colorScheme.error,
                    modifier = Modifier.padding(top = 6.dp))
            }
            if (e.takes.isNotEmpty()) {
                Muted("Записано ${e.takes.size} из ${e.minTakes}", Modifier.padding(top = 8.dp))
                FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), modifier = Modifier.padding(top = 4.dp)) {
                    e.takes.forEachIndexed { i, secs ->
                        val url = vm.api?.enrollTakeUrl(i)
                        InputChip(
                            selected = playing == url,
                            onClick = { url?.let(vm::play) },
                            label = { Text("%.1f с".format(secs)) },
                            leadingIcon = { Icon(Icons.Filled.PlayArrow, null, Modifier.size(18.dp)) },
                            enabled = !busy,
                            shape = CircleShape,
                        )
                        IconButton(onClick = { vm.enrollDeleteTake(i) }, enabled = !busy, modifier = Modifier.size(32.dp)) {
                            Icon(Icons.Outlined.Delete, "Удалить запись ${i + 1}", Modifier.size(18.dp))
                        }
                    }
                }
            }
        }

        Step(3, "Обычная речь, по желанию", done = e.speechSecs > 0) {
            Muted("20 секунд читайте вслух. Так станция научится не путать слово с вашей речью.")
            Surface(color = MaterialTheme.colorScheme.surfaceContainerHighest, shape = RoundedCornerShape(16.dp),
                modifier = Modifier.fillMaxWidth().padding(top = 8.dp)) {
                Text(
                    "Сегодня обещали тёплую погоду, поэтому мы решили погулять в парке. Вечером нужно купить хлеб, " +
                        "молоко и что-нибудь к чаю. Позвоню маме и спрошу, как у неё дела. Завтра рано вставать, так что " +
                        "лягу пораньше и почитаю книгу.",
                    style = MaterialTheme.typography.bodyMedium,
                    modifier = Modifier.padding(12.dp),
                )
            }
            StepAction("Читать 20 секунд", ui.running == EnrollStep.Speech, "Читайте вслух…", enabled = !busy, primary = false,
                onClick = vm::enrollSpeech)
        }

        Step(4, "Обучение", done = ui.trainStarted) {
            Muted("Около 2–3 минут на станции. Приложение можно закрыть.")
            Spacer(Modifier.height(8.dp))
            Choice("Действие по слову", action, ACTIONS, { action = it })
            StepAction("Обучить", ui.running == EnrollStep.Train, "Запускаю…", enabled = !busy && e.takes.size >= e.minTakes,
                primary = true, onClick = { vm.enrollTrain(action) })
        }
    }
}

@Composable
private fun Step(n: Int, title: String, done: Boolean, content: @Composable () -> Unit) {
    GroupItem {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Surface(
                color = if (done) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.surfaceContainerHighest,
                contentColor = if (done) MaterialTheme.colorScheme.onPrimary else MaterialTheme.colorScheme.onSurface,
                shape = CircleShape,
                modifier = Modifier.size(28.dp),
            ) {
                Column(verticalArrangement = Arrangement.Center, horizontalAlignment = Alignment.CenterHorizontally) {
                    Text(if (done) "✓" else "$n", style = MaterialTheme.typography.labelLarge)
                }
            }
            Spacer(Modifier.width(12.dp))
            Text(title, style = MaterialTheme.typography.titleMedium)
        }
        Column(Modifier.padding(top = 8.dp, start = 40.dp)) { content() }
    }
}

@Composable
private fun StepAction(
    label: String,
    running: Boolean,
    runningLabel: String,
    enabled: Boolean,
    primary: Boolean,
    onClick: () -> Unit,
) {
    Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.padding(top = 12.dp)) {
        if (running) {
            LoadingIndicator(Modifier.size(36.dp))
            Text(runningLabel, style = MaterialTheme.typography.bodyLarge, modifier = Modifier.padding(start = 8.dp))
        } else if (primary) {
            Button(onClick = onClick, enabled = enabled, shapes = ButtonDefaults.shapes()) { Text(label) }
        } else {
            FilledTonalButton(onClick = onClick, enabled = enabled, shapes = ButtonDefaults.shapes()) { Text(label) }
        }
    }
}

package org.librestation.app.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.PlayArrow
import androidx.compose.material.icons.filled.Stop
import androidx.compose.material.icons.outlined.Gavel
import androidx.compose.material3.ButtonGroupDefaults
import androidx.compose.material3.FilledTonalIconToggleButton
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.ToggleButton
import androidx.compose.material3.ToggleButtonDefaults
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import org.librestation.app.StationViewModel
import org.librestation.app.net.Hit

@Composable
fun LogScreen(vm: StationViewModel) {
    val hits by vm.hits.collectAsStateWithLifecycle()
    LazyColumn(Modifier.fillMaxSize(), contentPadding = ScreenPadding) {
        item(key = "list") {
            Group {
                if (hits.isEmpty()) GroupItem { Muted("Срабатываний пока не было.") }
                hits.forEach { HitRow(vm, it) }
            }
        }
        item(key = "help") {
            Spacer(Modifier.padding(top = 16.dp))
            Muted(
                "Если команда сработала зря, отметьте «Ложное»: запись пойдёт в обучение, и после 10 новых ложных " +
                    "слово переобучится само. Через 10 с после срабатывания Gemini слушает запись: от 70% ставит " +
                    "«верное», до 30% — «ложное». Ваш выбор Gemini не меняет.",
                Modifier.padding(horizontal = 16.dp),
            )
        }
    }
}

@Composable
fun HitRow(vm: StationViewModel, h: Hit) {
    val playing by vm.playing.collectAsStateWithLifecycle()
    val url = vm.api?.hitAudioUrl(h.id)
    val undone = h.undone > 0
    GroupItem(color = if (h.verdict == "false") MaterialTheme.colorScheme.surfaceContainerLow else MaterialTheme.colorScheme.surfaceContainer) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Column(Modifier.weight(1f)) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Text(h.name.ifBlank { h.word }, style = MaterialTheme.typography.titleMedium)
                    Spacer(Modifier.width(8.dp))
                    Muted("${(h.score * 100).toInt()}%")
                }
                Muted(listOf(clockOrDate(h.at), actionLabel(h.action).takeIf { h.action.isNotBlank() }).filterNotNull().joinToString(" · "))
            }
            if (url != null && h.source != "yandex") {
                FilledTonalIconToggleButton(checked = playing == url, onCheckedChange = { vm.play(url) }) {
                    Icon(if (playing == url) Icons.Filled.Stop else Icons.Filled.PlayArrow, "Послушать")
                }
            }
        }
        FlowRow(
            horizontalArrangement = Arrangement.spacedBy(6.dp),
            verticalArrangement = Arrangement.spacedBy(6.dp),
            modifier = Modifier.padding(top = 8.dp),
        ) {
            if (!h.fired) Tag("не выполнено")
            if (h.debounced) Tag("повтор")
            if (h.playback) Tag("во время музыки")
            if (h.source == "yandex") Tag("быстрая команда")
            if (undone) Tag("отменено через %.0f с".format(h.undone), MaterialTheme.colorScheme.tertiaryContainer)
            h.judge?.let { j ->
                Tag("Gemini: ${(j.probability * 100).toInt()}%" + if (j.heard.isNotBlank()) " · «${j.heard}»" else "")
            }
            if (h.judgeError.isNotBlank()) Tag("проверка: ${h.judgeError}", MaterialTheme.colorScheme.errorContainer)
            if (h.error.isNotBlank()) Tag(h.error, MaterialTheme.colorScheme.errorContainer)
            if (h.auto && h.verdict.isNotBlank()) Tag("разметила станция")
        }
        if (h.source != "yandex") {
            Row(
                horizontalArrangement = Arrangement.spacedBy(ButtonGroupDefaults.ConnectedSpaceBetween),
                verticalAlignment = Alignment.CenterVertically,
                modifier = Modifier.padding(top = 10.dp),
            ) {
                ToggleButton(
                    checked = h.verdict == "false",
                    onCheckedChange = { vm.verdict(h.id, if (it) "false" else "ok") },
                    shapes = ButtonGroupDefaults.connectedLeadingButtonShapes(),
                    colors = ToggleButtonDefaults.colors(
                        checkedContainerColor = MaterialTheme.colorScheme.error,
                        checkedContentColor = MaterialTheme.colorScheme.onError,
                    ),
                ) {
                    Icon(Icons.Filled.Close, null, Modifier.padding(end = 6.dp))
                    Text("Ложное")
                }
                ToggleButton(
                    checked = h.verdict == "ok",
                    onCheckedChange = { vm.verdict(h.id, "ok") },
                    shapes = ButtonGroupDefaults.connectedTrailingButtonShapes(),
                    colors = ToggleButtonDefaults.colors(),
                ) {
                    Icon(Icons.Filled.Check, null, Modifier.padding(end = 6.dp))
                    Text("Верное")
                }
                Spacer(Modifier.weight(1f))
                IconButton(onClick = { vm.rejudge(h.id) }) { Icon(Icons.Outlined.Gavel, "Проверить через Gemini ещё раз") }
            }
        }
    }
}

@Composable
fun Tag(text: String, color: Color = MaterialTheme.colorScheme.secondaryContainer) {
    Surface(color = color, shape = RoundedCornerShape(8.dp)) {
        Text(text, style = MaterialTheme.typography.labelMedium, modifier = Modifier.padding(horizontal = 8.dp, vertical = 4.dp))
    }
}

package org.librestation.app.ui

import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Pause
import androidx.compose.material.icons.filled.PlayArrow
import androidx.compose.material.icons.filled.SkipNext
import androidx.compose.material.icons.filled.SkipPrevious
import androidx.compose.material.icons.filled.VolumeDown
import androidx.compose.material.icons.filled.VolumeUp
import androidx.compose.material3.ButtonGroup
import androidx.compose.material3.ButtonGroupDefaults
import androidx.compose.material3.CircularWavyProgressIndicator
import androidx.compose.material3.FilledIconButton
import androidx.compose.material3.FilledTonalIconButton
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButtonDefaults
import androidx.compose.material3.LoadingIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import org.librestation.app.StationViewModel
import org.librestation.app.net.StationState

@Composable
fun HomeScreen(vm: StationViewModel, s: StationState) {
    val live by vm.live.collectAsStateWithLifecycle()
    val hits by vm.hits.collectAsStateWithLifecycle()
    DisposableEffect(Unit) {
        vm.wantLive(true)
        onDispose { vm.wantLive(false) }
    }

    val volume = live?.volume ?: s.volume?.volume
    val assistantState = live?.assistant ?: s.assistant.status?.state.takeIf { s.assistant.available }
    val level = live?.level ?: s.audio.level

    LazyColumn(Modifier.fillMaxSize(), contentPadding = ScreenPadding) {
        item(key = "ring") {
            Column(Modifier.fillMaxWidth().padding(top = 8.dp), horizontalAlignment = Alignment.CenterHorizontally) {
                VolumeRing(volume, assistantState, level, s.audio.ok)
                if (!s.audio.ok && s.audio.error.isNotBlank()) {
                    Text(s.audio.error, color = MaterialTheme.colorScheme.error, textAlign = TextAlign.Center,
                        modifier = Modifier.padding(top = 8.dp))
                }
                Spacer(Modifier.height(24.dp))
                PlayerControls(
                    playing = s.player.playing,
                    hasVolume = s.volume != null,
                    onVolume = vm::volume,
                    onPlayer = vm::player,
                )
            }
        }

        if (s.train.active) {
            item(key = "train") {
                Spacer(Modifier.height(20.dp))
                Banner("Идёт обучение слова «${s.train.name.ifBlank { s.train.word }}»")
            }
        }

        section("Последнее срабатывание")
        item(key = "lasthit") {
            Group {
                val h = hits.firstOrNull()
                if (h == null) {
                    GroupItem { Muted("Пока не было. Скажите своё слово, и запись появится здесь.") }
                } else {
                    HitRow(vm, h)
                }
            }
        }

        if (s.assistant.available) {
            section("Ассистент")
            item(key = "assistant") {
                val st = s.assistant.status
                Group {
                    GroupItem {
                        if (st == null || (st.lastReply.isBlank() && st.lastHeard.isBlank() && st.lastError.isBlank())) {
                            Muted("Запросов пока не было. Скажите слово с действием «ассистент» и спросите что угодно.")
                        } else {
                            if (st.at.isNotBlank()) Muted(clockOrDate(st.at))
                            if (st.lastReply.isNotBlank()) {
                                Text("«${st.lastReply}»", style = MaterialTheme.typography.bodyLarge, modifier = Modifier.padding(top = 4.dp))
                            }
                            if (st.lastHeard.isNotBlank()) Muted("инструменты: ${st.lastHeard}", Modifier.padding(top = 4.dp))
                            if (st.lastError.isNotBlank()) {
                                Text(st.lastError, color = MaterialTheme.colorScheme.error, modifier = Modifier.padding(top = 4.dp))
                            }
                        }
                    }
                }
            }
        }

        if (s.quick.available) {
            item(key = "quick") {
                Spacer(Modifier.height(16.dp))
                Group {
                    SwitchRow(
                        "Быстрые команды",
                        checked = !s.quick.off,
                        onChange = { vm.quickOff(!it) },
                        note = "«стоп», «дальше» и другие без слова-пробуждения",
                    )
                }
            }
        }
    }
}

private fun stateLabel(assistant: String?, audioOk: Boolean) = when {
    !audioOk -> "нет звука"
    assistant == "listening" -> "слушаю"
    assistant == "thinking" -> "думаю"
    assistant == "speaking" -> "говорю"
    assistant == "followup" -> "слушаю ещё"
    else -> "громкость"
}

@Composable
private fun VolumeRing(volume: Int?, assistant: String?, level: Double, audioOk: Boolean) {
    val progress by animateFloatAsState((volume ?: 0) / 100f, MaterialTheme.motionScheme.defaultSpatialSpec(), label = "vol")
    // Microphone level as the wave's amplitude: -70 dBFS is calm, -20 is loud.
    val amp by animateFloatAsState(((level + 70) / 50).toFloat().coerceIn(0f, 1f), label = "amp")
    val active = assistant != null && assistant != "idle"
    val ring = if (active) MaterialTheme.colorScheme.tertiary else MaterialTheme.colorScheme.primary

    Box(Modifier.size(280.dp), contentAlignment = Alignment.Center) {
        CircularWavyProgressIndicator(
            progress = { progress },
            modifier = Modifier.fillMaxSize(),
            color = ring,
            trackColor = MaterialTheme.colorScheme.surfaceContainerHighest,
            amplitude = { amp.coerceAtLeast(0.15f) },
            wavelength = 36.dp,
            waveSpeed = 24.dp,
        )
        AnimatedContent(targetState = assistant == "thinking", label = "center") { thinking ->
            if (thinking) {
                LoadingIndicator(Modifier.size(120.dp), color = MaterialTheme.colorScheme.tertiary)
            } else {
                Column(horizontalAlignment = Alignment.CenterHorizontally) {
                    Text(
                        volume?.toString() ?: "–",
                        style = MaterialTheme.typography.displayLarge.copy(fontWeight = FontWeight.Bold),
                        color = MaterialTheme.colorScheme.onSurface,
                    )
                    Text(
                        stateLabel(assistant, audioOk),
                        style = MaterialTheme.typography.titleMedium,
                        color = if (active) MaterialTheme.colorScheme.tertiary else MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }
        }
    }
}

@Composable
private fun PlayerControls(playing: Boolean, hasVolume: Boolean, onVolume: (Int) -> Unit, onPlayer: (String) -> Unit) {
    ButtonGroup(
        overflowIndicator = {},
        horizontalArrangement = Arrangement.spacedBy(ButtonGroupDefaults.ConnectedSpaceBetween * 4, Alignment.CenterHorizontally),
        modifier = Modifier.fillMaxWidth(),
    ) {
        if (hasVolume) item(Icons.Filled.VolumeDown, "Тише") { onVolume(-5) }
        item(Icons.Filled.SkipPrevious, "Предыдущий трек") { onPlayer("prev") }
        customItem(
            buttonGroupContent = {
                val source = remember { MutableInteractionSource() }
                FilledIconButton(
                    onClick = { onPlayer(if (playing) "pause" else "play") },
                    shapes = IconButtonDefaults.shapes(),
                    interactionSource = source,
                    modifier = Modifier.size(IconButtonDefaults.largeContainerSize(IconButtonDefaults.IconButtonWidthOption.Wide))
                        .animateWidth(source),
                ) {
                    Icon(
                        if (playing) Icons.Filled.Pause else Icons.Filled.PlayArrow,
                        if (playing) "Пауза" else "Продолжить",
                        Modifier.size(IconButtonDefaults.largeIconSize),
                    )
                }
            },
            menuContent = {},
        )
        item(Icons.Filled.SkipNext, "Следующий трек") { onPlayer("next") }
        if (hasVolume) item(Icons.Filled.VolumeUp, "Громче") { onVolume(5) }
    }
}

private fun androidx.compose.material3.ButtonGroupScope.item(
    icon: ImageVector,
    label: String,
    onClick: () -> Unit,
) {
    customItem(
        buttonGroupContent = {
            val source = remember { MutableInteractionSource() }
            FilledTonalIconButton(
                onClick = onClick,
                shapes = IconButtonDefaults.shapes(),
                interactionSource = source,
                modifier = Modifier.size(IconButtonDefaults.mediumContainerSize()).animateWidth(source),
            ) { Icon(icon, label) }
        },
        menuContent = {},
    )
}

package org.librestation.app.ui

import androidx.activity.compose.BackHandler
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.List
import androidx.compose.material.icons.filled.Alarm
import androidx.compose.material.icons.filled.Home
import androidx.compose.material.icons.filled.Mic
import androidx.compose.material.icons.filled.Tune
import androidx.compose.material.icons.outlined.Alarm
import androidx.compose.material.icons.outlined.Home
import androidx.compose.material.icons.outlined.Mic
import androidx.compose.material.icons.outlined.SwapHoriz
import androidx.compose.material.icons.outlined.Tune
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.MediumFlexibleTopAppBar
import androidx.compose.material3.Scaffold
import androidx.compose.material3.ShortNavigationBar
import androidx.compose.material3.ShortNavigationBarItem
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.input.nestedscroll.nestedScroll
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import org.librestation.app.Link
import org.librestation.app.StationViewModel
import org.librestation.app.net.Alarms

enum class Tab(val title: String, val icon: ImageVector, val selected: ImageVector) {
    Home("Главная", Icons.Outlined.Home, Icons.Filled.Home),
    Alarms("Будильники", Icons.Outlined.Alarm, Icons.Filled.Alarm),
    Words("Слова", Icons.Outlined.Mic, Icons.Filled.Mic),
    Log("Журнал", Icons.AutoMirrored.Outlined.List, Icons.AutoMirrored.Outlined.List),
    Settings("Настройки", Icons.Outlined.Tune, Icons.Filled.Tune),
}

@Composable
fun StationApp(vm: StationViewModel) {
    val address by vm.address.collectAsStateWithLifecycle()
    var switching by rememberSaveable { mutableStateOf(false) }

    AnimatedContent(
        targetState = address == null || switching,
        transitionSpec = { fadeIn() togetherWith fadeOut() },
        label = "connect",
    ) { connect ->
        if (connect) {
            if (switching) BackHandler { switching = false }
            ConnectScreen(
                current = address,
                onConnect = { vm.connect(it); switching = false },
                onBack = if (address != null) ({ switching = false }) else null,
            )
        } else {
            MainScreen(vm, onSwitch = { switching = true })
        }
    }
}

@Composable
private fun MainScreen(vm: StationViewModel, onSwitch: () -> Unit) {
    val link by vm.link.collectAsStateWithLifecycle()
    val state by vm.state.collectAsStateWithLifecycle()
    val info by vm.info.collectAsStateWithLifecycle()
    var tab by rememberSaveable { mutableStateOf(Tab.Home) }
    val snackbar = remember { SnackbarHostState() }
    val scroll = TopAppBarDefaults.exitUntilCollapsedScrollBehavior()

    LaunchedEffect(Unit) {
        vm.messages.collect { snackbar.showSnackbar(it) }
    }

    val hasAlarms = info?.features?.get("alarms") != false
    val tabs = Tab.entries.filter { it != Tab.Alarms || hasAlarms }
    if (tab != Tab.Home) BackHandler { tab = Tab.Home }

    Scaffold(
        modifier = Modifier.nestedScroll(scroll.nestedScrollConnection),
        topBar = {
            MediumFlexibleTopAppBar(
                title = { Text(if (tab == Tab.Home) state?.station?.ifBlank { null } ?: info?.name ?: "Станция" else tab.title) },
                subtitle = {
                    Text(
                        when (val l = link) {
                            Link.Online -> if (tab == Tab.Home) "на связи" else state?.station.orEmpty()
                            Link.Connecting, Link.NoAddress -> "подключаюсь…"
                            is Link.Offline -> l.reason
                        },
                    )
                },
                actions = {
                    IconButton(onClick = onSwitch) { Icon(Icons.Outlined.SwapHoriz, "Другая станция") }
                },
                scrollBehavior = scroll,
            )
        },
        bottomBar = {
            ShortNavigationBar {
                tabs.forEach { t ->
                    ShortNavigationBarItem(
                        selected = tab == t,
                        onClick = { tab = t },
                        icon = { Icon(if (tab == t) t.selected else t.icon, null) },
                        label = { Text(t.title) },
                    )
                }
            }
        },
        snackbarHost = { SnackbarHost(snackbar) },
    ) { pad ->
        Column(Modifier.padding(pad).fillMaxSize()) {
            AnimatedVisibility(link is Link.Offline && state != null) {
                Banner("Нет связи со станцией. Подключаюсь снова.", Modifier.padding(horizontal = 16.dp, vertical = 4.dp), error = true)
            }
            RingBanner(state?.alarms, onSnooze = vm::ringSnooze, onStop = vm::ringStop)
            val s = state
            if (s == null) {
                ConnectingPlaceholder(link, onSwitch)
            } else {
                AnimatedContent(
                    targetState = tab,
                    transitionSpec = { (fadeIn() + slideInVertically { it / 24 }) togetherWith fadeOut() },
                    label = "tab",
                ) { t ->
                    when (t) {
                        Tab.Home -> HomeScreen(vm, s)
                        Tab.Alarms -> AlarmsScreen(vm, s)
                        Tab.Words -> WordsScreen(vm, s)
                        Tab.Log -> LogScreen(vm)
                        Tab.Settings -> SettingsScreen(vm, s, onSwitch)
                    }
                }
            }
        }
    }
}

@Composable
private fun RingBanner(alarms: Alarms?, onSnooze: () -> Unit, onStop: () -> Unit) {
    val ring = alarms?.ring
    AnimatedVisibility(ring != null && ring.ring.isNotBlank()) {
        val r = ring ?: return@AnimatedVisibility
        Surface(
            color = MaterialTheme.colorScheme.tertiaryContainer,
            contentColor = MaterialTheme.colorScheme.onTertiaryContainer,
            shape = RoundedCornerShape(28.dp),
            modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 8.dp),
        ) {
            Column(Modifier.padding(20.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                val what = if (r.ring == "timer") "Таймер" else "Будильник"
                Text(
                    listOf(what, r.title).filter { it.isNotBlank() }.joinToString(" · "),
                    style = MaterialTheme.typography.headlineSmall,
                )
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    if (r.ring != "timer") {
                        FilledTonalButton(onClick = onSnooze, modifier = Modifier.weight(1f)) { Text("Отложить") }
                    }
                    Button(
                        onClick = onStop,
                        modifier = Modifier.weight(1f),
                        colors = ButtonDefaults.buttonColors(
                            containerColor = MaterialTheme.colorScheme.tertiary,
                            contentColor = MaterialTheme.colorScheme.onTertiary,
                        ),
                    ) { Text("Выключить") }
                }
            }
        }
    }
}

@Composable
private fun ConnectingPlaceholder(link: Link, onSwitch: () -> Unit) {
    Column(
        Modifier.fillMaxSize().padding(32.dp),
        verticalArrangement = Arrangement.Center,
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        androidx.compose.material3.ContainedLoadingIndicator()
        Text(
            if (link is Link.Offline) link.reason else "Подключаюсь к станции",
            style = MaterialTheme.typography.titleMedium,
            modifier = Modifier.padding(top = 24.dp),
        )
        if (link is Link.Offline) {
            FilledTonalButton(onClick = onSwitch, modifier = Modifier.padding(top = 16.dp)) { Text("Другой адрес") }
        }
    }
}

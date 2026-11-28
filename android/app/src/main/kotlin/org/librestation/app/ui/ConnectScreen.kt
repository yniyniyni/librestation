package org.librestation.app.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.outlined.Speaker
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LoadingIndicator
import androidx.compose.material3.MaterialShapes
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.toShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import org.librestation.app.net.StationApi
import org.librestation.app.net.StationException
import org.librestation.app.net.discoverStations
import org.librestation.app.net.normalizeAddress

@Composable
fun ConnectScreen(current: String?, onConnect: (String) -> Unit, onBack: (() -> Unit)?) {
    val context = LocalContext.current
    val found by remember { discoverStations(context) }.collectAsState(initial = emptyList())
    var manual by rememberSaveable { mutableStateOf(current?.removePrefix("http://")?.removeSuffix(":8780") ?: "") }
    var error by remember { mutableStateOf<String?>(null) }
    var checking by remember { mutableStateOf<String?>(null) }
    val scope = rememberCoroutineScope()

    fun tryConnect(base: String) {
        if (checking != null) return
        checking = base
        error = null
        scope.launch {
            try {
                val info = StationApi(base).info()
                if (info.apiVersion != 1) error("Станция говорит на API ${info.apiVersion}, приложение знает только 1")
                onConnect(base)
            } catch (e: CancellationException) {
                throw e
            } catch (e: StationException) {
                error = e.message
            } catch (e: Exception) {
                error = if (e is IllegalStateException) e.message else "Не отвечает: ${base.removePrefix("http://")}"
            } finally {
                checking = null
            }
        }
    }

    Box(Modifier.fillMaxSize().safeDrawingPadding().imePadding()) {
        Column(
            Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(horizontal = 24.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            Row(Modifier.fillMaxWidth().height(56.dp), verticalAlignment = Alignment.CenterVertically) {
                if (onBack != null) {
                    IconButton(onClick = onBack) { Icon(Icons.AutoMirrored.Filled.ArrowBack, "Назад") }
                }
            }
            Spacer(Modifier.height(24.dp))
            Box(
                Modifier.size(132.dp)
                    .clip(MaterialShapes.Cookie9Sided.toShape())
                    .background(MaterialTheme.colorScheme.primaryContainer),
                contentAlignment = Alignment.Center,
            ) {
                Icon(
                    Icons.Outlined.Speaker,
                    null,
                    tint = MaterialTheme.colorScheme.onPrimaryContainer,
                    modifier = Modifier.size(56.dp),
                )
            }
            Spacer(Modifier.height(28.dp))
            Text("Найдите станцию", style = MaterialTheme.typography.displaySmall)
            Spacer(Modifier.height(8.dp))
            Muted("Телефон и колонка должны быть в одной сети. Станция объявляет себя через mDNS.")

            Spacer(Modifier.height(28.dp))
            Group {
                if (found.isEmpty()) {
                    GroupItem {
                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(16.dp)) {
                            LoadingIndicator(Modifier.size(40.dp))
                            Muted("Ищу станции в сети…")
                        }
                    }
                }
                found.forEach { s ->
                    FieldRow(
                        title = s.name,
                        note = "${s.host}:${s.port}",
                        onClick = { tryConnect(s.base) },
                    ) {
                        if (checking == s.base) LoadingIndicator(Modifier.size(32.dp))
                    }
                }
            }

            SectionTitle("Или адрес вручную", Modifier.align(Alignment.Start))
            OutlinedTextField(
                value = manual,
                onValueChange = { manual = it; error = null },
                label = { Text("IP или имя") },
                placeholder = { Text("192.168.1.40") },
                singleLine = true,
                isError = error != null,
                supportingText = { Text(error ?: "Порт по умолчанию 8780") },
                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri, imeAction = ImeAction.Go),
                keyboardActions = KeyboardActions(onGo = { normalizeAddress(manual)?.let(::tryConnect) }),
                shape = RoundedCornerShape(20.dp),
                modifier = Modifier.fillMaxWidth(),
            )
            Spacer(Modifier.height(12.dp))
            val base = normalizeAddress(manual)
            Button(
                onClick = { base?.let(::tryConnect) },
                enabled = base != null && checking == null,
                modifier = Modifier.fillMaxWidth().height(ButtonDefaults.MediumContainerHeight),
                shapes = ButtonDefaults.shapes(),
                contentPadding = ButtonDefaults.contentPaddingFor(ButtonDefaults.MediumContainerHeight),
            ) {
                if (checking != null && checking == base) {
                    LoadingIndicator(Modifier.size(24.dp), color = MaterialTheme.colorScheme.onPrimary)
                } else {
                    Text("Подключиться", style = ButtonDefaults.textStyleFor(ButtonDefaults.MediumContainerHeight))
                }
            }
            Spacer(Modifier.height(32.dp))
        }
    }
}

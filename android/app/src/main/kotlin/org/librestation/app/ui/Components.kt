package org.librestation.app.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Check
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExposedDropdownMenuAnchorType
import androidx.compose.material3.ExposedDropdownMenuBox
import androidx.compose.material3.ExposedDropdownMenuDefaults
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.SwitchDefaults
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.unit.dp
import java.time.LocalDate
import java.time.OffsetDateTime
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.util.Locale

val ScreenPadding = PaddingValues(start = 16.dp, end = 16.dp, top = 8.dp, bottom = 24.dp)

/** A label above a group, like the panel's `gtitle`. */
@Composable
fun SectionTitle(text: String, modifier: Modifier = Modifier) {
    Text(
        text,
        style = MaterialTheme.typography.titleSmall,
        color = MaterialTheme.colorScheme.primary,
        modifier = modifier.padding(start = 16.dp, top = 20.dp, bottom = 8.dp),
    )
}

fun LazyListScope.section(title: String) {
    item(key = "title:$title") { SectionTitle(title) }
}

/**
 * Expressive segmented group: outer corners large, 2 dp gaps between rows. Every child should
 * be a [GroupItem] (or anything that paints its own surface).
 */
@Composable
fun Group(modifier: Modifier = Modifier, content: @Composable ColumnScope.() -> Unit) {
    Column(
        modifier.fillMaxWidth().clip(RoundedCornerShape(24.dp)),
        verticalArrangement = Arrangement.spacedBy(2.dp),
        content = content,
    )
}

@Composable
fun GroupItem(
    modifier: Modifier = Modifier,
    onClick: (() -> Unit)? = null,
    color: Color = MaterialTheme.colorScheme.surfaceContainer,
    content: @Composable ColumnScope.() -> Unit,
) {
    Surface(
        color = color,
        shape = RoundedCornerShape(4.dp),
        modifier = modifier.fillMaxWidth().then(if (onClick != null) Modifier.clickable(onClick = onClick) else Modifier),
    ) {
        Column(Modifier.padding(horizontal = 20.dp, vertical = 16.dp), content = content)
    }
}

/** A row with a title, an optional note, and something at the end. */
@Composable
fun FieldRow(
    title: String,
    note: String? = null,
    modifier: Modifier = Modifier,
    noteColor: Color = MaterialTheme.colorScheme.onSurfaceVariant,
    onClick: (() -> Unit)? = null,
    trailing: @Composable RowScope.() -> Unit = {},
) {
    GroupItem(modifier, onClick = onClick) {
        Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.heightIn(min = 40.dp)) {
            Column(Modifier.weight(1f)) {
                Text(title, style = MaterialTheme.typography.bodyLarge)
                if (!note.isNullOrBlank()) {
                    Text(note, style = MaterialTheme.typography.bodyMedium, color = noteColor)
                }
            }
            Spacer(Modifier.width(12.dp))
            trailing()
        }
    }
}

@Composable
fun SwitchRow(
    title: String,
    checked: Boolean,
    onChange: (Boolean) -> Unit,
    note: String? = null,
    enabled: Boolean = true,
) {
    FieldRow(title, note, onClick = if (enabled) ({ onChange(!checked) }) else null) {
        Switch(
            checked = checked,
            onCheckedChange = onChange,
            enabled = enabled,
            thumbContent = if (checked) {
                { Icon(Icons.Filled.Check, null, Modifier.padding(2.dp)) }
            } else null,
            colors = SwitchDefaults.colors(),
        )
    }
}

/** A labelled dropdown in a group row. [options] are (value, label). */
@Composable
fun ChoiceRow(
    title: String,
    value: String,
    options: List<Pair<String, String>>,
    onChange: (String) -> Unit,
    note: String? = null,
    enabled: Boolean = true,
) {
    GroupItem {
        Choice(title, value, options, onChange, enabled = enabled)
        if (!note.isNullOrBlank()) {
            Text(note, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant,
                modifier = Modifier.padding(top = 6.dp, start = 4.dp))
        }
    }
}

@Composable
fun Choice(
    label: String,
    value: String,
    options: List<Pair<String, String>>,
    onChange: (String) -> Unit,
    modifier: Modifier = Modifier,
    enabled: Boolean = true,
) {
    var open by remember { mutableStateOf(false) }
    ExposedDropdownMenuBox(expanded = open, onExpandedChange = { if (enabled) open = it }, modifier = modifier) {
        OutlinedTextField(
            value = options.firstOrNull { it.first == value }?.second ?: value,
            onValueChange = {},
            readOnly = true,
            enabled = enabled,
            singleLine = true,
            label = { Text(label) },
            trailingIcon = { ExposedDropdownMenuDefaults.TrailingIcon(open) },
            shape = RoundedCornerShape(16.dp),
            modifier = Modifier.fillMaxWidth().menuAnchor(ExposedDropdownMenuAnchorType.PrimaryNotEditable, enabled),
        )
        DropdownMenu(expanded = open, onDismissRequest = { open = false }, modifier = Modifier.exposedDropdownSize()) {
            options.forEach { (v, l) ->
                DropdownMenuItem(
                    text = { Text(l) },
                    onClick = { open = false; if (v != value) onChange(v) },
                    contentPadding = ExposedDropdownMenuDefaults.ItemContentPadding,
                )
            }
        }
    }
}

@Composable
fun Muted(text: String, modifier: Modifier = Modifier) {
    Text(text, modifier = modifier, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
}

@Composable
fun Banner(text: String, modifier: Modifier = Modifier, error: Boolean = false, content: @Composable RowScope.() -> Unit = {}) {
    val bg = if (error) MaterialTheme.colorScheme.errorContainer else MaterialTheme.colorScheme.secondaryContainer
    val fg = if (error) MaterialTheme.colorScheme.onErrorContainer else MaterialTheme.colorScheme.onSecondaryContainer
    Surface(color = bg, contentColor = fg, shape = RoundedCornerShape(20.dp), modifier = modifier.fillMaxWidth()) {
        Row(Modifier.padding(horizontal = 20.dp, vertical = 14.dp), verticalAlignment = Alignment.CenterVertically) {
            Text(text, Modifier.weight(1f), style = MaterialTheme.typography.bodyMedium)
            content()
        }
    }
}

@Composable
fun Centered(modifier: Modifier = Modifier, content: @Composable () -> Unit) {
    Box(modifier.fillMaxWidth().padding(24.dp), contentAlignment = Alignment.Center) { content() }
}

/** Helper for radio-like rows: whole row selects. */
fun Modifier.selectRow(onClick: () -> Unit) = clickable(role = Role.RadioButton, onClick = onClick)

// Time

private val ru = Locale.forLanguageTag("ru")
private val clock = DateTimeFormatter.ofPattern("H:mm", ru)
private val dayMonth = DateTimeFormatter.ofPattern("d MMMM", ru)

fun parseTime(s: String): OffsetDateTime? = if (s.isBlank()) null else runCatching { OffsetDateTime.parse(s) }.getOrNull()

/** "12:05" today, "вчера 12:05", "3 ноября 12:05" otherwise. */
fun clockOrDate(s: String): String {
    val t = parseTime(s)?.atZoneSameInstant(ZoneId.systemDefault()) ?: return ""
    val today = LocalDate.now()
    return when (t.toLocalDate()) {
        today -> t.format(clock)
        today.minusDays(1) -> "вчера " + t.format(clock)
        else -> t.format(dayMonth) + " " + t.format(clock)
    }
}

/** "сегодня в 7:30", "завтра в 7:30", "9 ноября в 7:30". */
fun whenNext(s: String): String {
    val t = parseTime(s)?.atZoneSameInstant(ZoneId.systemDefault()) ?: return ""
    val days = java.time.temporal.ChronoUnit.DAYS.between(LocalDate.now(), t.toLocalDate())
    val day = when (days) {
        0L -> "сегодня"
        1L -> "завтра"
        else -> t.format(dayMonth)
    }
    return "$day в ${t.format(clock)}"
}

fun mmss(seconds: Long): String {
    val s = seconds.coerceAtLeast(0)
    val h = s / 3600
    val m = (s % 3600) / 60
    val sec = s % 60
    return if (h > 0) "%d:%02d:%02d".format(h, m, sec) else "%d:%02d".format(m, sec)
}

val ACTIONS = listOf(
    "none" to "нет",
    "pause" to "пауза",
    "play" to "продолжить",
    "next" to "следующий",
    "prev" to "предыдущий",
    "louder" to "громче",
    "quieter" to "тише",
    "assistant" to "ассистент",
)

fun actionLabel(a: String) = ACTIONS.firstOrNull { it.first == a.ifBlank { "none" } }?.second ?: a

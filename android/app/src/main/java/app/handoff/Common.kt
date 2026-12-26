package app.handoff

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.outlined.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.TextUnit
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.core.net.toUri
import java.time.Instant
import java.time.LocalDate
import java.time.OffsetDateTime
import java.time.ZoneId
import java.time.ZoneOffset
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle

// Shared pieces, in the web app's shapes (web/src/components/app.tsx).

val Digits = TextStyle(fontFeatureSettings = "tnum")
val CardShape = RoundedCornerShape(16.dp)
val PillShape = RoundedCornerShape(50)

@Composable
fun HCard(modifier: Modifier = Modifier, content: @Composable ColumnScope.() -> Unit) = Surface(
    modifier.fillMaxWidth(), shape = CardShape, color = hc.card, contentColor = hc.fg, border = BorderStroke(1.dp, hc.border),
) { Column(content = content) }

@Composable
fun Line() = HorizontalDivider(color = hc.border)

@Composable
fun Small(text: String, modifier: Modifier = Modifier, color: Color = hc.mutedFg, size: TextUnit = 13.sp, maxLines: Int = Int.MAX_VALUE, weight: FontWeight? = null) =
    Text(text, modifier, color = color, fontSize = size, lineHeight = size * 1.4, maxLines = maxLines, overflow = TextOverflow.Ellipsis, fontWeight = weight)

@Composable
fun Heading(text: String, modifier: Modifier = Modifier) =
    Small(text, modifier.semantics { heading() }, weight = FontWeight.Medium)

@Composable
fun ErrorText(text: String?, modifier: Modifier = Modifier) {
    if (text != null) Text(text, modifier, color = hc.destructive, fontSize = 14.sp)
}

@Composable
fun Empty(text: String) = Text(text, Modifier.fillMaxWidth().padding(horizontal = 20.dp, vertical = 36.dp), color = hc.mutedFg, fontSize = 14.sp, lineHeight = 20.sp, textAlign = TextAlign.Center)

@Composable
fun Loading() = Box(Modifier.fillMaxWidth().padding(40.dp), contentAlignment = Alignment.Center) {
    CircularProgressIndicator(Modifier.size(24.dp).semantics { contentDescription = "Loading" }, strokeWidth = 2.dp)
}

/** An icon that does something: always a 48 dp target with a name for screen readers. */
@Composable
fun IconBtn(icon: ImageVector, label: String, onClick: () -> Unit, modifier: Modifier = Modifier, tint: Color = hc.mutedFg, size: Dp = 20.dp, enabled: Boolean = true) =
    IconButton(onClick, modifier, enabled = enabled) { Icon(icon, label, Modifier.size(size), tint = if (enabled) tint else tint.copy(alpha = .4f)) }

@Composable
fun Pill(text: String?, tint: Tint? = null, icon: ImageVector? = null, label: String? = null) {
    val t = tint ?: Tint(hc.accent, hc.fg.copy(alpha = .8f))
    Row(
        Modifier.clip(PillShape).background(t.bg).padding(horizontal = 8.dp, vertical = 2.dp)
            .then(if (label != null) Modifier.semantics(mergeDescendants = true) { contentDescription = label } else Modifier),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp),
    ) {
        icon?.let { Icon(it, null, Modifier.size(12.dp), tint = t.fg) }
        text?.let { Text(it, fontSize = 12.sp, lineHeight = 16.sp, fontWeight = FontWeight.Medium, color = t.fg, maxLines = 1, overflow = TextOverflow.Ellipsis, style = Digits) }
    }
}

/** A pill to press: a field of a task, a filter, a tab. */
@Composable
fun Chip(text: String, onClick: () -> Unit, modifier: Modifier = Modifier, on: Boolean = false, tint: Tint? = null, icon: ImageVector? = null, outlined: Boolean = false, enabled: Boolean = true, label: String? = null) {
    val fill = tint?.bg ?: if (on || !outlined) hc.accent else Color.Transparent
    val fg = tint?.fg ?: if (on || !outlined) hc.fg.copy(alpha = .85f) else hc.mutedFg
    Row(
        modifier.minimumInteractiveComponentSize().heightIn(min = 32.dp).clip(PillShape).background(fill)
            .then(if (outlined) Modifier.border(1.dp, if (on) hc.fg.copy(alpha = .25f) else hc.border, PillShape) else Modifier)
            .selectable(on, enabled = enabled, role = Role.Button, onClick = onClick)
            .then(if (label != null) Modifier.semantics { contentDescription = label } else Modifier)
            .padding(horizontal = 12.dp, vertical = 6.dp),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        icon?.let { Icon(it, null, Modifier.size(14.dp), tint = fg) }
        Text(text, fontSize = 13.sp, fontWeight = FontWeight.Medium, color = fg, maxLines = 1, overflow = TextOverflow.Ellipsis)
    }
}

@Composable
fun MainButton(text: String, onClick: () -> Unit, modifier: Modifier = Modifier, enabled: Boolean = true) =
    Button(onClick, modifier, enabled = enabled) { Text(text) }

@Composable
fun QuietButton(text: String, onClick: () -> Unit, modifier: Modifier = Modifier, enabled: Boolean = true, color: Color = hc.fg.copy(alpha = .8f)) =
    TextButton(onClick, modifier, enabled = enabled) { Text(text, color = if (enabled) color else hc.mutedFg) }

@Composable
fun Field(value: String, onChange: (String) -> Unit, placeholder: String, modifier: Modifier = Modifier, single: Boolean = true, minLines: Int = 1, keyboard: androidx.compose.foundation.text.KeyboardOptions = androidx.compose.foundation.text.KeyboardOptions.Default, actions: androidx.compose.foundation.text.KeyboardActions = androidx.compose.foundation.text.KeyboardActions.Default, leading: (@Composable () -> Unit)? = null) =
    OutlinedTextField(
        value, onChange, modifier.fillMaxWidth().semantics { contentDescription = placeholder },
        placeholder = { Text(placeholder, color = hc.mutedFg.copy(alpha = .8f)) }, singleLine = single, minLines = minLines,
        shape = RoundedCornerShape(12.dp), keyboardOptions = keyboard, keyboardActions = actions, leadingIcon = leading,
    )

@Composable
fun Avatar(m: Member, size: Int = 24) {
    val t = if (m.isAgent) hc.agent else Tint(hc.fg.copy(alpha = .1f), hc.fg.copy(alpha = .8f))
    Box(Modifier.size(size.dp).clip(CircleShape).background(t.bg).semantics { contentDescription = m.name }, contentAlignment = Alignment.Center) {
        val initials = m.name.split(Regex("\\s+")).mapNotNull { it.firstOrNull() }.joinToString("").take(2).uppercase()
        when {
            !m.emoji.isNullOrEmpty() -> Text(m.emoji, fontSize = (size * .5).sp)
            m.isAgent -> Icon(Icons.Outlined.SmartToy, null, Modifier.size((size * .58).dp), tint = t.fg)
            else -> Text(initials, fontSize = (size * .4).sp, lineHeight = (size * .5).sp, fontWeight = FontWeight.SemiBold, color = t.fg)
        }
    }
}

@Composable
fun PageTitle(title: String, modifier: Modifier = Modifier) = Text(
    title, modifier.semantics { heading() }, fontSize = 26.sp, lineHeight = 32.sp, fontWeight = FontWeight.SemiBold, color = hc.fg, letterSpacing = (-.4).sp,
)

/** The bar of a page that opens over the tabs. */
@Composable
fun TopLine(onBack: () -> Unit, title: String? = null, sub: String? = null, actions: @Composable RowScope.() -> Unit = {}) = Row(
    Modifier.fillMaxWidth().heightIn(min = 56.dp).padding(horizontal = 4.dp), verticalAlignment = Alignment.CenterVertically,
) {
    IconBtn(Icons.AutoMirrored.Outlined.ArrowBack, "Back", onBack)
    Column(Modifier.weight(1f).padding(start = 4.dp)) {
        title?.let { Text(it, Modifier.semantics { heading() }, fontSize = 16.sp, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis) }
        sub?.let { Small(it, maxLines = 1) }
    }
    actions()
}

@Composable
fun MenuRow(icon: ImageVector?, text: String, onClick: () -> Unit, danger: Boolean = false, end: String? = null, checked: Boolean = false, enabled: Boolean = true, emoji: String? = null) {
    val fg = (if (danger) hc.destructive else hc.fg).copy(alpha = if (enabled) 1f else .4f)
    Row(
        Modifier.fillMaxWidth().heightIn(min = 48.dp).selectable(checked, enabled = enabled, role = Role.Button, onClick = onClick).padding(horizontal = 20.dp, vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(14.dp),
    ) {
        if (emoji != null) Text(emoji, fontSize = 18.sp) else icon?.let { Icon(it, null, Modifier.size(20.dp), tint = if (danger) hc.destructive else hc.mutedFg) }
        Text(text, Modifier.weight(1f), fontSize = 15.sp, color = fg, maxLines = 2, overflow = TextOverflow.Ellipsis)
        end?.let { Small(it) }
        if (checked) Icon(Icons.Outlined.Check, "Chosen", Modifier.size(18.dp), tint = hc.mutedFg)
    }
}

@Composable
fun Sheet(onClose: () -> Unit, title: String? = null, content: @Composable ColumnScope.() -> Unit) = ModalBottomSheet(
    onDismissRequest = onClose, sheetState = rememberBottomSheetState(SheetValue.Hidden, setOf(SheetValue.Hidden, SheetValue.Expanded)),
    containerColor = hc.popover, contentColor = hc.fg,
) {
    title?.let { Text(it, Modifier.padding(horizontal = 20.dp, vertical = 8.dp).semantics { heading() }, fontSize = 18.sp, fontWeight = FontWeight.SemiBold) }
    Column(Modifier.padding(bottom = 16.dp), content = content)
}

/** A sheet of actions. Each closes it first. */
@Composable
fun MenuSheet(onClose: () -> Unit, title: String? = null, content: @Composable ColumnScope.() -> Unit) = Sheet(onClose, title) {
    Column(Modifier.verticalScroll(rememberScrollState()), content = content)
}

data class Choice(val value: String, val label: String, val icon: ImageVector? = null)

/** Picks from a list, with a field to find one when it's long. With many, picks toggle and the sheet stays open. */
@Composable
fun PickSheet(title: String, choices: List<Choice>, chosen: List<String>, onClose: () -> Unit, many: Boolean = false, onCreate: ((String) -> Unit)? = null, onPick: (List<String>) -> Unit) {
    var find by remember { mutableStateOf("") }
    val q = find.trim()
    val shown = choices.filter { it.label.contains(q, ignoreCase = true) }
    Sheet(onClose, title) {
        if (choices.size > 8 || onCreate != null) Field(find, { find = it.take(60) }, if (onCreate != null) "Find or add…" else "Find…", Modifier.padding(horizontal = 16.dp, vertical = 4.dp))
        LazyColumn {
            items(shown, key = { it.value }) { c ->
                val on = c.value in chosen
                MenuRow(c.icon, c.label, checked = on, onClick = {
                    if (many) onPick(if (on) chosen - c.value else chosen + c.value) else { onClose(); if (!on) onPick(listOf(c.value)) }
                })
            }
            if (onCreate != null && q.isNotEmpty() && choices.none { it.label.equals(q, ignoreCase = true) }) {
                item { MenuRow(Icons.Outlined.Add, "Add “$q”", { onCreate(q); find = ""; if (!many) onClose() }) }
            } else if (shown.isEmpty()) item { Empty("No matches.") }
        }
    }
}

fun peopleChoices(people: List<Member>) = people.map { Choice(it.id, if (it.isAgent) "${it.name} (agent)" else it.name, if (it.isAgent) Icons.Outlined.SmartToy else Icons.Outlined.Person) }

@Composable
fun Confirm(title: String, text: String, yes: String, onClose: () -> Unit, onYes: () -> Unit) = AlertDialog(
    onDismissRequest = onClose, containerColor = hc.popover,
    title = { Text(title, fontSize = 18.sp, fontWeight = FontWeight.SemiBold) }, text = { Text(text, color = hc.mutedFg) },
    confirmButton = { TextButton({ onClose(); onYes() }) { Text(yes, color = hc.destructive) } },
    dismissButton = { QuietButton("Cancel", onClose) },
)

/** Asks for one line of text. */
@Composable
fun Ask(title: String, start: String, placeholder: String, onClose: () -> Unit, max: Int = 200, keyboard: androidx.compose.foundation.text.KeyboardOptions = androidx.compose.foundation.text.KeyboardOptions.Default, blank: Boolean = false, valid: (String) -> Boolean = { true }, extra: @Composable () -> Unit = {}, onDone: (String) -> Unit) {
    var v by remember { mutableStateOf(start) }
    val ok = (blank || v.isNotBlank()) && valid(v.trim())
    AlertDialog(
        onDismissRequest = onClose, containerColor = hc.popover,
        title = { Text(title, fontSize = 18.sp, fontWeight = FontWeight.SemiBold) },
        text = { Column { Field(v, { v = it.take(max) }, placeholder, keyboard = keyboard); extra() } },
        confirmButton = { TextButton({ onClose(); onDone(v.trim()) }, enabled = ok) { Text("Save") } },
        dismissButton = { QuietButton("Cancel", onClose) },
    )
}

@Composable
fun DateDialog(value: String?, onClose: () -> Unit, clear: String? = "No date", onPick: (String) -> Unit) {
    // The picker counts days in UTC, whatever the device's timezone.
    val state = rememberDatePickerState((parseDay(value) ?: LocalDate.now()).atStartOfDay().toInstant(ZoneOffset.UTC).toEpochMilli())
    DatePickerDialog(
        onDismissRequest = onClose,
        confirmButton = { TextButton({ onClose(); state.selectedDateMillis?.let { onPick(Instant.ofEpochMilli(it).atZone(ZoneOffset.UTC).toLocalDate().toString()) } }) { Text("Set") } },
        dismissButton = {
            if (clear != null && !value.isNullOrEmpty()) QuietButton(clear, { onClose(); onPick("") })
            QuietButton("Cancel", onClose)
        },
    ) { DatePicker(state) }
}

@Composable
fun TimeDialog(value: String?, onClose: () -> Unit, onPick: (String) -> Unit) {
    val (h, m) = (value?.ifEmpty { null } ?: "09:00").split(":").map { it.toIntOrNull() ?: 0 }
    val state = rememberTimePickerState(h, m)
    AlertDialog(
        onDismissRequest = onClose, containerColor = hc.popover, title = { Text("Starts at", fontSize = 18.sp) },
        text = { TimeInput(state) },
        confirmButton = { TextButton({ onClose(); onPick("%02d:%02d".format(state.hour, state.minute)) }) { Text("Set") } },
        dismissButton = {
            if (!value.isNullOrEmpty()) QuietButton("Start of the day", { onClose(); onPick("") })
            QuietButton("Cancel", onClose)
        },
    )
}

fun instant(iso: String): Instant? = runCatching { OffsetDateTime.parse(iso).toInstant() }.getOrNull()

fun ago(iso: String): String {
    val t = instant(iso) ?: return ""
    val s = java.time.Duration.between(t, Instant.now()).seconds
    return when {
        s < 60 -> "just now"
        s < 3600 -> "${s / 60}m ago"
        s < 86400 -> "${s / 3600}h ago"
        s < 86400 * 7 -> "${s / 86400}d ago"
        else -> t.atZone(ZoneId.systemDefault()).toLocalDate().format(DateTimeFormatter.ofLocalizedDate(FormatStyle.MEDIUM))
    }
}

fun Context.copy(text: String) =
    getSystemService(ClipboardManager::class.java).setPrimaryClip(ClipData.newPlainText("Handoff", text))

/** Opens a web address in the browser; only web addresses, since these come out of messages. */
fun Context.openWeb(url: String) {
    if (!url.startsWith("https://") && !url.startsWith("http://") && !url.startsWith("mailto:")) return
    try {
        startActivity(android.content.Intent(android.content.Intent.ACTION_VIEW, url.toUri()))
    } catch (_: android.content.ActivityNotFoundException) {
        store.say("Nothing on this device opens that link")
    }
}

/** Clickable without the row's own padding getting in the way of its ripple. */
fun Modifier.press(onClick: () -> Unit) = clickable(role = Role.Button, onClick = onClick)

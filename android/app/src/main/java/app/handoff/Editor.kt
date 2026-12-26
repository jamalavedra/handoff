package app.handoff

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.input.InputTransformation
import androidx.compose.foundation.text.input.TextFieldState
import androidx.compose.foundation.text.input.rememberTextFieldState
import androidx.compose.foundation.text.input.setTextAndPlaceCursorAtEnd
import androidx.compose.material3.LocalTextStyle
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.core.content.edit
import kotlinx.coroutines.flow.drop

/** One line of text edited in place: it saves on leaving the field or Done, and an empty one goes back. */
@Composable
fun InlineText(value: String, label: String, onSave: (String) -> Unit, modifier: Modifier = Modifier, enabled: Boolean = true, style: TextStyle = TextStyle.Default, focus: Boolean = false) {
    val v = remember(value) { TextFieldState(value, TextRange(if (focus) 0 else value.length, value.length)) }
    var had by remember { mutableStateOf(false) }
    val focuses = LocalFocusManager.current
    val requester = remember { FocusRequester() }
    val save by rememberUpdatedState(onSave)
    fun commit() {
        had = false
        val next = v.text.toString().replace(Regex("\\s+"), " ").trim()
        if (next.isEmpty()) v.setTextAndPlaceCursorAtEnd(value) else if (next != value) save(next)
    }
    // Going back leaves the field without it hearing that it lost the focus.
    DisposableEffect(v) { onDispose { if (had) commit() } }
    BasicTextField(
        v,
        modifier.semantics { contentDescription = label }.focusRequester(requester).onFocusChanged { f ->
            if (had && !f.isFocused) commit()
            had = f.isFocused
        },
        enabled = enabled, textStyle = LocalTextStyle.current.merge(style), cursorBrush = SolidColor(hc.fg),
        keyboardOptions = KeyboardOptions(capitalization = KeyboardCapitalization.Sentences, imeAction = ImeAction.Done),
        onKeyboardAction = { focuses.clearFocus() },
        // It wraps, but stays one line of text.
        inputTransformation = InputTransformation { asCharSequence().toString().let { if ('\n' in it) replace(0, length, it.replace('\n', ' ')) } },
    )
    if (focus) LaunchedEffect(Unit) { requester.requestFocus() }
}

@Composable
fun TitleEditor(title: String, enabled: Boolean, done: Boolean, onSave: (String) -> Unit, modifier: Modifier = Modifier, focus: Boolean = false) =
    InlineText(title, "Title", onSave, modifier, enabled, TextStyle(fontSize = 24.sp, lineHeight = 30.sp, fontWeight = FontWeight.SemiBold, color = if (done) hc.mutedFg else hc.fg), focus)

/**
 * A markdown text shown formatted, and edited as its source after a tap. What's typed is kept on the
 * device until the server has it, so leaving mid-edit or a failed save never loses it.
 */
@Composable
fun TextEditor(key: String, text: String, placeholder: String, enabled: Boolean, breaks: Boolean, onSave: (text: String, done: (Boolean) -> Unit) -> Unit) {
    val local = LocalStore.current.local
    val draftKey = "draft:${LocalStore.current.me?.id}:$key" // unsaved text stays its writer's
    var draft by remember(key) { mutableStateOf(local.getString(draftKey, null)) }
    var editing by rememberSaveable(key) { mutableStateOf(false) }
    // The text this edit started from, to notice someone else changing it meanwhile.
    var base by rememberSaveable(key) { mutableStateOf(text) }
    var saving by remember { mutableStateOf<String?>(null) }

    fun drop() {
        local.edit { remove(draftKey) }
        draft = null
        editing = false
    }

    if (!editing) {
        val lost = draft
        if (lost != null && lost != text && saving == null && enabled) Banner(hc.amber, "Your last edit here didn't save.") {
            QuietButton("Restore", { base = text; editing = true }, color = hc.amber.fg)
            QuietButton("Discard", ::drop, color = hc.amber.fg)
        }
        val shown = saving ?: text
        val open = Modifier.fillMaxWidth().then(if (enabled) Modifier.press { base = text; editing = true } else Modifier)
        if (shown.isNotBlank()) Markdown(shown, open.padding(vertical = 4.dp), breaks = breaks)
        else if (enabled) Text(placeholder, open.padding(vertical = 10.dp), color = hc.mutedFg, fontSize = 15.sp)
        return
    }
    val requester = remember { FocusRequester() }
    val v = rememberTextFieldState(draft ?: text)
    LaunchedEffect(v) {
        snapshotFlow { v.text.toString() }.drop(1).collect { typed ->
            draft = typed
            local.edit { putString(draftKey, typed) }
        }
    }
    Column(Modifier.fillMaxWidth()) {
        if (text != base) Banner(hc.amber, "Someone changed this since you started. Saving replaces their version.")
        Surface(shape = RoundedCornerShape(12.dp), color = hc.muted) {
            BasicTextField(
                v,
                Modifier.fillMaxWidth().heightIn(min = 96.dp).padding(12.dp).focusRequester(requester).semantics { contentDescription = placeholder },
                textStyle = LocalTextStyle.current.copy(color = hc.fg, fontSize = 15.sp, lineHeight = 22.sp), cursorBrush = SolidColor(hc.fg),
                keyboardOptions = KeyboardOptions(capitalization = KeyboardCapitalization.Sentences),
            )
        }
        Row(Modifier.align(Alignment.End)) {
            QuietButton("Cancel", ::drop)
            QuietButton("Save", {
                editing = false
                val typed = v.text.toString().trim()
                if (typed == text.trim()) drop() else {
                    saving = typed
                    onSave(typed) { ok -> saving = null; if (ok && (draft == null || draft?.trim() == typed)) drop() }
                }
            })
        }
    }
    LaunchedEffect(Unit) { requester.requestFocus() }
}

/** A coloured line about the state of things, with what to do about it. */
@Composable
fun Banner(tint: Tint, text: String, modifier: Modifier = Modifier, icon: androidx.compose.ui.graphics.vector.ImageVector? = null, onClick: (() -> Unit)? = null, actions: @Composable RowScope.() -> Unit = {}) = Surface(
    modifier.fillMaxWidth().padding(vertical = 4.dp), shape = RoundedCornerShape(12.dp), color = tint.bg, contentColor = tint.fg,
) {
    Row(
        Modifier.then(if (onClick != null) Modifier.press(onClick) else Modifier).heightIn(min = 44.dp).padding(horizontal = 12.dp, vertical = 6.dp),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        icon?.let { androidx.compose.material3.Icon(it, null, Modifier.size(16.dp), tint = tint.fg) }
        Text(text, Modifier.weight(1f), fontSize = 14.sp, lineHeight = 19.sp)
        actions()
    }
}

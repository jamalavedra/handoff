package app.handoff

import android.net.Uri
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.AttachFile
import androidx.compose.material.icons.outlined.Close
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.unit.dp
import java.io.IOException
import java.time.LocalDate
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/** What the quick add sheet starts with: where it was opened, or what another app shared. */
data class Capture(val text: String = "", val body: String = "", val files: List<Uri> = emptyList(), val project: String? = null, val due: String? = null)

/** Shared text as a task: its first line (or the page's title) names it, the rest is its text. */
fun capture(subject: String?, text: String?, files: List<Uri> = emptyList()): Capture {
    val s = text.orEmpty().trim()
    val title = subject?.trim()?.ifEmpty { null } ?: s.lineSequence().firstOrNull().orEmpty()
    // A long first line stays whole in the text.
    val short = if (title.length > 200) title.take(199) + "…" else title
    return Capture(short, if (s == short) "" else s.removePrefix(short).trim(), files)
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun QuickAddSheet(start: Capture, onClose: () -> Unit) {
    val store = LocalStore.current
    val ctx = LocalContext.current
    val nav = LocalNav.current
    val scope = rememberCoroutineScope()
    val people = rememberPeople().map { Ref(it.id, it.name) }
    val projects = rememberProjects().data.orEmpty()
    var text by remember { mutableStateOf(start.text) }
    var body by remember { mutableStateOf(start.body) }
    val files = remember { mutableStateListOf<Picked>().apply { addAll(start.files.map(ctx::picked)) } }
    var attaching by remember { mutableStateOf(false) }
    var busy by remember { mutableStateOf(false) }
    val p = parseQuickAdd(text, people, projects.map { Ref(it.id, it.name) })
    val project = p.project?.id ?: start.project
    val due = p.due ?: start.due
    val requester = remember { FocusRequester() }

    fun add() {
        if (p.title.isBlank() || busy) return
        busy = true
        scope.launch {
            val kept = try {
                withContext(Dispatchers.IO) { files.map(ctx::keepForLater) }
            } catch (e: IOException) {
                busy = false
                return@launch store.say(e.message ?: "Couldn't read the file")
            }
            store.add(NewTask(p.title, due, p.assignee?.id, project, p.priority, p.repeat), body.trim().ifEmpty { null }, kept) { made ->
                store.toasts.trySend(Toast("Added “${made.title}”", "Open") { nav.go(Screen.Task(made.id)) })
            }
            onClose()
        }
    }

    Sheet(onClose, "New task") {
        Column(Modifier.padding(horizontal = 16.dp).imePadding(), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Field(text, { text = it }, "Send contract tomorrow @Marta #Sales !1", Modifier.focusRequester(requester),
                keyboard = KeyboardOptions(capitalization = KeyboardCapitalization.Sentences, imeAction = ImeAction.Done), actions = KeyboardActions(onDone = { add() }))
            if (start.body.isNotEmpty() || body.isNotEmpty()) Field(body, { body = it }, "Details", single = false)
            val chips = listOfNotNull(
                due?.let { "Due ${dueLabel(it).text}" }, p.assignee?.let { "@${it.name}" },
                projects.find { it.id == project }?.let { "#${it.name}" }, p.priority?.let { priorityText.getOrNull(it) }, p.repeat?.let { scheduleLabel(it, due) },
            )
            if (chips.isNotEmpty()) FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) { chips.forEach { Pill(it) } }
            files.forEach { f ->
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Small(f.name, Modifier.weight(1f), maxLines = 1)
                    IconBtn(Icons.Outlined.Close, "Remove ${f.name}", { files -= f }, size = 16.dp)
                }
            }
            Row(verticalAlignment = Alignment.CenterVertically) {
                IconBtn(Icons.Outlined.AttachFile, "Attach files", { attaching = true })
                Spacer(Modifier.weight(1f))
                MainButton("Add task", ::add, enabled = p.title.isNotBlank() && !busy)
            }
        }
        LaunchedEffect(Unit) { requester.requestFocus() }
    }
    if (attaching) AttachSheet({ attaching = false }) { files += it }
}

fun todayCapture() = Capture(due = LocalDate.now().toString())

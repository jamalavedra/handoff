package app.handoff

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.input.InputTransformation
import androidx.compose.foundation.text.input.TextFieldLineLimits
import androidx.compose.foundation.text.input.clearText
import androidx.compose.foundation.text.input.maxLengthTrim
import androidx.compose.foundation.text.input.rememberTextFieldState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.*
import androidx.compose.material3.Checkbox
import androidx.compose.material3.Icon
import androidx.compose.material3.LocalTextStyle
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import java.time.LocalDate
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive

// A task's page (web/src/pages/task.tsx): its fields, text, todos, files and links, with its chat a tap away.

val repeatLabel = linkedMapOf("daily" to "Every day", "weekdays" to "Every weekday", "weekly" to "Every week", "biweekly" to "Every 2 weeks", "monthly" to "Every month", "yearly" to "Every year")

/** Every workspace starts with this project; tasks land there unless filed elsewhere. */
private const val DEFAULT_PROJECT = "Inbox"

@Composable
fun rememberTask(id: String): Query<TaskDetail> = rememberQuery("task:$id", { it.to<TaskDetail>() }) { tool("get_task", "id" to id) }

/** Opening a task reads its notifications. */
@Composable
fun ReadNotifications(id: String, comments: Int?) {
    val store = LocalStore.current
    LaunchedEffect(id, comments) {
        if (comments != null && !store.guest) store.quietly({ store.changes.tryEmit(LiveMsg("inbox")) }) { tool("mark_read", "task" to id) }
    }
}

private enum class Pick { Status, Due, Date, Assignee, Priority, Repeat, Project, Related, Activity, More }

@Composable
fun TaskScreen(id: String) {
    val store = LocalStore.current
    val nav = LocalNav.current
    val ctx = LocalContext.current
    val q = rememberTask(id)
    val people = rememberPeople()
    val projects = rememberProjects().data.orEmpty()
    var pick by remember { mutableStateOf<Pick?>(null) }
    Watch("watch_task", id)
    ReadNotifications(id, q.data?.comments?.size)
    val d = q.data
    if (d == null) {
        Column { TopLine(nav::back); if (q.error != null) ErrorText(q.error, Modifier.padding(20.dp)) else Loading() }
        return
    }
    val t = d.task
    val locked = t.deleted_at != null || store.guest

    fun save(undo: String?, vararg patch: Pair<String, Any?>) = store.update(t, obj(*patch), undo)
    fun setStatus(s: String) {
        q.edit { it.copy(task = it.task.copy(status = s)) }
        val back = { q.edit { it.copy(task = t) } }
        if (s == "done" || s == "cancelled") store.close(t, s, back) else store.update(t, obj("status" to s), fail = back)
    }

    Column(Modifier.fillMaxSize()) {
        TopLine(nav::back, sub = if (t.deleted_at != null) "In trash" else if (store.guest) "Shared with you" else t.project) {
            Onlookers(d.here)
            if (!store.guest) IconBtn(Icons.Outlined.MoreHoriz, "More actions", { pick = Pick.More })
        }
        Column(Modifier.weight(1f).verticalScroll(rememberScrollState()).padding(horizontal = 16.dp)) {
            FieldPills(t, locked) { pick = it }
            Row(Modifier.padding(top = 8.dp), horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                TaskCheck(t, !locked, { setStatus(if (t.closed) "open" else "done") }, Modifier.offset(x = (-12).dp, y = (-8).dp))
                TitleEditor(t.title, !locked, t.closed, { v ->
                    q.edit { it.copy(task = it.task.copy(title = v)) }
                    save("Renamed the task", "title" to v)
                }, Modifier.weight(1f).offset(x = (-12).dp))
            }
            projects.find { it.id == t.project_id }?.properties?.takeIf { it.isNotEmpty() }?.let { Properties(t, it, people, locked) }
            t.claimed_by?.takeIf { !t.closed }?.let { Banner(if (it.isAgent) hc.agent else hc.amber, "${it.name} is working on this") }
            t.waiting_on?.takeIf { !t.closed }?.let { w ->
                Banner(hc.amber, (if (w.id == store.me?.id) "Your input is needed to go on" else "Waiting on ${w.name}") + ": answer in the chat",
                    icon = Icons.Outlined.QuestionAnswer, onClick = { nav.go(Screen.Chat(id)) })
            }
            if (!store.guest) Approvals(id)
            Spacer(Modifier.height(8.dp))
            TextEditor("task:$id", t.body, "Add details…", !locked, breaks = true) { v, done ->
                store.update(t, obj("body" to v, "body_mode" to "replace", "confirm" to true), "Changed the text", fail = { done(false) }, ok = {
                    q.edit { it.copy(task = it.task.copy(body = v)) }
                    done(true)
                })
            }
            Todos(q, t, locked)
            if (!store.guest) Attachments("task", id, locked)
            Links(t, locked)
            Related(t, locked) { pick = Pick.Related }
            Spacer(Modifier.height(24.dp))
        }
        ChatPreview(d) { nav.go(Screen.Chat(id)) }
    }

    val close = { pick = null }
    when (pick) {
        null -> Unit
        Pick.Status -> MenuSheet(close, "Status") {
            listOf("open", "in_progress", "done").forEach { s -> MenuRow(null, statusLabel.getValue(s), { close(); if (s != t.status) setStatus(s) }, checked = s == t.status) }
        }
        Pick.Due -> DueSheet(t.due, close, { pick = Pick.Date }) { save("Changed the due date", "due" to it) }
        Pick.Date -> DateDialog(t.due, close) { save("Changed the due date", "due" to it) }
        Pick.Assignee -> PickSheet("Assign to", listOf(Choice("", "Unassigned")) + peopleChoices(people), listOf(t.assignee?.id.orEmpty()), close) { save("Changed the assignee", "assignee" to it.first()) }
        Pick.Priority -> PickSheet("Priority", priorityText.mapIndexed { i, p -> Choice("$i", p) }, listOf("${t.priority}"), close) { save("Changed the priority", "priority" to it.first().toInt()) }
        Pick.Repeat -> PickSheet("Repeat", listOf(Choice("", "Doesn't repeat")) + repeatLabel.map { Choice(it.key, it.value) }, listOf(t.repeat.orEmpty()), close) { save("Changed the repeat", "repeat" to it.first()) }
        Pick.Project -> PickSheet("Move to project", projects.map { Choice(it.id, it.label) }, listOf(t.project_id), close) { save("Moved the task", "project" to it.first()) }
        Pick.Related -> TaskPicker("Add related task", listOf(id) + t.related.map { it.id }, close) { other -> store.relate(id, TaskRef(other.id, other.title), false) }
        Pick.Activity -> Activity("Activity", d.events.filter { it.kind != "commented" }, people, projects, locked, close) { body ->
            save("Previous version restored", "body" to body, "body_mode" to "replace", "confirm" to true)
        }
        Pick.More -> MenuSheet(close) {
            MenuRow(Icons.Outlined.History, "Activity", { pick = Pick.Activity }, end = "${d.events.count { it.kind != "commented" }}")
            MenuRow(Icons.Outlined.Link, "Copy link", { close(); ctx.copy("${store.api?.host}/tasks/$id") })
            MenuRow(Icons.Outlined.SmartToy, "Copy for agent", { close(); ctx.copy(agentBlock("task", id, t.title, store.api?.host.orEmpty())) })
            if (!locked) {
                Line()
                MenuRow(Icons.Outlined.PersonOutline, "Assign…", { pick = Pick.Assignee })
                MenuRow(Icons.Outlined.Flag, "Priority…", { pick = Pick.Priority })
                MenuRow(Icons.Outlined.Repeat, "Repeat…", { pick = Pick.Repeat })
                MenuRow(Icons.Outlined.Folder, "Move to project…", { pick = Pick.Project })
                MenuRow(Icons.Outlined.Hub, "Add related task…", { pick = Pick.Related })
                MenuRow(Icons.Outlined.AutoAwesome, "Ask the assistant about it", { close(); nav.go(Screen.Assistant(task = id, label = t.title)) })
                Line()
                if (t.status == "cancelled") MenuRow(Icons.Outlined.Unarchive, "Unarchive", { close(); setStatus("open") })
                if (!t.closed) MenuRow(Icons.Outlined.Archive, "Archive", { close(); setStatus("cancelled") })
                MenuRow(Icons.Outlined.Delete, "Move to trash", { close(); store.trash(t) }, danger = true)
            } else MenuRow(Icons.Outlined.Restore, "Restore", { close(); store.act { tool("restore_task", "id" to id) } })
        }
    }
}

@Composable
private fun FieldPills(t: TaskItem, locked: Boolean, onPick: (Pick) -> Unit) {
    val me = LocalStore.current.me
    Row(Modifier.horizontalScroll(rememberScrollState()), Arrangement.spacedBy(8.dp), Alignment.CenterVertically) {
        val tone = when (t.status) { "in_progress" -> hc.amber; "done" -> hc.green; else -> null }
        Chip(statusLabel[t.status] ?: t.status, { onPick(Pick.Status) }, tint = tone, enabled = !locked, label = "Status: ${statusLabel[t.status]}")
        val due = t.due?.ifEmpty { null }?.let { dueLabel(it) }
        if (due != null || !locked) Chip(due?.text ?: "No date", { onPick(Pick.Due) }, icon = Icons.Outlined.CalendarToday, enabled = !locked, label = "Due: ${due?.text ?: "no date"}",
            tint = if (t.closed) null else when (due?.tone) { "overdue" -> hc.red; "today" -> hc.blue; else -> null })
        // Like the web: these show once they say something, and the menu sets them.
        t.assignee?.takeIf { it.id != me?.id }?.let {
            Chip(it.name, { onPick(Pick.Assignee) }, icon = if (it.isAgent) Icons.Outlined.SmartToy else Icons.Outlined.PersonOutline, tint = if (it.isAgent) hc.agent else null, enabled = !locked, label = "Assignee: ${it.name}")
        }
        if (t.priority != 2) Chip(priorityText.getOrElse(t.priority) { "Normal" }, { onPick(Pick.Priority) }, icon = Icons.Outlined.Flag, enabled = !locked, label = "Priority: ${priorityText.getOrNull(t.priority)}",
            tint = when (t.priority) { 0 -> hc.red; 1 -> hc.orange; else -> null })
        t.repeat?.let { Chip(repeatLabel[it] ?: it, { onPick(Pick.Repeat) }, icon = Icons.Outlined.Repeat, enabled = !locked) }
        if (t.project.isNotEmpty() && t.project != DEFAULT_PROJECT) Chip(t.project, { onPick(Pick.Project) }, icon = Icons.Outlined.Folder, enabled = !locked, label = "Project: ${t.project}")
    }
}

@Composable
fun DueSheet(due: String?, onClose: () -> Unit, onOther: () -> Unit, onPick: (String) -> Unit) = MenuSheet(onClose, "Due") {
    val today = LocalDate.now()
    val monday = today.with(java.time.temporal.TemporalAdjusters.next(java.time.DayOfWeek.MONDAY))
    listOf("Today" to today, "Tomorrow" to today.plusDays(1), "Next week" to monday).forEach { (label, day) ->
        MenuRow(Icons.Outlined.CalendarToday, label, { onClose(); onPick(day.toString()) }, checked = due == day.toString(), end = dueLabel(day.toString()).text.takeIf { it != label })
    }
    MenuRow(Icons.Outlined.EditCalendar, "Pick a date…", onOther)
    if (!due.isNullOrEmpty()) MenuRow(Icons.Outlined.EventBusy, "No date", { onClose(); onPick("") })
}

/** Who else has this open now. */
@Composable
fun Onlookers(here: List<Here>) = Row(horizontalArrangement = Arrangement.spacedBy((-6).dp)) {
    here.take(4).forEach { Avatar(it.member, 26) }
}

@Composable
private fun Properties(t: TaskItem, properties: List<Property>, people: List<Member>, locked: Boolean) {
    val store = LocalStore.current
    var editing by remember { mutableStateOf<Property?>(null) }
    fun set(p: Property, v: Any) = store.update(t, obj("props" to mapOf(p.name to v)), "Changed ${p.name}")
    Column(Modifier.padding(bottom = 8.dp)) {
        properties.forEach { p ->
            val text = propText(p.type, t.props[p.name])
            Row(Modifier.fillMaxWidth().heightIn(min = 44.dp).then(if (locked) Modifier else Modifier.press { editing = p }), verticalAlignment = Alignment.CenterVertically) {
                Small(p.name, Modifier.weight(.35f), maxLines = 1)
                Text(text.ifEmpty { "Empty" }, Modifier.weight(.65f), fontSize = 14.sp, color = if (text.isEmpty()) hc.mutedFg.copy(alpha = .7f) else hc.fg, maxLines = 2, overflow = TextOverflow.Ellipsis)
            }
        }
    }
    val p = editing ?: return
    val close = { editing = null }
    when (p.type) {
        "date" -> DateDialog(propRaw(t.props[p.name]).firstOrNull(), close, "Clear") { set(p, it.ifEmpty { JsonNull }) }
        "text", "number" -> Ask(p.name, propRaw(t.props[p.name]).firstOrNull().orEmpty(), p.name, close, max = 2000, blank = true,
            keyboard = if (p.type == "number") KeyboardOptions(keyboardType = KeyboardType.Decimal) else KeyboardOptions.Default,
            valid = { p.type != "number" || it.isEmpty() || it.toDoubleOrNull()?.isFinite() == true },
        ) { set(p, if (it.isEmpty()) JsonNull else if (p.type == "number") it.toDouble() else it) }
        else -> {
            val many = p.type == "multi_select"
            var chosen by remember { mutableStateOf(propRaw(t.props[p.name])) }
            val none = if (many) emptyList() else listOf(Choice("", "Not set"))
            val save = { v: List<String> -> chosen = v; set(p, if (many) v else v.firstOrNull()?.ifEmpty { null } ?: JsonNull); Unit }
            PickSheet(p.name, none + if (p.type == "person") peopleChoices(people) else p.options.map { Choice(it, it) }, chosen.ifEmpty { if (many) chosen else listOf("") }, close, many,
                onCreate = if (p.type == "person") null else { o -> store.act(ok = { save(if (many) chosen + o else listOf(o)) }) { tool("update_property", "id" to p.id, "add_option" to o) } },
                onPick = { save(it) })
        }
    }
}

private fun propRaw(v: JsonElement?): List<String> = when (v) {
    null, JsonNull -> emptyList()
    is JsonArray -> v.mapNotNull { (it as? JsonPrimitive)?.content }
    is JsonObject -> listOfNotNull(v.str("id"))
    is JsonPrimitive -> listOf(v.content)
}

@Composable
private fun Todos(q: Query<TaskDetail>, t: TaskItem, locked: Boolean) {
    val store = LocalStore.current
    val adding = rememberTextFieldState()
    fun edit(f: (List<Todo>) -> List<Todo>) = q.edit { it.copy(task = it.task.copy(todos = f(it.task.todos))) }
    fun change(next: List<Todo>, call: Api.() -> JsonObject, ok: () -> Unit = {}) {
        val was = t.todos
        edit { next }
        store.act(fail = { edit { was } }, ok = { ok() }, block = call)
    }
    Column(Modifier.padding(vertical = 4.dp)) {
        t.todos.forEach { td ->
            key(td.id) {
                // One just added has no id of the server's yet.
                val fixed = locked || td.id.startsWith("new-")
                Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                    Checkbox(td.done, { on -> change(t.todos.map { if (it.id == td.id) it.copy(done = on) else it }, { tool("update_todo", "id" to td.id, "done" to on) }) },
                        Modifier.offset(x = (-12).dp).semantics { contentDescription = "Done: ${td.text}" }, enabled = !fixed)
                    Column(Modifier.weight(1f).offset(x = (-12).dp)) {
                        InlineText(td.text, "Todo: ${td.text}", { v -> change(t.todos.map { if (it.id == td.id) it.copy(text = v) else it }, { tool("update_todo", "id" to td.id, "text" to v) }) },
                            Modifier.fillMaxWidth(), !fixed, TextStyle(fontSize = 15.sp, lineHeight = 21.sp, color = if (td.done) hc.mutedFg else hc.fg, textDecoration = if (td.done) TextDecoration.LineThrough else null))
                        td.result?.ifEmpty { null }?.let { Small("→ $it") }
                    }
                    if (!fixed) IconBtn(Icons.Outlined.Close, "Remove “${td.text}”", {
                        change(t.todos - td, { tool("remove_todo", "id" to td.id) }) {
                            store.undoable("Removed “${td.text}”") {
                                val back = tool("add_todos", "task" to t.id, "items" to listOf(td.text)).list<Todo>("todos").last()
                                tool("update_todo", "id" to back.id, "done" to td.done, "position" to td.position, "result" to td.result)
                            }
                        }
                    }, Modifier.offset(x = 12.dp), size = 16.dp, tint = hc.mutedFg.copy(alpha = .7f))
                }
            }
        }
        if (!locked) {
            val add = {
                val text = adding.text.toString().replace(Regex("\\s+"), " ").trim()
                if (text.isNotEmpty()) {
                    adding.clearText()
                    change(t.todos + Todo("new-$text", text, position = t.todos.size), { tool("add_todos", "task" to t.id, "items" to listOf(text)) })
                }
            }
            Row(Modifier.heightIn(min = 48.dp), Arrangement.spacedBy(16.dp), Alignment.CenterVertically) {
                Icon(Icons.Outlined.Add, null, Modifier.size(20.dp), tint = hc.mutedFg)
                BasicTextField(adding, Modifier.weight(1f).semantics { contentDescription = "Add a todo" }, lineLimits = TextFieldLineLimits.SingleLine, inputTransformation = InputTransformation.maxLengthTrim(300), cursorBrush = SolidColor(hc.fg),
                    textStyle = LocalTextStyle.current.copy(color = hc.fg, fontSize = 15.sp),
                    keyboardOptions = KeyboardOptions(capitalization = KeyboardCapitalization.Sentences, imeAction = ImeAction.Next), onKeyboardAction = { add() },
                    decorator = { field -> Box { if (adding.text.isEmpty()) Text("Add a todo…", color = hc.mutedFg, fontSize = 15.sp); field() } })
                if (adding.text.isNotBlank()) IconBtn(Icons.Outlined.Check, "Add todo", add, tint = hc.fg)
            }
        }
    }
}

/** Dependencies, usually set by agents: people see them and can drop them. */
@Composable
private fun Links(t: TaskItem, locked: Boolean) {
    val store = LocalStore.current
    val nav = LocalNav.current
    t.blocked_by.forEach { b ->
        Banner(hc.amber, "Waits on $b", icon = Icons.Outlined.Lock, onClick = if (store.guest) null else ({ nav.go(Screen.Task(b)) })) {
            if (!locked) QuietButton("Remove", {
                store.act(ok = { store.undoable("Removed the dependency") { tool("link_tasks", "blocker" to b, "blocked" to t.id) } }) { tool("link_tasks", "blocker" to b, "blocked" to t.id, "remove" to true) }
            }, color = hc.amber.fg)
        }
    }
    t.blocks.forEach { b -> Banner(Tint(hc.accent, hc.fg.copy(alpha = .7f)), "Blocks $b", onClick = if (store.guest) null else ({ nav.go(Screen.Task(b)) })) }
}

fun Store.relate(task: String, other: TaskRef, remove: Boolean) {
    fun Api.link(remove: Boolean) = tool("link_tasks", "blocker" to task, "blocked" to other.id, "type" to "related", "remove" to remove)
    act(ok = { undoable("${if (remove) "Unlinked" else "Linked"} “${other.title}”") { link(!remove) } }) { link(remove) }
}

@Composable
private fun Related(t: TaskItem, locked: Boolean, onAdd: () -> Unit) {
    if (t.related.isEmpty()) return
    val store = LocalStore.current
    val nav = LocalNav.current
    Column(Modifier.padding(top = 12.dp)) {
        Heading("Related")
        t.related.forEach { r ->
            val done = r.status == "done" || r.status == "cancelled"
            Row(Modifier.fillMaxWidth().heightIn(min = 48.dp).press { nav.go(Screen.Task(r.id)) }, verticalAlignment = Alignment.CenterVertically) {
                Icon(Icons.Outlined.CheckBox, null, Modifier.size(18.dp), tint = hc.mutedFg)
                Text(r.title, Modifier.weight(1f).padding(horizontal = 10.dp), fontSize = 14.sp, maxLines = 1, overflow = TextOverflow.Ellipsis,
                    color = if (done) hc.mutedFg else hc.fg, textDecoration = if (done) TextDecoration.LineThrough else null)
                if (!locked) IconBtn(Icons.Outlined.Close, "Unlink “${r.title}”", { store.relate(t.id, r, true) }, size = 16.dp)
            }
        }
        if (!locked) QuietButton("Add related task", onAdd, color = hc.mutedFg)
    }
}

/** Finds a task by its title. With nothing typed it offers the latest ones. */
@Composable
fun TaskPicker(title: String, skip: List<String>, onClose: () -> Unit, onPick: (TaskItem) -> Unit) {
    var find by remember { mutableStateOf("") }
    val typed = rememberSettled(find.trim())
    val q = rememberQuery("find:$typed", { it.list<TaskItem>("tasks") }) {
        tool("search_tasks", "query" to typed, "include_done" to typed.isNotEmpty(), "sort" to if (typed.isEmpty()) "recent" else "", "limit" to 12)
    }
    Sheet(onClose, title) {
        Field(find, { find = it }, "Find a task…", Modifier.padding(horizontal = 16.dp, vertical = 4.dp))
        val found = q.data?.filter { it.id !in skip }
        LazyColumn {
            if (found?.isEmpty() == true) item { Empty("No matches.") }
            items(found.orEmpty(), key = { it.id }) { t -> MenuRow(Icons.Outlined.CheckBox, t.title, { onClose(); onPick(t) }, end = t.project) }
        }
    }
}

/** The value once it has stopped changing for a moment, so typing doesn't ask the server at every letter. */
@Composable
fun rememberSettled(v: String): String {
    var settled by remember { mutableStateOf(v) }
    LaunchedEffect(v) { kotlinx.coroutines.delay(200); settled = v }
    return settled
}

@Composable
fun Activity(title: String, events: List<Event>, people: List<Member>, projects: List<Project>, locked: Boolean, onClose: () -> Unit, onRestore: (String) -> Unit) {
    val store = LocalStore.current
    val names = people.associate { it.id to it.name } + projects.associate { it.id to it.name }
    Sheet(onClose, title) {
        LazyColumn(Modifier.padding(horizontal = 20.dp)) {
            if (events.isEmpty()) item { Empty("No activity yet.") }
            items(events, key = { it.id }) { e ->
                Column(Modifier.padding(vertical = 8.dp)) {
                    val detail = eventDetail(e, names)
                    Text("${e.actor?.name ?: "Someone"}${e.on_behalf_of?.let { " for ${it.name}" }.orEmpty()} ${verb(e)}${if (detail.isEmpty()) "" else " — $detail"}", fontSize = 14.sp, lineHeight = 20.sp)
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Small(ago(e.at), size = 12.sp)
                        if (!locked && revertable(e)) QuietButton("Revert", { store.act(ok = { store.say("Change reverted") }) { tool("revert_change", "event_id" to e.id) } }, color = hc.mutedFg)
                        val previous = e.data.str("previous_body")
                        if (!locked && previous != null && e.kind.endsWith("updated")) QuietButton("Restore this text", { onClose(); onRestore(previous) }, color = hc.mutedFg)
                    }
                }
            }
        }
    }
}

/** An agent's request on the task it concerns, to decide in place. */
@Composable
private fun Approvals(task: String) {
    val store = LocalStore.current
    val q = rememberQuery("approvals", { it.list<Approval>("approvals") }) { tool("list_approvals") }
    q.data?.filter { it.task?.id == task }?.forEach { a ->
        fun decide(yes: Boolean) = store.act(ok = { store.say(if (yes) "Approved" else "Request declined") }) { tool("decide_approval", "id" to a.id, "approve" to yes) }
        val what = if (a.action == "trash" || a.action == "delete") "move this task to the trash" else a.action
        Banner(hc.amber, "${a.agent.name} wants to $what${a.reason?.ifEmpty { null }?.let { ": $it" } ?: "."}") {
            QuietButton("Deny", { decide(false) }, color = hc.amber.fg)
            QuietButton("Approve", { decide(true) }, color = hc.amber.fg)
        }
    }
}

/** The latest message and a way into the chat; while an agent works on the task, its latest step. */
@Composable
private fun ChatPreview(d: TaskDetail, onOpen: () -> Unit) {
    val trail = LocalStore.current.trails["task:${d.task.id}"]
    val typing = d.here.filter { it.typing && !it.member.isAgent }
    val last = d.comments.lastOrNull()
    val agent = d.task.assignee?.takeIf { it.isAgent }
    val text = when {
        trail != null -> "${trail.agent?.name ?: "The agent"} · ${trail.steps.lastOrNull()?.let(::stepLine) ?: "working…"}"
        typing.isNotEmpty() -> "${typing.first().member.name} is typing…"
        last != null -> "${last.author?.name ?: "Someone"}: ${snippet(last.body)}"
        else -> agent?.let { "Message ${it.name}…" } ?: "Message…"
    }
    Surface(Modifier.padding(horizontal = 12.dp, vertical = 8.dp).fillMaxWidth(), shape = CardShape, color = hc.card, border = BorderStroke(1.dp, hc.border), shadowElevation = 6.dp) {
        Row(
            Modifier.press(onOpen).semantics(mergeDescendants = true) { contentDescription = "Open chat${if (d.comments.isEmpty()) "" else ", ${d.comments.size} messages"}" }
                .heightIn(min = 52.dp).padding(horizontal = 14.dp),
            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Icon(Icons.Outlined.ChatBubbleOutline, null, Modifier.size(18.dp), tint = hc.mutedFg)
            Text(text, Modifier.weight(1f).clearAndSetSemantics { }, fontSize = 14.sp, maxLines = 1, overflow = TextOverflow.Ellipsis, color = if (last != null || trail != null) hc.fg.copy(alpha = .8f) else hc.mutedFg)
            if (d.comments.isNotEmpty()) Pill("${d.comments.size}")
        }
    }
}

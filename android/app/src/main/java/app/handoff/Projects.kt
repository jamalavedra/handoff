package app.handoff

import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.*
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject

@Composable
fun ProjectsPage() {
    val store = LocalStore.current
    val nav = LocalNav.current
    val q = rememberProjects()
    var adding by remember { mutableStateOf(false) }
    LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(start = 16.dp, end = 16.dp, bottom = 120.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
        item {
            Row(verticalAlignment = Alignment.CenterVertically) {
                PageTitle("Projects", Modifier.weight(1f))
                QuietButton("New project", { adding = true })
            }
            OfflineNote()
        }
        item {
            val projects = q.data
            if (projects == null) { if (q.error != null) ErrorText(q.error) else Loading() } else HCard {
                if (projects.isEmpty()) Empty("No projects yet.")
                projects.forEachIndexed { i, p ->
                    if (i > 0) Line()
                    MenuRow(if (p.visibility == "private") Icons.Outlined.Lock else Icons.Outlined.Folder, p.name, { nav.go(Screen.ProjectTasks(p.id)) }, end = "${p.open_tasks} open", emoji = p.emoji?.ifEmpty { null })
                }
            }
        }
    }
    if (adding) {
        var private by remember { mutableStateOf(false) }
        Ask("New project", "", "Name", { adding = false }, max = 100, extra = {
            Row(Modifier.padding(top = 8.dp), Arrangement.spacedBy(8.dp)) {
                Chip("Whole company", { private = false }, on = !private, outlined = true)
                Chip("Private", { private = true }, on = private, outlined = true)
            }
        }) { name -> store.act { tool("create_project", "name" to name, "visibility" to if (private) "private" else "company") } }
    }
}

@Composable
fun ProjectScreen(id: String, startOnNotes: Boolean, onAdd: () -> Unit) {
    val nav = LocalNav.current
    val store = LocalStore.current
    val project = rememberProjects().data?.find { it.id == id }
    val views = rememberViews().data.orEmpty().filter { it.project_id == id && !it.page }
    var notes by rememberSaveable { mutableStateOf(startOnNotes) }
    var viewId by rememberSaveable { mutableStateOf<String?>(null) }
    var find by rememberSaveable { mutableStateOf<String?>(null) }
    var viewing by remember { mutableStateOf(false) }
    val view = views.find { it.id == viewId }
    val config = view?.config
    val prefs = remember(config) { readPrefs(config) }
    val look = rememberLook(view?.id ?: id, prefs)
    val showDone = look.prefs.showDone
    val ctx = Ctx(project?.properties.orEmpty(), rememberPeople())
    val q = rememberTasks("project:$id:$showDone".takeIf { !notes }, "project" to id, "include_done" to showDone)
    val board = look.prefs.layout == "board" && look.prefs.byStatus && !notes
    val done = rememberQuery("done:$id".takeIf { board }, { it.list<TaskItem>("tasks") }) {
        tool("search_tasks", "project" to id, "status" to listOf("done"), "sort" to "recent", "limit" to 20)
    }
    fun create() { store.act(ok = { r -> (r["note"] as? JsonObject)?.str("id")?.let { nav.go(Screen.NotePage(it)) } }) { tool("create_note", "project" to id, "title" to "Untitled") } }
    Column(Modifier.fillMaxSize()) {
        TopLine(nav::back) {
            if (notes) QuietButton("New note", ::create) else {
                IconBtn(Icons.Outlined.Search, "Find in this project", { find = if (find == null) "" else null })
                IconBtn(Icons.Outlined.Tune, "View", { viewing = true }, tint = if (look.changed || look.prefs.filter.active > 0) hc.fg else hc.mutedFg)
                IconBtn(Icons.Outlined.Add, "New task", onAdd, tint = hc.fg)
            }
        }
        val top = @Composable {
            Column {
                PageTitle(project?.label ?: "Project")
                Row(Modifier.horizontalScroll(rememberScrollState()), Arrangement.spacedBy(6.dp)) {
                    val off = Tint(Color.Transparent, hc.mutedFg)
                    Chip("Tasks", { notes = false }, on = !notes, tint = off.takeIf { notes })
                    Chip("Notes", { notes = true }, on = notes, tint = off.takeIf { !notes })
                    if (!notes && views.isNotEmpty()) {
                        Spacer(Modifier.width(4.dp))
                        Chip("All", { viewId = null }, on = view == null, outlined = true)
                        views.forEach { v -> Chip(v.name, { viewId = v.id }, on = v.id == viewId, outlined = true) }
                    }
                }
                find?.takeIf { !notes }?.let { f -> Field(f, { find = it }, "Find in this project", Modifier.padding(vertical = 4.dp)) }
                OfflineNote()
            }
        }
        if (notes) ProjectNotes(id, top) else TaskListView(q, done.data.orEmpty(), look, ctx, find.orEmpty().trim(), "No tasks here yet.") { item(key = "top") { top() } }
    }
    if (viewing) ViewSheet(look, ctx, { viewing = false }) { ViewActions(look, view, id) { viewing = false; viewId = it } }
}

@Composable
private fun ProjectNotes(project: String, top: @Composable () -> Unit) {
    val nav = LocalNav.current
    var pages by rememberSaveable { mutableIntStateOf(1) }
    val q = rememberQuery("notes:$project:$pages", { it.list<Note>("notes") }) {
        obj("notes" to (0 until pages).flatMap { tool("list_notes", "project" to project, "limit" to 100, "offset" to it * 100)["notes"] as JsonArray })
    }
    LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(start = 16.dp, end = 16.dp, bottom = 120.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
        item { top() }
        val notes = q.data
        if (notes == null) return@LazyColumn item { if (q.error != null) ErrorText(q.error) else Loading() }
        if (notes.isEmpty()) item { HCard { Empty("No notes yet. Notes are this project's context: decisions, preferences, references. The agent reads them whenever it works on a task here.") } }
        items(notes, key = { it.id }) { n ->
            HCard(Modifier.press { nav.go(Screen.NotePage(n.id)) }) {
                Column(Modifier.padding(horizontal = 16.dp, vertical = 12.dp)) {
                    Text(n.title, fontSize = 15.sp, fontWeight = FontWeight.Medium, maxLines = 2, overflow = TextOverflow.Ellipsis)
                    Small("${(n.updated_by ?: n.created_by)?.name ?: "Someone"} · ${ago(n.updated_at)}", size = 12.sp)
                }
            }
        }
        if (notes.size == pages * 100) item { QuietButton("Show more", { pages++ }) }
    }
}

@Composable
fun NoteScreen(id: String) {
    val store = LocalStore.current
    val nav = LocalNav.current
    val ctx = LocalContext.current
    val q = rememberQuery("note:$id", { it.to<NoteDetail>() }) { tool("get_note", "id" to id) }
    var menu by remember { mutableStateOf(false) }
    var history by remember { mutableStateOf(false) }
    Watch("watch_note", id)
    LaunchedEffect(id) { store.quietly({ store.changes.tryEmit(LiveMsg("inbox")) }) { tool("mark_read", "note" to id) } }
    val d = q.data
    if (d == null) {
        Column { TopLine(nav::back); if (q.error != null) ErrorText(q.error, Modifier.padding(20.dp)) else Loading() }
        return
    }
    val n = d.note
    val locked = n.deleted_at != null
    Column(Modifier.fillMaxSize().imePadding()) {
        TopLine(nav::back, sub = if (locked) "In trash" else "${n.project} / Notes") {
            Onlookers(d.here)
            IconBtn(Icons.Outlined.MoreHoriz, "More actions", { menu = true })
        }
        Column(Modifier.verticalScroll(rememberScrollState()).padding(horizontal = 16.dp).padding(bottom = 32.dp)) {
            TitleEditor(n.title, !locked, false, { v ->
                q.edit { it.copy(note = it.note.copy(title = v)) }
                store.act { tool("update_note", "id" to id, "title" to v) }
            }, Modifier.fillMaxWidth(), focus = n.title == "Untitled" && n.body.isEmpty() && !locked)
            Small("${n.created_by?.name ?: "Someone"} · updated ${ago(n.updated_at)}${n.updated_by?.takeIf { it.id != n.created_by?.id }?.let { " by ${it.name}" }.orEmpty()}", Modifier.padding(vertical = 8.dp))
            TextEditor("note:$id", n.body, "Write the note…", !locked, breaks = false) { v, done ->
                store.act(fail = { done(false) }, ok = { q.edit { it.copy(note = it.note.copy(body = v)) }; done(true) }) { tool("update_note", "id" to id, "body" to v) }
            }
            Spacer(Modifier.height(24.dp))
            Attachments("note", id, locked)
            if (d.comments.isNotEmpty()) Heading("Comments", Modifier.padding(top = 16.dp))
            d.comments.forEach { c ->
                Column(Modifier.padding(vertical = 8.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Small("${c.author?.name ?: "Someone"} · ${ago(c.created_at)}", size = 12.sp)
                    About(c.passage)
                    Markdown(c.body)
                }
            }
        }
    }
    if (menu) MenuSheet({ menu = false }) {
        val close = { menu = false }
        MenuRow(Icons.Outlined.History, "Activity", { close(); history = true }, end = "${d.events.size}")
        MenuRow(Icons.Outlined.Link, "Copy link", { close(); ctx.copy("${store.api?.host}/notes/$id") })
        MenuRow(Icons.Outlined.SmartToy, "Copy for agent", { close(); ctx.copy(agentBlock("note", id, n.title, store.api?.host.orEmpty())) })
        if (locked) MenuRow(Icons.Outlined.Restore, "Restore", { close(); store.act { tool("restore_note", "id" to id) } })
        else MenuRow(Icons.Outlined.Delete, "Move to trash", {
            close()
            store.act(ok = { store.undoable("Moved to trash") { tool("restore_note", "id" to id) } }) { tool("trash_note", "id" to id) }
        }, danger = true)
    }
    if (history) Activity("Activity", d.events, emptyList(), emptyList(), locked, { history = false }) { body ->
        store.act(ok = { store.say("Previous version restored") }) { tool("update_note", "id" to id, "body" to body) }
    }
}

@Composable
fun SearchScreen(onAssistant: () -> Unit) {
    val nav = LocalNav.current
    var find by rememberSaveable { mutableStateOf("") }
    val typed = rememberSettled(find.trim())
    val asked = typed.length > 1
    val q = rememberQuery("search:$typed".takeIf { asked }, { it.to<Found>() }) { tool("search", "query" to typed, "limit" to 10) }
    // The last answer stays while the next one is on its way.
    var last by remember { mutableStateOf<Found?>(null) }
    LaunchedEffect(q.data, asked) { if (!asked) last = null else q.data?.let { last = it } }
    val requester = remember { FocusRequester() }
    LaunchedEffect(Unit) { if (find.isEmpty()) requester.requestFocus() }
    Column(Modifier.fillMaxSize().imePadding()) {
        TopLine(nav::back, "Search")
        Field(find, { find = it }, "Tasks, notes, people and projects", Modifier.padding(horizontal = 16.dp).focusRequester(requester), leading = { Icon(Icons.Outlined.Search, null, tint = hc.mutedFg) })
        LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(vertical = 8.dp)) {
            val f = last
            if (q.error != null) item { ErrorText(q.error, Modifier.padding(20.dp)) }
            if (f == null) return@LazyColumn item { if (asked && q.error == null) Loading() else MenuRow(Icons.Outlined.AutoAwesome, "Ask the assistant instead", onAssistant) }
            if (f.tasks.isEmpty() && f.notes.isEmpty() && f.people.isEmpty() && f.projects.isEmpty()) item { Empty("No matches.") }
            fun group(title: String, n: Int, row: @Composable (Int) -> Unit) {
                if (n == 0) return
                item { Heading(title, Modifier.padding(start = 20.dp, top = 12.dp)) }
                items(n) { row(it) }
            }
            group("Tasks", f.tasks.size) { f.tasks[it].let { t -> MenuRow(if (t.closed) Icons.Outlined.CheckCircle else Icons.Outlined.CheckBox, t.title, { nav.go(Screen.Task(t.id)) }, end = t.project) } }
            group("Notes", f.notes.size) { f.notes[it].let { n -> MenuRow(Icons.Outlined.Description, n.title, { nav.go(Screen.NotePage(n.id)) }, end = n.project) } }
            group("Projects", f.projects.size) { f.projects[it].let { p -> MenuRow(Icons.Outlined.Folder, p.label, { nav.go(Screen.ProjectTasks(p.id)) }, end = "${p.open_tasks}") } }
            group("People", f.people.size) { i -> f.people[i].let { m -> Row(Modifier.padding(horizontal = 20.dp, vertical = 10.dp), Arrangement.spacedBy(12.dp), Alignment.CenterVertically) { Avatar(m); Text(m.name) } } }
        }
    }
}

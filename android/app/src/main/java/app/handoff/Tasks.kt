package app.handoff

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.*
import androidx.compose.material.icons.rounded.Flag
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.PathEffect
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.core.content.edit
import java.time.LocalDate
import kotlinx.serialization.json.JsonObject

// Task lists: rows, sections, the board, and how a list is shown (web/src/pages/tasks.tsx, board.tsx).

@Composable
fun StatusCircle(t: TaskItem) {
    val size = Modifier.size(20.dp)
    when {
        t.status == "done" -> Box(size.background(hc.primary, CircleShape), Alignment.Center) { Icon(Icons.Outlined.Check, null, Modifier.size(14.dp), tint = hc.primaryFg) }
        t.status == "cancelled" -> Box(size.border(1.5.dp, hc.input, CircleShape), Alignment.Center) { Icon(Icons.Outlined.Close, null, Modifier.size(12.dp), tint = hc.mutedFg) }
        t.status == "in_progress" || t.claimed_by != null -> {
            val amber = Color(0xFFF59E0B)
            Canvas(size) {
                drawCircle(amber, this.size.minDimension / 2 - .75.dp.toPx(), style = Stroke(1.5.dp.toPx()))
                drawArc(amber, 90f, 180f, true)
            }
        }
        else -> {
            val blocked = !t.ready && t.blocked_by.isNotEmpty()
            val color = if (blocked) hc.input else hc.fg.copy(alpha = .4f)
            Canvas(size) {
                drawCircle(color, this.size.minDimension / 2 - 1.dp.toPx(), style = Stroke(1.5.dp.toPx(), pathEffect = if (blocked) PathEffect.dashPathEffect(floatArrayOf(8f, 6f)) else null))
            }
        }
    }
}

@Composable
fun TaskCheck(t: TaskItem, enabled: Boolean, onToggle: () -> Unit, modifier: Modifier = Modifier) =
    IconButton(onToggle, modifier.semantics { contentDescription = if (t.closed) "Reopen ${t.title}" else "Mark ${t.title} done" }, enabled = enabled) { StatusCircle(t) }

@Composable
fun DuePill(due: String, done: Boolean) {
    val l = dueLabel(due)
    Pill(l.text, if (done) null else when (l.tone) { "overdue" -> hc.red; "today" -> hc.blue; else -> null })
}

@OptIn(ExperimentalFoundationApi::class, ExperimentalLayoutApi::class)
@Composable
fun TaskRow(t: TaskItem, onToggle: () -> Unit, onOpen: () -> Unit, onHold: (() -> Unit)? = null, properties: List<Property> = emptyList(), enabled: Boolean = true) {
    val me = LocalStore.current.me
    Surface(shape = CardShape, color = hc.card, border = BorderStroke(1.dp, hc.border), modifier = Modifier.fillMaxWidth()) {
        Row(
            Modifier.combinedClickable(onLongClick = onHold, onLongClickLabel = "Move", onClickLabel = "Open", onClick = onOpen).heightIn(min = 56.dp).padding(end = 12.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            TaskCheck(t, enabled, onToggle)
            Column(Modifier.weight(1f).padding(vertical = 8.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    if (t.unseen && !t.closed) Box(Modifier.semantics { contentDescription = "Changed by someone else" }) { Dot(hc.unseen) }
                    Text(t.title, Modifier.weight(1f, fill = false), fontSize = 15.sp, lineHeight = 20.sp, fontWeight = FontWeight.Medium, maxLines = 2, overflow = TextOverflow.Ellipsis,
                        color = if (t.closed) hc.mutedFg else hc.fg, textDecoration = if (t.closed) TextDecoration.LineThrough else null)
                    if (t.priority < 2 && !t.closed) Icon(if (t.priority == 0) Icons.Rounded.Flag else Icons.Outlined.Flag, priorityText.getOrNull(t.priority), Modifier.size(14.dp), tint = if (t.priority == 0) Color(0xFFEF4444) else Color(0xFFF97316))
                }
                val note = t.agent_note?.lineSequence()?.firstOrNull()?.ifBlank { null }
                if (t.triage == "pending") Small("Being looked at…", color = hc.violet)
                else if (note != null && !t.closed) Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                    Icon(Icons.Outlined.SmartToy, null, Modifier.size(12.dp), tint = hc.violet)
                    Small(snippet(note), maxLines = 1)
                }
                val own = properties.mapNotNull { p -> propText(p.type, t.props[p.name]).ifEmpty { null } }
                if (own.isNotEmpty()) FlowRow(Modifier.padding(top = 2.dp), horizontalArrangement = Arrangement.spacedBy(4.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) { own.forEach { Pill(it) } }
            }
            Row(Modifier.padding(start = 8.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                t.claimed_by?.takeIf { !t.closed }?.let { Avatar(it, 20) }
                t.waiting_on?.takeIf { !t.closed }?.let { w ->
                    if (w.id == me?.id) Pill("Needs you", hc.amber) else Pill(null, hc.amber, icon = Icons.Outlined.QuestionAnswer, label = "Needs ${w.name}")
                }
                if (!t.closed && !t.ready && t.blocked_by.isNotEmpty() && t.claimed_by == null) Pill(null, hc.amber, icon = Icons.Outlined.Lock, label = "Waiting on another task")
                t.assignee?.takeIf { it.id != me?.id && it.id != t.claimed_by?.id }?.let { Avatar(it) }
                if (t.repeat != null && !t.closed) Icon(Icons.Outlined.Repeat, "Repeats", Modifier.size(14.dp), tint = hc.mutedFg)
                t.todo_progress?.takeIf { it.total > 0 }?.let { p ->
                    Text("${p.done}/${p.total}", Modifier.semantics { contentDescription = "${p.done} of ${p.total} todos done" }, fontSize = 12.sp, style = Digits, color = if (p.done == p.total) hc.green.fg else hc.mutedFg)
                }
                t.due?.ifEmpty { null }?.let { DuePill(it, t.closed) }
            }
        }
    }
}

// ── How a list is shown ──────────────────────────────────────────────────────

/** A list's look: as its view was saved, until it's changed on this device. */
class ListLook(private val local: android.content.SharedPreferences, scope: String, saved: ListPrefs) {
    private val key = "view:$scope"
    val saved = saved
    var prefs by mutableStateOf(local.getString(key, null)?.let { runCatching { readPrefs(json.parseToJsonElement(it)) }.getOrNull() } ?: saved)
        private set
    val changed get() = prefs != saved

    fun set(p: ListPrefs) {
        prefs = p
        local.edit { if (p == saved) remove(key) else putString(key, p.toJson().toString()) }
    }
}

@Composable
fun rememberLook(scope: String, saved: ListPrefs): ListLook {
    val local = LocalStore.current.local
    return remember(scope, saved) { ListLook(local, scope, saved) }
}

/** The sheet behind a list's View button: layout, grouping, order and filters, and keeping them as a view. */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun ViewSheet(look: ListLook, ctx: Ctx, onClose: () -> Unit, actions: @Composable ColumnScope.() -> Unit) {
    val p = look.prefs
    var picking by remember { mutableStateOf<String?>(null) }
    fun filter(f: Filter.() -> Filter) = look.set(p.copy(filter = p.filter.f()))
    fun <T> List<T>.flip(x: T) = if (x in this) this - x else this + x
    Sheet(onClose, "View") {
        LazyColumn(Modifier.padding(horizontal = 20.dp)) {
            item {
                Options("Layout") {
                    Chip("List", { look.set(p.copy(layout = "list")) }, on = p.layout != "board", outlined = true)
                    Chip("Board", { look.set(p.copy(layout = "board")) }, on = p.layout == "board", outlined = true)
                }
                Row(Modifier.fillMaxWidth().padding(vertical = 4.dp), Arrangement.SpaceBetween, Alignment.CenterVertically) {
                    Text("Group by")
                    val name = groupChoices(ctx.properties).find { it.first == p.groupBy.substringBefore(':') }?.second
                    val unit = p.groupBy.substringAfter(':', "")
                    Chip(if (name == null) (if (p.layout == "board") "Status" else "None") else if (unit.isEmpty()) name else "$name, by $unit", { picking = "group" })
                }
                Row(Modifier.fillMaxWidth().padding(vertical = 4.dp), Arrangement.SpaceBetween, Alignment.CenterVertically) {
                    Text("Sort by")
                    Chip(sortLabel.getValue(p.sort), { picking = "sort" })
                }
                Row(Modifier.fillMaxWidth(), Arrangement.SpaceBetween, Alignment.CenterVertically) {
                    Text("Show completed")
                    Switch(p.showDone, { look.set(p.copy(showDone = it)) }, Modifier.semantics { contentDescription = "Show completed" })
                }
                Options("Status") { statusFilterLabel.forEach { (k, l) -> Chip(l, { filter { copy(status = status.flip(k)) } }, on = k in p.filter.status, outlined = true) } }
                Options("Due") { dueFilterLabel.forEach { (k, l) -> Chip(l, { filter { copy(due = due.flip(k)) } }, on = k in p.filter.due, outlined = true) } }
                Options("Priority") { priorityText.forEachIndexed { i, l -> Chip(l, { filter { copy(priority = priority.flip(i)) } }, on = i in p.filter.priority, outlined = true) } }
                ctx.properties.filter { it.type in setOf("select", "multi_select", "person") }.forEach { prop ->
                    val options = if (prop.type == "person") ctx.people.map { it.id to it.name } else prop.options.map { it to it }
                    val picked = p.filter.props[prop.id].orEmpty()
                    Options(prop.name) {
                        (options + ("" to "Not set")).forEach { (k, l) -> Chip(l, { filter { copy(props = (props + (prop.id to picked.flip(k))).filterValues { it.isNotEmpty() }) } }, on = k in picked, outlined = true) }
                    }
                }
                Row {
                    if (p.filter.active > 0) QuietButton("Clear filters", { filter { Filter() } })
                    if (look.changed) QuietButton("Reset view", { look.set(look.saved) })
                }
            }
            item { Column(content = actions) }
        }
    }
    when (picking) {
        "sort" -> PickSheet("Sort by", sortLabel.map { Choice(it.key, it.value) }, listOf(p.sort), { picking = null }) { look.set(p.copy(sort = it.first())) }
        "group" -> PickSheet("Group by", listOf(Choice("", "None")) + groupChoices(ctx.properties).flatMap { (k, l, date) ->
            // A due date alone groups as overdue, today, upcoming; any date also by day, week or month.
            (if (!date || k == "due") listOf(Choice(k, l)) else emptyList()) + if (date) listOf("day", "week", "month").map { Choice("$k:$it", "$l, by $it") } else emptyList()
        }, listOf(p.groupBy), { picking = null }) { look.set(p.copy(groupBy = it.first(), columns = emptyList())) }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun Options(title: String, content: @Composable FlowRowScope.() -> Unit) = Column(Modifier.padding(vertical = 6.dp)) {
    Heading(title)
    FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), content = content)
}

/** Asks for a view's name, and whether it's for everyone when that's a choice. */
@Composable
fun NameView(title: String, name: String, canShare: Boolean, onClose: () -> Unit, onSave: (String, Boolean) -> Unit) {
    var shared by remember { mutableStateOf(false) }
    Ask(title, name, "Name", onClose, max = 60, extra = {
        if (canShare) Row(Modifier.padding(top = 8.dp), Arrangement.spacedBy(12.dp), Alignment.CenterVertically) {
            Switch(shared, { shared = it }, Modifier.semantics { contentDescription = "Everyone in the project sees it" })
            Text("Everyone in the project sees it", fontSize = 14.sp)
        }
    }) { onSave(it, shared) }
}

/** Saving, renaming and deleting the view a list shows. project is null for the person's own tasks. */
@Composable
fun ColumnScope.ViewActions(look: ListLook, view: SavedView?, project: String?, onOpen: (String?) -> Unit) {
    val store = LocalStore.current
    var naming by remember { mutableStateOf<String?>(null) }
    val config = look.prefs.toJson()
    Line()
    if (look.changed && view != null) MenuRow(Icons.Outlined.Save, if (view.shared) "Save “${view.name}” for everyone" else "Save “${view.name}”", {
        store.act(ok = { look.set(look.saved); store.say("“${view.name}” saved") }) { tool("save_view", "id" to view.id, "config" to config) }
    })
    MenuRow(Icons.Outlined.BookmarkAdd, if (project == null) "Save as page…" else "Save as new view…", { naming = "new" })
    if (view != null) {
        MenuRow(Icons.Outlined.Edit, "Rename “${view.name}”…", { naming = "rename" })
        if (!view.shared && project != null) MenuRow(Icons.Outlined.Group, "Share “${view.name}” with everyone", { store.act(ok = { store.say("Everyone in the project sees it now") }) { tool("save_view", "id" to view.id, "shared" to true) } })
        MenuRow(Icons.Outlined.Delete, if (view.shared) "Delete “${view.name}” for everyone" else "Delete “${view.name}”", {
            onOpen(null)
            store.act(ok = {
                store.undoable("Deleted “${view.name}”") { tool("save_view", "project" to view.project_id, "page" to view.page, "name" to view.name, "shared" to view.shared, "config" to view.config) }
            }) { tool("delete_view", "id" to view.id) }
        }, danger = true)
    }
    when (naming) {
        "new" -> NameView(if (project == null) "Save as page" else "Save as new view", "", project != null, { naming = null }) { name, shared ->
            store.act(ok = { r -> look.set(look.saved); onOpen(r.str("id")) }) {
                tool("save_view", "project" to project, "page" to (project == null), "name" to name, "shared" to shared.takeIf { project != null }, "config" to config)
            }
        }
        "rename" -> NameView("Rename", view?.name.orEmpty(), false, { naming = null }) { name, _ -> store.act { tool("save_view", "id" to view?.id, "name" to name) } }
    }
}

// ── The list and the board ───────────────────────────────────────────────────

@Composable
fun OfflineNote() {
    val store = LocalStore.current
    if (!store.online) Banner(Tint(hc.accent, hc.fg.copy(alpha = .8f)), "Offline: showing what was here last time.", icon = Icons.Outlined.CloudOff)
}

/** Tasks added on this device that the server doesn't have yet. */
fun LazyListScope.waitingTasks(tasks: List<PendingTask>, store: Store) = items(tasks, key = { it.external_id }) { t ->
    HCard {
        Row(Modifier.padding(start = 16.dp, end = 4.dp).heightIn(min = 56.dp), verticalAlignment = Alignment.CenterVertically) {
            Column(Modifier.weight(1f).padding(vertical = 8.dp)) {
                Text(t.title, fontSize = 15.sp, fontWeight = FontWeight.Medium, maxLines = 2)
                Small(t.error?.let { "Not added: $it" } ?: "Waiting to be sent", color = if (t.error != null) hc.destructive else hc.mutedFg)
            }
            if (t.error != null) {
                QuietButton("Retry", { store.outbox.retry(t.external_id); store.sendWaiting() })
                IconBtn(Icons.Outlined.Close, "Discard ${t.title}", { store.outbox.drop(t.external_id) }, size = 16.dp)
            }
        }
    }
}

/** One list of tasks as its look says, with whatever goes above it. done are the latest finished ones. */
@Composable
fun TaskListView(q: Query<List<TaskItem>>, done: List<TaskItem>, look: ListLook, ctx: Ctx, query: String, empty: String, header: LazyListScope.() -> Unit = {}) {
    val store = LocalStore.current
    val nav = LocalNav.current
    val p = look.prefs
    val pull = Modifier.fillMaxSize()
    val refresh = { store.sendWaiting(); q.refresh() }
    var pulled by remember { mutableStateOf(false) }
    LaunchedEffect(q.loading) { if (!q.loading) pulled = false }
    PullToRefreshBox(pulled && q.loading, { pulled = true; refresh() }, pull) {
        if (p.layout == "board") {
            val all = q.data.orEmpty().let { l -> if (p.byStatus) l + done.filter { d -> l.none { it.id == d.id } } else l }
            val groups = orderGroups(groupTasks(sortTasks(filterTasks(all, p.filter, ctx, query), p.sort), p.groupBy, ctx), p.columns)
            Column {
                // The page's top scrolls sideways with nothing, so it sits above the columns.
                LazyColumn(Modifier.padding(horizontal = 16.dp), verticalArrangement = Arrangement.spacedBy(8.dp), userScrollEnabled = false) { header() }
                if (q.data == null) { if (q.error != null) ErrorText(q.error, Modifier.padding(20.dp)) else Loading() } else Board(q, groups, look, ctx)
            }
            return@PullToRefreshBox
        }
        LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(start = 16.dp, end = 16.dp, bottom = 120.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            header()
            val tasks = q.data
            if (tasks == null) return@LazyColumn item { if (q.error != null) ErrorText(q.error, Modifier.padding(8.dp)) else Loading() }
            val finished = if (p.showDone) filterTasks(done.filter { d -> tasks.none { it.id == d.id } }, p.filter, ctx, query) else emptyList()
            val sections = arrange(tasks, p, ctx, query)
            fun rows(list: List<TaskItem>, where: String) = items(list, key = { "$where:${it.id}" }) { t ->
                TaskRow(t, { store.toggleIn(q, t) }, { nav.go(Screen.Task(t.id)) }, properties = ctx.properties)
            }
            if (sections.isEmpty()) item {
                HCard {
                    Empty(if (query.isNotEmpty()) "No tasks match “$query”." else if (p.filter.active > 0) "No tasks match these filters." else empty)
                    if (p.filter.active > 0) QuietButton("Clear filters", { look.set(p.copy(filter = Filter())) }, Modifier.align(Alignment.CenterHorizontally))
                }
            }
            sections.forEach { s ->
                if (s.title.isNotEmpty()) item(key = "h:${s.key}") { SectionTitle(s.title, s.tasks.size, s.key == "overdue") }
                rows(s.tasks, s.key)
            }
            if (finished.isNotEmpty()) {
                item(key = "h:finished") { SectionTitle("Completed", finished.size) }
                rows(finished, "finished")
            }
        }
    }
}

@Composable
private fun SectionTitle(title: String, n: Int, late: Boolean = false) = Row(Modifier.padding(start = 4.dp, top = 12.dp), Arrangement.spacedBy(8.dp)) {
    Small(title, Modifier.semantics { heading() }, if (late) hc.destructive else hc.mutedFg, weight = FontWeight.Medium)
    Small("$n", color = hc.fg.copy(alpha = .45f))
}

/** Puts a task in a group: a status, which may release a claim, or a field's value. */
private fun Store.move(q: Query<List<TaskItem>>, t: TaskItem, g: Group) {
    val set = g.set ?: return
    val status = set.str("status") ?: return Unit.also { update(t, set, "Moved “${t.title}” to ${g.title}") }
    val back = { q.patch(t.id) { t } }
    q.patch(t.id) { it.copy(status = status, claimed_by = if (status == "open") null else it.claimed_by) }
    when (status) {
        "done" -> close(t, fail = back)
        "in_progress" -> act(back) { tool("update_task", "id" to t.id, "status" to "in_progress") }
        else -> act(back) {
            val held = t.claimed_by != null
            if (held) tool("release_task", "id" to t.id) // which reopens a started task
            if (t.status == "open" || (held && t.status == "in_progress")) obj() else tool("update_task", "id" to t.id, "status" to "open")
        }
    }
}

/** A column per group; holding a card (or its arrow) moves it to another. */
@Composable
private fun Board(q: Query<List<TaskItem>>, groups: List<Group>, look: ListLook, ctx: Ctx) {
    val store = LocalStore.current
    val nav = LocalNav.current
    var moving by remember { mutableStateOf<Pair<TaskItem, String>?>(null) }
    var column by remember { mutableStateOf<String?>(null) }
    LazyRow(Modifier.fillMaxSize(), contentPadding = PaddingValues(horizontal = 16.dp, vertical = 8.dp), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
        items(groups, key = { it.key }) { g ->
            Column(Modifier.fillParentMaxWidth(.82f).clip(RoundedCornerShape(16.dp)).background(hc.accent).padding(8.dp)) {
                Row(Modifier.padding(start = 8.dp), Arrangement.spacedBy(8.dp), Alignment.CenterVertically) {
                    Heading(g.title)
                    Small("${g.tasks.size}", Modifier.weight(1f))
                    IconBtn(Icons.Outlined.MoreHoriz, "Move the column ${g.title}", { column = g.key }, size = 18.dp)
                }
                LazyColumn(contentPadding = PaddingValues(bottom = 110.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    if (g.tasks.isEmpty()) item { Empty("Nothing here") }
                    items(g.tasks, key = { it.id }) { t ->
                        TaskRow(t, { store.toggleIn(q, t) }, { nav.go(Screen.Task(t.id)) }, { moving = t to g.key }, ctx.properties)
                    }
                }
            }
        }
    }
    moving?.let { (t, from) ->
        MenuSheet({ moving = null }, "Move “${t.title}” to") {
            groups.filter { it.set != null }.forEach { g -> MenuRow(null, g.title, { moving = null; if (g.key != from) store.move(q, t, g) }, checked = g.key == from) }
        }
    }
    column?.let { key ->
        val keys = groups.map { it.key }
        val i = keys.indexOf(key)
        fun shift(by: Int) { column = null; look.set(look.prefs.copy(columns = keys.toMutableList().apply { removeAt(i); add(i + by, key) })) }
        MenuSheet({ column = null }) {
            MenuRow(Icons.Outlined.ChevronLeft, "Move left", { shift(-1) }, enabled = i > 0)
            MenuRow(Icons.Outlined.ChevronRight, "Move right", { shift(1) }, enabled = i < keys.lastIndex)
        }
    }
}

// ── My tasks, Today and saved pages ──────────────────────────────────────────

@Composable
fun rememberViews(): Query<List<SavedView>> = rememberQuery("views", { it.list("views") }) { tool("list_views") }

private val todayLook = ListPrefs(groupBy = "due")

/** Today's tasks: due today or overdue, from every project. Shared with the widget. */
fun Api.today(): JsonObject = allTasks("assignee" to "me", "due_before" to LocalDate.now().plusDays(1).toString())

/** page is "mine", "today", or the id of a list saved as a page. */
@Composable
fun MyTasks(page: String, onPage: (String) -> Unit, onFind: () -> Unit) {
    val store = LocalStore.current
    val views = rememberViews().data.orEmpty()
    val pages = views.filter { it.page }
    val saved = pages.find { it.id == page }
    val today = page == "today"
    // A page of a project's tasks reads that project; the others, this person's own.
    val project = saved?.project_id
    val config = saved?.config
    val prefs = remember(page, config) { if (today) todayLook else readPrefs(config) }
    val look = rememberLook(page, prefs)
    val ctx = Ctx(rememberProjects().data?.find { it.id == project }?.properties.orEmpty(), rememberPeople())
    val q = rememberQuery(if (today) "today" else project?.let { "project:$it" } ?: "mine", { it.list<TaskItem>("tasks") }) {
        if (today) today() else if (project != null) allTasks("project" to project) else allTasks("assignee" to "me", "sort" to "recent")
    }
    val wantDone = look.prefs.showDone || look.prefs.layout == "board"
    val done = rememberQuery("done:${project ?: "mine"}".takeIf { wantDone }, { it.list<TaskItem>("tasks") }) {
        tool("search_tasks", "assignee" to "me".takeIf { project == null }, "project" to project, "status" to listOf("done"), "sort" to "recent", "limit" to 20)
    }
    var viewing by remember { mutableStateOf(false) }
    val pending by store.outbox.pending.collectAsState()
    TaskListView(q, done.data.orEmpty(), look, ctx, "", if (today) "Nothing due today." else "Nothing assigned to you. Agents can assign tasks to you too.") {
        item(key = "top") {
            Column {
                Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                    PageTitle(if (today) "Today" else saved?.name ?: "My tasks", Modifier.weight(1f))
                    IconBtn(Icons.Outlined.Search, "Search", onFind)
                    IconBtn(Icons.Outlined.Tune, "View", { viewing = true }, tint = if (look.changed || look.prefs.filter.active > 0) hc.fg else hc.mutedFg)
                }
                Row(Modifier.horizontalScroll(rememberScrollState()), Arrangement.spacedBy(6.dp)) {
                    Chip("My tasks", { onPage("mine") }, on = page == "mine", outlined = true)
                    Chip("Today", { onPage("today") }, on = today, outlined = true)
                    pages.forEach { v -> Chip(v.name, { onPage(v.id) }, on = v.id == page, outlined = true) }
                }
                OfflineNote()
            }
        }
        waitingTasks(pending.filter(store::mine), store)
    }
    if (viewing) ViewSheet(look, ctx, { viewing = false }) { ViewActions(look, saved, project) { viewing = false; onPage(it ?: "mine") } }
}

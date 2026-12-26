package app.handoff

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.*
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import java.time.Duration
import java.time.LocalDate
import java.util.UUID

data class Inbox(val items: List<Notification>, val unread: Int)

@Composable
fun rememberInbox(): Query<Inbox> = rememberQuery("inbox", { Inbox(it.list("notifications"), it.str("unread")?.toIntOrNull() ?: 0) }) { tool("inbox", "limit" to 200) }

@Composable
fun InboxPage(q: Query<Inbox>) {
    val store = LocalStore.current
    val nav = LocalNav.current
    fun read(vararg what: Pair<String, Any?>) = store.act { tool("mark_read", *what) }
    LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(start = 16.dp, end = 16.dp, bottom = 120.dp)) {
        item {
            Row(Modifier.heightIn(min = 48.dp), verticalAlignment = Alignment.CenterVertically) {
                PageTitle("Notifications", Modifier.weight(1f))
                if ((q.data?.unread ?: 0) > 0) QuietButton("Mark all read", { read("all" to true) })
            }
            OfflineNote()
            Spacer(Modifier.height(8.dp))
        }
        val rows = q.data?.let { fold(it.items) }
        if (rows == null) return@LazyColumn item { if (q.error != null) ErrorText(q.error) else Loading() }
        if (rows.isEmpty()) return@LazyColumn item { HCard { Empty("Nothing yet. When someone @mentions you, gives you a task, one of your agents needs approval, or the agent finishes something you asked for, it shows up here.") } }
        itemsIndexed(rows, key = { _, r -> r.top.id }) { i, r ->
            val n = r.top
            if (i > 0) Line()
            Row(
                Modifier.fillMaxWidth().clipFirst(i, rows.lastIndex).background(if (n.read) hc.card else hc.accent)
                    .press { if (!n.read) read("ids" to r.all.map { it.id }); n.screen?.let(nav::go) }.padding(horizontal = 12.dp, vertical = 12.dp),
                horizontalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                Box {
                    n.actor?.let { Avatar(it, 34) }
                    val icon = when (n.kind) { "mention" -> Icons.Outlined.AlternateEmail; "assigned" -> Icons.Outlined.PersonAdd; "approval" -> Icons.Outlined.Shield; "followed" -> Icons.Outlined.NotificationsActive; else -> Icons.Outlined.AutoAwesome }
                    Icon(icon, null, Modifier.align(Alignment.BottomEnd).offset(4.dp, 4.dp).background(hc.card, CircleShape).padding(2.dp).size(13.dp), tint = hc.mutedFg)
                }
                Column(Modifier.weight(1f)) {
                    Text("${r.who} ${n.task_title}", fontSize = 15.sp, lineHeight = 20.sp, fontWeight = if (n.read) null else FontWeight.Medium, maxLines = 3, overflow = TextOverflow.Ellipsis)
                    n.excerpt?.takeIf { it.isNotEmpty() && n.kind != "assigned" }?.let { Small(snippet(it), maxLines = 2) }
                    Small(ago(n.at) + if (r.all.size > 1) " · ${r.all.size} updates" else "", size = 12.sp)
                }
                if (!n.read) Box(Modifier.padding(top = 6.dp).semantics { contentDescription = "Unread" }) { Dot(hc.primary) }
            }
        }
    }
}

private fun Modifier.clipFirst(i: Int, last: Int): Modifier {
    val (top, bottom) = (if (i == 0) 16.dp else 0.dp) to (if (i == last) 16.dp else 0.dp)
    return clip(RoundedCornerShape(top, top, bottom, bottom))
}

@Composable
fun MorePage(onToday: () -> Unit) {
    val store = LocalStore.current
    val nav = LocalNav.current
    var leaving by remember { mutableStateOf(false) }
    Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(horizontal = 16.dp).padding(bottom = 120.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
        PageTitle("More", Modifier.padding(vertical = 8.dp))
        HCard {
            MenuRow(Icons.Outlined.WbSunny, "Today", onToday)
            Line()
            MenuRow(Icons.Outlined.Bolt, "Automations", { nav.go(Screen.Automations) })
            Line()
            MenuRow(Icons.Outlined.AutoAwesome, "Assistant", { nav.go(Screen.Assistant()) })
            Line()
            MenuRow(Icons.Outlined.Delete, "Trash", { nav.go(Screen.Trash) })
            Line()
            val open = rememberLinkOpener()
            MenuRow(Icons.Outlined.Language, "Team and settings on the web", { store.api?.let { open("${it.host}/settings") } })
        }
        Appearance()
        Account { leaving = true }
        Small("Version ${BuildConfig.VERSION_NAME}", Modifier.align(Alignment.CenterHorizontally), size = 12.sp)
    }
    if (leaving) SignOut { leaving = false }
}

@Composable
fun Appearance() = HCard {
    val store = LocalStore.current
    Row(Modifier.padding(horizontal = 16.dp, vertical = 8.dp), verticalAlignment = Alignment.CenterVertically) {
        Text("Appearance", Modifier.weight(1f), fontSize = 15.sp)
        listOf("system" to "Auto", "light" to "Light", "dark" to "Dark").forEach { (t, l) -> Chip(l, { store.chooseTheme(t) }, Modifier.padding(start = 4.dp), on = store.theme == t, outlined = true) }
    }
}

@Composable
fun Account(onLeave: () -> Unit) = HCard {
    val store = LocalStore.current
    Row(Modifier.padding(start = 16.dp, top = 12.dp, end = 4.dp, bottom = 12.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
        store.me?.let {
            Avatar(it, 40)
            Column(Modifier.weight(1f)) {
                Text(it.name, fontWeight = FontWeight.Medium, maxLines = 1)
                Small(it.email, maxLines = 1)
                Small(store.orgName, maxLines = 1)
            }
        }
        QuietButton("Sign out", onLeave)
    }
}

@Composable
fun SignOut(onClose: () -> Unit) {
    val store = LocalStore.current
    val n = store.waiting.size
    val text = if (n == 0) "You'll need a sign-in link or a code to come back." else "${if (n == 1) "A task" else "$n tasks"} added on this phone ${if (n == 1) "hasn't" else "haven't"} been sent yet. Signing in again here sends ${if (n == 1) "it" else "them"}."
    Confirm("Sign out?", text, "Sign out", onClose) { store.signOut() }
}

@Composable
fun TrashScreen() {
    val store = LocalStore.current
    val nav = LocalNav.current
    val q = rememberQuery("trash", { it.list<TaskItem>("tasks") }) { tool("search_tasks", "trashed" to true, "limit" to 200) }
    Column {
        TopLine(nav::back, "Trash")
        LazyColumn(contentPadding = PaddingValues(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            val tasks = q.data ?: return@LazyColumn item { if (q.error != null) ErrorText(q.error) else Loading() }
            if (tasks.isEmpty()) item { HCard { Empty("Trash is empty.") } }
            itemsIndexed(tasks, key = { _, t -> t.id }) { _, t ->
                HCard(Modifier.press { nav.go(Screen.Task(t.id)) }) {
                    Row(Modifier.padding(start = 16.dp, end = 4.dp).heightIn(min = 56.dp), verticalAlignment = Alignment.CenterVertically) {
                        Text(t.title, Modifier.weight(1f), fontSize = 15.sp, maxLines = 2, overflow = TextOverflow.Ellipsis)
                        QuietButton("Restore", { store.act { tool("restore_task", "id" to t.id) } })
                    }
                }
            }
        }
    }
}

// ── Automations (web/src/pages/automations.tsx) ──────────────────────────────

@Composable
fun AutomationsScreen() {
    val nav = LocalNav.current
    val q = rememberTasks("automations", "repeating" to true)
    var adding by remember { mutableStateOf(false) }
    Column {
        TopLine(nav::back) { QuietButton("New automation", { adding = true }) }
        LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(start = 16.dp, end = 16.dp, bottom = 40.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            item { PageTitle("Automations", Modifier.padding(bottom = 8.dp)); OfflineNote() }
            // Soonest first, paused ones last.
            val tasks = q.data?.filter { it.repeat != null }?.sortedWith(compareBy({ it.paused }, { it.due ?: "9999" }))
                ?: return@LazyColumn item { if (q.error != null) ErrorText(q.error) else Loading() }
            if (tasks.isEmpty()) item { HCard { Empty("Automations are tasks that repeat on a schedule, usually handed to an agent. Each time one comes due its assignee picks it up, and finishing it schedules the next.") } }
            itemsIndexed(tasks, key = { _, t -> t.id }) { _, t -> AutomationCard(q, t) }
        }
    }
    if (adding) NewAutomation { adding = false }
}

@Composable
private fun AutomationCard(q: Query<List<TaskItem>>, t: TaskItem) {
    val store = LocalStore.current
    val nav = LocalNav.current
    var runs by remember { mutableStateOf(false) }
    var time by remember { mutableStateOf(false) }
    var busy by remember { mutableStateOf(false) }
    val byAgent = t.assignee?.isAgent == true
    fun Api.pause(on: Boolean) = if (byAgent) tool("update_task", "id" to t.id, "paused" to on) else tool("update_task", "id" to t.id, "repeat" to if (on) "" else t.repeat)
    HCard {
        Column(Modifier.press { nav.go(Screen.Task(t.id)) }.padding(start = 16.dp, end = 16.dp, top = 14.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
            Text(t.title, fontSize = 15.sp, fontWeight = FontWeight.Medium, maxLines = 2, overflow = TextOverflow.Ellipsis)
            Small("${scheduleLabel(t.repeat.orEmpty(), t.due)}${t.run_at?.ifEmpty { null }?.let { " at $it" }.orEmpty()} · ${t.project}")
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                t.assignee?.let { Avatar(it, 20) }
                Small(t.assignee?.name ?: "Unassigned", Modifier.weight(1f), maxLines = 1)
                if (t.paused) Pill("Paused") else t.due?.let { DuePill(it, false) }
            }
        }
        Row(Modifier.padding(horizontal = 4.dp)) {
            if (byAgent) QuietButton("Run now", {
                busy = true
                store.act(fail = { busy = false }, ok = { r -> busy = false; store.say(r.str("message") ?: "Started") }) { tool("run_automation", "id" to t.id) }
            }, enabled = !busy)
            QuietButton(if (t.paused) "Turn on" else "Pause", {
                val on = !t.paused
                if (byAgent) q.patch(t.id) { it.copy(paused = on) }
                store.act(fail = { q.patch(t.id) { t } }, ok = { store.undoable("${if (on) "Paused" else "Turned on"} “${t.title}”") { pause(!on) } }) { pause(on) }
            })
            if (byAgent) QuietButton(if (runs) "Hide runs" else "Runs", { runs = !runs })
        }
        if (runs) Column(Modifier.background(hc.muted).fillMaxWidth().padding(16.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                Small("Starts at", color = hc.fg)
                Chip(t.run_at?.ifEmpty { null } ?: "Start of the day", { time = true })
                t.timezone?.let { Small(it, size = 12.sp) }
            }
            Runs(t.id)
        }
    }
    if (time) TimeDialog(t.run_at, { time = false }) { at -> store.act { tool("update_task", "id" to t.id, "run_at" to at) } }
}

private val triggerLabel = mapOf("schedule" to "On schedule", "run_now" to "Run now", "assigned" to "Handed over", "webhook" to "Webhook")

/** How a run ended, for its pill. A webhook run only knows whether the call got through. */
fun runStatus(r: Run): String = when (r.status) {
    "running" -> if (r.trigger == "webhook") "Calling" else "Running"
    "done" -> if (r.trigger == "webhook") "Delivered" else "Finished"
    "asked_person" -> "Asked a person"
    "stopped" -> "Stopped at the limit"
    else -> if (r.trigger == "webhook") "Not delivered" else "Failed"
}

fun took(r: Run): String {
    val (a, b) = (instant(r.started_at) ?: return "") to (instant(r.ended_at ?: return "") ?: return "")
    val min = Math.round(Duration.between(a, b).toMillis() / 60_000.0)
    return if (min < 1) "under a minute" else if (min < 60) "$min min" else "${min / 60} h ${min % 60} min"
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun Runs(task: String) {
    val nav = LocalNav.current
    val q = rememberQuery("runs:$task", { it.list<Run>("runs") }) { tool("list_automation_runs", "id" to task) }
    val runs = q.data ?: return if (q.error != null) ErrorText(q.error) else Small("Loading runs…")
    if (runs.isEmpty()) return Small("No runs yet. They show up here once an agent runs this.")
    runs.forEach { r ->
        Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                Pill(runStatus(r), when (r.status) { "done" -> hc.green; "asked_person", "stopped" -> hc.amber; "running" -> null; else -> hc.red })
                Small(listOfNotNull(triggerLabel[r.trigger], ago(r.started_at), took(r).ifEmpty { null }, r.agent?.name).joinToString(" · "), size = 12.sp)
            }
            r.note?.ifEmpty { null }?.let { Small(it, color = hc.fg) }
            Trail(r.steps)
            FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                Chip(if (r.reply_id != null) "Open its reply" else "Open the task", { nav.go(if (r.reply_id != null) Screen.Chat(r.task.id) else Screen.Task(r.task.id)) }, outlined = true)
                r.touched.forEach { t -> Chip(t.title.ifEmpty { t.id }, { nav.go(Screen.Task(t.id)) }, outlined = true) }
            }
        }
    }
}

@Composable
private fun NewAutomation(onClose: () -> Unit) {
    val store = LocalStore.current
    val people = rememberPeople()
    val projects = rememberProjects().data.orEmpty()
    val assistant = rememberAssistant()
    var title by remember { mutableStateOf("") }
    var repeat by remember { mutableStateOf("weekly") }
    var due by remember { mutableStateOf(LocalDate.now().toString()) }
    var who by remember { mutableStateOf<String?>(null) }
    var project by remember { mutableStateOf<String?>(null) }
    var at by remember { mutableStateOf("") }
    var pick by remember { mutableStateOf<String?>(null) }
    var busy by remember { mutableStateOf(false) }
    // One id per sheet: a retry returns the same automation instead of a second one.
    val submission = remember { "automation-${UUID.randomUUID()}" }
    val runner = people.find { it.id == who } ?: people.find { it.id == assistant.data?.agent?.id } ?: store.me
    val home = projects.find { it.id == project } ?: projects.find { it.name == "Inbox" } ?: projects.firstOrNull()
    Sheet(onClose, "New automation") {
        Column(Modifier.padding(horizontal = 16.dp).imePadding(), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Field(title, { title = it }, "Write the weekly summary")
            @Composable fun line(label: String, value: String, key: String) = Row(Modifier.fillMaxWidth(), Arrangement.SpaceBetween, Alignment.CenterVertically) { Text(label); Chip(value, { pick = key }, label = "$label: $value") }
            line("How often", repeatLabel.getValue(repeat), "repeat")
            line("First run", dueLabel(due).text, "due")
            line("Who", runner?.name ?: "Me", "who")
            line("Project", home?.label ?: "Inbox", "project")
            if (runner?.isAgent == true) line("Starts at", at.ifEmpty { "Start of the day" }, "at")
            Small(scheduleLabel(repeat, due))
            MainButton("Create", {
                busy = true
                store.act(fail = { busy = false }, ok = { store.say("Scheduled “${title.trim()}”"); onClose() }) {
                    tool("create_tasks", "tasks" to listOf(obj("title" to title.trim(), "repeat" to repeat, "due" to firstRun(repeat, due), "assignee" to runner?.id, "project" to home?.id,
                        "run_at" to at.takeIf { it.isNotEmpty() && runner?.isAgent == true }, "external_id" to submission)))
                }
            }, Modifier.fillMaxWidth(), enabled = title.isNotBlank() && !busy)
        }
    }
    val close = { pick = null }
    when (pick) {
        "repeat" -> PickSheet("How often", repeatLabel.map { Choice(it.key, it.value) }, listOf(repeat), close) { repeat = it.first() }
        "due" -> DateDialog(due, close, clear = null) { due = it }
        "who" -> PickSheet("Who", peopleChoices(people.sortedBy { !it.isAgent }), listOfNotNull(runner?.id), close) { who = it.first() }
        "project" -> PickSheet("Project", projects.map { Choice(it.id, it.label) }, listOfNotNull(home?.id), close) { project = it.first() }
        "at" -> TimeDialog(at, close) { at = it }
    }
}

/** A weekday series that would start on a weekend starts on the Monday after. */
fun firstRun(repeat: String, due: String): String {
    var d = parseDay(due) ?: return due
    if (repeat == "weekdays") while (d.dayOfWeek.value > 5) d = d.plusDays(1)
    return d.toString()
}

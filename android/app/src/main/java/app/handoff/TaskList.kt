package app.handoff

import java.text.NumberFormat
import java.time.DayOfWeek
import java.time.LocalDate
import java.time.format.DateTimeFormatter
import java.time.temporal.TemporalAdjusters
import java.time.temporal.WeekFields
import java.util.Locale
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.doubleOrNull
import kotlinx.serialization.json.intOrNull

// Port of web/src/tasklist.ts and undo.ts: how a list is filtered, sorted and grouped, in the shape a
// saved view keeps it. Keep the two in step.

data class Filter(
    val status: List<String> = emptyList(),
    val priority: List<Int> = emptyList(),
    val due: List<String> = emptyList(),
    /** Picked values by property id: an option, a member id, or "" for not set. */
    val props: Map<String, List<String>> = emptyMap(),
) {
    val active get() = status.size + priority.size + due.size + props.values.sumOf { it.size }
}

data class ListPrefs(
    val layout: String = "list",
    /** "", status, assignee, due, or a property's id; dates also take a unit, as in "due:week". */
    val groupBy: String = "",
    val sort: String = "manual",
    val filter: Filter = Filter(),
    val visible: List<String>? = null,
    val columns: List<String> = emptyList(),
    val showDone: Boolean = false,
) {
    val byStatus get() = groupBy.isEmpty() || groupBy == "status"

    fun toJson() = obj(
        "layout" to layout, "group_by" to groupBy, "sort" to sort,
        "filter" to obj("status" to filter.status, "priority" to filter.priority, "due" to filter.due, "props" to filter.props),
        "visible" to (visible ?: JsonNull), "columns" to columns, "show_done" to showDone,
    )
}

val sortLabel = linkedMapOf("manual" to "Manual", "title" to "Title", "status" to "Status", "due" to "Due date", "created" to "Date added", "updated" to "Last edited")
val dueFilterLabel = linkedMapOf("today" to "Today and overdue", "tomorrow" to "Tomorrow", "this_week" to "This week", "next_week" to "Next week", "overdue" to "Overdue", "none" to "No date")
val statusFilterLabel = linkedMapOf("open" to "Todo", "in_progress" to "In progress")
val priorityText = listOf("Urgent", "High", "Normal", "Low", "Someday")
val statusLabel = mapOf("open" to "Open", "in_progress" to "In progress", "done" to "Done", "cancelled" to "Archived")
private val layouts = setOf("list", "board", "table")

private fun strings(v: JsonElement?) = (v as? JsonArray).orEmpty().mapNotNull { (it as? JsonPrimitive)?.takeIf { p -> p.isString }?.content }

/** readPrefs takes a saved view's config, keeping only what's still valid. */
fun readPrefs(raw: JsonElement?): ListPrefs {
    val v = raw as? JsonObject ?: return ListPrefs()
    val f = v["filter"] as? JsonObject ?: JsonObject(emptyMap())
    return ListPrefs(
        layout = v.str("layout")?.takeIf { it in layouts } ?: "list",
        groupBy = v.str("group_by").orEmpty(),
        sort = v.str("sort")?.takeIf { it in sortLabel } ?: "manual",
        filter = Filter(
            status = strings(f["status"]).filter { it in statusFilterLabel },
            priority = (f["priority"] as? JsonArray).orEmpty().mapNotNull { (it as? JsonPrimitive)?.takeIf { p -> !p.isString }?.intOrNull }.filter { it in 0..4 },
            due = strings(f["due"]).filter { it in dueFilterLabel },
            props = (f["props"] as? JsonObject).orEmpty().mapValues { strings(it.value) }.filterValues { it.isNotEmpty() },
        ),
        visible = (v["visible"] as? JsonArray)?.let(::strings),
        columns = strings(v["columns"]),
        showDone = (v["show_done"] as? JsonPrimitive)?.booleanOrNull == true,
    )
}

/** What a list is read with: the project's own properties, the people in the workspace, and today. */
data class Ctx(
    val properties: List<Property> = emptyList(),
    val people: List<Member> = emptyList(),
    val now: LocalDate = LocalDate.now(),
    val weekStart: DayOfWeek = WeekFields.of(Locale.getDefault()).firstDayOfWeek,
)

fun parseDay(s: String?): LocalDate? = s?.let { runCatching { LocalDate.parse(it.take(10)) }.getOrNull() }

private fun startOfWeek(d: LocalDate, first: DayOfWeek) = d.with(TemporalAdjusters.previousOrSame(first))

/** The days a due filter covers: from the first (null: no start) up to, but not including, the last. */
private fun dueDays(d: String, c: Ctx): Pair<LocalDate?, LocalDate> {
    val week = startOfWeek(c.now, c.weekStart)
    return when (d) {
        "overdue" -> null to c.now
        "today" -> null to c.now.plusDays(1)
        "tomorrow" -> c.now.plusDays(1) to c.now.plusDays(2)
        "this_week" -> week to week.plusDays(7)
        else -> week.plusDays(7) to week.plusDays(14)
    }
}

private fun memberId(v: JsonElement?) = (v as? JsonObject)?.str("id")

/** The values a property holds, as a filter or group names them. */
private fun values(v: JsonElement?): List<String> = when (v) {
    null, JsonNull -> listOf("")
    is JsonArray -> strings(v)
    is JsonObject -> listOf(memberId(v).orEmpty())
    is JsonPrimitive -> listOf(v.content)
}

/**
 * filterTasks keeps the tasks matching every group that has a pick; within a group, any pick matches.
 * Closed tasks pass the status filter: they're shown only when asked for.
 */
fun filterTasks(tasks: List<TaskItem>, f: Filter, c: Ctx = Ctx(), query: String = ""): List<TaskItem> {
    val ranges = f.due.map { if (it == "none") null else dueDays(it, c) }
    val words = query.lowercase().split(Regex("\\s+")).filter { it.isNotEmpty() }
    val props = c.properties.filter { !f.props[it.id].isNullOrEmpty() }
    fun dueIn(r: Pair<LocalDate?, LocalDate>?, due: LocalDate?) =
        if (r == null) due == null else due != null && due < r.second && (r.first == null || due >= r.first)
    return tasks.filter { t ->
        val due = parseDay(t.due)
        (f.status.isEmpty() || t.closed || t.status in f.status) &&
            (f.priority.isEmpty() || t.priority in f.priority) &&
            (f.due.isEmpty() || ranges.any { dueIn(it, due) }) &&
            props.all { p -> values(t.props[p.name]).any { it in f.props.getValue(p.id) } } &&
            words.all { t.title.lowercase().contains(it) }
    }
}

private val statusRank = mapOf("in_progress" to 0, "open" to 1, "done" to 2, "cancelled" to 3)

/** sortTasks orders the list. Ties keep the input order (the server's: priority, then due). */
fun sortTasks(tasks: List<TaskItem>, sort: String): List<TaskItem> = when (sort) {
    "title" -> tasks.sortedWith(compareBy(String.CASE_INSENSITIVE_ORDER) { it.title })
    "status" -> tasks.sortedBy { statusRank[it.status] ?: 9 }
    "due" -> tasks.sortedWith(compareBy<TaskItem, String?>(nullsLast()) { it.due?.ifEmpty { null } }.thenBy { it.priority })
    "created" -> tasks.sortedByDescending { it.created_at }
    "updated" -> tasks.sortedByDescending { it.updated_at }
    else -> tasks
}

/** A section of a list or a column of a board. set is the change that puts a task in it; null takes none. */
data class Group(val key: String, val title: String, val tasks: List<TaskItem>, val set: JsonObject? = null)

fun groupChoices(properties: List<Property>): List<Triple<String, String, Boolean>> =
    listOf(Triple("status", "Status", false), Triple("assignee", "Assignee", false), Triple("due", "Due date", true)) +
        properties.filter { it.type in setOf("select", "person", "date") }.map { Triple(it.id, it.name, it.type == "date") }

private val DAY = DateTimeFormatter.ofPattern("EEE, MMM d, yyyy", Locale.US)
private val DATE = DateTimeFormatter.ofPattern("MMM d, yyyy", Locale.US)
private val MONTH = DateTimeFormatter.ofPattern("MMMM yyyy", Locale.US)

/**
 * groupTasks splits tasks by groupBy, keeping their order within each group. Every option and person
 * gets a group, even an empty one, so a board can take a card there; dates only those in use.
 */
fun groupTasks(tasks: List<TaskItem>, groupBy: String, c: Ctx = Ctx()): List<Group> {
    val key = groupBy.substringBefore(':')
    val unit = groupBy.substringAfter(':', "").ifEmpty { null }
    fun put(groups: List<Group>, of: (TaskItem) -> String): List<Group> {
        val by = tasks.groupBy(of)
        return groups.map { it.copy(tasks = by[it.key].orEmpty()) }
    }
    fun byValue(vals: List<Pair<String, String>>, none: String, set: (String) -> JsonObject, of: (TaskItem) -> String) =
        put(listOf(Group("", none, emptyList(), set(""))) + vals.map { (k, title) -> Group(k, title, emptyList(), set(k)) }, of)
    // Someone who has left still has a group while tasks name them.
    fun byPerson(none: String, set: (String) -> JsonObject, of: (TaskItem) -> Member?) =
        byValue((c.people + tasks.mapNotNull(of)).associate { it.id to it.name }.toList(), none, set) { of(it)?.id.orEmpty() }
    fun byDate(unit: String, none: String, set: (String) -> JsonObject, of: (TaskItem) -> String?): List<Group> {
        fun start(d: LocalDate) = when (unit) { "day" -> d; "month" -> d.withDayOfMonth(1); else -> startOfWeek(d, c.weekStart) }
        fun keyOf(t: TaskItem) = parseDay(of(t))?.let { start(it).toString() }.orEmpty()
        val keys = tasks.map(::keyOf).filter { it.isNotEmpty() }.distinct().sorted().map {
            val d = LocalDate.parse(it)
            it to when (unit) { "day" -> d.format(DAY); "month" -> d.format(MONTH); else -> "Week of ${d.format(DATE)}" }
        }
        return byValue(keys, none, set, ::keyOf)
    }

    c.properties.find { it.id == key }?.let { p ->
        val set = { v: String -> obj("props" to mapOf(p.name to v.ifEmpty { null })) }
        when (p.type) {
            "select" -> return byValue(p.options.map { it to it }, "No ${p.name}", set) { values(it.props[p.name]).first() }
            "person" -> return byPerson("No ${p.name}", set) { t -> (t.props[p.name] as? JsonObject)?.to<Member>() }
            "date" -> return byDate(unit ?: "week", "No ${p.name}", set) { values(it.props[p.name]).first() }
        }
    }
    if (key == "assignee") return byPerson("Unassigned", { obj("assignee" to it) }) { it.assignee }
    if (key == "due" && unit != null) return byDate(unit, "No date", { obj("due" to it) }) { it.due }
    if (key == "due") {
        val today = c.now.toString()
        return put(listOf(
            Group("overdue", "Overdue", emptyList()),
            Group("today", "Today", emptyList(), obj("due" to today)),
            Group("upcoming", "Upcoming", emptyList()),
            Group("none", "No date", emptyList(), obj("due" to "")),
        )) { t ->
            when {
                t.due.isNullOrEmpty() -> "none"
                t.due < today -> "overdue"
                t.due == today -> "today"
                else -> "upcoming"
            }
        }
    }
    // By status, and by anything that's gone (a deleted property): claimed work is being worked on.
    return put(listOf(
        Group("open", "To do", emptyList(), obj("status" to "open")),
        Group("in_progress", "Working", emptyList(), obj("status" to "in_progress")),
        Group("done", "Done", emptyList(), obj("status" to "done")),
    )) { t -> if (t.closed) "done" else if (t.status == "in_progress" || t.claimed_by != null) "in_progress" else "open" }
}

/** orderGroups applies the order people gave the groups; ones they haven't seen go last. */
fun orderGroups(groups: List<Group>, order: List<String>): List<Group> =
    groups.sortedBy { g -> order.indexOf(g.key).let { if (it < 0) order.size else it } }

/** arrange filters, sorts and (if asked) splits a list into sections, dropping empty ones. */
fun arrange(tasks: List<TaskItem>, p: ListPrefs, c: Ctx = Ctx(), query: String = ""): List<Group> {
    val shown = sortTasks(filterTasks(tasks, p.filter, c, query), p.sort)
    val groups = if (p.groupBy.isEmpty()) listOf(Group("all", "", shown)) else orderGroups(groupTasks(shown, p.groupBy, c), p.columns)
    return groups.filter { it.tasks.isNotEmpty() }
}

/** propText is a property's value as people read it. */
fun propText(type: String, v: JsonElement?): String = when (v) {
    null, JsonNull -> ""
    is JsonArray -> strings(v).joinToString(", ")
    is JsonObject -> v.str("name").orEmpty()
    is JsonPrimitive -> when (type) {
        "date" -> parseDay(v.content)?.format(DATE) ?: v.content
        "number" -> v.doubleOrNull?.let { NumberFormat.getInstance(Locale.US).apply { maximumFractionDigits = 20 }.format(it) } ?: v.content
        else -> v.contentOrNull.orEmpty()
    }
}

/** inversePatch is the update_task input that puts back what patch changes on t. */
fun inversePatch(t: TaskItem, patch: JsonObject): JsonObject {
    val was = obj("title" to t.title, "status" to t.status, "priority" to t.priority, "assignee" to t.assignee?.id.orEmpty(),
        "due" to t.due.orEmpty(), "repeat" to t.repeat.orEmpty(), "project" to t.project_id)
    val back = was.filterKeys { it in patch }.toMutableMap()
    (patch["props"] as? JsonObject)?.let { props ->
        back["props"] = JsonObject(props.mapValues { (k, _) -> t.props[k].let { v -> (v as? JsonObject)?.get("id") ?: v ?: JsonNull } })
    }
    if ("body" in patch) back += obj("body" to t.body, "body_mode" to "replace", "confirm" to true)
    return JsonObject(back)
}

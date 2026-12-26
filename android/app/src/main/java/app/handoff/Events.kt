package app.handoff

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.intOrNull

// How a change in a history reads: its verb and a short "what" (port of web/src/events.ts).

private val verbs = mapOf(
    "created" to "created", "updated" to "updated", "claimed" to "started working on", "released" to "released",
    "closed" to "closed", "commented" to "commented on", "comment_edited" to "edited a message on",
    "comment_deleted" to "deleted a message on", "linked" to "added a dependency to", "unlinked" to "removed a dependency from",
    "trashed" to "trashed", "restored" to "restored", "approval_requested" to "asked to delete",
    "approval_approved" to "approved deleting", "approval_rejected" to "rejected deleting", "triaged" to "triaged",
    "triage_failed" to "couldn't triage", "repeat_ended" to "ended the repeating series of", "run_now" to "ran",
    "related" to "linked a related task to", "unrelated" to "unlinked a related task from", "shared" to "shared",
    "unshared" to "stopped sharing", "todos_added" to "added todos to", "todo_updated" to "changed a todo on",
    "todo_removed" to "removed a todo from", "file_added" to "attached a file to", "file_removed" to "deleted a file from",
    "reverted" to "reverted a change to", "note_created" to "wrote", "note_updated" to "updated",
    "note_trashed" to "trashed", "note_restored" to "restored",
)

// The fields an update records old values for (from_<key>): their name, and the key with the name to show for the new value.
private val fields = linkedMapOf(
    "title" to ("title" to null), "status" to ("status" to null), "priority" to ("priority" to null),
    "assignee_id" to ("assignee" to "assignee"), "due" to ("due" to null), "labels" to ("labels" to null),
    "repeat" to ("repeat" to null), "run_at" to ("time" to null), "paused" to ("paused" to null),
    "project_id" to ("project" to "project"),
)

fun verb(e: Event): String {
    val done = (e.data["done"] as? JsonPrimitive)?.booleanOrNull
    if (e.kind == "todo_updated" && done != null) return if (done) "ticked a todo on" else "unticked a todo on"
    return verbs[e.kind] ?: e.kind.replace('_', ' ')
}

private fun texts(v: JsonElement?) = (v as? JsonArray).orEmpty().mapNotNull { (it as? JsonPrimitive)?.contentOrNull }

private fun show(key: String, v: JsonElement?, names: Map<String, String>): String {
    val s = when (v) {
        null, JsonNull -> ""
        is JsonArray -> texts(v).joinToString(", ")
        is JsonPrimitive -> v.content
        is JsonObject -> v.str("name").orEmpty()
    }
    return when {
        key == "paused" -> if (s == "true") "on" else "off"
        s.isEmpty() -> "none"
        key == "status" -> statusLabel[s]?.lowercase() ?: s
        key == "priority" -> (v as? JsonPrimitive)?.intOrNull?.let { priorityText.getOrNull(it)?.lowercase() } ?: s
        key == "assignee_id" || key == "project_id" -> names[s] ?: "another"
        s.length > 40 -> s.take(39) + "…"
        else -> s
    }
}

/** What an update changed, as "due Oct 1 → Oct 4". */
private fun changes(e: Event, names: Map<String, String>): List<String> {
    val d = e.data
    val own = (d["props"] as? JsonArray).orEmpty().mapNotNull { it as? JsonObject }.map { p ->
        val key = if (p.str("type") == "person") "assignee_id" else "props"
        "${p.str("name")} ${show(key, p["from"], names)} → ${show(key, p["to"], names)}"
    }
    return fields.filterKeys { "from_$it" in d && it in d }.map { (k, f) ->
        val to = f.second?.let { d.str(it) } ?: show(k, d[k], names)
        "${f.first} ${show(k, d["from_$k"], names)} → $to"
    } + own
}

/** names maps member and project ids to their names, for the old value of an assignee or project. */
fun eventDetail(e: Event, names: Map<String, String> = emptyMap()): String {
    val d = e.data
    return when (e.kind) {
        "closed" -> listOfNotNull(d.str("status"), d.str("reason")?.ifEmpty { null }).joinToString(": ")
        "updated" -> (changes(e, names) + listOfNotNull("text".takeIf { "body" in d })).joinToString(", ")
        "note_updated" -> listOfNotNull("title".takeIf { "from_title" in d }, "text".takeIf { "body" in d }).joinToString(", ")
        "reverted" -> texts(d["fields"]).joinToString(", ") { if (it == "props") "properties" else fields[it]?.first ?: it }
        "triaged" -> texts(d["changed"]).joinToString(", ")
        "triage_failed" -> d.str("error").orEmpty()
        "linked", "unlinked" -> "waits on ${d.str("blocker")}"
        "file_added", "file_removed" -> d.str("file").orEmpty()
        "run_now" -> d.str("agent").orEmpty()
        "todos_added" -> texts(d["todos"]).joinToString(" · ")
        "todo_updated" -> d.str("text").orEmpty() + d.str("result")?.ifEmpty { null }?.let { " → $it" }.orEmpty()
        "todo_removed" -> d.str("text").orEmpty()
        else -> ""
    }
}

/** revertable: revert_change can undo this event (unless something changed it again since). */
fun revertable(e: Event): Boolean = when (e.kind) {
    "updated" -> changes(e, emptyMap()).isNotEmpty() || "body_hash" in e.data
    "note_updated" -> "from_title" in e.data || "body_hash" in e.data
    "todo_removed" -> "position" in e.data
    "closed", "trashed", "restored" -> true
    "todo_updated" -> listOf("from", "from_done", "from_result", "from_position").any { it in e.data }
    else -> false
}

// ── Notifications (port of web/src/inbox.ts) ─────────────────────────────────

private val ownRow = setOf("mention", "assigned", "approval")
private val kindVerb = mapOf("mention" to "mentioned you in", "assigned" to "assigned you", "approval" to "needs your approval on", "agent_done" to "finished", "followed" to "changed")

/** A row is its newest notification, with everything folded into it (itself first). */
data class InboxRow(val top: Notification, val all: List<Notification>) {
    /** Who did what, newest first: "Ana and Bo finished". */
    val who: String get() = all.groupBy { kindVerb[it.kind] ?: "updated" }.map { (verb, ns) ->
        val names = ns.map { it.actor?.name ?: "Someone" }.distinct()
        val list = if (names.size < 3) names.joinToString(" and ") else "${names.take(2).joinToString(", ")} and ${names.size - 2} more"
        "$list $verb"
    }.joinToString(", ")
}

/** fold puts unread updates about one task or note in a single row; what asks something of you keeps its own. */
fun fold(items: List<Notification>): List<InboxRow> {
    val rows = mutableListOf<MutableList<Notification>>()
    val open = mutableMapOf<String, MutableList<Notification>>()
    for (n in items) {
        val folds = !n.read && n.kind !in ownRow
        val row = if (folds) open[n.note_id ?: n.task_id] else null
        if (row != null) { row += n; continue }
        val fresh = mutableListOf(n)
        rows += fresh
        if (folds) open[n.note_id ?: n.task_id] = fresh
    }
    return rows.map { InboxRow(it.first(), it) }
}

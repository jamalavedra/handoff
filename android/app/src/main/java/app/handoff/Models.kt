package app.handoff

import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.contentOrNull

// The server's shapes (web/src/lib.ts). Unknown keys are ignored, so a newer server keeps working.

val json = Json { ignoreUnknownKeys = true; explicitNulls = false; coerceInputValues = true }

@Serializable
data class Member(
    val id: String,
    val name: String,
    val kind: String = "human",
    val email: String = "",
    val role: String = "",
    val status: String = "active",
    val emoji: String? = null,
    val guest: Boolean = false,
    val timezone: String? = null,
) {
    val isAgent get() = kind == "agent"
    val firstName get() = name.substringBefore(' ')
}

@Serializable
data class Todo(
    val id: String,
    val text: String,
    val done: Boolean = false,
    val position: Int = 0,
    val result: String? = null,
)

@Serializable
data class TodoProgress(val done: Int, val total: Int)

@Serializable
data class TaskRef(val id: String, val title: String = "", val status: String = "open")

@Serializable
data class TaskItem(
    val id: String,
    val title: String,
    val body: String = "",
    val status: String = "open",
    val priority: Int = 2,
    val project: String = "",
    val project_id: String = "",
    val assignee: Member? = null,
    val due: String? = null,
    val labels: List<String> = emptyList(),
    val claimed_by: Member? = null,
    val created_by: Member? = null,
    val on_behalf_of: Member? = null,
    val waiting_on: Member? = null,
    val blocked_by: List<String> = emptyList(),
    val blocks: List<String> = emptyList(),
    val related: List<TaskRef> = emptyList(),
    val created_at: String = "",
    val updated_at: String = "",
    val deleted_at: String? = null,
    val triage: String? = null,
    val repeat: String? = null,
    val run_at: String? = null,
    val timezone: String? = null,
    val paused: Boolean = false,
    val ready: Boolean = false,
    val unseen: Boolean = false,
    val todos: List<Todo> = emptyList(),
    val todo_progress: TodoProgress? = null,
    val agent_note: String? = null,
    val props: Map<String, JsonElement> = emptyMap(),
) {
    val closed get() = status == "done" || status == "cancelled"
}

@Serializable
data class Reaction(val emoji: String, val count: Int = 0, val mine: Boolean = false, val by: List<String> = emptyList())

@Serializable
data class ReplyRef(
    val id: String = "",
    val author: Member? = null,
    val excerpt: String = "",
    val quoted: Boolean = false,
    val deleted: Boolean = false,
)

/** The part of a task's text or a note that a message is about. changed: the text doesn't say it any more. */
@Serializable
data class Passage(val text: String = "", val before: String = "", val changed: Boolean = false)

@Serializable
data class Lookup(val source: String = "", val tool: String = "", val query: String? = null, val failed: Boolean = false)

@Serializable
data class ActivityStep(
    val type: String = "tool",
    val text: String = "",
    val tool: String? = null,
    val source: String? = null,
    val query: String? = null,
    val tasks: List<TaskRef> = emptyList(),
    val error: String? = null,
)

@Serializable
data class Block(val type: String, val data: JsonElement = JsonNull)

@Serializable
data class Comment(
    val id: String,
    val author: Member? = null,
    val on_behalf_of: Member? = null,
    val body: String = "",
    val created_at: String = "",
    val edited_at: String? = null,
    val reactions: List<Reaction> = emptyList(),
    val lookups: List<Lookup> = emptyList(),
    val activity: List<ActivityStep> = emptyList(),
    val options: List<String> = emptyList(),
    val blocks: List<Block> = emptyList(),
    val reply_to: ReplyRef? = null,
    val passage: Passage? = null,
)

@Serializable
data class Event(
    val id: Long,
    val actor: Member? = null,
    val on_behalf_of: Member? = null,
    val via: String = "",
    val kind: String = "",
    val data: JsonObject = JsonObject(emptyMap()),
    val at: String = "",
)

@Serializable
data class Here(val member: Member, val typing: Boolean = false)

@Serializable
data class TaskDetail(
    val task: TaskItem,
    val comments: List<Comment> = emptyList(),
    val events: List<Event> = emptyList(),
    val here: List<Here> = emptyList(),
)

@Serializable
data class Property(val id: String, val name: String, val type: String, val options: List<String> = emptyList())

@Serializable
data class Project(
    val id: String,
    val name: String,
    val emoji: String? = null,
    val visibility: String = "company",
    val open_tasks: Int = 0,
    val properties: List<Property> = emptyList(),
) {
    val label get() = if (emoji.isNullOrEmpty()) name else "$emoji $name"
}

@Serializable
data class SavedView(
    val id: String,
    val name: String,
    val project_id: String? = null,
    val shared: Boolean = false,
    val page: Boolean = false,
    val config: JsonElement = JsonNull,
)

@Serializable
data class Note(
    val id: String,
    val title: String,
    val body: String = "",
    val project: String = "",
    val project_id: String = "",
    val created_by: Member? = null,
    val updated_by: Member? = null,
    val on_behalf_of: Member? = null,
    val updated_at: String = "",
    val deleted_at: String? = null,
)

@Serializable
data class NoteDetail(val note: Note, val comments: List<Comment> = emptyList(), val events: List<Event> = emptyList(), val here: List<Here> = emptyList())

@Serializable
data class Attachment(
    val id: String,
    val name: String,
    val content_type: String = "",
    val size: Long = 0,
    val created_by: Member? = null,
    val created_at: String = "",
) {
    val isImage get() = content_type.startsWith("image/")
}

@Serializable
data class Notification(
    val id: Long,
    val kind: String,
    val task_id: String = "",
    val task_title: String = "",
    val note_id: String? = null,
    val actor: Member? = null,
    val excerpt: String? = null,
    val read: Boolean = false,
    val at: String = "",
) {
    /** What it's about, or null when there's nothing to open. */
    val screen: Screen? get() = about(task_id, note_id)
}

fun about(task: String?, note: String?): Screen? =
    note?.ifEmpty { null }?.let { Screen.NotePage(it) } ?: task?.ifEmpty { null }?.let { Screen.Task(it) }

@Serializable
data class Found(
    val tasks: List<TaskItem> = emptyList(),
    val notes: List<Note> = emptyList(),
    val people: List<Member> = emptyList(),
    val projects: List<Project> = emptyList(),
)

@Serializable
data class Run(
    val id: String,
    val task: TaskRef,
    val agent: Member? = null,
    val trigger: String = "",
    val started_at: String = "",
    val ended_at: String? = null,
    val status: String = "",
    val note: String? = null,
    val steps: List<ActivityStep> = emptyList(),
    val touched: List<TaskRef> = emptyList(),
    val reply_id: String? = null,
)

@Serializable
data class Approval(
    val id: String,
    val agent: Member,
    val action: String = "",
    val task: TaskItem? = null,
    val reason: String? = null,
)

@Serializable
data class FcmConfig(val project_id: String, val app_id: String, val api_key: String, val sender_id: String)

/** Builds a tool's input. A null value is left out; pass JsonNull to send one. */
fun obj(vararg fields: Pair<String, Any?>): JsonObject =
    JsonObject(fields.mapNotNull { (k, v) -> v?.let { k to toJson(it) } }.toMap())

private fun toJson(v: Any?): JsonElement = when (v) {
    null -> JsonNull
    is JsonElement -> v
    is String -> JsonPrimitive(v)
    is Number -> JsonPrimitive(v)
    is Boolean -> JsonPrimitive(v)
    is List<*> -> JsonArray(v.map(::toJson))
    is Map<*, *> -> JsonObject(v.entries.associate { it.key.toString() to toJson(it.value) })
    else -> error("can't send ${v::class}")
}

fun JsonObject.str(key: String): String? = (this[key] as? JsonPrimitive)?.contentOrNull

inline fun <reified T> JsonElement.to(): T = json.decodeFromJsonElement(kotlinx.serialization.serializer(), this)

inline fun <reified T> JsonObject.list(key: String): List<T> =
    (this[key] as? JsonArray)?.map { it.to<T>() } ?: emptyList()

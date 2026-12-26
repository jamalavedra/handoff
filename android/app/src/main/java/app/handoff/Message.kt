package app.handoff

import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonElement

// Pure helpers behind the chats: mentions, replies, files, the assistant's history, dictation. Ports of
// web/src/mention.ts, reply.ts, files.ts, assistant-history.ts and dictation.ts.

private val word = Regex("[\\p{L}\\p{N}]")

/** The "@partial" being typed just before the caret: where it starts and what's typed so far. */
fun mentionQuery(text: String, caret: Int): Pair<Int, String>? {
    val before = text.take(caret.coerceAtLeast(0))
    val at = before.lastIndexOf('@')
    if (at < 0 || (at > 0 && word.matches(before[at - 1].toString()))) return null
    val query = before.substring(at + 1)
    if (query.length > 30 || Regex("\\n|\\s\\s").containsMatchIn(query)) return null
    return at to query
}

/** matchMembers ranks names starting with the query (or a word in them) above other matches. */
fun matchMembers(members: List<Member>, query: String, limit: Int = 5): List<Member> {
    val q = query.trim().lowercase()
    if (q.isEmpty()) return members.take(limit)
    fun rank(name: String): Int {
        val n = name.lowercase()
        return when {
            n.startsWith(q) -> 0
            n.split(Regex("\\s+")).any { it.startsWith(q) } -> 1
            q in n -> 2
            else -> 9
        }
    }
    return members.filter { rank(it.name) < 9 }.sortedBy { rank(it.name) }.take(limit)
}

/** A markdown link to a task, as picking one in the @ menu writes it. */
fun taskLink(t: TaskItem): String {
    val title = t.title.replace(Regex("[\\[\\]\\\\]")) { "\\" + it.value }.replace(Regex("\\s+"), " ").trim().ifEmpty { t.id }
    return "[$title](/tasks/${t.id}) "
}

/** Splits text into runs, marking "@Name" for known names, longest first. */
fun splitMentions(text: String, names: List<String>): List<Pair<String, Boolean>> {
    val sorted = names.filter { it.isNotEmpty() }.sortedByDescending { it.length }
    val out = mutableListOf<Pair<String, Boolean>>()
    val buf = StringBuilder()
    var i = 0
    while (i < text.length) {
        val free = text[i] == '@' && (i == 0 || !word.matches(text[i - 1].toString()))
        val name = if (free) sorted.find { n ->
            text.startsWith(n, i + 1, ignoreCase = true) && text.getOrNull(i + 1 + n.length)?.let { !word.matches(it.toString()) } != false
        } else null
        if (name == null) { buf.append(text[i++]); continue }
        if (buf.isNotEmpty()) { out += buf.toString() to false; buf.clear() }
        out += text.substring(i, i + 1 + name.length) to true
        i += 1 + name.length
    }
    if (buf.isNotEmpty()) out += buf.toString() to false
    return out
}

/** The start of a message as plain text, for the reply chip and the chat preview. */
fun snippet(md: String, max: Int = 140): String {
    val t = md.replace(Regex("!?\\[([^\\]]*)]\\([^)]*\\)"), "$1").replace(Regex("[#*_`>~]"), "").replace(Regex("\\s+"), " ").trim()
    if (t.codePointCount(0, t.length) <= max) return t
    return t.substring(0, t.offsetByCodePoints(0, max - 1)) + "…"
}

/** The server's cap for one file. */
const val MAX_FILE_BYTES = 10 * 1024 * 1024

/** How a text points at a file: an image shows in it, anything else is a link. */
fun fileMarkdown(f: Attachment): String {
    val label = f.name.replace('[', '(').replace(']', ')').replace("\\", "")
    return "${if (f.isImage) "!" else ""}[$label](/api/files/${f.id})"
}

fun withFiles(body: String, files: List<Attachment>): String =
    (listOf(body.trim()) + files.map(::fileMarkdown)).filter { it.isNotEmpty() }.joinToString("\n\n")

fun sizeText(bytes: Long): String = when {
    bytes < 1000 -> "$bytes B"
    bytes < 999_500 -> "${Math.round(bytes / 1000.0)} KB"
    else -> "%.1f MB".format(java.util.Locale.US, bytes / 1_000_000.0)
}

/** The sites a message links to, once each, in order: host and address. */
fun sources(md: String, max: Int = 4): List<Pair<String, String>> =
    Regex("https?://[^\\s)<>\\]\"']+").findAll(md)
        .mapNotNull { m -> runCatching { java.net.URI(m.value).host }.getOrNull()?.removePrefix("www.")?.let { it to m.value } }
        .distinctBy { it.first }.take(max).toList()

/** The block "Copy for agent" puts on the clipboard. */
fun agentBlock(kind: String, id: String, title: String, origin: String, message: Comment? = null): String {
    val lines = mutableListOf("${if (kind == "task") "Task" else "Note"}: $title", "URL: $origin/${kind}s/$id", "ID: $id")
    if (message != null) {
        lines += listOf("", "Message from ${message.author?.name ?: "someone"} (comment id ${message.id}):")
        lines += message.body.lines().map { "> $it".trimEnd() }
    }
    lines += listOf("", "Use the Handoff MCP tool get_$kind with id $id to read it.")
    return lines.joinToString("\n")
}

// ── The private assistant ────────────────────────────────────────────────────

@Serializable
data class AssistantStep(
    val tool: String = "",
    val summary: String = "",
    val tasks: List<TaskRef> = emptyList(),
    val error: String? = null,
    val type: String? = null,
    val lookup: Lookup? = null,
)

@Serializable
data class Msg(
    val role: String,
    val content: String,
    val steps: List<AssistantStep> = emptyList(),
    val blocks: List<Block> = emptyList(),
    /** The turn stopped early; steps (if any) were still done. */
    val error: Boolean = false,
    /** The id a user message was sent with, so a retry resumes that turn on the server. */
    val turn: String? = null,
)

private const val MAX_MESSAGE_BYTES = 8000
private const val MAX_NOTED_TASKS = 10
private val writeTools = setOf("create_tasks", "update_task", "close_task", "comment")

/** Shortens text to at most max UTF-8 bytes without splitting a character. */
fun clipBytes(text: String, max: Int): String {
    if (text.toByteArray().size <= max) return text
    var used = 0
    var end = 0
    while (end < text.length) {
        val cp = text.codePointAt(end)
        used += String(Character.toChars(cp)).toByteArray().size
        if (used > max) break
        end += Character.charCount(cp)
    }
    return text.substring(0, end)
}

/** The server only reads text, so the ids of tasks the assistant changed travel as a note on its reply. */
fun toApi(m: Msg): JsonElement {
    val ids = m.steps.filter { it.error == null && it.tool != "get_task" && it.tool != "search_tasks" }.flatMap { it.tasks }.map { it.id }.distinct()
    val note = if (m.role != "assistant" || ids.isEmpty()) "" else {
        val more = if (ids.size > MAX_NOTED_TASKS) ", and ${ids.size - MAX_NOTED_TASKS} more" else ""
        "\n\n(Tasks I changed: ${ids.take(MAX_NOTED_TASKS).joinToString(", ")}$more)"
    }
    return obj("role" to m.role, "content" to clipBytes(m.content, MAX_MESSAGE_BYTES - note.toByteArray().size) + note)
}

fun fromSteps(steps: List<AssistantStep>): List<ActivityStep> = steps.map { s ->
    ActivityStep(
        type = if (s.lookup != null) "lookup" else s.type ?: if (s.tool in writeTools) "write" else "tool",
        text = s.summary, tool = s.lookup?.tool?.ifEmpty { null } ?: s.tool.ifEmpty { null },
        source = s.lookup?.source, query = s.lookup?.query, tasks = s.tasks, error = s.error,
    )
}

/** Adds dictated words after what was already typed, with exactly one space between. */
fun appendSpoken(base: String, spoken: String): String {
    val s = spoken.trim()
    return when {
        s.isEmpty() -> base
        base.isBlank() -> s
        base.last().isWhitespace() -> base + s
        else -> "$base $s"
    }
}

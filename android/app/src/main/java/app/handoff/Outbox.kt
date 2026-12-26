package app.handoff

import java.io.File
import java.io.IOException
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.jsonObject

/** A file waiting to go up with its task: a copy of ours, since what was shared may be gone by then. */
@Serializable
data class PendingUpload(val name: String, val path: String)

@Serializable
data class PendingTask(
    /** Sent with the task, so trying again never makes a second one. */
    val external_id: String,
    /** The workspace and person who wrote it; nobody else's sign-in sends it. */
    val owner: String,
    val title: String,
    val body: String? = null,
    val due: String? = null,
    val assignee: String? = null,
    val project: String? = null,
    val priority: Int? = null,
    val repeat: String? = null,
    val files: List<PendingUpload> = emptyList(),
    /** The task it became, once created: only its files are left to send. */
    val task: String? = null,
    /** Why the server refused it. It waits for the person to try again or drop it. */
    val error: String? = null,
) {
    fun input() = obj("title" to title, "body" to body, "due" to due, "assignee" to assignee, "project" to project,
        "priority" to priority, "repeat" to repeat, "external_id" to external_id)
}

/**
 * Tasks added here that the server doesn't have yet. Each one is on disk before it's sent and leaves
 * once the server has it, so a lost connection or a killed app never loses one.
 */
class Outbox(private val file: File) {
    private val sending = Mutex()
    private val items = MutableStateFlow(read())
    val pending: StateFlow<List<PendingTask>> = items.asStateFlow()

    private fun read(): List<PendingTask> =
        runCatching { json.decodeFromString<List<PendingTask>>(file.readText()) }.getOrDefault(emptyList())

    @Synchronized
    private fun change(f: (List<PendingTask>) -> List<PendingTask>) {
        val next = f(items.value)
        val tmp = File(file.path + ".tmp")
        tmp.writeText(json.encodeToString(next))
        if (!tmp.renameTo(file)) throw IOException("Couldn't save the task on this device")
        items.value = next
    }

    private fun update(id: String, f: (PendingTask) -> PendingTask) =
        change { l -> l.map { if (it.external_id == id) f(it) else it } }

    fun add(t: PendingTask) = change { it + t }

    fun drop(id: String) {
        items.value.find { it.external_id == id }?.files?.forEach { File(it.path).delete() }
        change { l -> l.filter { it.external_id != id } }
    }

    fun retry(id: String) = update(id) { it.copy(error = null) }

    fun dropAll(owner: String) = items.value.filter { it.owner == owner }.forEach { drop(it.external_id) }

    /** Sends what's waiting for this owner. Returns the tasks that got through; stops when the server can't be reached. */
    suspend fun flush(api: Api, owner: String): List<TaskItem> = sending.withLock {
        val sent = mutableListOf<TaskItem>()
        for (id in items.value.filter { it.owner == owner && it.error == null }.map { it.external_id }) {
            val t = items.value.find { it.external_id == id } ?: continue
            try {
                sent += deliver(api, t) ?: continue
            } catch (e: ApiException) {
                if (e.code >= 500 || e.code == 429) break // the server's trouble, not the task's
                update(id) { it.copy(error = e.message) }
            } catch (_: IOException) {
                break
            }
        }
        sent
    }

    private fun deliver(api: Api, t: PendingTask): TaskItem? {
        var made: TaskItem? = null
        val id = t.task ?: run {
            made = (api.tool("create_tasks", "tasks" to listOf(t.input()))["tasks"] as JsonArray).first().jsonObject.to<TaskItem>()
            made.id.also { id -> update(t.external_id) { it.copy(task = id) } }
        }
        for (f in t.files) {
            val local = File(f.path)
            if (local.exists()) api.upload("task", id, f.name, local.readBytes())
            update(t.external_id) { p -> p.copy(files = p.files - f) }
            local.delete()
        }
        drop(t.external_id)
        return made
    }
}

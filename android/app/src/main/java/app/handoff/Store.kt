package app.handoff

import android.app.Application
import android.content.Context
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.core.content.edit
import java.io.File
import java.io.IOException
import java.security.MessageDigest
import java.util.UUID
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.channels.BufferOverflow
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.conflate
import kotlinx.coroutines.flow.filter
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.flow.merge
import kotlinx.coroutines.flow.onStart
import kotlinx.coroutines.flow.receiveAsFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonObject
import okhttp3.Cache

class HandoffApp : Application() {
    val store by lazy { Store(this) }

    override fun onCreate() {
        super.onCreate()
        Push.resume(this)
    }
}

val Context.store: Store get() = (applicationContext as HandoffApp).store

val LocalStore = staticCompositionLocalOf<Store> { error("no store") }

private fun hash(s: String) =
    MessageDigest.getInstance("SHA-256").digest(s.toByteArray()).joinToString("") { "%02x".format(it) }

/** The last answer to each query, so lists show without a connection. */
class DiskCache(private val dir: File) {
    private fun file(key: String) = File(dir, hash(key))

    fun read(key: String): JsonObject? =
        runCatching { json.parseToJsonElement(file(key).readText()).jsonObject }.getOrNull()

    fun write(key: String, v: JsonObject) {
        dir.mkdirs()
        try {
            val tmp = File.createTempFile("query", null, dir)
            tmp.writeText(v.toString())
            tmp.renameTo(file(key))
        } catch (_: IOException) {
            return // a full device only loses the copy
        }
        dir.listFiles()?.takeIf { it.size > KEEP }?.sortedBy { it.lastModified() }?.dropLast(KEEP)?.forEach { it.delete() }
    }

    fun drop(key: String) {
        file(key).delete()
    }

    private companion object {
        const val KEEP = 300
    }
}

/** A message at the bottom of the screen, with at most one thing to do about it. */
class Toast(val text: String, val action: String? = null, val run: () -> Unit = {})

/** A query's answer: what's known now (perhaps from last time), and whether it's being asked again. */
class Query<T : Any> {
    var data by mutableStateOf<T?>(null)
        internal set
    var error by mutableStateOf<String?>(null)
        internal set
    var loading by mutableStateOf(false)
        internal set
    internal val asked = Channel<Unit>(Channel.CONFLATED)
    internal var edits = 0

    /** Shows a change at once. The answer to an earlier question no longer replaces it. */
    fun edit(f: (T) -> T) {
        edits++
        data = data?.let(f)
    }

    fun refresh() {
        asked.trySend(Unit)
    }
}

/**
 * Everything that outlives a screen: who is signed in, the server's client, the cache, what's waiting to
 * be sent, and what changed lately.
 */
class Store(private val context: Context) {
    val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    val session = Session(context)

    // Shared by every client, since two may not use one folder; and before api, which is made with it.
    private val http = Cache(File(context.cacheDir, "http"), 50L * 1024 * 1024)
    val outbox = Outbox(File(context.filesDir, "outbox.json"))

    /** This device's own choices: how lists look, the theme, unsaved text. */
    val local = context.getSharedPreferences("local", Context.MODE_PRIVATE)!!

    var api by mutableStateOf(session.host?.let { h -> session.cookie?.let { newApi(h, it) } })
        private set
    var me by mutableStateOf(session.member)
        private set
    var orgName by mutableStateOf(session.orgName)
        private set
    var online by mutableStateOf(true)
    var theme by mutableStateOf(local.getString("theme", null) ?: "system")
        private set

    val changes = MutableSharedFlow<LiveMsg>(extraBufferCapacity = 64, onBufferOverflow = BufferOverflow.DROP_OLDEST)
    val toasts = Channel<Toast>(8, BufferOverflow.DROP_OLDEST)

    /** Agents at work, by "task:<id>" or "turn:<id>". */
    val trails = mutableStateMapOf<String, Trail>()
    private val quiet = mutableMapOf<String, Job>()

    val signedIn get() = api != null && me != null
    val guest get() = me?.role == "guest"
    private val owner get() = "${api?.host}|${me?.id}"
    val waiting get() = outbox.pending.value.filter { it.owner == owner }

    fun mine(t: PendingTask) = t.owner == owner

    fun newApi(host: String, cookie: String?) = Api(host, cookie, http)

    private val cacheRoot = File(context.filesDir, "cache")

    // Each account has a folder of its own, so a late answer never lands in the next person's lists.
    fun cache() = DiskCache(File(cacheRoot, hash(owner)))

    private var talk: Pair<String, Conversation>? = null

    /** The person's conversation with the assistant, one per account. */
    fun conversation(): Conversation =
        talk?.takeIf { it.first == owner }?.second ?: Conversation(this).also { talk = owner to it }

    fun chooseTheme(t: String) {
        theme = t
        local.edit { putString("theme", t) }
    }

    fun signIn(client: Api, who: Api.Me) {
        session.host = client.host
        session.cookie = client.cookie
        api = client
        know(who)
        sendWaiting()
    }

    /** Keeps what the server says about the signed-in person. */
    fun know(who: Api.Me) {
        session.member = who.member
        session.orgName = who.orgName
        me = who.member
        orgName = who.orgName
    }

    fun signOut() {
        val was = api ?: return
        val token = session.pushToken
        api = null
        me = null
        trails.clear()
        talk = null
        session.signOut()
        // What was read with this account goes; its unsent tasks wait for it to sign in again.
        scope.launch(Dispatchers.IO) {
            cacheRoot.deleteRecursively()
            clearFiles(context)
            try {
                http.evictAll()
            } catch (_: IOException) {
                // nothing readable to remove
            }
            // Signing out here matters even if the server can't be reached.
            try {
                token?.let { was.tool("unregister_device", "token" to it) }
                was.logout()
            } catch (_: IOException) {
                // the session ends on its own in time
            }
            updateWidgets(context)
        }
        Push.stop(context)
    }

    fun say(text: String) {
        toasts.trySend(Toast(text))
    }

    fun errorText(e: Exception) = when (e) {
        is ApiException -> e.message ?: "Something went wrong"
        is IOException -> "Couldn't reach your workspace. Check your connection."
        else -> "Something went wrong"
    }

    /**
     * Makes a change. It runs to the end even when its screen closes, then everything open reads again.
     * A failure says so and calls fail, to put back what was shown.
     */
    fun act(fail: () -> Unit = {}, ok: (JsonObject) -> Unit = {}, block: Api.() -> JsonObject): Job = scope.launch {
        val client = api ?: return@launch
        try {
            ok(withContext(Dispatchers.IO) { client.block() })
        } catch (_: AuthException) {
            return@launch signOut()
        } catch (e: IOException) {
            say(errorText(e))
            fail()
        }
        changes.emit(LiveMsg())
    }

    /** Says what happened, with a button that takes it back. */
    fun undoable(text: String, undo: Api.() -> JsonObject) {
        toasts.trySend(Toast(text, "Undo") { act(block = undo, ok = { r -> r.str("message")?.takeIf { it.isNotEmpty() }?.let(::say) }) })
    }

    // ── Changes to a task ────────────────────────────────────────────────────

    /** Applies an update_task patch, through close_task when it closes the task. */
    fun Api.save(id: String, patch: JsonObject): JsonObject {
        val status = patch.str("status")
        val rest = JsonObject(patch - "status")
        if (status != "done" && status != "cancelled") return tool("update_task", "id" to id, *patch.toList().toTypedArray())
        if (rest.isNotEmpty()) tool("update_task", "id" to id, *rest.toList().toTypedArray())
        return tool("close_task", "id" to id, "status" to status, "today" to java.time.LocalDate.now().toString())
    }

    fun update(t: TaskItem, patch: JsonObject, undo: String? = null, fail: () -> Unit = {}, ok: () -> Unit = {}) = act(fail, {
        ok()
        if (undo != null) undoable(undo) { save(t.id, inversePatch(t, patch)) }
    }) { save(t.id, patch) }

    fun close(t: TaskItem, status: String = "done", fail: () -> Unit = {}) = act(fail, { r ->
        val next = (r["next"] as? JsonObject)?.to<TaskItem>()?.due?.let { " · next ${dueLabel(it).text}" }.orEmpty()
        val event = r["event_id"]
        undoable((if (status == "done") "Completed “${t.title}”" else "Archived “${t.title}”") + next) { tool("revert_change", "event_id" to event) }
    }) { save(t.id, obj("status" to status)) }

    fun toggle(t: TaskItem, fail: () -> Unit = {}) =
        if (t.closed) act(fail) { tool("update_task", "id" to t.id, "status" to "open") } else close(t, fail = fail)

    fun trash(t: TaskItem) = act(ok = { r ->
        if (r.str("status") == "pending_approval") say("Someone has to approve that first")
        else undoable("Moved to trash") { tool("restore_task", "id" to t.id) }
    }) { tool("trash_task", "id" to t.id) }

    // ── Tasks added here ─────────────────────────────────────────────────────

    /** Keeps the task on the device first, then sends it: now, or when there's a connection again. */
    fun add(t: NewTask, body: String? = null, files: List<PendingUpload> = emptyList(), added: (TaskItem) -> Unit = {}) {
        val p = PendingTask("android-${UUID.randomUUID()}", owner, t.title, body, t.due, t.assignee, t.project, t.priority, t.repeat, files)
        scope.launch {
            try {
                withContext(Dispatchers.IO) { outbox.add(p) }
            } catch (_: IOException) {
                return@launch say("Couldn't save the task: this device is out of space")
            }
            val made = flush()
            made.lastOrNull()?.let(added)
            if (waiting.any { it.external_id == p.external_id && it.error == null }) {
                say("Saved here. It's sent when you're back online.")
                SendWorker.schedule(context)
            }
        }
    }

    fun sendWaiting() {
        if (waiting.isNotEmpty()) scope.launch { flush() }
    }

    suspend fun flush(): List<TaskItem> {
        val client = api ?: return emptyList()
        val o = owner
        val made = withContext(Dispatchers.IO) { outbox.flush(client, o) }
        if (made.isNotEmpty()) changes.emit(LiveMsg())
        return made
    }

    // ── What the live stream says ────────────────────────────────────────────

    fun hear(m: LiveMsg) {
        if (m.kind != "progress") {
            changes.tryEmit(m)
            return
        }
        val key = if (m.task.isNotEmpty()) "task:${m.task}" else "turn:${m.turn}"
        val next = (trails[key] ?: Trail()).advance(m)
        quiet.remove(key)?.cancel()
        if (!next.working) {
            trails.remove(key)
            return
        }
        trails[key] = next
        // A turn that goes quiet without ending (a lost connection, a restart) stops showing.
        quiet[key] = scope.launch { delay(90_000); trails.remove(key) }
    }

    // ── Queries ──────────────────────────────────────────────────────────────

    suspend fun <T : Any> run(q: Query<T>, key: String, read: (JsonObject) -> T, fetch: Api.() -> JsonObject) {
        val cache = cache()
        withContext(Dispatchers.IO) { cache.read(key)?.let { runCatching { read(it) }.getOrNull() } }?.let { q.data = it }
        merge(changes.filter { it.touches(key) }.map { }, q.asked.receiveAsFlow())
            .onStart { emit(Unit) }.conflate().collect {
                load(q, key, cache, read, fetch)
                delay(150) // changes come in bursts
            }
    }

    private suspend fun <T : Any> load(q: Query<T>, key: String, cache: DiskCache, read: (JsonObject) -> T, fetch: Api.() -> JsonObject) {
        val client = api ?: return
        val edits = q.edits
        q.loading = true
        try {
            val (raw, value) = withContext(Dispatchers.IO) { client.fetch().let { it to read(it) } }
            if (q.edits == edits) q.data = value
            q.error = null
            online = true
            withContext(Dispatchers.IO) { cache.write(key, raw) }
        } catch (_: AuthException) {
            signOut()
        } catch (e: ApiException) {
            // Gone, or no longer ours to see: what was kept goes too.
            if (e.code == 404 || e.code == 403) {
                q.data = null
                cache.drop(key)
            }
            q.error = e.message
        } catch (_: IOException) {
            online = false
            if (q.data == null) q.error = "You're offline, and this hasn't been opened on this device yet."
        } catch (_: kotlinx.serialization.SerializationException) {
            q.error = "This needs a newer version of the app"
        } finally {
            q.loading = false
        }
    }
}

/** Asks the server, showing the last known answer meanwhile, and asks again when something changes. A null key asks nothing. */
@Composable
fun <T : Any> rememberQuery(key: String?, read: (JsonObject) -> T, fetch: Api.() -> JsonObject): Query<T> {
    val store = LocalStore.current
    val q = remember(key) { Query<T>() }
    LaunchedEffect(q) { if (key != null) store.run(q, key, read, fetch) }
    return q
}

@Composable
fun rememberPeople(): List<Member> {
    val guest = LocalStore.current.guest
    val q = rememberQuery("members".takeIf { !guest }, { it.list<Member>("members") }) { tool("list_members") }
    return q.data?.filter { it.status != "removed" && it.status != "revoked" } ?: emptyList()
}

@Composable
fun rememberProjects(): Query<List<Project>> {
    val guest = LocalStore.current.guest
    return rememberQuery("projects".takeIf { !guest }, { it.list("projects") }) { tool("list_projects") }
}

@Composable
fun rememberTasks(key: String?, vararg args: Pair<String, Any?>): Query<List<TaskItem>> =
    rememberQuery(key, { it.list("tasks") }) { allTasks(*args) }

fun Query<List<TaskItem>>.patch(id: String, f: (TaskItem) -> TaskItem) = edit { l -> l.map { if (it.id == id) f(it) else it } }

/** Completes or reopens a task in a list, answering at once. */
fun Store.toggleIn(q: Query<List<TaskItem>>, t: TaskItem) {
    q.patch(t.id) { it.copy(status = if (t.closed) "open" else "done") }
    toggle(t) { q.patch(t.id) { t } }
}

fun JsonElement?.asObject(): JsonObject = this as? JsonObject ?: JsonObject(emptyMap())

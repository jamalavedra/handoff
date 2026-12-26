package app.handoff

import android.content.Context
import android.net.ConnectivityManager
import android.net.Network
import java.io.IOException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.awaitCancellation
import kotlinx.coroutines.channels.awaitClose
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.callbackFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.serialization.Serializable

/** One message of /api/live: what changed, or (kind "progress") a step of the agent at work. */
@Serializable
data class LiveMsg(
    val kind: String = "event",
    val task: String = "",
    val note: String = "",
    val turn: String? = null,
    val agent: Member? = null,
    val step: ActivityStep? = null,
    val done: Boolean = false,
)

/** liveMessage reads one line of the stream; anything but a data line (pings, retry hints) is null. */
fun liveMessage(line: String): LiveMsg? {
    if (!line.startsWith("data:")) return null
    // Something changed that this version can't read: refresh everything.
    return runCatching { json.decodeFromString<LiveMsg>(line.removePrefix("data:").trim()) }.getOrDefault(LiveMsg())
}

/** touches says whether a message makes the query stored under key out of date. */
fun LiveMsg.touches(key: String): Boolean = when (kind) {
    "progress" -> false
    "sidebar" -> key == "projects"
    "presence" -> (task.isNotEmpty() && key == "task:$task") || (note.isNotEmpty() && key == "note:$note")
    else -> true
}

/** Whether there's a network, and again each time it's another one: a dead connection can take a minute to say so. */
fun networks(context: Context): Flow<Boolean> = callbackFlow {
    val manager = context.getSystemService(ConnectivityManager::class.java)
    val callback = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(network: Network) { trySend(true) }
        override fun onLost(network: Network) { trySend(false) }
    }
    if (manager.activeNetwork == null) trySend(false)
    manager.registerDefaultNetworkCallback(callback)
    awaitClose { manager.unregisterNetworkCallback(callback) }
}

/** Listens until cancelled, reconnecting after a drop. onUp runs on each connection, to catch up on what was missed. */
suspend fun listen(api: Api, onUp: () -> Unit, onDown: () -> Unit, onSignedOut: () -> Unit, onMessage: (LiveMsg) -> Unit) {
    while (true) {
        try {
            stream(api, onUp, onMessage)
        } catch (_: AuthException) {
            return onSignedOut()
        } catch (_: IOException) {
            // reconnect below
        }
        currentCoroutineContext().ensureActive() // closed by us, not lost
        onDown()
        delay(3000)
    }
}

private suspend fun stream(api: Api, onUp: () -> Unit, onMessage: (LiveMsg) -> Unit) = coroutineScope {
    val call = api.live()
    // Reading blocks its thread, so cancelling has to close the connection.
    val closer = launch { try { awaitCancellation() } finally { call.cancel() } }
    try {
        withContext(Dispatchers.IO) {
            call.execute().use { resp ->
                if (resp.code == 401) throw AuthException()
                if (!resp.isSuccessful) throw IOException("HTTP ${resp.code}")
                onUp()
                val source = resp.body.source()
                while (true) liveMessage(source.readUtf8Line() ?: break)?.let(onMessage)
            }
        }
    } finally {
        closer.cancel()
    }
}

// ── The agent's trail (port of web/src/activity.ts) ──────────────────────────

/** One turn of an agent so far. */
data class Trail(val turn: String? = null, val agent: Member? = null, val steps: List<ActivityStep> = emptyList(), val working: Boolean = false)

private const val MAX_STEPS = 60

/** A new turn starts afresh; done clears it, since by then the reply (which keeps its own trail) has landed. */
fun Trail.advance(m: LiveMsg): Trail = when {
    m.done -> if (turn == null || m.turn == turn) Trail() else this
    m.step == null -> this
    else -> Trail(m.turn, m.agent, ((if (m.turn == turn) steps else emptyList()) + m.step).takeLast(MAX_STEPS), true)
}

private fun toolName(fn: String?) = fn.orEmpty().replace(Regex("^ext_.*?__"), "")

fun stepLine(s: ActivityStep): String =
    if (s.type == "lookup" && s.source != null) "${s.source} · ${s.query?.let { "“$it”" } ?: toolName(s.tool)}" else s.text

data class TrailSummary(val headline: String, val label: String, val failed: Int)

fun summary(steps: List<ActivityStep>): TrailSummary {
    val n = steps.count { it.type != "thought" }
    val sources = steps.filter { it.type == "lookup" && it.source != null }.map { it.source!! }.distinct()
    val headline = when {
        steps.any { it.tool == "ask_person" && it.error == null } -> "Needs your input"
        steps.any { it.tool?.startsWith("ext_apps__") == true && it.text.startsWith("Prepared:") && it.error == null } -> "Ready for your approval"
        sources.isNotEmpty() -> "Looked up ${sources.joinToString(", ")}"
        steps.any { it.type == "write" && it.error == null } -> "Made changes"
        n == 0 -> "Thought it through"
        else -> "Checked the tasks"
    }
    return TrailSummary(headline, when (n) { 0 -> "reasoning"; 1 -> "1 step"; else -> "$n steps" }, steps.count { it.error != null })
}

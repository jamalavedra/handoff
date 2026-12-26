package app.handoff

import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.remember
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.platform.LocalContext
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.serialization.Serializable

@Serializable
sealed interface Screen {
    @Serializable data object Home : Screen
    @Serializable data class Task(val id: String) : Screen
    @Serializable data class Chat(val task: String) : Screen
    @Serializable data class ProjectTasks(val id: String, val notes: Boolean = false) : Screen
    @Serializable data class NotePage(val id: String) : Screen
    @Serializable data object Search : Screen
    @Serializable data object Automations : Screen
    @Serializable data object Trash : Screen
    @Serializable data class Assistant(val task: String? = null, val project: String? = null, val label: String? = null) : Screen
}

interface Nav {
    fun go(s: Screen)
    fun back()
}

val LocalNav = staticCompositionLocalOf<Nav> { error("no nav") }

/** What a link in a text leads to, when it's one of the workspace's own pages; null for any other address. */
fun appLink(url: String, host: String?): Screen? {
    val path = (if (host != null && url.startsWith("$host/")) url.removePrefix(host) else url).substringBefore('?').substringBefore('#')
    val (kind, id) = Regex("^/(tasks|notes|projects)/([^/]+)/?$").find(path)?.destructured ?: return null
    return when (kind) {
        "tasks" -> Screen.Task(id)
        "notes" -> Screen.NotePage(id)
        else -> Screen.ProjectTasks(id)
    }
}

/** Opens a link from a text: the workspace's pages here, its files in their app, the rest in the browser. */
@Composable
fun rememberLinkOpener(): (String) -> Unit {
    val nav = LocalNav.current
    val store = LocalStore.current
    val ctx = LocalContext.current
    return remember(nav, store, ctx) {
        { url ->
            val host = store.api?.host
            val screen = appLink(url, host)
            val file = Regex("^/api/files/([^/?#]+)").find(url)?.groupValues?.get(1)
            when {
                screen != null -> nav.go(screen)
                file != null -> store.openFile(ctx, file)
                url.startsWith("/") && !url.startsWith("//") -> ctx.openWeb("$host$url")
                else -> ctx.openWeb(url)
            }
        }
    }
}

/** Tells others you have a task or note open, for as long as you're really looking. */
@Composable
fun Watch(tool: String, id: String) {
    val store = LocalStore.current
    val owner = LocalLifecycleOwner.current
    LaunchedEffect(tool, id, owner) {
        owner.lifecycle.repeatOnLifecycle(Lifecycle.State.STARTED) {
            while (true) {
                store.quietly { tool(tool, "id" to id) }
                delay(15_000)
            }
        }
    }
    DisposableEffect(tool, id) { onDispose { store.quietly { tool(tool, "id" to id, "leave" to true) } } }
}

/** A call nobody waits for, whose failure changes nothing on screen. */
fun Store.quietly(ok: () -> Unit = {}, block: Api.() -> Unit) {
    val client = api ?: return
    scope.launch(Dispatchers.IO) {
        if (runCatching { client.block() }.isSuccess) launch(Dispatchers.Main) { ok() }
    }
}

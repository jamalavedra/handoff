package app.handoff

import android.content.Intent
import android.net.Uri
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.SystemBarStyle
import androidx.activity.compose.BackHandler
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.*
import androidx.compose.material3.Icon
import androidx.compose.material3.SnackbarDuration
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.SnackbarResult
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.listSaver
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import androidx.compose.runtime.snapshots.SnapshotStateList
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.testTagsAsResourceId
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.core.content.IntentCompat
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LifecycleStartEffect
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

const val ACTION_ADD = "app.handoff.ADD"
const val ACTION_TODAY = "app.handoff.TODAY"

/** What a notification or the widget opens. The names are what the server puts in a push's data. */
const val EXTRA_TASK = "task"
const val EXTRA_NOTE = "note"

/** What an intent asks for, once someone is signed in. */
sealed interface Ask {
    data class Open(val screen: Screen) : Ask
    data class Add(val capture: Capture) : Ask
    data object Today : Ask
}

fun readIntent(i: Intent): Ask? = when (i.action) {
    ACTION_ADD -> Ask.Add(Capture())
    ACTION_TODAY -> Ask.Today
    Intent.ACTION_SEND -> Ask.Add(capture(i.getStringExtra(Intent.EXTRA_SUBJECT), i.getStringExtra(Intent.EXTRA_TEXT), listOfNotNull(IntentCompat.getParcelableExtra(i, Intent.EXTRA_STREAM, Uri::class.java)).filter(::shared)))
    Intent.ACTION_SEND_MULTIPLE -> Ask.Add(capture(i.getStringExtra(Intent.EXTRA_SUBJECT), i.getStringExtra(Intent.EXTRA_TEXT), IntentCompat.getParcelableArrayListExtra(i, Intent.EXTRA_STREAM, Uri::class.java).orEmpty().filter(::shared)))
    Intent.ACTION_PROCESS_TEXT -> Ask.Add(capture(null, i.getCharSequenceExtra(Intent.EXTRA_PROCESS_TEXT)?.toString()))
    else -> about(i.getStringExtra(EXTRA_TASK), i.getStringExtra(EXTRA_NOTE))?.let { Ask.Open(it) }
}

/** Only what another app shares through its provider: a path, or our own files, could be a trick to send the app's data. */
private fun shared(u: Uri) = u.scheme == "content" && u.authority?.startsWith(BuildConfig.APPLICATION_ID) != true

class MainActivity : ComponentActivity() {
    private var ask by mutableStateOf<Ask?>(null)

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        // Coming back after the system closed the app isn't asking again.
        if (savedInstanceState == null) ask = readIntent(intent)
        setContent {
            val dark = isDark(store.theme)
            DisposableEffect(dark) {
                val style = if (dark) SystemBarStyle.dark(Color.Transparent.toArgb()) else SystemBarStyle.light(Color.Transparent.toArgb(), Color.Transparent.toArgb())
                enableEdgeToEdge(style, style)
                onDispose { }
            }
            CompositionLocalProvider(LocalStore provides store) {
                HandoffTheme(dark) {
                    Surface(Modifier.fillMaxSize().semantics { testTagsAsResourceId = true }, color = hc.bg) {
                        if (!store.signedIn) Box(Modifier.systemBarsPadding().imePadding()) { SignInScreen() }
                        // Someone else's back stack isn't this person's.
                        else key(store.me?.id) { App(ask) { ask = null } }
                    }
                }
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        readIntent(intent)?.let { ask = it }
    }
}

private enum class Tab(val label: String, val icon: ImageVector) {
    Tasks("Tasks", Icons.Outlined.CheckBox), Inbox("Inbox", Icons.Outlined.Notifications), Projects("Projects", Icons.Outlined.Folder), More("More", Icons.Outlined.MoreHoriz)
}

private val stackSaver = listSaver<SnapshotStateList<Screen>, String>(
    save = { l -> l.map { json.encodeToString(Screen.serializer(), it) } },
    restore = { l -> mutableStateListOf<Screen>().apply { addAll(l.map { json.decodeFromString(Screen.serializer(), it) }) } },
)

@Composable
private fun App(ask: Ask?, onAsked: () -> Unit) {
    val store = LocalStore.current
    val stack = rememberSaveable(saver = stackSaver) { mutableStateListOf(Screen.Home) }
    var tab by rememberSaveable { mutableStateOf(Tab.Tasks) }
    var page by rememberSaveable { mutableStateOf("mine") }
    var adding by remember { mutableStateOf<Capture?>(null) }
    val saved = rememberSaveableStateHolder()
    val nav = remember {
        object : Nav {
            override fun go(s: Screen) { if (stack.last() != s) stack += s }
            override fun back() { if (stack.size > 1) stack.removeAt(stack.lastIndex) }
        }
    }
    val today = { while (stack.size > 1) nav.back(); tab = Tab.Tasks; page = "today" }
    LaunchedEffect(ask) {
        when (ask) {
            null -> return@LaunchedEffect
            is Ask.Open -> nav.go(ask.screen)
            is Ask.Add -> if (!store.guest) adding = ask.capture
            Ask.Today -> today()
        }
        onAsked()
    }
    Live()
    val snack = remember { SnackbarHostState() }
    LaunchedEffect(Unit) {
        for (t in store.toasts) {
            snack.currentSnackbarData?.dismiss()
            launch {
                val r = snack.showSnackbar(t.text, t.action, duration = if (t.action != null) SnackbarDuration.Long else SnackbarDuration.Short)
                if (r == SnackbarResult.ActionPerformed) t.run()
            }
        }
    }
    CompositionLocalProvider(LocalNav provides nav) {
        BackHandler(stack.size > 1, nav::back)
        BackHandler(stack.size == 1 && (tab != Tab.Tasks || page != "mine")) { if (tab != Tab.Tasks) tab = Tab.Tasks else page = "mine" }
        Box(Modifier.fillMaxSize().systemBarsPadding()) {
            val top = stack.last()
            saved.SaveableStateProvider("${stack.size}:$top") {
                when (top) {
                    Screen.Home -> if (store.guest) GuestHome() else Column(Modifier.fillMaxSize()) {
                        val inbox = rememberInbox()
                        val unread = inbox.data?.unread ?: 0
                        TopBar(unread, { tab = Tab.Inbox }) { adding = if (tab == Tab.Tasks && page == "today") todayCapture() else Capture() }
                        Box(Modifier.weight(1f)) {
                            saved.SaveableStateProvider("$tab:$page") {
                                when (tab) {
                                    Tab.Tasks -> MyTasks(page, { page = it }) { nav.go(Screen.Search) }
                                    Tab.Inbox -> InboxPage(inbox)
                                    Tab.Projects -> ProjectsPage()
                                    Tab.More -> MorePage(today)
                                }
                            }
                            Column(Modifier.align(Alignment.BottomCenter).padding(12.dp), horizontalAlignment = Alignment.End) {
                                AssistantButton { nav.go(Screen.Assistant()) }
                                TabBar(tab, unread) { tab = it }
                            }
                        }
                    }
                    is Screen.Task -> TaskScreen(top.id)
                    is Screen.Chat -> ChatScreen(top.task)
                    is Screen.ProjectTasks -> ProjectScreen(top.id, top.notes) { adding = Capture(project = top.id) }
                    is Screen.NotePage -> NoteScreen(top.id)
                    Screen.Search -> SearchScreen { nav.back(); nav.go(Screen.Assistant()) }
                    Screen.Automations -> AutomationsScreen()
                    Screen.Trash -> TrashScreen()
                    is Screen.Assistant -> AssistantScreen(top)
                }
            }
            SnackbarHost(snack, Modifier.align(Alignment.BottomCenter).imePadding().padding(bottom = 76.dp))
        }
        adding?.let { c -> key(c) { QuickAddSheet(c) { adding = null } } }
    }
}

/** While the app is on screen: hears changes as they happen, catches up on coming back, and sends what waits. */
@Composable
private fun Live() {
    val store = LocalStore.current
    val owner = LocalLifecycleOwner.current
    val api = store.api ?: return
    val ctx = LocalContext.current
    LaunchedEffect(api, owner) {
        owner.lifecycle.repeatOnLifecycle(Lifecycle.State.STARTED) {
            launch {
                try {
                    // Who this is may have changed: a new name or role, or a removed account.
                    val who = withContext(Dispatchers.IO) { api.me() }
                    if (who.member == null) store.signOut() else store.know(who)
                } catch (_: java.io.IOException) {
                    // Offline: what's known stands.
                }
            }
            networks(ctx).collectLatest { up ->
                api.reconnect()
                if (!up) store.online = false
                else listen(api, onUp = {
                store.scope.launch {
                    store.online = true
                    store.changes.emit(LiveMsg())
                    store.sendWaiting()
                }
            }, onDown = { store.online = false }, onSignedOut = store::signOut, onMessage = { m -> store.scope.launch { store.hear(m) } })
            }
        }
    }
    LifecycleStartEffect(Unit) { onStopOrDispose { updateWidgets(ctx) } }
    PushSetup(api)
}

@Composable
private fun TopBar(unread: Int, onBell: () -> Unit, onAdd: () -> Unit) {
    val store = LocalStore.current
    Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 6.dp), Arrangement.spacedBy(8.dp), Alignment.CenterVertically) {
        Surface(shape = PillShape, color = hc.card, contentColor = hc.fg, border = BorderStroke(1.dp, hc.border)) {
            Text(store.orgName.ifBlank { "Handoff" }, Modifier.widthIn(max = 200.dp).padding(horizontal = 14.dp, vertical = 6.dp), fontSize = 14.sp, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        Spacer(Modifier.weight(1f))
        Box {
            RoundButton(Icons.Outlined.Notifications, if (unread > 0) "Notifications, $unread unread" else "Notifications", onBell)
            if (unread > 0) Badge(unread, Color(0xFFDC2626), Modifier.align(Alignment.TopEnd))
        }
        RoundButton(Icons.Outlined.Add, "New task", onAdd)
    }
}

@Composable
private fun Badge(n: Int, color: Color, modifier: Modifier) = Text(
    if (n > 9) "9+" else "$n", modifier.clip(PillShape).background(color).padding(horizontal = 5.dp, vertical = 1.dp), color = Color.White, fontSize = 10.sp, lineHeight = 13.sp, fontWeight = FontWeight.SemiBold,
)

@Composable
private fun RoundButton(icon: ImageVector, label: String, onClick: () -> Unit) =
    Surface(onClick, Modifier.size(48.dp).padding(3.dp).semantics { contentDescription = label }, shape = CircleShape, color = hc.card, contentColor = hc.fg, border = BorderStroke(1.dp, hc.border)) {
        Box(contentAlignment = Alignment.Center) { Icon(icon, null, Modifier.size(20.dp)) }
    }

@Composable
private fun AssistantButton(onClick: () -> Unit) =
    Surface(onClick, Modifier.padding(bottom = 12.dp).size(48.dp).semantics { contentDescription = "Assistant" }, shape = CircleShape, color = hc.popover, contentColor = hc.violet, border = BorderStroke(1.dp, hc.border), shadowElevation = 6.dp) {
        Box(contentAlignment = Alignment.Center) { Icon(Icons.Outlined.AutoAwesome, null, Modifier.size(20.dp)) }
    }

@Composable
private fun TabBar(tab: Tab, unread: Int, onTab: (Tab) -> Unit) =
    Surface(shape = CardShape, color = hc.popover, border = BorderStroke(1.dp, hc.border), shadowElevation = 6.dp) {
        Row(Modifier.padding(4.dp), Arrangement.spacedBy(4.dp)) {
            Tab.entries.forEach { t ->
                val on = t == tab
                val color = if (on) hc.fg else hc.mutedFg
                Column(
                    Modifier.weight(1f).clip(RoundedCornerShape(12.dp)).background(if (on) hc.accent else Color.Transparent).selectable(on, role = Role.Tab) { onTab(t) }.padding(vertical = 7.dp),
                    horizontalAlignment = Alignment.CenterHorizontally,
                ) {
                    Box {
                        Icon(t.icon, null, Modifier.size(20.dp), tint = color)
                        if (t == Tab.Inbox && unread > 0) Badge(unread, Color(0xFFD97706), Modifier.align(Alignment.TopEnd).offset(12.dp, (-4).dp))
                    }
                    Text(t.label, fontSize = 11.sp, lineHeight = 15.sp, fontWeight = FontWeight.Medium, color = color)
                }
            }
        }
    }

/** All a guest gets: the tasks shared with them, each with its text, todos and chat (web/src/pages/guest.tsx). */
@Composable
private fun GuestHome() {
    val store = LocalStore.current
    val nav = LocalNav.current
    var leaving by remember { mutableStateOf(false) }
    val q = rememberQuery("shared", { it.list<TaskItem>("tasks") }) { tool("shared_tasks") }
    androidx.compose.foundation.lazy.LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
        item {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                Text(store.orgName, fontWeight = FontWeight.SemiBold)
                Pill("Guest")
            }
            PageTitle("Shared with you", Modifier.padding(top = 12.dp))
            OfflineNote()
        }
        item {
            val tasks = q.data
            if (tasks == null) { if (q.error != null) ErrorText(q.error) else Loading() } else HCard {
                if (tasks.isEmpty()) Empty("No task is shared with you right now.")
                tasks.forEachIndexed { i, t ->
                    if (i > 0) Line()
                    Row(Modifier.press { nav.go(Screen.Task(t.id)) }.heightIn(min = 52.dp).padding(horizontal = 16.dp, vertical = 8.dp), Arrangement.spacedBy(8.dp), Alignment.CenterVertically) {
                        Text(t.title, Modifier.weight(1f), fontWeight = FontWeight.Medium, maxLines = 2, overflow = TextOverflow.Ellipsis)
                        t.due?.ifEmpty { null }?.let { DuePill(it, t.closed) }
                        Pill(statusLabel[t.status])
                    }
                }
            }
        }
        item { Appearance() }
        item { Account { leaving = true } }
    }
    if (leaving) SignOut { leaving = false }
}

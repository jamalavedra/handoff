package app.handoff

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.input.clearText
import androidx.compose.foundation.text.input.rememberTextFieldState
import androidx.compose.foundation.text.input.setTextAndPlaceCursorAtEnd
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.PlaylistAdd
import androidx.compose.material.icons.outlined.*
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.runtime.snapshots.SnapshotStateList
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import java.util.UUID
import kotlinx.serialization.Serializable

// The private assistant (web/src/components/assistant.tsx): a chat with the workspace's agent, which
// answers and makes changes for the person asking. The conversation lives on this device.

@Serializable
data class AssistantStatus(val enabled: Boolean = false, val agent: Member? = null)

@Composable
fun rememberAssistant(): Query<AssistantStatus> = rememberQuery("assistant", { it.to<AssistantStatus>() }) { tool("get_assistant") }

/** The conversation, kept in the account's cache, which goes on sign-out. It outlives the screen, so a reply on its way still lands. */
class Conversation(private val store: Store) {
    private val cache = store.cache()
    val messages: SnapshotStateList<Msg> = mutableStateListOf<Msg>().apply { cache.read("conversation")?.let { addAll(it.list("messages")) } }
    var turn by mutableStateOf<String?>(null)
        private set
    // Bumped by a new chat, so a reply to the old one isn't added to it.
    private var chat = 0

    private fun save() = cache.write("conversation", obj("messages" to messages.takeLast(40).map { json.encodeToJsonElement(Msg.serializer(), it) }))

    fun ask(text: String, task: String?, project: String?) {
        messages += Msg("user", text, turn = UUID.randomUUID().toString())
        send(task, project)
    }

    /** Sends the last turn again: the server carries on from what it already did instead of redoing it. */
    fun retry(task: String?, project: String?) {
        messages.removeAll { it.error }
        send(task, project)
    }

    fun clear() {
        chat++
        turn = null
        messages.clear()
        save()
    }

    private fun send(task: String?, project: String?) {
        val history = messages.filter { !it.error }
        val id = history.last().turn ?: UUID.randomUUID().toString()
        val asked = chat
        turn = id
        save()
        fun answer(m: Msg) {
            if (asked != chat) return
            turn = null
            messages += m
            save()
        }
        // The server reads at most this many messages.
        val input = obj("turn" to id, "messages" to history.takeLast(30).map(::toApi), "task" to task, "project" to project)
        store.act(fail = { answer(Msg("assistant", "That didn't go through.", error = true)) }, ok = { r ->
            val steps = r.list<AssistantStep>("steps")
            val error = r.str("error")?.ifEmpty { null }
            answer(if (error != null) Msg("assistant", error, steps, error = true) else Msg("assistant", r.str("reply").orEmpty(), steps, r.list("blocks")))
        }) { slowTool("assistant_chat", input) }
    }
}

private class Idea(val icon: androidx.compose.ui.graphics.vector.ImageVector, val title: String, val sub: String, val prompt: String, val prefill: Boolean = false)

@Composable
fun AssistantScreen(s: Screen.Assistant) {
    val store = LocalStore.current
    val nav = LocalNav.current
    val status = rememberAssistant().data
    val chat = remember(store.me?.id) { store.conversation() }
    val draft = rememberTextFieldState()
    var about by remember { mutableStateOf(s.task != null || s.project != null) }
    val task = s.task.takeIf { about }
    val project = s.project.takeIf { about }
    val list = rememberLazyListState()
    val trail = chat.turn?.let { store.trails["turn:$it"] }
    val n = chat.messages.size
    LaunchedEffect(n, trail?.steps?.size, chat.turn) { if (n > 0) list.scrollToItem(n) }
    val agent = status?.agent

    Column(Modifier.fillMaxSize().imePadding()) {
        TopLine(nav::back, "Assistant", agent?.let { "Private · acts as ${it.name} for you" }) {
            if (n > 0) IconBtn(Icons.Outlined.EditNote, "New chat", chat::clear, size = 24.dp)
        }
        Line()
        if (status?.enabled == false) {
            Empty("The assistant isn't set up yet. It uses the workspace's triage agent and model, which an admin chooses in Settings on the web.")
            return@Column
        }
        LazyColumn(Modifier.weight(1f).padding(horizontal = 16.dp), list, contentPadding = PaddingValues(vertical = 16.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
            if (n == 0) item {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text("How can I help${store.me?.let { ", ${it.firstName}" }.orEmpty()}?", fontSize = 20.sp, fontWeight = FontWeight.SemiBold)
                    Small("Ask about tasks, or ask me to create, move, close or comment on them.")
                    Spacer(Modifier.height(4.dp))
                    val ideas = listOf(
                        if (task != null) Idea(Icons.Outlined.Description, "Summarise this task", "Where it stands and what's next", "Summarise this task: where it stands, what was discussed and what's next.")
                        else Idea(Icons.Outlined.ErrorOutline, "What's overdue?", "Late tasks across your projects", if (project != null) "What's overdue in this project?" else "What's overdue? Group it by project."),
                        Idea(Icons.Outlined.CalendarMonth, "My week", "Your open tasks by due date", "What's on my plate this week? List my open tasks by due date."),
                        Idea(Icons.AutoMirrored.Outlined.PlaylistAdd, "Plan some work", "Turn a goal into tasks", if (project != null) "Create tasks in this project for: " else "Create tasks for: ", prefill = true),
                    )
                    ideas.forEach { i ->
                        HCard(Modifier.press { if (i.prefill) draft.setTextAndPlaceCursorAtEnd(i.prompt) else if (chat.turn == null) chat.ask(i.prompt, task, project) }) {
                            Row(Modifier.padding(12.dp), Arrangement.spacedBy(12.dp), Alignment.CenterVertically) {
                                Icon(i.icon, null, Modifier.size(20.dp), tint = hc.mutedFg)
                                Column { Text(i.title, fontWeight = FontWeight.Medium); Small(i.sub, size = 12.sp) }
                            }
                        }
                    }
                }
            }
            items(chat.messages.size) { i ->
                val m = chat.messages[i]
                if (m.role == "user") Row(Modifier.fillMaxWidth(), Arrangement.End) {
                    Text(m.content, Modifier.padding(start = 40.dp).clip(RoundedCornerShape(16.dp, 16.dp, 6.dp, 16.dp)).background(hc.accent).padding(horizontal = 12.dp, vertical = 8.dp), fontSize = 15.sp, lineHeight = 21.sp)
                } else Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                    Avatar(agent ?: Member("assistant", "Assistant", "agent"), 32)
                    Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        if (m.error) ErrorText(m.content) else Markdown(m.content)
                        MessageBlocks(m.blocks)
                        Trail(fromSteps(m.steps))
                        if (m.error && i == chat.messages.lastIndex && chat.turn == null) QuietButton("Try again", { chat.retry(task, project) })
                    }
                }
            }
            if (chat.turn != null) item { LiveTrail(trail, agent) }
        }
        Composer(
            draft, if (task != null) "Ask about this task…" else "Ask or tell the assistant…",
            canSend = draft.text.isNotBlank(), sending = chat.turn != null,
            onSend = { chat.ask(draft.text.toString().trim(), task, project); draft.clearText() },
            above = {
                if (about) Row(Modifier.padding(start = 12.dp), verticalAlignment = Alignment.CenterVertically) {
                    Small("About ${s.label ?: "this"}", Modifier.weight(1f), maxLines = 1)
                    IconBtn(Icons.Outlined.Close, "Don't include this", { about = false }, size = 16.dp)
                }
            },
        )
    }
}

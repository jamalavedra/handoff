package app.handoff

import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.input.clearText
import androidx.compose.foundation.text.input.rememberTextFieldState
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.Reply
import androidx.compose.material.icons.outlined.*
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import kotlinx.coroutines.flow.drop
import kotlinx.coroutines.flow.filter
import kotlinx.coroutines.launch

// A task's chat (web/src/components/task-chat.tsx): the team and its agents, in one thread.

private val quickReactions = listOf("👍", "✅", "👀", "🎉", "❤️", "🙏", "😄", "🚀")

/** The message (or the part of one) the next message answers. */
private data class Answering(val to: Comment)

@Composable
fun ChatScreen(id: String) {
    val nav = LocalNav.current
    val q = rememberTask(id)
    Watch("watch_task", id)
    ReadNotifications(id, q.data?.comments?.size)
    Column(Modifier.fillMaxSize().imePadding()) {
        TopLine(nav::back, "Task chat", q.data?.task?.title) { Onlookers(q.data?.here.orEmpty()) }
        Line()
        val d = q.data
        when {
            d != null -> Thread(d, Modifier.weight(1f))
            q.error != null -> ErrorText(q.error, Modifier.padding(20.dp))
            else -> Loading()
        }
    }
}

@Composable
private fun Thread(d: TaskDetail, modifier: Modifier) {
    val store = LocalStore.current
    val ctx = LocalContext.current
    val t = d.task
    val guest = store.guest
    val locked = t.deleted_at != null
    val people = rememberPeople()
    val names = people.map { it.name }
    val list = rememberLazyListState()
    val scope = rememberCoroutineScope()
    val draft = rememberTextFieldState()
    var answering by remember { mutableStateOf<Answering?>(null) }
    val files = remember { mutableStateListOf<Picked>() }
    var sending by remember { mutableStateOf(false) }
    var menu by remember { mutableStateOf<Comment?>(null) }
    var editing by remember { mutableStateOf<Comment?>(null) }
    var deleting by remember { mutableStateOf<Comment?>(null) }
    var reacting by remember { mutableStateOf<Comment?>(null) }
    var attaching by remember { mutableStateOf(false) }
    var typedAt by remember { mutableLongStateOf(0L) }
    val trail = store.trails["task:${t.id}"]

    // New messages and steps bring the end into view.
    val end = d.comments.size + 1
    LaunchedEffect(d.comments.size, trail?.steps?.size) { list.scrollToItem(end) }

    fun send(body: String, to: Comment?, with: List<Picked>, done: () -> Unit) {
        sending = true
        store.act(fail = { sending = false }, ok = { sending = false; done() }) {
            val sent = with.map { p -> p.sent ?: ctx.readPicked(p).let { (n, b) -> upload("task", t.id, n, b) }.also { p.sent = it } }
            tool("comment", "id" to t.id, "body" to withFiles(body, sent), "reply_to" to to?.id)
        }
    }

    LazyColumn(modifier.padding(horizontal = 16.dp).semantics { liveRegion = LiveRegionMode.Polite }, list, verticalArrangement = Arrangement.spacedBy(12.dp), contentPadding = PaddingValues(vertical = 16.dp)) {
        if (d.comments.isEmpty()) item(key = "empty") {
            Empty("No messages yet.\n" + when {
                t.assignee?.isAgent == true -> "Ask ${t.assignee.name} anything about this task, or type @ to bring someone in."
                guest -> "Talk about this task here."
                else -> "Talk about this task here. Type @ to mention someone or an agent."
            })
        }
        itemsIndexed(d.comments, key = { _, c -> c.id }) { i, c ->
            Message(c, c.author?.id == store.me?.id, names, locked,
                onMenu = { menu = c }, onReact = { reacting = c },
                onQuote = { ref -> d.comments.indexOfFirst { it.id == ref }.takeIf { it >= 0 }?.let { scope.launch { list.animateScrollToItem(it) } } })
            // The agent's question, while the task waits on me: its answers are a tap away.
            if (i == d.comments.lastIndex && t.waiting_on?.id == store.me?.id && c.options.isNotEmpty() && !locked) Answers(c.options, !sending) { a -> send(a, null, emptyList()) { answering = null } }
        }
        item(key = "end") {
            Column {
                if (trail != null) LiveTrail(trail, t.assignee?.takeIf { it.isAgent })
                val typing = d.here.filter { it.typing && !it.member.isAgent }.map { it.member.name }
                if (typing.isNotEmpty()) Small("${typing.joinToString(" and ")} ${if (typing.size == 1) "is" else "are"} typing…")
            }
        }
    }
    if (locked) return

    val at = if (guest) null else mentionQuery(draft.text.toString(), draft.selection.end)
    val found = rememberMentions(at?.second, people, t.id)
    fun insert(text: String) {
        val from = at?.first ?: return
        draft.edit {
            replace(from, selection.end, text)
            placeCursorBeforeCharAt(from + text.length)
        }
    }
    if (at != null && (found.first.isNotEmpty() || found.second.isNotEmpty())) HCard(Modifier.padding(horizontal = 12.dp).heightIn(max = 260.dp)) {
        // From the bottom up: tasks arrive a moment later, and must not move a name from under a finger.
        LazyColumn(reverseLayout = true) {
            items(found.first.size) { i -> found.first[i].let { m -> MenuRow(if (m.isAgent) Icons.Outlined.SmartToy else Icons.Outlined.PersonOutline, m.name, { insert("@${m.name} ") }) } }
            items(found.second.size) { i -> found.second[i].let { x -> MenuRow(Icons.Outlined.CheckBox, x.title, { insert(taskLink(x)) }, end = x.project) } }
        }
    }
    LaunchedEffect(draft) {
        snapshotFlow { draft.text.toString() }.drop(1).filter { it.isNotEmpty() }.collect {
            // Others see "typing…" for a few seconds; no need to say so at every letter.
            if (System.currentTimeMillis() - typedAt > 3000) {
                typedAt = System.currentTimeMillis()
                store.quietly { tool("watch_task", "id" to t.id, "typing" to true) }
            }
        }
    }
    Composer(
        draft,
        t.assignee?.takeIf { it.isAgent }?.let { "Message ${it.name}…" } ?: "Message…",
        canSend = draft.text.isNotBlank() || files.isNotEmpty(), sending = sending,
        onSend = {
            val (text, with, to) = Triple(draft.text.toString(), files.toList(), answering)
            send(text, to?.to, with) {
                // What was typed since stays.
                if (draft.text.toString() == text) draft.clearText()
                files.removeAll(with)
                if (answering == to) answering = null
            }
        },
        above = {
            answering?.let { r ->
                Row(Modifier.padding(start = 12.dp), verticalAlignment = Alignment.CenterVertically) {
                    Icon(Icons.AutoMirrored.Outlined.Reply, null, Modifier.size(14.dp), tint = hc.mutedFg)
                    Small("Replying to ${r.to.author?.name ?: "message"}: “${snippet(r.to.body)}”", Modifier.weight(1f).padding(start = 6.dp), maxLines = 1)
                    IconBtn(Icons.Outlined.Close, "Cancel reply", { answering = null }, size = 16.dp)
                }
            }
            files.forEach { f ->
                Row(Modifier.padding(start = 12.dp), verticalAlignment = Alignment.CenterVertically) {
                    Icon(Icons.Outlined.AttachFile, null, Modifier.size(14.dp), tint = hc.mutedFg)
                    Small(f.name, Modifier.weight(1f).padding(start = 6.dp), maxLines = 1)
                    IconBtn(Icons.Outlined.Close, "Remove ${f.name}", { files -= f }, size = 16.dp, enabled = !sending)
                }
            }
        },
        buttons = {
            if (!guest) {
                IconBtn(Icons.Outlined.AlternateEmail, "Mention a person, agent or task", {
                    val c = draft.selection.end
                    val ins = if (c > 0 && !draft.text[c - 1].isWhitespace()) " @" else "@"
                    draft.edit { replace(c, c, ins); placeCursorBeforeCharAt(c + ins.length) }
                })
                IconBtn(Icons.Outlined.AttachFile, "Attach files", { attaching = true })
            }
        },
    )

    if (attaching) AttachSheet({ attaching = false }) { files += it }
    menu?.let { c ->
        val mine = c.author?.id == store.me?.id
        val close = { menu = null }
        MenuSheet(close) {
            Reactions { e -> close(); store.act { tool("react", "comment" to c.id, "emoji" to e) } }
            MenuRow(Icons.AutoMirrored.Outlined.Reply, "Reply", { close(); answering = Answering(c) })
            MenuRow(Icons.Outlined.ContentCopy, "Copy text", { close(); ctx.copy(c.body) })
            if (!guest) MenuRow(Icons.Outlined.SmartToy, "Copy for agent", { close(); ctx.copy(agentBlock("task", t.id, t.title, store.api?.host.orEmpty(), c)) })
            if (mine && !guest) MenuRow(Icons.Outlined.Edit, "Edit", { close(); editing = c })
            if (!guest && (mine || store.me?.role == "admin")) MenuRow(Icons.Outlined.Delete, "Delete…", { close(); deleting = c }, danger = true)
        }
    }
    reacting?.let { c -> MenuSheet({ reacting = null }, "React") { Reactions { e -> reacting = null; store.act { tool("react", "comment" to c.id, "emoji" to e) } } } }
    editing?.let { c -> EditMessage(c) { editing = null } }
    deleting?.let { c ->
        Confirm("Delete this message?", "It disappears from the chat for everyone and can't be brought back. Replies to it show “Message deleted”.", "Delete", { deleting = null }) {
            store.act { tool("delete_comment", "comment" to c.id) }
        }
    }
}

/** What the @ menu offers: people and agents first, then tasks. */
@Composable
private fun rememberMentions(query: String?, people: List<Member>, task: String): Pair<List<Member>, List<TaskItem>> {
    val typed = rememberSettled(query.orEmpty().trim())
    val q = rememberQuery("find:$typed".takeIf { query != null }, { it.list<TaskItem>("tasks") }) {
        tool("search_tasks", "query" to typed, "include_done" to typed.isNotEmpty(), "sort" to if (typed.isEmpty()) "recent" else "", "limit" to 12)
    }
    if (query == null) return emptyList<Member>() to emptyList()
    return matchMembers(people, query, 6) to q.data.orEmpty().filter { it.id != task }.take(if (typed.isEmpty()) 3 else 5)
}

@Composable
private fun EditMessage(c: Comment, onClose: () -> Unit) {
    val store = LocalStore.current
    var text by remember { mutableStateOf(c.body) }
    var saving by remember { mutableStateOf(false) }
    Sheet(onClose, "Edit message") {
        Column(Modifier.padding(horizontal = 16.dp).imePadding()) {
            Field(text, { text = it }, "Message", single = false, minLines = 2)
            Row(Modifier.align(Alignment.End)) {
                QuietButton("Cancel", onClose)
                // The sheet stays open until the server has it, so a failed save loses nothing.
                QuietButton("Save", {
                    if (text.trim() == c.body) onClose() else {
                        saving = true
                        store.act(fail = { saving = false }, ok = { onClose() }) { tool("edit_comment", "comment" to c.id, "body" to text) }
                    }
                }, enabled = text.isNotBlank() && !saving)
            }
        }
    }
}

@Composable
private fun Reactions(onPick: (String) -> Unit) = Row(Modifier.fillMaxWidth().padding(horizontal = 8.dp), Arrangement.SpaceEvenly) {
    quickReactions.forEach { e ->
        Box(Modifier.size(42.dp, 48.dp).press { onPick(e) }.semantics { contentDescription = "React $e" }, contentAlignment = Alignment.Center) { Text(e, fontSize = 22.sp) }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun Answers(options: List<String>, enabled: Boolean, onAnswer: (String) -> Unit) =
    FlowRow(Modifier.padding(start = 46.dp, top = 4.dp), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
        options.forEach { a -> Chip(a, { onAnswer(a) }, outlined = true, on = true, enabled = enabled) }
    }

@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun Message(c: Comment, mine: Boolean, names: List<String>, locked: Boolean, onMenu: () -> Unit, onReact: () -> Unit, onQuote: (String) -> Unit) {
    val hold = if (locked) Modifier else Modifier.combinedClickable(onLongClickLabel = "Message actions", onLongClick = onMenu, onClick = {})
    val meta = ago(c.created_at) + if (c.edited_at != null) " · Edited" else ""
    if (c.author?.isAgent == true) {
        // An agent's message reads like a post: name, time and its steps on top, then the answer.
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            Avatar(c.author, 36)
            Column(Modifier.weight(1f).clip(SoftShape).then(hold), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    Text(c.author.name, fontSize = 14.sp, fontWeight = FontWeight.SemiBold)
                    Small(listOfNotNull(c.on_behalf_of?.let { "for ${it.name}" }, meta).joinToString(" · "), size = 12.sp)
                }
                if (c.activity.isNotEmpty()) Trail(c.activity)
                else if (c.lookups.isNotEmpty()) Trail(c.lookups.map { ActivityStep("lookup", tool = it.tool, source = it.source, query = it.query, error = "This lookup failed".takeIf { _ -> it.failed }) })
                Quoted(c.reply_to, onQuote)
                About(c.passage)
                Markdown(c.body, mentions = names)
                MessageBlocks(c.blocks)
                SourceLinks(c.body)
                Reactions(c, locked, onReact, onMenu)
            }
        }
        return
    }
    Row(Modifier.fillMaxWidth(), if (mine) Arrangement.End else Arrangement.spacedBy(10.dp)) {
        if (!mine) c.author?.let { Avatar(it, 28) }
        val shape = RoundedCornerShape(16.dp, 16.dp, if (mine) 6.dp else 16.dp, if (mine) 16.dp else 6.dp)
        Column(Modifier.widthIn(max = 320.dp).clip(shape).background(if (mine) hc.accent else hc.muted).then(hold).padding(horizontal = 12.dp, vertical = 8.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
            if (!mine) Small("${c.author?.name ?: "Someone"}${if (c.author?.guest == true) " (guest)" else ""} · $meta", size = 12.sp)
            Quoted(c.reply_to, onQuote)
            About(c.passage)
            Markdown(c.body, mentions = names)
            MessageBlocks(c.blocks)
            if (mine) Small(meta, size = 11.sp)
            Reactions(c, locked, onReact, onMenu)
        }
    }
}

/** The passage of the text a message is about. */
@Composable
fun About(p: Passage?) {
    if (p == null || p.text.isEmpty()) return
    val bar = hc.unseen
    Small("“${p.text}”${if (p.changed) " (the text has changed since)" else ""}", Modifier.drawBehind { drawRect(bar, size = Size(2.dp.toPx(), size.height)) }.padding(start = 8.dp, top = 2.dp, bottom = 2.dp), size = 12.sp, maxLines = 4)
}

@Composable
private fun Quoted(r: ReplyRef?, onOpen: (String) -> Unit) {
    if (r == null) return
    val bar = hc.input
    val text = when { r.deleted -> r.excerpt; r.quoted -> "${r.author?.name ?: "Someone"}: “${r.excerpt}”"; else -> "${r.author?.name ?: "Someone"}: ${r.excerpt}" }
    Small(text, Modifier.drawBehind { drawRect(bar, size = Size(2.dp.toPx(), size.height)) }.then(if (r.deleted) Modifier else Modifier.press { onOpen(r.id) }).padding(start = 8.dp, top = 2.dp, bottom = 2.dp), size = 12.sp, maxLines = 2)
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun Reactions(c: Comment, locked: Boolean, onReact: () -> Unit, onMenu: () -> Unit) {
    val store = LocalStore.current
    if (locked && c.reactions.isEmpty()) return
    FlowRow(horizontalArrangement = Arrangement.spacedBy(4.dp), verticalArrangement = Arrangement.Center, itemVerticalAlignment = Alignment.CenterVertically) {
        c.reactions.forEach { r ->
            Chip("${r.emoji} ${r.count}", { store.act { tool("react", "comment" to c.id, "emoji" to r.emoji) } }, on = r.mine, outlined = true, enabled = !locked,
                label = "${r.emoji} ${r.count}, ${if (r.mine) "remove yours" else "react"}")
        }
        if (!locked) {
            IconBtn(Icons.Outlined.AddReaction, "Add reaction", onReact, Modifier.size(36.dp), size = 16.dp)
            IconBtn(Icons.Outlined.MoreHoriz, "Message actions", onMenu, Modifier.size(36.dp), size = 16.dp)
        }
    }
}

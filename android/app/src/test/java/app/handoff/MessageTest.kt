package app.handoff

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class MessageTest {
    private val people = listOf("Marta", "Tomas", "Ana Marin").mapIndexed { i, n -> Member("$i", n) }

    @Test fun `the @ menu follows what's typed before the caret`() {
        assertEquals(4 to "ma", mentionQuery("Ask @ma later", 7))
        assertEquals(0 to "", mentionQuery("@", 1))
        assertNull(mentionQuery("mail@me", 7))
        assertNull(mentionQuery("@ma\nnew line", 12))
        assertNull(mentionQuery("", 0))
        assertEquals(listOf("Marta", "Ana Marin", "Tomas"), matchMembers(people, "ma").map { it.name })
        assertEquals(emptyList<Member>(), matchMembers(people, "zz"))
    }

    @Test fun `mentions match the longest name and never part of a word`() {
        assertEquals(listOf("Hi " to false, "@Ana Marin" to true, "!" to false), splitMentions("Hi @Ana Marin!", listOf("Ana", "Ana Marin")))
        assertEquals(listOf("@Anabel" to false), splitMentions("@Anabel", listOf("Ana")))
    }

    @Test fun `files show in a text by kind, and names can't break it`() {
        assertEquals("![a(1).png](/api/files/f1)", fileMarkdown(Attachment("f1", "a[1].png", "image/png")))
        assertEquals("Hi\n\n[b.pdf](/api/files/f2)", withFiles(" Hi ", listOf(Attachment("f2", "b.pdf", "application/pdf"))))
        assertEquals("", withFiles("  ", emptyList()))
        assertEquals(listOf("999 B", "2 KB", "1.5 MB"), listOf(999L, 1500L, 1_500_000L).map(::sizeText))
    }

    @Test fun `links know the workspace's own pages`() {
        val host = "https://acme.example.com"
        assertEquals(Screen.Task("acme-1"), appLink("/tasks/acme-1", host))
        assertEquals(Screen.NotePage("n1"), appLink("$host/notes/n1?x=1", host))
        assertNull(appLink("https://acme.example.com.evil.test/tasks/acme-1", host))
        assertNull(appLink("//evil.test/tasks/1", host))
        assertNull(appLink("/tasks/a/b", host))
    }

    @Test fun `a message for the model stays within the server's limit`() {
        val step = AssistantStep("update_task", "Changed", listOf(TaskRef("t1")))
        assertTrue(toApi(Msg("assistant", "Done", listOf(step))).asObject().str("content")!!.endsWith("(Tasks I changed: t1)"))
        assertEquals("Done", toApi(Msg("assistant", "Done", listOf(step.copy(error = "no")))).asObject().str("content"))
        val long = toApi(Msg("user", "é".repeat(8000))).asObject().str("content")!!
        assertTrue(long.toByteArray().size <= 8000)
        assertEquals("a", clipBytes("a😀", 4))
    }

    @Test fun `dictated words go after what was typed`() {
        assertEquals("Buy milk", appendSpoken("Buy ", " milk "))
        assertEquals("Buy milk", appendSpoken("Buy", "milk"))
        assertEquals("milk", appendSpoken("  ", "milk"))
        assertEquals("Buy", appendSpoken("Buy", " "))
    }

    @Test fun `shared text becomes a title and a text`() {
        assertEquals(Capture("Title", "https://x.test"), capture("Title", "https://x.test"))
        assertEquals(Capture("One", "two\nthree"), capture(null, "One\ntwo\nthree"))
        assertEquals(Capture("Only"), capture("", "Only"))
        assertEquals(Capture(), capture(null, null))
        val long = capture(null, "x".repeat(300))
        assertEquals(200, long.text.length)
        assertEquals("x".repeat(300), long.body)
    }

    @Test fun `a snippet is plain and short`() {
        assertEquals("Look at this now", snippet("**Look** at [this](https://x.test)\n\nnow"))
        assertEquals(140, snippet("a".repeat(500)).length)
        assertEquals(listOf("x.test" to "https://www.x.test/a"), sources("[a](https://www.x.test/a) https://x.test/b"))
    }

    @Test fun `checklists in markdown know what's ticked`() {
        val items = parseMarkdown("- [x] a\n- [ ] b\n- c").firstChild.children()
        assertEquals(listOf(true, false, null), items.map(::ticked))
    }

    // ── Live updates and the agent's trail ──

    @Test fun `the stream's lines become messages`() {
        assertNull(liveMessage(": ping"))
        assertNull(liveMessage(""))
        assertEquals("t1", liveMessage("""data: {"kind":"event","task":"t1","actor":"m","new":1}""")?.task)
        assertEquals("event", liveMessage("data: not json")?.kind)
    }

    @Test fun `each message refreshes only what it touches`() {
        val presence = LiveMsg("presence", task = "t1")
        assertTrue(presence.touches("task:t1"))
        assertFalse(presence.touches("task:t2"))
        assertFalse(presence.touches("mine"))
        assertFalse(LiveMsg("progress", task = "t1").touches("task:t1"))
        assertTrue(LiveMsg().touches("mine"))
        assertTrue(LiveMsg("sidebar").touches("projects"))
    }

    @Test fun `a trail follows one turn and empties when it ends`() {
        val step = ActivityStep(text = "Looked")
        val one = Trail().advance(LiveMsg("progress", turn = "a", step = step)).advance(LiveMsg("progress", turn = "a", step = step))
        assertEquals(2, one.steps.size)
        assertEquals(1, one.advance(LiveMsg("progress", turn = "b", step = step)).steps.size)
        assertEquals(one, one.advance(LiveMsg("progress", turn = "b", done = true)))
        assertFalse(one.advance(LiveMsg("progress", turn = "a", done = true)).working)
        assertEquals(60, (1..80).fold(Trail()) { t, _ -> t.advance(LiveMsg("progress", turn = "a", step = step)) }.steps.size)
    }

    @Test fun `a trail's headline says what mattered`() {
        assertEquals(TrailSummary("Looked up Web", "1 step", 1), summary(listOf(ActivityStep("thought"), ActivityStep("lookup", source = "Web", error = "no"))))
        assertEquals("Needs your input", summary(listOf(ActivityStep(tool = "ask_person"), ActivityStep("write"))).headline)
        assertEquals("reasoning", summary(emptyList()).label)
    }

    // ── History and notifications ──

    @Test fun `history says what changed and what can be taken back`() {
        val e = Event(1, kind = "updated", data = obj("due" to "2026-10-04", "from_due" to "", "assignee_id" to "m2", "from_assignee_id" to "m1", "assignee" to "Bo"))
        assertEquals("assignee Ana → Bo, due none → 2026-10-04", eventDetail(e, mapOf("m1" to "Ana")))
        assertTrue(revertable(e))
        assertFalse(revertable(Event(2, kind = "updated", data = obj("body" to true))))
        assertFalse(revertable(Event(3, kind = "commented")))
        assertEquals("unticked a todo on", verb(Event(4, kind = "todo_updated", data = obj("done" to false))))
    }

    @Test fun `unread updates about a task fold, requests don't`() {
        fun n(id: Long, kind: String, task: String, who: String, read: Boolean = false) = Notification(id, kind, task, actor = Member(who, who), read = read)
        val rows = fold(listOf(n(5, "agent_done", "a", "Ana"), n(4, "mention", "a", "Bo"), n(3, "agent_done", "a", "Bo"), n(2, "agent_done", "b", "Bo"), n(1, "agent_done", "a", "Cy", read = true)))
        assertEquals(listOf(5L, 4L, 2L, 1L), rows.map { it.top.id })
        assertEquals("Ana and Bo finished", rows[0].who)
        assertTrue(fold(emptyList()).isEmpty())
    }

    @Test fun `notifications open what they're about, and kinds from a newer server still read`() {
        val note = Notification(1, "followed", note_id = "n1", task_title = "Tone", actor = Member("a", "Ana"))
        assertEquals(Screen.NotePage("n1"), note.screen)
        assertEquals(Screen.Task("t1"), Notification(2, "mention", task_id = "t1").screen)
        assertNull(Notification(3, "approval").screen)
        assertEquals("Ana changed", fold(listOf(note)).single().who)
        assertEquals("Someone updated", fold(listOf(Notification(4, "brand_new", task_id = "t1"))).single().who)
        // Two notes both have an empty task: they aren't about the same thing.
        assertEquals(2, fold(listOf(note, note.copy(id = 5, note_id = "n2"))).size)
        val c = json.parseToJsonElement("""{"id":"c1","body":"Why?","passage":{"text":"by April","before":"Be in 40 shops"}}""").to<Comment>()
        assertEquals("by April", c.passage?.text)
    }
}

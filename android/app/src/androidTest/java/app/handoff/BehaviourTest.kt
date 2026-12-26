package app.handoff

import android.content.Intent
import java.time.LocalDate
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Test

/** Does things in the app, then asks the server what came of it. */
class BehaviourTest : AppTest() {
    @Test fun editsATaskAndUndoes() {
        val t = make("Order boxes", "assignee" to "me")
        start("maya")
        openTask(t.id)
        type("Title", "Order fifty boxes")
        type("Add a todo", "Measure one")
        tap("Add todo")
        waitFor("the todo on the server") { task(t.id).task.todos.any { it.text == "Measure one" } }
        waitFor("the title on the server") { task(t.id).task.title == "Order fifty boxes" }
        ui.waitForIdle()
        tap("Measure one", whole = true)
        waitFor("the todo ticked") { task(t.id).task.todos.single().done }
        tap("Due: no date")
        tap("Tomorrow")
        waitFor("a due date") { task(t.id).task.due == LocalDate.now().plusDays(1).toString() }
        tap("Undo")
        waitFor("no due date again") { task(t.id).task.due.isNullOrEmpty() }
        tap("More actions")
        tap("Priority…")
        tap("Urgent")
        waitFor("the priority") { task(t.id).task.priority == 0 }
        tap("Mark Order fifty boxes done")
        waitFor("it done") { task(t.id).task.status == "done" }
        tap("Undo")
        waitFor("it open again") { task(t.id).task.status == "open" }
        tap("Remove “Measure one”")
        waitFor("the todo gone") { task(t.id).task.todos.isEmpty() }
    }

    @Test fun writesTheText() {
        val t = make("Plan the stand", "assignee" to "me", "body" to "First idea")
        start("maya")
        openTask(t.id)
        tap("First idea")
        type("Add details…", "**Bring** the blue cloth")
        tap("Save")
        waitFor("the text on the server") { task(t.id).task.body == "**Bring** the blue cloth" }
        see("Bring the blue cloth")
    }

    @Test fun setsProperties() {
        val project = server.tool("list_projects").list<Project>("projects").first { it.name == "Spring launch" }
        val t = make("Print the menu", "assignee" to "me", "project" to project.id)
        start("maya")
        openTask(t.id)
        tap("Stage", whole = false)
        tap("Shipped")
        waitFor("the stage") { propText("select", task(t.id).task.props["Stage"]) == "Shipped" }
        tap("Budget", whole = false)
        type("Budget", "300")
        tap("Save")
        waitFor("the budget") { propText("number", task(t.id).task.props["Budget"]) == "300" }
    }

    @Test fun talksInTheChat() {
        val t = make("Choose a colour", "assignee" to "me")
        start("maya")
        openTask(t.id)
        tap("Open chat", whole = false)
        type("Message…", "Ask @Bo")
        tap("Bo Lindqvist")
        tap("Send")
        waitFor("the mention on the server") { task(t.id).comments.singleOrNull()?.body?.trim() == "Ask @Bo Lindqvist" }
        see("just now")
        tap("Message actions")
        tap("Reply")
        type("Message…", "Blue then")
        tap("Send")
        waitFor("the reply") { task(t.id).comments.let { it.size == 2 && it[1].reply_to?.id == it[0].id } }
        see("Blue then")
        tap("Add reaction")
        tap("React 🎉")
        waitFor("the reaction") { task(t.id).comments[0].reactions.any { it.emoji == "🎉" && it.mine } }
        tap("Message actions")
        tap("Edit")
        type("Message", "Ask them all")
        tap("Save")
        waitFor("the edit") { task(t.id).comments[0].let { it.body == "Ask them all" && it.edited_at != null } }
        tap("Message actions")
        tap("Delete…")
        tap("Delete")
        waitFor("the message gone") { task(t.id).comments.none { it.body == "Ask them all" } }
    }

    @Test fun answersTheAgentWithATap() {
        val t = make("Compare bags", "assignee" to "me")
        server.tool("comment", "id" to t.id, "body" to "@Acme Agent find a bag supplier")
        waitFor("the agent's question", 40) { task(t.id).task.waiting_on != null }
        start("maya")
        openTask(t.id)
        tap("Your input is needed", whole = false)
        tap("Greenleaf")
        waitFor("the answer on the server") { task(t.id).comments.any { it.body == "Greenleaf" && it.author?.isAgent == false } }
        waitFor("the agent's reply", 40) { task(t.id).comments.last().author?.isAgent == true }
        see("I'll keep an eye on it")
    }

    @Test fun showsOthersChangesWithoutAsking() {
        val t = make(fresh("Quiet title"), "assignee" to "me")
        val louder = fresh("Louder title")
        start("maya")
        see(t.title)
        server.tool("update_task", "id" to t.id, "title" to louder)
        see(louder)
    }

    @Test fun worksOffline() {
        val kept = make("Kept for later", "assignee" to "me")
        val title = fresh("Written on the train")
        start("maya")
        see(kept.title)
        online(false)
        see("Offline")
        tap("New task")
        type("Send contract tomorrow @Marta #Sales !1", "$title tomorrow")
        tap("Add task")
        see("Waiting to be sent")
        start(null) // opened again, still offline
        see(kept.title)
        see("Waiting to be sent")
        online(true)
        waitFor("the task on the server", 40) { find(title) != null }
        gone("Waiting to be sent")
        assertEquals(1, server.tool("search_tasks", "query" to title).list<TaskItem>("tasks").count { it.title == title })
    }

    @Test fun takesWhatAnotherAppShares() {
        val title = fresh("Shared page")
        start("maya")
        see("My tasks")
        open(Intent(Intent.ACTION_SEND).setType("text/plain").putExtra(Intent.EXTRA_SUBJECT, title).putExtra(Intent.EXTRA_TEXT, "https://example.com/page"))
        see(title)
        tap("Add task")
        waitFor("the shared task") { find(title) != null }
        assertEquals("https://example.com/page", task(find(title)!!.id).task.body)
        open(addIntent(context))
        see("New task")
    }

    @Test fun editsANote() {
        val project = server.tool("list_projects").list<Project>("projects").first { it.name == "Spring launch" }
        val title = fresh("Tone")
        val note = server.tool("create_note", "project" to project.id, "title" to title, "body" to "Plain words").let { it["note"].asObject().to<Note>() }
        start("maya")
        tap("Search")
        type("Tasks, notes, people and projects", title)
        see("Notes", whole = true)
        tap(title, last = true)
        tap("Plain words")
        type("Write the note…", "Plain words, short lines")
        tap("Save")
        waitFor("the note on the server") { server.tool("get_note", "id" to note.id).to<NoteDetail>().note.body == "Plain words, short lines" }
    }

    @Test fun runsAndPausesAutomations() {
        val t = make("Count the stock", "assignee" to "Acme Agent", "repeat" to "weekly", "due" to LocalDate.now().plusDays(1).toString())
        start("maya")
        tap("More")
        tap("Automations")
        see("Count the stock")
        // It's the next one due, so it comes first.
        tap("Pause")
        waitFor("it paused") { task(t.id).task.paused }
        tap("Undo")
        waitFor("it on again") { !task(t.id).task.paused }
        tap("Run now")
        waitFor("a run", 40) { server.tool("list_automation_runs", "id" to t.id).list<Run>("runs").isNotEmpty() }
    }

    @Test fun asksTheAssistant() {
        start("maya")
        tap("Assistant")
        tap("What's overdue?", whole = false)
        see("Start with the invoices")
        see("1 step")
    }

    @Test fun showsAGuestOnlyWhatIsShared() {
        start("guest")
        see("Send the launch note")
        absent("New task")
        absent("Pay the print shop's invoices")
        tap("Send the launch note", whole = false)
        see("Draft the note")
        absent("More actions")
        absent("Add a todo")
        tap("Open chat", whole = false)
        type("Message…", "Thank you for sharing")
        tap("Send")
        waitFor("the guest's message") { task(arg("note_task")).comments.any { it.body == "Thank you for sharing" && it.author?.guest == true } }
        absent("Attach files")
        task(arg("note_task")).comments.filter { it.author?.guest == true }.forEach { server.tool("delete_comment", "comment" to it.id) }
    }

    @Test fun signsInAndOut() {
        signOut()
        start(null)
        tap("Use a different workspace")
        type("acme.handoff.app", arg("host"))
        tap("Continue")
        type("you@work.com", "maya@acme.test")
        tap("Email me a sign-in link")
        see("My tasks")
        assertTrue(store.signedIn)
        val session = store.api!!.cookie
        tap("More")
        tap("Sign out")
        tap("Sign out", last = true)
        see("Sign in to")
        assertFalse(store.signedIn)
        waitFor("the session ended") { Api(arg("host"), session).me().member == null }
        assertNotNull(server.me().member)
    }
}

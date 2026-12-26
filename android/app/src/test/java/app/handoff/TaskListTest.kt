package app.handoff

import java.time.DayOfWeek
import java.time.LocalDate
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class TaskListTest {
    private val now = LocalDate.of(2026, 10, 14) // a Wednesday
    private val ana = Member("m1", "Ana")
    private val stage = Property("p1", "Stage", "select", listOf("Lead", "Won"))
    private val owner = Property("p2", "Owner", "person")
    private val ctx = Ctx(listOf(stage, owner), listOf(ana), now, DayOfWeek.MONDAY)

    private fun task(id: String, due: String? = null, status: String = "open", priority: Int = 2, stage: String? = null, title: String = id) =
        TaskItem(id, title, status = status, priority = priority, due = due, props = stage?.let { mapOf("Stage" to JsonPrimitive(it)) }.orEmpty())

    private fun ids(l: List<TaskItem>) = l.map { it.id }

    @Test fun `due filters cover their days`() {
        val all = listOf(task("late", "2026-10-13"), task("today", "2026-10-14"), task("tomorrow", "2026-10-15"), task("sunday", "2026-10-18"), task("monday", "2026-10-19"), task("none"))
        fun due(vararg d: String) = ids(filterTasks(all, Filter(due = d.toList()), ctx))
        assertEquals(listOf("late"), due("overdue"))
        assertEquals(listOf("late", "today"), due("today"))
        assertEquals(listOf("tomorrow"), due("tomorrow"))
        assertEquals(listOf("late", "today", "tomorrow", "sunday"), due("this_week"))
        assertEquals(listOf("monday"), due("next_week"))
        assertEquals(listOf("tomorrow", "none"), due("tomorrow", "none"))
    }

    @Test fun `groups of filters all have to match, and closed tasks pass the status one`() {
        val all = listOf(task("a", priority = 0, stage = "Lead"), task("b", priority = 0), task("c", stage = "Lead"), task("d", status = "done", priority = 0, stage = "Lead"))
        assertEquals(listOf("a", "d"), ids(filterTasks(all, Filter(status = listOf("open"), priority = listOf(0), props = mapOf("p1" to listOf("Lead"))), ctx)))
        assertEquals(listOf("b"), ids(filterTasks(all, Filter(props = mapOf("p1" to listOf(""))), ctx)))
        // A pick for a property that's gone filters nothing.
        assertEquals(4, filterTasks(all, Filter(props = mapOf("gone" to listOf("x"))), ctx).size)
    }

    @Test fun `a query matches words of the title in any order`() {
        val all = listOf(task("a", title = "Send the contract"), task("b", title = "Contract review"))
        assertEquals(listOf("a"), ids(filterTasks(all, Filter(), ctx, " contract SEND ")))
    }

    @Test fun `sorting keeps ties in order and puts no date last`() {
        val all = listOf(task("none"), task("b", "2026-10-15"), task("a", "2026-10-15"), task("first", "2026-10-01"))
        assertEquals(listOf("first", "b", "a", "none"), ids(sortTasks(all, "due")))
        assertEquals(listOf("none", "b", "a", "first"), ids(sortTasks(all, "manual")))
    }

    @Test fun `by due date there are four groups, and two take a task`() {
        val g = groupTasks(listOf(task("late", "2026-10-13"), task("now", "2026-10-14"), task("none")), "due", ctx)
        assertEquals(listOf("overdue" to listOf("late"), "today" to listOf("now"), "upcoming" to emptyList(), "none" to listOf("none")), g.map { it.key to ids(it.tasks) })
        assertNull(g[0].set)
        assertEquals("2026-10-14", g[1].set?.str("due"))
        assertEquals("", g[3].set?.str("due"))
    }

    @Test fun `a select property groups by its options, empty ones too`() {
        val g = groupTasks(listOf(task("a", stage = "Won"), task("b")), "p1", ctx)
        assertEquals(listOf("No Stage" to listOf("b"), "Lead" to emptyList(), "Won" to listOf("a")), g.map { it.title to ids(it.tasks) })
        assertEquals(obj("props" to mapOf("Stage" to "Won")), g[2].set)
        assertEquals(JsonNull, g[0].set?.get("props").asObject()["Stage"])
    }

    @Test fun `someone who left keeps a group while a task names them`() {
        val gone = Member("m9", "Gone")
        val g = groupTasks(listOf(task("a").copy(assignee = gone)), "assignee", ctx)
        assertEquals(listOf("Unassigned", "Ana", "Gone"), g.map { it.title })
    }

    @Test fun `weeks start on the reader's first day`() {
        val t = listOf(task("sun", "2026-10-18"), task("mon", "2026-10-19"))
        assertEquals(listOf("", "2026-10-12", "2026-10-19"), groupTasks(t, "due:week", ctx).map { it.key })
        assertEquals(listOf("", "2026-10-18"), groupTasks(t, "due:week", ctx.copy(weekStart = DayOfWeek.SUNDAY)).map { it.key })
    }

    @Test fun `claimed work counts as being worked on, and a deleted property groups by status`() {
        val g = groupTasks(listOf(task("a").copy(claimed_by = ana), task("b", status = "cancelled")), "gone", ctx)
        assertEquals(listOf("open" to emptyList(), "in_progress" to listOf("a"), "done" to listOf("b")), g.map { it.key to ids(it.tasks) })
    }

    @Test fun `people's column order comes first, new columns last`() {
        val g = orderGroups(groupTasks(emptyList(), "p1", ctx), listOf("Won"))
        assertEquals(listOf("Won", "", "Lead"), g.map { it.key })
    }

    @Test fun `a saved view reads back as it was, and junk is dropped`() {
        val p = ListPrefs("board", "p1", "due", Filter(listOf("open"), listOf(0), listOf("today"), mapOf("p1" to listOf("Lead"))), listOf("due"), listOf("Won"), true)
        assertEquals(p, readPrefs(json.parseToJsonElement(p.toJson().toString())))
        assertEquals(ListPrefs(), readPrefs(null))
        assertEquals(ListPrefs(), readPrefs(json.parseToJsonElement("""{"layout":"sky","sort":3,"filter":{"status":["x"],"priority":[9,"1"],"due":"today"},"columns":[1]}""")))
    }

    @Test fun `undoing a change sends back what was there`() {
        val t = task("a", "2026-10-13", stage = "Lead").copy(body = "Old", props = mapOf("Stage" to JsonPrimitive("Lead"), "Owner" to obj("id" to "m1", "name" to "Ana")))
        assertEquals(obj("due" to "2026-10-13"), inversePatch(t, obj("due" to "")))
        assertEquals(obj("assignee" to ""), inversePatch(t, obj("assignee" to "m1")))
        assertEquals(obj("body" to "Old", "body_mode" to "replace", "confirm" to true), inversePatch(t, obj("body" to "New", "body_mode" to "replace", "confirm" to true)))
        assertEquals(obj("props" to mapOf("Owner" to "m1", "Cost" to null)), inversePatch(t, obj("props" to mapOf("Owner" to null, "Cost" to 3))))
    }

    @Test fun `property values read as people say them`() {
        assertEquals("1,200.5", propText("number", JsonPrimitive(1200.5)))
        assertEquals("Oct 4, 2026", propText("date", JsonPrimitive("2026-10-04")))
        assertEquals("Ana", propText("person", obj("id" to "m1", "name" to "Ana")))
        assertEquals("", propText("text", null))
        assertTrue(propText("multi_select", obj("x" to listOf("a", "b"))["x"]) == "a, b")
    }

    @Test fun `a weekday series never starts on a weekend`() {
        assertEquals("2026-10-19", firstRun("weekdays", "2026-10-17"))
        assertEquals("2026-10-17", firstRun("weekly", "2026-10-17"))
        assertEquals("Every month on the 22nd", scheduleLabel("monthly", "2026-10-22"))
        assertEquals("Every month on the 11th", scheduleLabel("monthly", "2026-10-11"))
        assertEquals("Every week", scheduleLabel("weekly", null))
    }
}

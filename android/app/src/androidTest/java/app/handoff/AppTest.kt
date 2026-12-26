package app.handoff

import android.accessibilityservice.AccessibilityService
import android.content.Intent
import android.graphics.Bitmap
import android.os.ParcelFileDescriptor
import androidx.compose.ui.test.isDisplayed
import androidx.compose.ui.test.ComposeTimeoutException
import androidx.compose.ui.test.hasClickAction
import androidx.compose.ui.test.hasContentDescription
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.v2.createEmptyComposeRule
import androidx.compose.ui.test.isEnabled
import androidx.compose.ui.test.isToggleable
import androidx.compose.ui.test.onFirst
import androidx.compose.ui.test.onLast
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.performTextReplacement
import androidx.test.platform.app.InstrumentationRegistry
import java.io.File
import org.junit.After
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule

/**
 * A test against a real server with the workspace of android/ci/demo.py. Its sign-ins come as
 * instrumentation arguments: host, session (an admin's), note_task, question_task.
 */
abstract class AppTest {
    private companion object {
        // Shared by the run: the server only sends so many sign-in links a minute.
        val sessions = mutableMapOf<String, Api>()

        // What the demo workspace starts with. Everything else is a test's, and goes after it.
        var seeded: Set<String>? = null
    }

    @get:Rule val ui = createEmptyComposeRule()

    private val instrumentation = InstrumentationRegistry.getInstrumentation()
    val context get() = instrumentation.targetContext!!
    val store get() = context.store

    fun arg(name: String) = requireNotNull(InstrumentationRegistry.getArguments().getString(name)) { "run with -e $name (see android/README.md)" }

    /** The same workspace, asked directly: what the server has, whatever the app shows. */
    val server by lazy { Api(arg("host"), arg("session")) }

    fun task(id: String): TaskDetail = server.tool("get_task", "id" to id).to()

    /** A title no other test or earlier run has used. */
    fun fresh(name: String) = name + " " + (1..6).map { ('a'..'z').random() }.joinToString("")
    fun find(title: String): TaskItem? = server.tool("search_tasks", "query" to title, "include_done" to true).list<TaskItem>("tasks").find { it.title == title }
    fun make(title: String, vararg fields: Pair<String, Any?>): TaskItem = server.tool("create_tasks", "tasks" to listOf(obj("title" to title, *fields))).list<TaskItem>("tasks").first()

    @Before fun clean() {
        shell("pm grant ${context.packageName} android.permission.POST_NOTIFICATIONS")
        if (sessions.isEmpty()) signOut() // whatever an earlier run left
        if (seeded == null) seeded = everything().keys
    }

    /** Every task and note, with the tool that removes it. */
    private fun everything(): Map<String, String> =
        server.allTasks("include_done" to true).list<TaskItem>("tasks").associate { it.id to "trash_task" } +
            server.tool("list_notes", "limit" to 200).list<Note>("notes").associate { it.id to "trash_note" }

    @After fun leaveAsFound() {
        online(true)
        val keep = seeded ?: return // the test never got as far as knowing what isn't its own
        waitFor("the server again", 30) { server.me().member != null }
        (everything() - keep).forEach { (id, trash) -> server.tool(trash, "id" to id) }
    }

    private fun signIn(who: String): Api {
        val api = Api(arg("host"), null)
        api.cookie = api.verifyToken(linkToken(api.login("$who@${if (who == "guest") "partner" else "acme"}.test")!!)!!)
        return api
    }

    /** Signing out in the app ends that session on the server too. */
    fun signOut() {
        sessions.values.removeAll { it.cookie == store.api?.cookie }
        instrumentation.runOnMainSync { store.signOut() }
    }

    fun shell(command: String): String =
        ParcelFileDescriptor.AutoCloseInputStream(instrumentation.uiAutomation.executeShellCommand(command)).bufferedReader().use { it.readText() }

    fun online(on: Boolean) {
        val to = if (on) "enable" else "disable"
        shell("svc wifi $to")
        shell("svc data $to")
    }

    fun start(who: String?, theme: String = "light", intent: Intent = Intent()) {
        val me = who?.let { w -> sessions.getOrPut(w) { signIn(w) } }?.let { it to it.me() }
        instrumentation.runOnMainSync {
            store.chooseTheme(theme)
            if (me != null) store.signIn(me.first, me.second)
        }
        context.startActivity(intent.setClass(context, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TASK))
    }

    fun open(i: Intent) = context.startActivity(i.setClass(context, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP))
    fun openTask(id: String) = open(Intent("open:$id").putExtra(EXTRA_TASK, id))

    // Texts and names both count: an icon has only the latter.
    private fun named(text: String, whole: Boolean) = hasText(text, substring = !whole) or hasContentDescription(text, substring = !whole)

    fun waitFor(what: String, seconds: Long = 15, check: () -> Boolean) = try {
        ui.waitUntil(what, seconds * 1000) {
            try {
                check()
            } catch (_: java.io.IOException) {
                false // the emulator's network takes a moment to come back
            }
        }
    } catch (e: ComposeTimeoutException) {
        shot("failed-${javaClass.simpleName}-${System.currentTimeMillis()}")
        throw e
    }

    fun see(text: String, whole: Boolean = false) = waitFor("“$text” on screen") { ui.onAllNodes(named(text, whole)).fetchSemanticsNodes().isNotEmpty() }
    fun gone(text: String, whole: Boolean = false) = waitFor("no “$text” on screen") { ui.onAllNodes(named(text, whole)).fetchSemanticsNodes().isEmpty() }

    /** last picks the topmost of several, such as a dialog's button over the page's. */
    fun tap(text: String, whole: Boolean = true, last: Boolean = false) {
        see(text, whole)
        val nodes = ui.onAllNodes(named(text, whole) and (hasClickAction() or isToggleable()) and isEnabled())
        waitFor("“$text” to tap") { nodes.fetchSemanticsNodes().isNotEmpty() }
        val node = if (last) nodes.onLast() else nodes.onFirst()
        // Only what's in a scrolling page can be scrolled to; anything else is on screen already.
        if (!node.isDisplayed()) try {
            node.performScrollTo()
        } catch (_: AssertionError) {
            // nothing here scrolls
        }
        node.performClick()
    }

    fun absent(text: String) = assertTrue("“$text” is on screen", ui.onAllNodes(named(text, true)).fetchSemanticsNodes().isEmpty())

    fun type(field: String, text: String) {
        see(field)
        ui.onAllNodes(hasSetTextAction() and hasContentDescription(field)).onFirst().performTextReplacement(text)
    }

    fun back() {
        ui.waitForIdle()
        instrumentation.uiAutomation.performGlobalAction(AccessibilityService.GLOBAL_ACTION_BACK)
        ui.waitForIdle()
    }

    fun shot(name: String) {
        ui.waitForIdle()
        Thread.sleep(700) // pictures and sheets settle
        val dir = File(InstrumentationRegistry.getArguments().getString("additionalTestOutputDir") ?: context.getExternalFilesDir("screens")!!.path).apply { mkdirs() }
        val image = instrumentation.uiAutomation.takeScreenshot()
        File(dir, "$name.png").outputStream().use { image.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }
}

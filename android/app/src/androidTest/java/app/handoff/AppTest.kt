package app.handoff

import android.content.Intent
import android.graphics.Bitmap
import android.graphics.Point
import android.net.ConnectivityManager
import android.os.SystemClock
import androidx.test.platform.app.InstrumentationRegistry
import androidx.test.uiautomator.By
import androidx.test.uiautomator.StaleObjectException
import androidx.test.uiautomator.UiDevice
import androidx.test.uiautomator.UiObject2
import java.io.File
import java.io.IOException
import java.util.regex.Pattern
import org.junit.After
import org.junit.Assume.assumeTrue
import org.junit.Before

/**
 * A test against a real server with the workspace of android/ci/demo.py. Its sign-ins come as
 * instrumentation arguments: host, session (an admin's), note_task, question_task.
 *
 * It uses the app from outside, as a screen reader would, so everything it touches has a name and the
 * app runs on its own clock.
 */
abstract class AppTest {
    private companion object {
        // Shared by the run: the server only sends so many sign-in links a minute.
        val sessions = mutableMapOf<String, Api>()

        // What the demo workspace starts with. Everything else is a test's, and goes after it.
        var seeded: Set<String>? = null
    }

    private val instrumentation = InstrumentationRegistry.getInstrumentation()
    private val device = UiDevice.getInstance(instrumentation)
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
        network(true)
        val keep = seeded ?: return // the test never got as far as knowing what isn't its own
        waitFor("the server again", 30) { server.me().member != null }
        (everything() - keep).forEach { (id, trash) -> server.tool(trash, "id" to id) }
    }

    /** Signs in afresh: a session signed out in the app has ended on the server. */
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

    fun shell(command: String): String = device.executeShellCommand(command)

    private fun network(on: Boolean) {
        val to = if (on) "enable" else "disable"
        shell("svc wifi $to")
        shell("svc data $to")
    }

    fun online(on: Boolean) {
        network(on)
        if (on) return
        val manager = context.getSystemService(ConnectivityManager::class.java)
        val until = SystemClock.uptimeMillis() + 5000
        while (manager.activeNetwork != null && SystemClock.uptimeMillis() < until) SystemClock.sleep(100)
        assumeTrue("this emulator can't be taken offline (Android 8's ignores being asked)", manager.activeNetwork == null)
    }

    fun start(who: String?, theme: String = "light") {
        val me = who?.let { w -> sessions.getOrPut(w) { signIn(w) } }?.let { it to it.me() }
        instrumentation.runOnMainSync {
            store.chooseTheme(theme)
            if (me != null) store.signIn(me.first, me.second)
        }
        context.startActivity(Intent(context, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TASK))
    }

    fun open(i: Intent) = context.startActivity(i.setClass(context, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP))
    fun openTask(id: String) = open(Intent("open:$id").putExtra(EXTRA_TASK, id))

    /** What's on screen with this text or name, in reading order. An icon has only a name. */
    private fun nodes(text: String, whole: Boolean): List<UiObject2> {
        val p = Pattern.compile((if (whole) "" else ".*") + Pattern.quote(text) + (if (whole) "" else ".*"), Pattern.DOTALL)
        val app = By.pkg(context.packageName)
        return (device.findObjects(app.text(p)) + device.findObjects(By.pkg(context.packageName).desc(p)))
    }

    fun waitFor(what: String, seconds: Long = 15, check: () -> Boolean) {
        val until = SystemClock.uptimeMillis() + seconds * 1000
        while (true) {
            val ok = try {
                check()
            } catch (_: IOException) {
                false // the emulator's network takes a moment to come back
            } catch (_: StaleObjectException) {
                false // it changed while being read
            }
            if (ok) return
            if (SystemClock.uptimeMillis() > until) {
                shot("failed-${javaClass.simpleName}-${System.currentTimeMillis()}")
                throw AssertionError("after $seconds seconds, still not: $what")
            }
            SystemClock.sleep(100)
        }
    }

    fun see(text: String, whole: Boolean = false) = waitFor("“$text” on screen") { nodes(text, whole).isNotEmpty() }
    fun gone(text: String, whole: Boolean = false) = waitFor("no “$text” on screen") { nodes(text, whole).isEmpty() }
    fun absent(text: String) = check(nodes(text, true).isEmpty()) { "“$text” is on screen" }

    private fun usable(o: UiObject2) = generateSequence(o) { it.parent }.firstOrNull { it.isClickable || it.isCheckable }?.isEnabled == true

    /** last picks the lowest of several, such as a dialog's button below the page's. */
    fun tap(text: String, whole: Boolean = true, last: Boolean = false) = act(text, whole, last) { device.click(it.x, it.y) }

    fun hold(text: String) = act(text, whole = true, last = false) { device.swipe(it.x, it.y, it.x, it.y, 150) }

    private fun act(text: String, whole: Boolean, last: Boolean, how: (Point) -> Unit) {
        var tries = 0
        var before: Point? = null
        waitFor("“$text” to tap") {
            val found = nodes(text, whole).filter(::usable)
            val o = if (last) found.maxByOrNull { it.visibleCenter.y } else found.firstOrNull()
            if (o == null) {
                before = null
                // It may be further down the page.
                if (++tries % 15 == 0) device.swipe(device.displayWidth / 2, device.displayHeight * 6 / 10, device.displayWidth / 2, device.displayHeight * 3 / 10, 20)
                return@waitFor false
            }
            // Only once it holds still: a sheet slides in, a list settles.
            val at = o.visibleCenter
            if (at != before) {
                before = at
                return@waitFor false
            }
            how(at)
            true
        }
    }

    fun type(field: String, text: String) = waitFor("“$field” to type in") {
        // A field's name is on a node inside it.
        val o = device.findObjects(By.pkg(context.packageName).desc(field)).firstNotNullOfOrNull { n -> n.parent?.takeIf { it.className == "android.widget.EditText" } } ?: return@waitFor false
        if (!o.isFocused) o.click()
        o.text = text
        o.text == text
    }

    fun back() {
        device.waitForIdle()
        device.pressBack()
        device.waitForIdle()
    }

    /** Once in a while a sheet that changes size while it closes stays open; a person presses again. */
    fun closeSheet(shows: String) = waitFor("the sheet with “$shows” closed") {
        back()
        SystemClock.sleep(800)
        nodes(shows, false).isEmpty()
    }

    fun shot(name: String) {
        SystemClock.sleep(900) // pictures and sheets settle
        val dir = File(InstrumentationRegistry.getArguments().getString("additionalTestOutputDir") ?: context.getExternalFilesDir("screens")!!.path).apply { mkdirs() }
        val image = instrumentation.uiAutomation.takeScreenshot()
        File(dir, "$name.png").outputStream().use { image.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }
}

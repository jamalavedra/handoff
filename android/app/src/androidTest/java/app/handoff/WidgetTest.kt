package app.handoff

import android.appwidget.AppWidgetHost
import android.appwidget.AppWidgetManager
import android.content.ComponentName
import android.view.View
import android.view.ViewGroup
import android.widget.TextView
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.Test

/** The Today widget as a home screen would show it. */
class WidgetTest : AppTest() {
    @Test fun showsWhatIsDueToday() {
        val t = make(fresh("Due now"), "assignee" to "me", "due" to java.time.LocalDate.now().toString())
        start("maya")
        see(t.title)
        val main = InstrumentationRegistry.getInstrumentation()
        shell("appwidget grantbind --package ${context.packageName} --user 0")
        val host = AppWidgetHost(context, 7)
        val id = host.allocateAppWidgetId()
        val manager = AppWidgetManager.getInstance(context)
        try {
            check(manager.bindAppWidgetIdIfAllowed(id, ComponentName(context, TodayWidgetReceiver::class.java))) { "the widget couldn't be placed" }
            lateinit var view: ViewGroup
            main.runOnMainSync {
                host.startListening()
                view = host.createView(context, id, manager.getAppWidgetInfo(id))
                view.measure(View.MeasureSpec.makeMeasureSpec(900, View.MeasureSpec.EXACTLY), View.MeasureSpec.makeMeasureSpec(900, View.MeasureSpec.EXACTLY))
            }
            updateWidgets(context)
            waitFor("the widget's title with its count", 20) { texts(view).any { it.startsWith("Today · ") } }
            signOut()
            waitFor("nothing left of the account", 20) { texts(view).any { it == "Open Handoff to sign in." } }
        } finally {
            main.runOnMainSync { host.stopListening() }
            host.deleteAppWidgetId(id)
        }
    }

    private fun texts(v: View): List<String> = when (v) {
        is TextView -> listOf(v.text.toString())
        is ViewGroup -> (0 until v.childCount).flatMap { texts(v.getChildAt(it)) }
        else -> emptyList()
    }
}

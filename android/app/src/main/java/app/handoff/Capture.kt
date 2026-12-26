package app.handoff

import android.annotation.SuppressLint
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.os.Build
import android.service.quicksettings.TileService
import androidx.compose.runtime.Composable
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.glance.ColorFilter
import androidx.glance.GlanceId
import androidx.glance.GlanceModifier
import androidx.glance.Image
import androidx.glance.ImageProvider
import androidx.glance.action.clickable
import androidx.glance.appwidget.GlanceAppWidget
import androidx.glance.appwidget.GlanceAppWidgetReceiver
import androidx.glance.appwidget.action.actionStartActivity
import androidx.glance.appwidget.cornerRadius
import androidx.glance.appwidget.lazy.LazyColumn
import androidx.glance.appwidget.lazy.items
import androidx.glance.appwidget.provideContent
import androidx.glance.appwidget.updateAll
import androidx.glance.background
import androidx.glance.color.ColorProvider
import androidx.glance.layout.Alignment
import androidx.glance.layout.Column
import androidx.glance.layout.Row
import androidx.glance.layout.fillMaxSize
import androidx.glance.layout.fillMaxWidth
import androidx.glance.layout.padding
import androidx.glance.layout.size
import androidx.glance.semantics.contentDescription
import androidx.glance.semantics.semantics
import androidx.glance.text.FontWeight
import androidx.glance.text.Text
import androidx.glance.text.TextStyle
import androidx.work.Constraints
import androidx.work.CoroutineWorker
import androidx.work.ExistingWorkPolicy
import androidx.work.NetworkType
import androidx.work.OneTimeWorkRequestBuilder
import androidx.work.WorkManager
import androidx.work.WorkerParameters
import java.io.IOException
import java.time.LocalDate
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

// What works without opening the app: sending waiting tasks, the Today widget, and the add-a-task tile.

/** Sends tasks added offline once there's a connection, even if the app isn't opened again. */
class SendWorker(context: Context, params: WorkerParameters) : CoroutineWorker(context, params) {
    override suspend fun doWork(): Result {
        val store = applicationContext.store
        store.flush()
        return if (store.waiting.any { it.error == null }) Result.retry() else Result.success()
    }

    companion object {
        fun schedule(context: Context) {
            val work = OneTimeWorkRequestBuilder<SendWorker>().setConstraints(Constraints.Builder().setRequiredNetworkType(NetworkType.CONNECTED).build()).build()
            WorkManager.getInstance(context).enqueueUniqueWork("send", ExistingWorkPolicy.REPLACE, work)
        }
    }
}

fun addIntent(context: Context) = Intent(context, MainActivity::class.java).setAction(ACTION_ADD).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP)

class AddTile : TileService() {
    override fun onClick() {
        val open = { start(addIntent(this)) }
        if (isLocked) unlockAndRun(open) else open()
    }

    @SuppressLint("StartActivityAndCollapseDeprecated") // the only way before Android 14
    private fun start(i: Intent) {
        if (Build.VERSION.SDK_INT >= 34) startActivityAndCollapse(PendingIntent.getActivity(this, 0, i, PendingIntent.FLAG_IMMUTABLE))
        else @Suppress("DEPRECATION") startActivityAndCollapse(i)
    }
}

/** Today's tasks on the home screen. It reads them again every half hour and whenever the app is left. */
class TodayWidget : GlanceAppWidget() {
    override suspend fun provideGlance(context: Context, id: GlanceId) {
        val store = context.store
        val tasks = if (store.signedIn && !store.guest) withContext(Dispatchers.IO) { load(store) } else null
        provideContent { TodayList(context, tasks, store.signedIn) }
    }

    private fun load(store: Store): List<TaskItem> {
        val api = store.api ?: return emptyList()
        val cache = store.cache()
        val raw = try {
            api.today().also { cache.write("today", it) }
        } catch (_: IOException) {
            cache.read("today")
        } ?: return emptyList()
        // What was kept yesterday may hold less than today; what's no longer due today isn't in it.
        return raw.list<TaskItem>("tasks").filter { !it.closed && it.due.orEmpty() <= LocalDate.now().toString() }.sortedBy { it.due }
    }
}

class TodayWidgetReceiver : GlanceAppWidgetReceiver() {
    override val glanceAppWidget: GlanceAppWidget = TodayWidget()
}

fun updateWidgets(context: Context) {
    val app = context.applicationContext
    CoroutineScope(Dispatchers.Default).launch { TodayWidget().updateAll(app) }
}

private val card = ColorProvider(Color(0xFFFFFFFF), Color(0xFF141414))
private val ink = ColorProvider(Color(0xFF1A1A1A), Color(0xFFFAFAFA))
private val soft = ColorProvider(Color(0xFF737373), Color(0xFFA3A3A3))
private val late = ColorProvider(Color(0xFFC10007), Color(0xFFFFA2A2))

@Composable
private fun TodayList(context: Context, tasks: List<TaskItem>?, signedIn: Boolean) {
    val home = Intent(context, MainActivity::class.java).setAction(ACTION_TODAY)
    Column(GlanceModifier.fillMaxSize().background(card).cornerRadius(20.dp).padding(12.dp)) {
        Row(GlanceModifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
            Text(if (tasks.isNullOrEmpty()) "Today" else "Today · ${tasks.size}", GlanceModifier.defaultWeight().padding(start = 4.dp).clickable(actionStartActivity(home)), TextStyle(ink, 16.sp, FontWeight.Bold))
            if (tasks != null) Image(ImageProvider(R.drawable.ic_add), "Add a task", GlanceModifier.size(48.dp).padding(12.dp).clickable(actionStartActivity(addIntent(context))), colorFilter = ColorFilter.tint(ink))
        }
        when {
            !signedIn -> Hint("Open Handoff to sign in.", home)
            tasks == null -> Hint("Open Handoff to see what's shared with you.", home)
            tasks.isEmpty() -> Hint("Nothing due today.", home)
            else -> LazyColumn {
                items(tasks, { it.id.hashCode().toLong() }) { t ->
                    val open = Intent(context, MainActivity::class.java).setAction("open:${t.id}").putExtra(EXTRA_TASK, t.id)
                    val overdue = t.due.orEmpty() < LocalDate.now().toString()
                    Row(GlanceModifier.fillMaxWidth().padding(horizontal = 4.dp, vertical = 10.dp).clickable(actionStartActivity(open)).semantics { contentDescription = t.title }, verticalAlignment = Alignment.CenterVertically) {
                        Text(t.title, GlanceModifier.defaultWeight(), TextStyle(ink, 14.sp), maxLines = 2)
                        if (overdue) Text(dueLabel(t.due!!).text, GlanceModifier.padding(start = 8.dp), TextStyle(late, 12.sp))
                    }
                }
            }
        }
    }
}

@Composable
private fun Hint(text: String, open: Intent) = Text(text, GlanceModifier.fillMaxWidth().padding(4.dp).clickable(actionStartActivity(open)), TextStyle(soft, 14.sp))

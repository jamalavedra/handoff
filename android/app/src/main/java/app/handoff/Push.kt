// The server sends to registration tokens (register_device), which these older calls hand out; their
// replacement hands out installation ids, which would need another kind of message.
@file:Suppress("DEPRECATION", "OVERRIDE_DEPRECATION")

package app.handoff

import android.Manifest
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.ui.platform.LocalContext
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import androidx.core.content.ContextCompat
import androidx.core.content.edit
import com.google.firebase.FirebaseApp
import com.google.firebase.FirebaseOptions
import com.google.firebase.messaging.FirebaseMessaging
import com.google.firebase.messaging.FirebaseMessagingService
import com.google.firebase.messaging.RemoteMessage
import java.io.IOException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

const val CHANNEL = "for-you"

/**
 * Push starts from what the workspace's server says (GET /api/app/push) instead of a file built into the
 * app, since anyone can run their own server. Without it, everything else works the same.
 */
object Push {
    private const val SAVED = "push"

    fun options(c: FcmConfig): FirebaseOptions = FirebaseOptions.Builder()
        .setProjectId(c.project_id).setApplicationId(c.app_id).setApiKey(c.api_key).setGcmSenderId(c.sender_id).build()

    private fun channel(context: Context) = context.getSystemService(NotificationManager::class.java)
        .createNotificationChannel(NotificationChannel(CHANNEL, "For you", NotificationManager.IMPORTANCE_DEFAULT).apply { description = "Mentions, tasks given to you, and what agents need from you" })

    /** Starts Firebase for this workspace, or says it can't. Another workspace's settings replace the old ones. */
    fun start(context: Context, c: FcmConfig) {
        channel(context)
        val want = options(c)
        FirebaseApp.getApps(context).firstOrNull()?.let { if (it.options == want) return else it.delete() }
        FirebaseApp.initializeApp(context, want)
        // Kept for messages that wake the app: they arrive before anyone can ask the server.
        context.getSharedPreferences(SAVED, Context.MODE_PRIVATE).edit { putString("fcm", json.encodeToString(FcmConfig.serializer(), c)) }
    }

    /** Firebase needs its settings before any of its parts run; the process may start for a message alone. */
    fun resume(context: Context) {
        val saved = context.getSharedPreferences(SAVED, Context.MODE_PRIVATE).getString("fcm", null) ?: return
        try {
            start(context, json.decodeFromString(FcmConfig.serializer(), saved))
        } catch (_: IllegalArgumentException) {
            stop(context) // settings Firebase can't use: the next sign-in reads them again
        }
    }

    fun stop(context: Context) {
        context.getSharedPreferences(SAVED, Context.MODE_PRIVATE).edit { clear() }
        NotificationManagerCompat.from(context).cancelAll()
        if (FirebaseApp.getApps(context).isNotEmpty()) FirebaseMessaging.getInstance().deleteToken()
    }

    fun show(context: Context, task: String?, note: String?, title: String, text: String) {
        if (ContextCompat.checkSelfPermission(context, Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED && Build.VERSION.SDK_INT >= 33) return
        channel(context)
        val open = Intent(context, MainActivity::class.java).putExtra(EXTRA_TASK, task).putExtra(EXTRA_NOTE, note).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP)
        // One notification per task or note: a newer one replaces it.
        val id = (note ?: task ?: text).hashCode()
        val n = NotificationCompat.Builder(context, CHANNEL).setSmallIcon(R.drawable.ic_notification).setContentTitle(title).setContentText(text)
            .setStyle(NotificationCompat.BigTextStyle().bigText(text)).setAutoCancel(true)
            .setContentIntent(PendingIntent.getActivity(context, id, open, PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)).build()
        NotificationManagerCompat.from(context).notify(id, n)
    }
}

/** Registers this device once signed in, when the server sends push. Asks for permission only then. */
@Composable
fun PushSetup(api: Api) {
    val store = LocalStore.current
    val ctx = LocalContext.current
    val ask = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { }
    LaunchedEffect(api) {
        val config = try {
            withContext(Dispatchers.IO) { api.push() }
        } catch (_: IOException) {
            return@LaunchedEffect // tried again next time the app opens
        } ?: return@LaunchedEffect
        try {
            Push.start(ctx.applicationContext, config)
        } catch (_: IllegalArgumentException) {
            return@LaunchedEffect // the server's settings are incomplete: no push, everything else works
        }
        FirebaseMessaging.getInstance().token.addOnSuccessListener(store::registerPush)
        if (Build.VERSION.SDK_INT >= 33 && ContextCompat.checkSelfPermission(ctx, Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) ask.launch(Manifest.permission.POST_NOTIFICATIONS)
    }
}

fun Store.registerPush(token: String) = quietly({ session.pushToken = token }) { tool("register_device", "platform" to "android", "token" to token) }

class PushService : FirebaseMessagingService() {
    override fun onNewToken(token: String) {
        if (store.signedIn) store.registerPush(token)
    }

    override fun onMessageReceived(m: RemoteMessage) {
        if (!store.signedIn) return
        val text = m.notification?.body ?: m.data["body"] ?: m.data["text"] ?: return
        store.changes.tryEmit(LiveMsg())
        Push.show(this, m.data[EXTRA_TASK]?.ifEmpty { null }, m.data[EXTRA_NOTE]?.ifEmpty { null }, m.notification?.title ?: m.data["title"] ?: getString(R.string.app_name), text)
    }
}

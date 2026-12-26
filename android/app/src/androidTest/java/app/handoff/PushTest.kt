package app.handoff

import android.app.NotificationManager
import com.google.firebase.FirebaseApp
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

/** What push does on the device. Google's part needs real settings, so these stand in for them. */
class PushTest : AppTest() {
    private val manager get() = context.getSystemService(NotificationManager::class.java)

    @Test fun tappingANotificationOpensItsTask() {
        start("maya")
        see("My tasks")
        Push.show(context, arg("note_task"), null, "Bo mentioned you", "Can you add the dates?")
        waitFor("the notification") { manager.activeNotifications.isNotEmpty() }
        manager.activeNotifications.single().notification.contentIntent.send()
        see("Two short paragraphs")
    }

    @Test fun startsFromTheServersSettingsAndChangesWithThem() {
        val one = FcmConfig("project-one", "1:1234567890:android:abcdef", "AIza" + "a".repeat(35), "1234567890")
        Push.start(context, one)
        Push.start(context, one)
        assertEquals("project-one", FirebaseApp.getInstance().options.projectId)
        Push.start(context, one.copy(project_id = "project-two"))
        assertEquals("project-two", FirebaseApp.getInstance().options.projectId)
        Push.stop(context)
        assertTrue(manager.activeNotifications.isEmpty())
    }
}

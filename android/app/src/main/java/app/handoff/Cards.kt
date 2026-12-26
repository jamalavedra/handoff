package app.handoff

import android.content.ActivityNotFoundException
import android.content.Intent
import android.provider.CalendarContract
import androidx.compose.foundation.background
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.*
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import java.time.LocalDate
import java.time.LocalTime
import java.time.ZoneId
import java.time.ZoneOffset
import java.time.format.DateTimeFormatter
import java.time.format.TextStyle
import java.util.Locale
import kotlinx.serialization.SerializationException
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonElement

// The small artifacts an agent attaches to a message (web/src/blocks): each kind has a card here, and
// kinds this version doesn't know are skipped. Places and routes open in the device's maps app.

@Serializable private data class Img(val src: String, val page: String = "", val host: String = "", val caption: String? = null)
@Serializable private data class Images(val images: List<Img> = emptyList())
@Serializable private data class Place(val name: String, val lat: Double, val lng: Double, val address: String? = null, val url: String? = null, val note: String? = null)
@Serializable private data class Places(val places: List<Place> = emptyList())
@Serializable private data class Route(val from: Place, val to: Place, val mode: String = "walk", val distance_m: Double = 0.0, val duration_s: Double = 0.0, val note: String? = null)
@Serializable data class Reminder(val title: String, val at: String, val all_day: Boolean = false, val note: String? = null, val task: String? = null)
@Serializable private data class Person(val name: String, val url: String, val network: String = "web", val handle: String? = null, val headline: String? = null, val note: String? = null, val avatar: String? = null)
@Serializable private data class People(val people: List<Person> = emptyList())
@Serializable private data class ActionField(val label: String, val value: String)
@Serializable private data class Action(val id: String, val app: String = "", val title: String = "", val verb: String? = null, val status: String = "pending", val fields: List<ActionField> = emptyList(), val result: String? = null, val mine: Boolean = false)

private inline fun <reified T> read(v: JsonElement): T? = try { v.to<T>() } catch (_: SerializationException) { null }

@Composable
fun MessageBlocks(blocks: List<Block>) = blocks.forEach { b ->
    when (b.type) {
        "images" -> read<Images>(b.data)?.let { ImagesCard(it.images) }
        "map" -> read<Places>(b.data)?.let { PlacesCard(it.places) }
        "route" -> read<Route>(b.data)?.let { RouteCard(it) }
        "reminder" -> read<Reminder>(b.data)?.let { ReminderCard(it) }
        "people" -> read<People>(b.data)?.let { PeopleCard(it.people) }
        "action" -> read<Action>(b.data)?.let { ActionCard(it) }
    }
}

@Composable
private fun Strip(content: @Composable RowScope.() -> Unit) = Row(Modifier.horizontalScroll(rememberScrollState()), Arrangement.spacedBy(8.dp), content = content)

@Composable
private fun ImagesCard(images: List<Img>) = Strip {
    val open = rememberLinkOpener()
    images.forEach { i ->
        HCard(Modifier.width(176.dp).press { open(i.page) }) {
            Picture(i.src, i.caption ?: i.host, Modifier.fillMaxWidth().height(128.dp), scale = ContentScale.Crop, hideBroken = true)
            Column(Modifier.padding(8.dp)) {
                i.caption?.let { Small(it, size = 12.sp, maxLines = 1, color = hc.fg, weight = FontWeight.Medium) }
                Small(i.host, size = 11.sp, maxLines = 1)
            }
        }
    }
}

@Composable
private fun PlacesCard(places: List<Place>) = Strip {
    val open = rememberLinkOpener()
    places.forEach { p ->
        HCard(Modifier.width(220.dp).press { open("https://www.google.com/maps/search/?api=1&query=${p.lat},${p.lng}") }) {
            Column(Modifier.padding(12.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                    Icon(Icons.Outlined.Place, null, Modifier.size(16.dp), tint = hc.violet)
                    Text(p.name, fontSize = 14.sp, fontWeight = FontWeight.Medium, maxLines = 1)
                }
                (p.note ?: p.address)?.let { Small(it, size = 12.sp, maxLines = 2) }
                p.url?.let { u -> QuietButton(sources(u).firstOrNull()?.first ?: "Website", { open(u) }) }
            }
        }
    }
}

fun duration(seconds: Double): String {
    val m = maxOf(1, Math.round(seconds / 60).toInt())
    return when { m < 60 -> "$m min"; m % 60 == 0 -> "${m / 60} h"; else -> "${m / 60} h ${m % 60} min" }
}

fun distance(m: Double): String = if (m < 1000) "${Math.round(m)} m" else "%.${if (m < 10_000) 1 else 0}f km".format(Locale.US, m / 1000)

@Composable
private fun RouteCard(r: Route) {
    val open = rememberLinkOpener()
    val (travel, label) = when (r.mode) { "bike" -> "bicycling" to "by bike"; "drive" -> "driving" to "drive"; else -> "walking" to "walk" }
    HCard {
        Row(Modifier.padding(12.dp), verticalAlignment = Alignment.CenterVertically) {
            Column(Modifier.weight(1f)) {
                Text("${duration(r.duration_s)} $label · ${distance(r.distance_m)}", fontSize = 14.sp, fontWeight = FontWeight.Medium)
                Small("${r.from.name} → ${r.to.name}", size = 12.sp, maxLines = 2)
                r.note?.let { Small(it, size = 12.sp) }
            }
            MainButton("Directions", { open("https://www.google.com/maps/dir/?api=1&origin=${r.from.lat},${r.from.lng}&destination=${r.to.lat},${r.to.lng}&travelmode=$travel") })
        }
    }
}

/** When a reminder is, as the person would say it: "Tomorrow, 9:30". */
fun reminderWhen(r: Reminder, now: LocalDate = LocalDate.now()): String {
    val day = parseDay(r.at) ?: return r.at
    val text = when (val n = java.time.temporal.ChronoUnit.DAYS.between(now, day)) {
        0L -> "Today"
        1L -> "Tomorrow"
        in 2..6 -> day.dayOfWeek.getDisplayName(TextStyle.FULL, Locale.US)
        else -> if (n == -1L) "Yesterday" else day.format(DateTimeFormatter.ofPattern(if (day.year == now.year) "EEE, MMM d" else "MMM d, yyyy", Locale.US))
    }
    return if (r.all_day) text else "$text, ${r.at.substringAfter('T', "00:00").take(5)}"
}

@Composable
private fun ReminderCard(r: Reminder) {
    val ctx = LocalContext.current
    val store = LocalStore.current
    val day = parseDay(r.at) ?: return
    HCard {
        Row(Modifier.padding(12.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
            Icon(Icons.Outlined.NotificationsActive, null, tint = hc.violet)
            Column(Modifier.weight(1f)) {
                Text(r.title, fontSize = 14.sp, fontWeight = FontWeight.Medium)
                Small(reminderWhen(r), size = 12.sp)
                r.note?.let { Small(it, size = 12.sp) }
            }
        }
        Row(Modifier.padding(start = 4.dp, bottom = 4.dp)) {
            QuietButton("Add to calendar", {
                val time = if (r.all_day) null else runCatching { LocalTime.parse(r.at.substringAfter('T').take(5)) }.getOrNull()
                // An all-day event is counted in UTC, one with a time where the person is.
                val start = if (time == null) day.atStartOfDay().toInstant(ZoneOffset.UTC) else day.atTime(time).atZone(ZoneId.systemDefault()).toInstant()
                val add = Intent(Intent.ACTION_INSERT, CalendarContract.Events.CONTENT_URI)
                    .putExtra(CalendarContract.Events.TITLE, r.title).putExtra(CalendarContract.Events.DESCRIPTION, r.note.orEmpty())
                    .putExtra(CalendarContract.EXTRA_EVENT_BEGIN_TIME, start.toEpochMilli())
                    .putExtra(CalendarContract.EXTRA_EVENT_END_TIME, start.toEpochMilli() + if (time == null) 86_400_000 else 1_800_000)
                    .putExtra(CalendarContract.EXTRA_EVENT_ALL_DAY, time == null)
                try { ctx.startActivity(add) } catch (_: ActivityNotFoundException) { store.say("There's no calendar app on this device") }
            })
            r.task?.takeIf { !store.guest }?.let { t ->
                QuietButton("Make it the due date", { store.act(ok = { store.say("Due date set") }) { tool("update_task", "id" to t, "due" to day.toString()) } })
            }
        }
    }
}

private val networks = mapOf("linkedin" to ("LinkedIn" to "Connect"), "github" to ("GitHub" to "Follow"), "x" to ("X" to "Follow"), "instagram" to ("Instagram" to "Follow"), "facebook" to ("Facebook" to "Add"), "youtube" to ("YouTube" to "Subscribe"), "tiktok" to ("TikTok" to "Follow"), "mastodon" to ("Mastodon" to "Follow"))

@Composable
private fun PeopleCard(people: List<Person>) = Strip {
    val open = rememberLinkOpener()
    people.forEach { p ->
        val (label, action) = networks[p.network] ?: ("Website" to "Visit")
        HCard(Modifier.width(240.dp)) {
            Column(Modifier.padding(12.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                    if (p.avatar != null) Picture(p.avatar, "", Modifier.size(44.dp).clip(CircleShape), scale = ContentScale.Crop, hideBroken = true) else Avatar(Member(p.url, p.name), 44)
                    Column {
                        Text(p.name, fontSize = 14.sp, fontWeight = FontWeight.Medium, maxLines = 1)
                        p.headline?.let { Small(it, size = 12.sp, maxLines = 1) }
                        Small(listOfNotNull(label, p.handle).joinToString(" · "), size = 11.sp, maxLines = 1)
                    }
                }
                p.note?.let { Small(it, size = 12.sp, maxLines = 3) }
                Chip(action, { open(p.url) }, label = "$action ${p.name} on $label")
            }
        }
    }
}

/** Something the agent prepared in someone's app. Every field that would go out shows, and only its owner sends it. */
@Composable
private fun ActionCard(first: Action) {
    val store = LocalStore.current
    val q = rememberQuery("action:${first.id}".takeIf { !store.guest }, { it.to<Action>() }) { tool("get_app_action", "id" to first.id) }
    val a = q.data ?: first.copy(mine = false)
    var busy by remember { mutableStateOf(false) }
    fun decide(yes: Boolean) {
        busy = true
        store.act(fail = { busy = false }, ok = { r ->
            busy = false
            if (r.str("status") == "failed") store.say(r.str("result") ?: "It didn't go through")
        }) { tool("decide_app_action", "id" to a.id, "approve" to yes) }
    }
    HCard {
        Column(Modifier.padding(12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(a.title, Modifier.weight(1f), fontSize = 14.sp, fontWeight = FontWeight.Medium)
                Small(a.app)
            }
            a.fields.forEach { f ->
                Column {
                    Small(f.label, size = 11.sp)
                    Text(f.value, fontSize = 14.sp, lineHeight = 20.sp)
                }
            }
            when (a.status) {
                "pending" -> if (a.mine) Row {
                    MainButton(a.verb ?: "Send", { decide(true) }, enabled = !busy)
                    QuietButton("Cancel", { decide(false) }, enabled = !busy)
                } else Small("Waiting for its owner to send it.")
                "sending" -> Small("Sending…")
                "sent" -> Pill("Sent", hc.green)
                "failed" -> Small("Didn't go through${a.result?.let { ": $it" }.orEmpty()}", color = hc.amber.fg)
                else -> Small("Cancelled")
            }
        }
    }
}

@Composable
fun SourceLinks(md: String) {
    val open = rememberLinkOpener()
    val cited = remember(md) { sources(md) }
    if (cited.isEmpty()) return
    Row(Modifier.horizontalScroll(rememberScrollState()), Arrangement.spacedBy(6.dp), Alignment.CenterVertically) {
        Small("Sources", size = 12.sp)
        cited.forEach { (host, url) -> Chip(host, { open(url) }, outlined = true, icon = Icons.Outlined.Public) }
    }
}

@Composable
fun Dot(color: Color) = Box(Modifier.size(8.dp).clip(CircleShape).background(color))

val SoftShape = RoundedCornerShape(12.dp)

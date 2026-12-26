package app.handoff

import android.content.ActivityNotFoundException
import android.content.ClipData
import android.content.Context
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.ImageDecoder
import android.net.Uri
import android.os.Build
import android.provider.OpenableColumns
import android.util.LruCache
import android.webkit.MimeTypeMap
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.detectTransformGestures
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.InsertDriveFile
import androidx.compose.material.icons.outlined.*
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.core.content.FileProvider
import androidx.core.net.toUri
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.IOException
import java.nio.ByteBuffer
import java.util.UUID
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

// Files on tasks, notes and messages: picking and sending them, and showing pictures.

/** Largest side a picture is decoded at: enough for any phone, and small enough for its memory. */
private const val MAX_SIDE = 2048

private object Pictures {
    val shown = object : LruCache<String, ImageBitmap>((Runtime.getRuntime().maxMemory() / 8).toInt()) {
        override fun sizeOf(key: String, value: ImageBitmap) = value.width * value.height * 4
    }
}

/** Forgets the pictures and files of the account that's leaving. */
fun clearFiles(context: Context) {
    Pictures.shown.evictAll()
    listOf("open", "camera").forEach { File(context.cacheDir, it).deleteRecursively() }
}

/** Decodes a picture the right way up, or null when it isn't one this device can read. */
fun decodePicture(bytes: ByteArray, maxSide: Int = MAX_SIDE): Bitmap? = try {
    if (Build.VERSION.SDK_INT >= 28) {
        ImageDecoder.decodeBitmap(ImageDecoder.createSource(ByteBuffer.wrap(bytes))) { d, info, _ ->
            d.allocator = ImageDecoder.ALLOCATOR_SOFTWARE
            val side = maxOf(info.size.width, info.size.height)
            if (side > maxSide) d.setTargetSize(maxOf(1, info.size.width * maxSide / side), maxOf(1, info.size.height * maxSide / side))
        }
    } else {
        val size = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        BitmapFactory.decodeByteArray(bytes, 0, bytes.size, size)
        var by = 1
        while (maxOf(size.outWidth, size.outHeight) / by > maxSide) by *= 2
        BitmapFactory.decodeByteArray(bytes, 0, bytes.size, BitmapFactory.Options().apply { inSampleSize = by })
    }
} catch (_: IOException) {
    null
}

/** A picture from the workspace, or from a page an agent cites. hideBroken leaves nothing where it can't load. */
@Composable
fun Picture(url: String, name: String, modifier: Modifier = Modifier, zoom: Boolean = false, scale: ContentScale = ContentScale.Fit, hideBroken: Boolean = false) {
    val api = LocalStore.current.api
    var failed by remember(url) { mutableStateOf(false) }
    val picture by produceState(Pictures.shown[url], url, api) {
        if (value != null || api == null) return@produceState
        value = withContext(Dispatchers.IO) {
            try {
                decodePicture(api.bytes(url))?.asImageBitmap()?.also { Pictures.shown.put(url, it) }
            } catch (_: IOException) {
                null
            } catch (_: IllegalArgumentException) {
                null // not an address
            }
        }
        failed = value == null
    }
    var open by remember { mutableStateOf(false) }
    val p = picture
    when {
        p != null -> Image(p, name, modifier.then(if (zoom) Modifier.press { open = true } else Modifier), contentScale = scale)
        failed && hideBroken -> Unit
        failed -> Small("Couldn't load ${name.ifEmpty { "the picture" }}")
        else -> Box(modifier.defaultMinSize(120.dp, 80.dp).background(hc.muted))
    }
    if (open && p != null) Viewer(p, name) { open = false }
}

/** The picture over the whole screen, to pinch and drag. */
@Composable
private fun Viewer(p: ImageBitmap, name: String, onClose: () -> Unit) = Dialog(onClose, DialogProperties(usePlatformDefaultWidth = false)) {
    var zoom by remember { mutableFloatStateOf(1f) }
    var x by remember { mutableFloatStateOf(0f) }
    var y by remember { mutableFloatStateOf(0f) }
    Box(Modifier.fillMaxSize().background(Color.Black).pointerInput(Unit) {
        detectTransformGestures { _, pan, by, _ ->
            zoom = (zoom * by).coerceIn(1f, 6f)
            val (mx, my) = size.width * (zoom - 1) / 2 to size.height * (zoom - 1) / 2
            x = (x + pan.x).coerceIn(-mx, mx)
            y = (y + pan.y).coerceIn(-my, my)
        }
    }) {
        Image(p, name, Modifier.fillMaxSize().graphicsLayer(zoom, zoom, translationX = x, translationY = y))
        IconBtn(Icons.Outlined.Close, "Close", onClose, Modifier.align(Alignment.TopEnd).padding(8.dp), tint = Color.White)
    }
}

/** A file picked on this device, not sent yet. sent is what it became, so trying again doesn't attach it twice. */
class Picked(val uri: Uri, val name: String) {
    var sent: Attachment? = null
}

private fun Context.nameOf(uri: Uri): String =
    contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use { if (it.moveToFirst()) it.getString(0) else null }
        ?: uri.lastPathSegment ?: "file"

fun Context.picked(uri: Uri): Picked = Picked(uri, nameOf(uri).let { n ->
    // The server goes by the name's ending; some apps share files without one.
    if ('.' in n) n else MimeTypeMap.getSingleton().getExtensionFromMimeType(contentResolver.getType(uri))?.let { "$n.$it" } ?: n
})

private val heic = Regex("\\.hei[cf]$", RegexOption.IGNORE_CASE)

/**
 * Reads a picked file for sending. HEIC photos, which many browsers can't show, become JPEG; so does a
 * photo over the server's limit, at a size that fits.
 */
fun Context.readPicked(p: Picked): Pair<String, ByteArray> {
    val bytes = try {
        contentResolver.openInputStream(p.uri)?.use { s ->
            // One byte over what could still be shrunk is enough to know it's too big.
            val out = ByteArrayOutputStream()
            val buf = ByteArray(64 * 1024)
            while (true) {
                val n = s.read(buf)
                if (n < 0) break
                out.write(buf, 0, n)
                if (out.size() > 8 * MAX_FILE_BYTES) throw IOException("${p.name} is over 10 MB")
            }
            out.toByteArray()
        }
    } catch (_: SecurityException) {
        null
    } ?: throw IOException("Couldn't read ${p.name}")
    val photo = heic.containsMatchIn(p.name) || contentResolver.getType(p.uri)?.startsWith("image/hei") == true
    if (!photo && bytes.size <= MAX_FILE_BYTES) return p.name to bytes
    val picture = decodePicture(bytes, 4096) ?: throw IOException(if (photo) "Couldn't convert ${p.name}. Try it as a JPEG." else "${p.name} is over 10 MB")
    val jpeg = ByteArrayOutputStream().also { picture.compress(Bitmap.CompressFormat.JPEG, 88, it) }.toByteArray()
    return "${p.name.substringBeforeLast('.')}.jpg" to jpeg
}

/** Copies a shared file into the app, for a task that may only be sent later. */
fun Context.keepForLater(p: Picked): PendingUpload {
    val (name, bytes) = readPicked(p)
    val dir = File(filesDir, "outbox").apply { mkdirs() }
    return PendingUpload(name, File(dir, UUID.randomUUID().toString()).apply { writeBytes(bytes) }.path)
}

fun Context.shareable(f: File): Uri = FileProvider.getUriForFile(this, "$packageName.files", f)

/** The three ways to add a file: the camera, the photos, or any file. */
@Composable
fun AttachSheet(onClose: () -> Unit, onPick: (List<Picked>) -> Unit) {
    val ctx = LocalContext.current
    var shot by rememberSaveable { mutableStateOf<String?>(null) }
    fun done(uris: List<Uri>) {
        onClose()
        if (uris.isNotEmpty()) onPick(uris.map(ctx::picked))
    }
    val photos = rememberLauncherForActivityResult(ActivityResultContracts.PickMultipleVisualMedia(10)) { done(it) }
    val files = rememberLauncherForActivityResult(ActivityResultContracts.OpenMultipleDocuments()) { done(it) }
    val camera = rememberLauncherForActivityResult(ActivityResultContracts.TakePicture()) { ok -> done(if (ok) listOfNotNull(shot?.toUri()) else emptyList()) }
    MenuSheet(onClose, "Attach") {
        MenuRow(Icons.Outlined.PhotoCamera, "Take a photo", {
            val dir = File(ctx.cacheDir, "camera").apply { mkdirs() }
            // Photos of earlier messages have gone up by now.
            dir.listFiles()?.filter { it.lastModified() < System.currentTimeMillis() - 86_400_000 }?.forEach { it.delete() }
            val uri = ctx.shareable(File(dir, "photo-${System.currentTimeMillis()}.jpg"))
            shot = uri.toString()
            try {
                camera.launch(uri)
            } catch (_: ActivityNotFoundException) {
                ctx.store.say("There's no camera app on this device")
            }
        })
        MenuRow(Icons.Outlined.Image, "Photos", { photos.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageOnly)) })
        MenuRow(Icons.Outlined.AttachFile, "Files", { files.launch(arrayOf("*/*")) })
    }
}

/** Downloads a file and opens it in whatever app shows its kind. */
fun Store.openFile(ctx: Context, id: String, name: String? = null, type: String? = null) {
    val app = ctx.applicationContext
    say("Opening ${name ?: "the file"}…")
    act(block = {
        val bytes = bytes("/api/files/$id")
        val safe = (name ?: "file").replace(Regex("[^\\p{L}\\p{N}._ -]"), "_").trimStart('.').takeLast(100).ifEmpty { "file" }
        val dir = File(app.cacheDir, "open").apply { deleteRecursively(); mkdirs() }
        obj("uri" to app.shareable(File(dir, safe).apply { writeBytes(bytes) }).toString())
    }, ok = { r ->
        val uri = r.str("uri").orEmpty().toUri()
        val mime = type?.ifEmpty { null } ?: app.contentResolver.getType(uri) ?: "application/octet-stream"
        val view = Intent(Intent.ACTION_VIEW).setDataAndType(uri, mime).addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_ACTIVITY_NEW_TASK)
        view.clipData = ClipData.newRawUri(null, uri)
        try {
            app.startActivity(view)
        } catch (_: ActivityNotFoundException) {
            say("No app on this device opens ${name ?: "this file"}")
        }
    })
}

/** The files of a task or note: open, delete, add. parent is "task" or "note". */
@Composable
fun Attachments(parent: String, id: String, locked: Boolean) {
    val store = LocalStore.current
    val ctx = LocalContext.current
    val q = rememberQuery("files:$parent:$id", { it.list<Attachment>("attachments") }) { tool("list_attachments", parent to id) }
    var adding by remember { mutableStateOf(false) }
    var deleting by remember { mutableStateOf<Attachment?>(null) }
    val uploading = remember { mutableStateListOf<String>() }
    Column(Modifier.fillMaxWidth()) {
        q.data?.forEach { f ->
            Row(Modifier.fillMaxWidth().heightIn(min = 52.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                val box = Modifier.size(40.dp).clip(RoundedCornerShape(8.dp)).background(hc.accent)
                if (f.isImage) Picture("/api/files/${f.id}", f.name, box, zoom = true, scale = ContentScale.Crop)
                else Box(box, contentAlignment = Alignment.Center) { Icon(Icons.AutoMirrored.Outlined.InsertDriveFile, null, Modifier.size(18.dp), tint = hc.mutedFg) }
                Column(Modifier.weight(1f).press { store.openFile(ctx, f.id, f.name, f.content_type) }) {
                    Text(f.name, fontSize = 14.sp, fontWeight = FontWeight.Medium, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    Small("${sizeText(f.size)} · ${f.created_by?.name ?: "Someone"} · ${ago(f.created_at)}", size = 12.sp, maxLines = 1)
                }
                if (!locked && (f.created_by?.id == store.me?.id || store.me?.role == "admin")) IconBtn(Icons.Outlined.Delete, "Delete ${f.name}", { deleting = f })
            }
        }
        uploading.forEach { Small("Uploading $it…", Modifier.padding(vertical = 8.dp)) }
        ErrorText(q.error)
        if (!locked) QuietButton("Attach files", { adding = true }, color = hc.mutedFg)
    }
    if (adding) AttachSheet({ adding = false }) { picked ->
        picked.forEach { p ->
            uploading += p.name
            store.act(fail = { uploading -= p.name }, ok = { uploading -= p.name }) {
                val (name, bytes) = ctx.readPicked(p)
                upload(parent, id, name, bytes)
                obj()
            }
        }
    }
    deleting?.let { f ->
        Confirm("Delete this file?", "${f.name} is deleted for everyone and can't be brought back. Text and messages that show it lose it too.", "Delete", { deleting = null }) {
            store.act { tool("delete_attachment", "id" to f.id) }
        }
    }
}

package app.handoff

import java.io.IOException
import java.util.concurrent.TimeUnit
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonObject
import okhttp3.Cache
import okhttp3.Call
import okhttp3.FormBody
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody

class AuthException : IOException("Signed out")

/** The server answered, and said no. Anything else that's an IOException means it wasn't reached. */
class ApiException(val code: Int, message: String) : IOException(message)

private val JSON_TYPE = "application/json".toMediaType()

/** Client for the same HTTP API the web app uses: session cookie + X-Handoff header. */
class Api(val host: String, var cookie: String?, cache: Cache? = null) {
    // Redirects aren't followed: OkHttp would carry the session cookie along to another host.
    private val client = OkHttpClient.Builder()
        .followRedirects(false)
        .readTimeout(30, TimeUnit.SECONDS)
        .cache(cache)
        .build()

    class Me(val member: Member?, val orgName: String, val apex: Boolean)

    private fun request(path: String) = Request.Builder()
        .url("$host$path")
        .header("X-Handoff", "1")
        .apply { cookie?.let { header("Cookie", "handoff_session=$it") } }

    private fun <T> run(req: Request, client: OkHttpClient = this.client, read: (okhttp3.Response) -> T): T =
        client.newCall(req).execute().use { resp ->
            if (resp.code == 401) throw AuthException()
            if (!resp.isSuccessful) throw ApiException(resp.code, errorText(resp.body.string(), resp.code))
            read(resp)
        }

    private fun errorText(body: String, code: Int): String =
        runCatching { json.parseToJsonElement(body).jsonObject.str("error") }.getOrNull()
            ?: "The server answered with an error ($code)"

    /** An answer that isn't the server's own (a proxy's page, a cut connection) counts as its trouble, not ours. */
    private fun parse(body: String): JsonObject = try {
        json.parseToJsonElement(body).jsonObject
    } catch (_: IllegalArgumentException) {
        throw ApiException(502, "The server's answer couldn't be read")
    }

    private fun send(path: String, body: JsonObject, client: OkHttpClient = this.client): JsonObject =
        run(request(path).post(body.toString().toRequestBody(JSON_TYPE)).build(), client) { parse(it.body.string()) }

    private fun get(path: String): JsonObject =
        run(request(path).build()) { parse(it.body.string()) }

    fun tool(name: String, vararg args: Pair<String, Any?>): JsonObject = send("/api/tools/$name", obj(*args))

    /** The assistant answers when its turn ends, which can take minutes. */
    fun slowTool(name: String, args: JsonObject): JsonObject =
        send("/api/tools/$name", args, client.newBuilder().readTimeout(6, TimeUnit.MINUTES).build())

    /** Every task of a search, paging at the server's largest page. */
    fun allTasks(vararg args: Pair<String, Any?>): JsonObject {
        val all = mutableListOf<kotlinx.serialization.json.JsonElement>()
        while (true) {
            val page = tool("search_tasks", *args, "limit" to PAGE, "offset" to all.size)["tasks"] as? JsonArray ?: break
            all.addAll(page)
            if (page.size < PAGE) break
        }
        return obj("tasks" to JsonArray(all))
    }

    fun me(): Me {
        val o = get("/api/me")
        return Me(
            member = o["member"]?.takeIf { it !is JsonNull }?.to(),
            orgName = (o["org"] as? JsonObject)?.str("name").orEmpty(),
            apex = o.str("apex") == "true",
        )
    }

    /** Emails the magic link; in dev mode returns the link itself. */
    fun login(email: String): String? = send("/api/login", obj("email" to email, "next" to "/")).str("dev_link")

    /** Redeems a magic-link token for the session cookie. The cookie travels as Set-Cookie. */
    fun verifyToken(token: String): String {
        val req = Request.Builder().url("$host/auth/verify").post(FormBody.Builder().add("token", token).build()).build()
        client.newCall(req).execute().use { resp ->
            resp.headers("Set-Cookie")
                .firstNotNullOfOrNull { Regex("handoff_session=([^;]+)").find(it)?.groupValues?.get(1) }
                ?.let { return it }
            throw ApiException(resp.code, "That link has expired or was already used")
        }
    }

    /** Swaps a "Pair a device" code for a session token. */
    fun redeemCode(code: String) {
        cookie = send("/api/app/redeem", obj("code" to code)).str("token")
    }

    fun logout() {
        send("/api/logout", obj())
    }

    /** parent is "task" or "note". */
    fun upload(parent: String, id: String, name: String, bytes: ByteArray): Attachment {
        val url = "$host/api/uploads".toHttpUrl().newBuilder().addQueryParameter(parent, id).addQueryParameter("name", name).build()
        val req = request("/api/uploads").url(url).post(bytes.toRequestBody("application/octet-stream".toMediaType())).build()
        return run(req) { parse(it.body.string()).to() }
    }

    /** A file or picture. Only the workspace's own addresses get the session cookie. */
    fun bytes(url: String): ByteArray {
        val req = if (url.startsWith("/") && !url.startsWith("//")) request(url).build()
        else Request.Builder().url(url.toHttpUrl()).build()
        return run(req) { it.body.bytes() }
    }

    /** What push needs to start here, or null when the server doesn't send any (or is too old to say). */
    fun push(): FcmConfig? = try {
        get("/api/app/push")["fcm"]?.takeIf { it is JsonObject }?.to()
    } catch (e: AuthException) {
        throw e
    } catch (_: ApiException) {
        null // an older server doesn't know the address, or answers with the web app's page
    }

    /** After a change of network the connections kept open are dead, and a call on one would wait for nothing. */
    fun reconnect() = client.connectionPool.evictAll()

    /** The live stream; the server pings every 25 seconds, so a silent minute is a lost connection. */
    fun live(): Call = client.newBuilder().readTimeout(60, TimeUnit.SECONDS).cache(null).build()
        .newCall(request("/api/live").header("Accept", "text/event-stream").build())

    private companion object {
        const val PAGE = 500
    }
}

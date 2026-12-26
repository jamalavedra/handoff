package app.handoff

import java.io.File
import java.io.IOException
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import mockwebserver3.Dispatcher
import mockwebserver3.MockResponse
import mockwebserver3.MockWebServer
import mockwebserver3.RecordedRequest
import mockwebserver3.SocketEffect
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder

/** The client and the outbox against a server that misbehaves on request. */
class ServerTest {
    @get:Rule val tmp = TemporaryFolder()
    private val server = MockWebServer()
    private val other = MockWebServer()
    private val api by lazy { Api(server.url("/").toString().removeSuffix("/"), "secret") }
    private val box by lazy { Outbox(File(tmp.root, "outbox.json")) }

    @Before fun up() { server.start(); other.start() }
    @After fun down() { server.close(); other.close() }

    private fun answer(code: Int, body: String) = server.enqueue(MockResponse(code = code, body = body))
    private fun pending(id: String, owner: String = "me", files: List<PendingUpload> = emptyList()) = PendingTask(id, owner, "Task $id", files = files)
    private val made = """{"tasks":[{"id":"t1","title":"Task a"}]}"""

    @Test fun `calls carry the session and the header the server asks for`() {
        answer(200, "{}")
        api.tool("mark_read", "all" to true, "task" to null)
        val r = server.takeRequest()
        assertEquals("/api/tools/mark_read", r.url.encodedPath)
        assertEquals("handoff_session=secret", r.headers["Cookie"])
        assertEquals("1", r.headers["X-Handoff"])
        assertEquals("""{"all":true}""", r.body?.utf8())
    }

    @Test fun `another site never gets the session, not even by redirect`() {
        other.enqueue(MockResponse(body = "x"))
        api.bytes(other.url("/pic.png").toString())
        assertNull(other.takeRequest().headers["Cookie"])
        server.enqueue(MockResponse(code = 302, headers = okhttp3.Headers.headersOf("Location", other.url("/steal").toString())))
        assertThrows(ApiException::class.java) { api.tool("get_context") }
        assertEquals(1, other.requestCount)
    }

    @Test fun `errors say what the server said`() {
        answer(400, """{"error":"Say \"please\""}""")
        assertEquals("Say \"please\"", assertThrows(ApiException::class.java) { api.tool("x") }.message)
        answer(502, "<html>")
        assertEquals(502, assertThrows(ApiException::class.java) { api.tool("x") }.code)
        answer(401, "{}")
        assertThrows(AuthException::class.java) { api.tool("x") }
    }

    @Test fun `long lists are read to the end`() {
        val page = (1..500).joinToString(",", """{"tasks":[""", "]}") { """{"id":"$it","title":"x"}""" }
        answer(200, page)
        answer(200, """{"tasks":[{"id":"last","title":"x"}]}""")
        assertEquals(501, api.allTasks("assignee" to "me").list<TaskItem>("tasks").size)
        server.takeRequest()
        assertTrue(server.takeRequest().body!!.utf8().contains("\"offset\":500"))
    }

    @Test fun `push is off without settings, and with a server that never heard of it`() {
        answer(200, """{"fcm":null,"apns":true}""")
        assertNull(api.push())
        answer(200, "<!doctype html><title>Handoff</title>")
        assertNull(api.push())
        answer(404, "{}")
        assertNull(api.push())
        answer(200, """{"fcm":{"project_id":"p","app_id":"a","api_key":"k","sender_id":"1"},"apns":false}""")
        assertEquals(FcmConfig("p", "a", "k", "1"), api.push())
    }

    @Test fun `a task stays on disk until the server has it`() = runBlocking {
        box.add(pending("a"))
        server.enqueue(MockResponse.Builder().onRequestStart(SocketEffect.ShutdownConnection).build())
        assertEquals(emptyList<TaskItem>(), box.flush(api, "me"))
        assertEquals(listOf("a"), Outbox(File(tmp.root, "outbox.json")).pending.value.map { it.external_id })
        server.enqueue(MockResponse(body = made))
        assertEquals(listOf("t1"), box.flush(api, "me").map { it.id })
        assertTrue(Outbox(File(tmp.root, "outbox.json")).pending.value.isEmpty())
    }

    @Test fun `each try sends the same id, so a lost answer makes no second task`() = runBlocking {
        val ids = mutableListOf<String?>()
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                val task = json.parseToJsonElement(request.body!!.utf8()).jsonObject["tasks"]!!.jsonArray[0].jsonObject
                ids += task.str("external_id")
                return if (ids.size == 1) MockResponse(code = 503, body = "{}") else MockResponse(body = made)
            }
        }
        box.add(pending("a"))
        box.flush(api, "me")
        assertNull(box.pending.value.single().error)
        box.flush(api, "me")
        assertEquals(listOf<String?>("a", "a"), ids)
    }

    @Test fun `a refused task waits with the reason, and the next one still goes`() = runBlocking {
        box.add(pending("a"))
        box.add(pending("b"))
        answer(400, """{"error":"No such project"}""")
        answer(200, made)
        box.flush(api, "me")
        assertEquals("No such project", box.pending.value.single().error)
        box.flush(api, "me") // not sent again by itself
        assertEquals(2, server.requestCount)
        box.retry("a")
        answer(200, made)
        box.flush(api, "me")
        assertTrue(box.pending.value.isEmpty())
    }

    @Test fun `someone else's sign-in never sends my tasks`() = runBlocking {
        box.add(pending("a", owner = "me"))
        box.flush(api, "someone else")
        assertEquals(0, server.requestCount)
        assertEquals(1, box.pending.value.size)
    }

    @Test fun `a file that didn't make it goes up later, without a second task`() = runBlocking {
        val file = tmp.newFile("photo").apply { writeText("bytes") }
        box.add(pending("a", files = listOf(PendingUpload("photo.jpg", file.path))))
        answer(200, made)
        answer(503, "{}")
        box.flush(api, "me")
        assertEquals("t1", box.pending.value.single().task)
        answer(201, """{"id":"f1","name":"photo.jpg"}""")
        box.flush(api, "me")
        assertTrue(box.pending.value.isEmpty() && !file.exists())
        val paths = (1..3).map { server.takeRequest().url }
        assertEquals(listOf("/api/tools/create_tasks", "/api/uploads", "/api/uploads"), paths.map { it.encodedPath })
        assertEquals("t1", paths[2].queryParameter("task"))
    }

    @Test fun `an unreadable outbox starts empty`() {
        File(tmp.root, "outbox.json").writeText("{broken")
        assertTrue(Outbox(File(tmp.root, "outbox.json")).pending.value.isEmpty())
        assertThrows(IOException::class.java) { Outbox(File(tmp.root, "no/such/dir/outbox.json")).add(pending("a")) }
    }
}

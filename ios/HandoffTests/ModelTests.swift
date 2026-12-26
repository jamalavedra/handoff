import Foundation
import Testing
@testable import Handoff

// Fixtures/server.json holds answers recorded from a real server, one per call.
private func answer<T: Decodable>(_ name: String, _: T.Type = T.self) throws -> T {
    let file = URL(fileURLWithPath: #filePath).deletingLastPathComponent().appendingPathComponent("Fixtures/server.json")
    let all = try JSONSerialization.jsonObject(with: Data(contentsOf: file)) as! [String: Any]
    return try JSONDecoder().decode(T.self, from: JSONSerialization.data(withJSONObject: all[name]!))
}

struct ModelTests {
    @Test func readsATaskWithItsChat() throws {
        let d: TaskDetail = try answer("get_task")
        #expect(d.task.title == "Send contract" && d.task.due == "2026-12-26")
        #expect(d.task.todos?.first?.done == true && d.task.todos?.first?.result == "ok")
        #expect(d.task.related?.map(\.title) == ["Second"])
        let props = try #require(d.task.props)
        #expect(props["Stage"] == .text("Lead") && props["Tags"] == .list(["New"]) && props["Budget"] == .number(12.5))
        #expect(props["Owner"]?.keys == d.task.assignee.map { [$0.id] })
        #expect(propText("number", props["Budget"]) == 12.5.formatted())
        #expect(d.comments[0].reactions?.first?.mine == true)
        #expect(d.comments[1].reply_to?.excerpt == "First")
        #expect(markdownBlocks(d.comments[1].body).contains { if case .image = $0 { true } else { false } })
    }

    @Test func readsTheOtherAnswers() throws {
        #expect(try answer("me", Me.self).member?.role == "admin")
        #expect(try answer("me_signed_out", Me.self).member == nil)
        #expect(try answer("create_tasks", CreateTasksOut.self).created == 2)
        #expect(try answer("close_task", CloseOut.self).next?.repeat == "weekly")
        #expect(try answer("update_todo", TodosOut.self).todos.count == 2)
        #expect(try answer("list_projects", ProjectsOut.self).projects.contains { $0.properties?.count == 6 })
        #expect(people(try answer("list_members")).contains { $0.kind == "agent" })
        #expect(try answer("list_views", ViewsOut.self).views.first?.config.layout == "board")
        #expect(try answer("save_view", SavedView.self).name == "Pipeline")
        #expect(try answer("get_sidebar", Sidebar.self).sections.first?.id == "projects")
        #expect(try answer("list_attachments", AttachmentsOut.self).attachments.first?.isImage == true)
        #expect(try answer("upload", Attachment.self).name == "a b.png")
        #expect(try answer("get_note", NoteOut.self).note.body == "# Hi")
        #expect(try answer("list_notes", NotesOut.self).notes.contains { $0.title == "Pricing" })
        #expect(try answer("search", SearchOut.self).tasks.first?.title == "Send contract")
        #expect(try answer("get_assistant", AssistantStatus.self).enabled == false)
        _ = try answer("inbox", InboxOut.self)
        _ = try answer("list_automation_runs", RunsOut.self)
        _ = try answer("list_approvals", ApprovalsOut.self)
        _ = try answer("revert_change", MessageOut.self)
    }

    @Test func readsAnswersTheRecordingHasNone() throws {
        let decode = { (s: String) in Data(s.utf8) }
        let run = try JSONDecoder().decode(RunsOut.self, from: decode(#"{"runs":[{"id":"r","task":{"id":"t","title":"T"},"agent":null,"trigger":"schedule","started_at":"2026-10-13T10:00:00Z","status":"stopped","stop_reason":"step_limit","note":"Stopped after 6 steps","steps":[{"type":"tool","text":"Looked","tasks":[{"id":"t","title":"T"}]}],"touched":[]}]}"#))
        #expect(runStatus(run.runs[0]).label == "Stopped at the limit")
        let inbox = try JSONDecoder().decode(InboxOut.self, from: decode(#"{"unread":3,"notifications":[{"id":3,"kind":"followed","task_id":"","note_id":"n1","task_title":"Brief","actor":null,"read":false,"at":""},{"id":2,"kind":"followed","task_id":"","note_id":"n2","task_title":"Plan","actor":null,"read":false,"at":""},{"id":1,"kind":"hologram","task_id":"t","task_title":"T","actor":null,"read":false,"at":""}]}"#))
        let rows = foldInbox(inbox.notifications)
        #expect(rows.count == 3) // two notes aren't one subject
        #expect(rows.map { subject(task: $0.first.task_id, note: $0.first.note_id) } == [.note("n1"), .note("n2"), .task("t")])
        #expect(inboxText(rows[0]) == "Someone changed Brief")
        let c = try JSONDecoder().decode(Handoff.Comment.self, from: decode(#"{"id":"c","author":null,"body":"x","created_at":"","passage":{"text":"80 people","before":"for","changed":true}}"#))
        #expect(c.passage == Passage(text: "80 people", changed: true))
        // A block kind this version doesn't know still reads, so its message shows.
        let blocks = try JSONDecoder().decode([Block].self, from: decode(#"[{"type":"images","data":{"images":[{"src":"/api/image?u=1","page":"https://a.b","host":"a.b"}]}},{"type":"hologram","data":[1]}]"#))
        #expect(blocks.map(\.images.count) == [1, 0])
        #expect(try JSONDecoder().decode([Block].self, from: JSONEncoder().encode(blocks)) == blocks)
    }

    @Test func theSessionStaysWithItsWorkspace() throws {
        let c = Client(base: URL(string: "http://acme.localhost:80")!, cookie: "secret")
        #expect(try c.urlRequest("GET", "/api/files/1?x=2").url?.absoluteString == "http://acme.localhost:80/api/files/1?x=2")
        for elsewhere in ["https://evil.example/a", "//evil.example/a", "http://acme.localhost:81/a", "https://acme.localhost:80/a"] {
            #expect(throws: URLError.self) { try c.urlRequest("GET", elsewhere) }
        }
    }
}

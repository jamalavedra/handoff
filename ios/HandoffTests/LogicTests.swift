import Foundation
import Testing
@testable import Handoff

private let now = isoDay("2026-10-13")! // a Tuesday
private let ana = MemberRef(id: "ana", name: "Ana Ruiz", kind: "human"), bot = MemberRef(id: "bot", name: "Legal bot", kind: "agent")
private let stage = Property(id: "s", name: "Stage", type: "select", options: ["Lead", "Won"])
private let owner = Property(id: "o", name: "Owner", type: "person")
private let ctx = ListContext(properties: [stage, owner], people: [ana], now: now, weekStart: 2)
private func ids(_ gs: [TaskGroup]) -> [String] { gs.map { $0.key + ":" + $0.tasks.map(\.id).joined() } }

struct ListTests {
    let tasks = [
        makeTask("a", title: "Beta 10", due: "2026-10-12", props: ["Stage": .text("Lead")]),
        makeTask("b", title: "beta 9", status: "in_progress", priority: 0, due: "2026-10-18"),
        makeTask("c", title: "Alpha", status: "done", assignee: bot, props: ["Owner": .member(ana)]),
        makeTask("d", title: "Call", due: "2026-10-13"),
    ]

    @Test(arguments: [("overdue", "a"), ("today", "ad"), ("this_week", "abd"), ("next_week", ""), ("none", "c"), ("nonsense", "")])
    func filtersByDue(_ due: String, _ want: String) {
        var f = ViewFilter(); f.due = [due]
        #expect(filterTasks(tasks, f, ctx).map(\.id).joined() == want)
    }

    @Test func filtersByStatusPriorityPropertyAndWords() {
        var f = ViewFilter(); f.status = ["open"]
        #expect(filterTasks(tasks, f, ctx).map(\.id) == ["a", "c", "d"]) // closed ones pass: they show only when asked for
        f = ViewFilter(); f.priority = [0]
        #expect(filterTasks(tasks, f, ctx).map(\.id) == ["b"])
        f = ViewFilter(); f.props = ["s": ["Lead"], "gone": ["x"]]
        #expect(filterTasks(tasks, f, ctx).map(\.id) == ["a"])
        f.props = ["s": [""]]
        #expect(filterTasks(tasks, f, ctx).map(\.id) == ["b", "c", "d"])
        #expect(filterTasks(tasks, ViewFilter(), ctx, query: " 9  BETA ").map(\.id) == ["b"])
    }

    @Test(arguments: [("manual", "abcd"), ("title", "cbad"), ("status", "badc"), ("due", "adbc")])
    func sorts(_ by: String, _ want: String) { #expect(sortTasks(tasks, by).map(\.id).joined() == want) }

    @Test func groupsKeepEmptyColumnsOnlyOnABoard() {
        var v = ViewConfig(); v.group_by = "s"
        #expect(ids(arrange(tasks, v, ctx)) == [":bcd", "Lead:a"])
        v.layout = "board"; v.columns = ["Won", "Lead"]
        #expect(ids(arrange(tasks, v, ctx)) == ["Won:", "Lead:a", ":bcd"])
        v.group_by = "deleted-property"; v.columns = []
        #expect(ids(arrange(tasks, v, ctx)) == ["open:ad", "in_progress:b", "done:c"])
    }

    @Test func groupsByPersonAndDate() {
        #expect(ids(groupTasks(tasks, "assignee", ctx)) == [":abd", "ana:", "bot:c"])
        #expect(ids(groupTasks(tasks, "due", ctx)) == ["overdue:a", "today:d", "upcoming:b", "none:c"])
        #expect(ids(groupTasks(tasks, "due:week", ctx)) == [":c", "2026-10-12:abd"])
        #expect(groupTasks(tasks, "due", ctx)[0].set == nil)
        #expect((groupTasks(tasks, "s", ctx)[0].set?["props"] as? [String: Any])?["Stage"] is NSNull)
    }

    @Test func readsAViewWithMissingParts() throws {
        let v = try JSONDecoder().decode(ViewConfig.self, from: Data(#"{"layout":"board","filter":{"due":["today"]},"visible":null}"#.utf8))
        #expect(v.layout == "board" && v.sort == "manual" && v.filter.due == ["today"] && v.visible == nil)
        #expect((v.json as? [String: Any])?["visible"] is NSNull)
    }
}

struct EditTests {
    @Test func inverseOfAPatch() {
        let t = makeTask("a", due: "2026-10-12", assignee: ana, props: ["Owner": .member(ana)])
        let back = inversePatch(t, ["due": "", "assignee": "", "props": ["Owner": "x", "Stage": "Lead"]])
        #expect(back["due"] as? String == "2026-10-12" && back["assignee"] as? String == "ana" && back.count == 3)
        #expect((back["props"] as? [String: Any])?["Owner"] as? String == "ana")
        #expect((back["props"] as? [String: Any])?["Stage"] is NSNull)
        let body = inversePatch(t, ["body": "new", "body_mode": "replace", "confirm": true])
        #expect(body["body"] as? String == "" && body["body_mode"] as? String == "replace" && body["confirm"] as? Bool == true)
        #expect(changedText(["due": "", "body": "x", "body_mode": "replace", "props": ["Stage": 1]]) == "Changed text, due date, Stage")
    }

    @Test func movesATodoWithinTheList() {
        let ts = ["a", "b", "c"].enumerated().map { Todo(id: $1, text: $1, done: false, position: $0) }
        #expect(moveTodo(ts, "a", to: 9).map(\.id) == ["b", "c", "a"])
        #expect(moveTodo(ts, "c", to: -1).map(\.position) == [0, 1, 2])
        #expect(moveTodo(ts, "zz", to: 0) == ts)
    }

    @Test func messagesCarryTheirFiles() {
        let img = Attachment(id: "1", name: "a[1].png", content_type: "image/png", size: 1, created_at: "")
        let pdf = Attachment(id: "2", name: "b.pdf", content_type: "application/pdf", size: 1, created_at: "")
        #expect(withFiles(" hi ", [img, pdf]) == "hi\n\n![a(1).png](/api/files/1)\n\n[b.pdf](/api/files/2)")
        #expect(withFiles("", [pdf]) == "[b.pdf](/api/files/2)")
        #expect([999, 1000, 999_500].map { sizeText($0) } == ["999 B", "1 KB", "1.0 MB"])
    }
}

struct ChatTests {
    @Test(arguments: [("", "a", 1), ("hi ", "hi @", 4), ("hi there", "hi @there", 4), ("abc", "ac", 1), ("@an", "@ann", 4), ("@ann", "@an", 3), ("a teh b", "a the b", 5)])
    func findsTheCaret(_ old: String, _ new: String, _ want: Int) { #expect(caretAfter(old, new) == want) }

    @Test func findsTheMentionBeingTyped() {
        #expect(mentionQuery("hi @leg", 7)?.start == 3)
        #expect(mentionQuery("@legal bot", 10)?.query == "legal bot")
        #expect(mentionQuery("@", 1)?.query == "")
        for (s, c) in [("ops@example", 11), ("hi there", 8), ("@a\nb", 4), ("@a  b", 5), ("", 0)] { #expect(mentionQuery(s, c) == nil) }
        #expect(replaceQuery("hi @le now", start: 3, caret: 6, with: "@Legal bot ") == "hi @Legal bot  now")
    }

    @Test func ranksNames() {
        let m = [bot, ana, MemberRef(id: "x", name: "Bo Liang", kind: "human")]
        #expect(matchMembers(m, "l").map(\.id) == ["bot", "x"])
        #expect(matchMembers(m, "bo").map(\.id) == ["x", "bot"])
        #expect(matchMembers(m, "").count == 3)
        #expect(matchMembers(m, "zz").isEmpty)
    }

    @Test func followsATurn() {
        let step = { (t: String) in LiveMessage(kind: "progress", task: "t", turn: t, agent: bot, step: ActivityStep(type: "tool", text: t)) }
        let one = advance(nil, step("1")), two = advance(one, step("1"))
        #expect(two?.steps.count == 2 && two?.agent == bot)
        #expect(advance(two, step("2"))?.steps.count == 1)
        #expect(advance(two, LiveMessage(kind: "progress", turn: "0", done: true)) == two)
        #expect(advance(two, LiveMessage(kind: "progress", turn: "1", done: true)) == nil)
    }

    @Test func sumsUpSteps() {
        let look = ActivityStep(type: "lookup", text: "x", tool: "ext_1__find", source: "Web search", query: "cakes")
        #expect(stepLine(look) == "Web search · “cakes”")
        #expect(stepSummary([look, ActivityStep(type: "write", text: "y", error: "no")]).label == "2 steps · 1 failed")
        #expect(stepSummary([look]).headline == "Looked up Web search")
        #expect(stepSummary([ActivityStep(type: "thought", text: "hm")]).headline == "Thought it through")
        #expect(stepSummary([ActivityStep(type: "tool", text: "", tool: "ask_person")]).headline == "Needs your input")
    }

    @Test func assistantHistoryCarriesTaskIds() {
        var m = AssistantMessage(mine: false, text: String(repeating: "é", count: 5000))
        m.steps = [ActivityStep(type: "write", text: "", tool: "create_tasks", tasks: (0..<12).map { TaskRef(id: "t\($0)", title: "") }), ActivityStep(type: "tool", text: "", tool: "get_task", tasks: [TaskRef(id: "read", title: "")])]
        let s = forServer(m)["content"] as! String
        #expect(s.utf8.count <= 8000 && s.hasSuffix("t9, and 2 more)") && !s.contains("read"))
        #expect(forServer(AssistantMessage(mine: true, text: "hi"))["content"] as? String == "hi")
    }

    @Test func snippets() {
        #expect(snippet("## **Hi** [Ana](/x)\n`there`") == "Hi Ana there")
        #expect(snippet("abcdef", max: 4) == "abc…")
    }
}

struct MarkdownTests {
    @Test func splitsBlocks() {
        let md = "# Title\nOne\ntwo\n\n- a\n  - [x] b\n1. c\n> q\n> r\n---\n```go\n# not a title\n```\n| A | B |\n|---|:-:|\n| 1 | x\\|y |\n| 2 |"
        #expect(markdownBlocks(md) == [
            .heading(1, "Title"), .text("One\ntwo"), .item(indent: 0, marker: "•", text: "a"), .item(indent: 1, marker: "[x]", text: "b"),
            .item(indent: 0, marker: "1.", text: "c"), .quote("q\nr"), .rule, .code("# not a title"), .table([["A", "B"], ["1", "x|y"], ["2", ""]]),
        ])
        #expect(markdownBlocks("").isEmpty)
        #expect(markdownBlocks("```\nopen") == [.code("open")])
        #expect(markdownBlocks("a | b\nno table") == [.text("a | b\nno table")])
    }

    @Test func showsOnlyTheWorkspacesOwnPictures() {
        #expect(markdownBlocks("see ![x](/api/files/1) ok") == [.text("see"), .image(name: "x", path: "/api/files/1"), .text("ok")])
        #expect(markdownBlocks("![x](https://evil.example/a.png)") == [.text("![x](https://evil.example/a.png)")])
    }

    @Test func marksMentions() {
        let s = "@Legal bot and a@Ana and @ana."
        #expect(mentionRanges(s, ["Legal", "Legal bot", "Ana", ""]).map { String(s[$0]) } == ["@Legal bot", "@ana"])
    }

    @Test func opensOnlyItsOwnLinks() {
        let base = URL(string: "https://acme.example.com")
        #expect(route(for: URL(string: "/tasks/acme-1")!, base: base) == .task("acme-1"))
        #expect(route(for: URL(string: "https://acme.example.com/notes/n1")!, base: base) == .note("n1"))
        #expect(route(for: URL(string: "https://other.example.com/tasks/1")!, base: base) == nil)
        #expect(route(for: URL(string: "handoff://tasks/acme-1")!, base: base) == .task("acme-1"))
        #expect(route(for: URL(string: "handoff://add")!, base: nil) == .add)
        #expect(route(for: URL(string: "/settings/x/y")!, base: base) == nil)
    }
}

struct InboxAndSidebarTests {
    private func note(_ id: Int64, _ kind: String, _ who: MemberRef?, read: Bool = false) -> Handoff.Notification {
        .init(id: id, kind: kind, task_id: "t", task_title: "Ship", actor: who, read: read, at: "")
    }

    @Test func foldsUnreadUpdates() {
        let rows = foldInbox([note(5, "agent_done", bot), note(4, "mention", ana), note(3, "agent_done", ana), note(2, "agent_done", bot, read: true)])
        #expect(rows.map(\.id) == [5, 4, 2] && rows[0].all.count == 2)
        #expect(inboxText(rows[0]) == "Legal bot and Ana Ruiz finished Ship")
        #expect(inboxText(InboxRow(first: note(1, "new_kind", nil), all: [note(1, "new_kind", nil)])) == "Someone updated Ship")
    }

    @Test func pinsAndMoves() {
        let item = { SidebarItem(kind: "project", id: $0) }
        var s = Sidebar(pins: [], sections: [SidebarSection(id: "projects", name: "Projects", collapsed: false, items: ["a", "b", "c"].map(item))])
        s.togglePin("b")
        s.nudge("c", by: -1)
        s.nudge("c", by: -1) // already first
        let ps = ["a", "b", "c"].map { Project(id: $0, name: $0, open_tasks: 0) }
        #expect(s.shown(ps).pins.map(\.id) == ["b"])
        #expect(s.shown(ps).sections[0].projects.map(\.id) == ["c", "a"])
        #expect(s.shown([]).pins.isEmpty)
        #expect(projectLines(s, ps).map(\.id) == ["pinned", "b", "section:projects", "c", "a"])
        // Before the sidebar arrives, the same projects have the same rows.
        #expect(projectLines(nil, ps).map(\.id) == ps.map(\.id))
        s.togglePin("b")
        #expect(projectLines(s, ps).allSatisfy { $0.title == nil })
        s.togglePin("b")
        #expect(s.pins.isEmpty)
    }

    @Test func describesRuns() {
        let r = Run(id: "1", task: TaskRef(id: "t", title: ""), agent: bot, trigger: "webhook", started_at: "2026-10-13T10:00:00Z", ended_at: "2026-10-13T11:05:00.5Z", status: "failed", steps: [], touched: [])
        #expect(runStatus(r).label == "Not delivered")
        #expect(runLine(r, now: isoTime("2026-10-13T12:00:00Z")!) == "Webhook · 2h ago · 1 h 5 min · Legal bot")
    }
}

struct SharedTextTests {
    @Test func makesATaskOfWhatWasShared() {
        #expect(sharedTask(said: ["Great article"], links: ["https://a.b/c"]) == ("Great article", "https://a.b/c"))
        #expect(sharedTask(said: ["https://a.b/c"], links: ["https://a.b/c"]) == ("", "https://a.b/c"))
        #expect(sharedTask(said: ["One\nTwo"], links: []) == ("One", "One\nTwo"))
        let long = String(repeating: "x", count: 200)
        #expect(sharedTask(said: [long], links: []).title.count == 120)
        #expect(sharedTask(said: [long], links: []).body == long)
        #expect(sharedTask(said: [], links: []) == ("", ""))
    }
}

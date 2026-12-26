import Foundation
import Network

// StubServer is a small workspace on this machine: enough of the JSON API for the app to run against,
// holding its state in memory. Everything runs on one queue.
final class StubServer {
    typealias JSON = [String: Any]
    let port: UInt16
    private let listener: NWListener
    private let queue = DispatchQueue(label: "stub")
    private var live: [NWConnection] = []

    private var role = "member"
    private var down = false
    private var tasks: [JSON] = []
    private var comments: [String: [JSON]] = [:]
    private var calls: [(name: String, input: JSON)] = []
    private var note: JSON = [:]
    private var nextID = 100

    static let ana: JSON = ["id": "ana", "name": "Ana Ruiz", "kind": "human"]
    static let leo: JSON = ["id": "leo", "name": "Leo Park", "kind": "human"]
    static let bot: JSON = ["id": "bot", "name": "Scout", "kind": "agent", "emoji": "🧭"]
    static func day(_ n: Int) -> String {
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX")
        f.dateFormat = "yyyy-MM-dd"
        return f.string(from: Date(timeIntervalSinceNow: Double(n) * 86400))
    }
    static func time(_ minutesAgo: Double) -> String { ISO8601DateFormatter().string(from: Date(timeIntervalSinceNow: -minutesAgo * 60)) }

    init() throws {
        port = UInt16.random(in: 20000...60000)
        listener = try NWListener(using: .tcp, on: NWEndpoint.Port(rawValue: port)!)
        listener.newConnectionHandler = { [weak self] c in self?.accept(c) }
        seed()
        let ready = DispatchSemaphore(value: 0)
        listener.stateUpdateHandler = { if case .ready = $0 { ready.signal() } }
        listener.start(queue: queue)
        if ready.wait(timeout: .now() + 5) == .timedOut { throw URLError(.cannotConnectToHost) }
    }

    // ---- what tests do to it and ask of it ----

    func become(_ r: String) { queue.sync { role = r } }
    func setDown(_ d: Bool) { queue.sync { down = d; if d { live.forEach { $0.cancel() }; live = [] } } }
    func called(_ name: String) -> [JSON] { queue.sync { calls.filter { $0.name == name }.map(\.input) } }
    var log: String { queue.sync { calls.map { "\($0.name) \($0.input)" }.joined(separator: "\n") } }
    func task(_ id: String) -> JSON { queue.sync { tasks.first { $0["id"] as? String == id } ?? [:] } }
    func change(_ id: String, _ patch: JSON) { queue.sync { edit(id) { $0.merge(patch) { $1 } }; tell(["kind": "event", "task": id]) } }
    func progress(_ id: String, _ text: String) {
        queue.sync { tell(["kind": "progress", "task": id, "turn": "t1", "agent": Self.bot, "step": ["type": "lookup", "text": text, "source": "Web search", "query": text]]) }
    }
    func stop() { queue.sync { live.forEach { $0.cancel() } }; listener.cancel() }

    // ---- data ----

    private func seed() {
        func t(_ id: String, _ title: String, _ more: JSON) -> JSON {
            ["id": id, "title": title, "status": "open", "priority": 2, "project": "Launch", "project_id": "p1", "assignee": Self.ana, "labels": [], "blocked_by": [], "ready": true,
             "created_at": Self.time(3000), "updated_at": Self.time(60)].merging(more) { $1 }
        }
        tasks = [
            t("acme-1", "Pick a venue for the spring launch", ["due": Self.day(0), "priority": 1, "status": "in_progress", "assignee": Self.bot, "waiting_on": Self.ana, "agent_note": "Three places fit the budget. Which one should I book?",
               "body": "Room for **80 people**, near the station. Budget is in [the plan](https://example.com/plan).", "props": ["Stage": "Shortlist", "Budget": 4200],
               "todos": [["id": "td1", "text": "List places with room for 80", "done": true, "result": "6 found, 3 fit", "position": 0], ["id": "td2", "text": "Ask for quotes", "done": true, "position": 1], ["id": "td3", "text": "Book: by Friday", "done": false, "position": 2]],
               "todo_progress": ["done": 2, "total": 3], "related": [["id": "acme-2", "title": "Send the invitations", "status": "open"]]]),
            t("acme-2", "Send the invitations", ["due": Self.day(0)]),
            t("acme-3", "Reply to the press questions", ["due": Self.day(-2), "priority": 0]),
            t("acme-4", "Draft the announcement", ["due": Self.day(4), "claimed_by": Self.bot, "todo_progress": ["done": 1, "total": 4]]),
            t("acme-5", "Order name badges", ["assignee": Self.leo]),
            t("acme-6", "Write the weekly summary", ["assignee": Self.bot, "due": Self.day(3), "repeat": "weekly", "run_at": "09:00", "project": "Team", "project_id": "p2"]),
        ]
        comments["acme-1"] = [
            ["id": "c1", "author": Self.leo, "body": "@Ana Ruiz can we keep it walkable from the station?", "created_at": Self.time(50), "reactions": [["emoji": "👍", "count": 1, "mine": true, "by": ["Ana Ruiz"]]]],
            ["id": "c2", "author": Self.bot, "on_behalf_of": Self.ana, "body": "Three places fit:\n\n| Place | Room | Price |\n|---|---|---|\n| Dockside Hall | 90 | 3,800 |\n| The Foundry | 120 | 4,100 |\n| Garden Loft | 80 | 2,900 |\n\nWhich one should I book?",
             "created_at": Self.time(5), "reactions": [], "options": ["Dockside Hall", "The Foundry", "Keep looking"],
             "activity": [["type": "lookup", "text": "venues", "source": "Web search", "query": "event venues for 80 near the station"], ["type": "write", "text": "Ticked “Ask for quotes”", "tasks": [["id": "acme-1", "title": "Pick a venue for the spring launch"]]]]],
        ]
        note = ["id": "n1", "title": "Launch brief", "body": "# Goal\nShow the new app to **80 customers**.\n\n- [x] Date agreed\n- [ ] Speakers\n\n> Keep it short.", "project": "Launch", "project_id": "p1", "created_by": Self.ana, "updated_at": Self.time(300)]
    }

    private var projects: [JSON] {
        [["id": "p1", "name": "Launch", "emoji": "🚀", "open_tasks": 5, "visibility": "company", "properties": [["id": "s", "name": "Stage", "type": "select", "options": ["Shortlist", "Booked"]], ["id": "b", "name": "Budget", "type": "number"]]],
         ["id": "p2", "name": "Team", "open_tasks": 1, "visibility": "private"], ["id": "p3", "name": "Website", "emoji": "🌐", "open_tasks": 0, "visibility": "company"]]
    }
    private func edit(_ id: String?, _ f: (inout JSON) -> Void) {
        guard let i = tasks.firstIndex(where: { $0["id"] as? String == id }) else { return }
        f(&tasks[i])
        var todos = tasks[i]["todos"] as? [JSON] ?? []
        for j in todos.indices { todos[j]["position"] = j }
        tasks[i]["todos"] = todos
        if !todos.isEmpty { tasks[i]["todo_progress"] = ["done": todos.filter { $0["done"] as? Bool == true }.count, "total": todos.count] }
    }
    private func detail(_ id: String) -> JSON { ["task": tasks.first { $0["id"] as? String == id } ?? [:], "comments": comments[id] ?? [], "here": [], "events": []] }

    // ---- the tools ----

    private func tool(_ name: String, _ i: JSON) -> (Int, Any) {
        calls.append((name, i))
        let id = i["id"] as? String ?? ""
        if role == "guest", !["get_task", "comment", "react", "watch_task", "shared_tasks"].contains(name) { return (403, ["error": "guests can't do this"]) }
        switch name {
        case "search_tasks", "shared_tasks":
            var out = tasks.filter { $0["deleted_at"] == nil }
            if name == "shared_tasks" { return (200, ["tasks": [tasks[0]]]) }
            if i["include_done"] as? Bool != true { out = out.filter { !["done", "cancelled"].contains($0["status"] as! String) } }
            if i["assignee"] as? String == "me" { out = out.filter { ($0["assignee"] as? JSON)?["id"] as? String == "ana" || ($0["waiting_on"] as? JSON)?["id"] as? String == "ana" } }
            if let d = i["due_before"] as? String { out = out.filter { ($0["due"] as? String).map { $0 < d } ?? false } }
            if let p = i["project"] as? String { out = out.filter { $0["project_id"] as? String == p } }
            if i["repeating"] as? Bool == true { out = out.filter { $0["repeat"] != nil } }
            if let q = i["query"] as? String { out = out.filter { ($0["title"] as! String).localizedCaseInsensitiveContains(q) } }
            return (200, ["tasks": out])
        case "get_task": return (200, detail(id))
        case "create_tasks":
            var made: [JSON] = []
            for n in i["tasks"] as? [JSON] ?? [] {
                nextID += 1
                let p = projects.first { $0["id"] as? String == n["project"] as? String }
                let t: JSON = ["id": "acme-\(nextID)", "title": n["title"]!, "status": "open", "priority": n["priority"] ?? 2, "project": p?["name"] ?? "Inbox", "project_id": p?["id"] ?? "p0", "assignee": Self.ana, "labels": [], "blocked_by": [], "ready": true,
                               "due": n["due"] ?? NSNull(), "body": n["body"] ?? NSNull(), "created_at": Self.time(0), "updated_at": Self.time(0)]
                tasks.append(t)
                made.append(t)
            }
            return (200, ["tasks": made, "created": made.count])
        case "update_task":
            edit(id) { t in
                for (k, v) in i {
                    switch k {
                    case "id", "body_mode", "confirm": break
                    case "due", "repeat": t[k] = (v as? String)?.isEmpty == true ? nil : v
                    case "assignee": t[k] = [Self.ana, Self.leo, Self.bot].first { $0["id"] as? String == v as? String }
                    case "project": t["project_id"] = v; t["project"] = projects.first { $0["id"] as? String == v as? String }?["name"]
                    case "props": t[k] = (t[k] as? JSON ?? [:]).merging(v as? JSON ?? [:]) { $1 }.filter { !($0.value is NSNull) }
                    default: t[k] = v
                    }
                }
            }
            return (200, detail(id))
        case "close_task": edit(id) { $0["status"] = i["status"] as? String == "archived" ? "cancelled" : i["status"] }; return (200, ["task": detail(id)["task"]!, "unblocked": [], "event_id": 7])
        case "revert_change": if let last = calls.last(where: { $0.name == "close_task" }) { edit(last.input["id"] as? String) { $0["status"] = "open" } }; return (200, [:] as JSON)
        case "add_todos":
            nextID += 1
            edit(i["task"] as? String) { $0["todos"] = ($0["todos"] as? [JSON] ?? []) + (i["items"] as! [String]).map { ["id": "td\(nextID)", "text": $0, "done": false, "position": 9] } }
            return (200, ["todos": (detail(i["task"] as! String)["task"] as! JSON)["todos"]!])
        case "update_todo", "remove_todo":
            guard let t = tasks.first(where: { ($0["todos"] as? [JSON] ?? []).contains { $0["id"] as? String == id } })?["id"] as? String else { return (404, ["error": "no todo"]) }
            edit(t) { t in
                var ts = t["todos"] as! [JSON]
                let at = ts.firstIndex { $0["id"] as? String == id }!
                var td = ts.remove(at: at)
                if name == "update_todo" {
                    for k in ["text", "done", "result"] { if let v = i[k] { td[k] = v } }
                    ts.insert(td, at: min(i["position"] as? Int ?? at, ts.count))
                }
                t["todos"] = ts
            }
            return (200, ["todos": (detail(t)["task"] as! JSON)["todos"]!])
        case "comment":
            nextID += 1
            var c: JSON = ["id": "c\(nextID)", "author": Self.ana, "body": i["body"]!, "created_at": Self.time(0), "reactions": []]
            if let r = comments[id]?.first(where: { $0["id"] as? String == i["reply_to"] as? String }) { c["reply_to"] = ["id": r["id"]!, "author": r["author"]!, "excerpt": r["body"]!] }
            comments[id, default: []].append(c)
            edit(id) { $0["waiting_on"] = nil }
            return (200, detail(id))
        case "react":
            for (t, cs) in comments { if let at = cs.firstIndex(where: { $0["id"] as? String == i["comment"] as? String }) { comments[t]![at]["reactions"] = [["emoji": i["emoji"]!, "count": 1, "mine": true, "by": ["Ana Ruiz"]]] } }
            return (200, ["added": true])
        case "list_members": return (200, ["members": [Self.ana, Self.leo, Self.bot].map { $0.merging(["status": "active"]) { $1 } }])
        case "list_projects": return (200, ["projects": projects])
        case "get_sidebar": return (200, ["pins": [["kind": "project", "id": "p2"]], "sections": [["id": "projects", "name": "Projects", "collapsed": false, "items": ["p1", "p2", "p3"].map { ["kind": "project", "id": $0] }]]])
        case "set_sidebar": return (200, i)
        case "list_views": return (200, ["views": [["id": "v1", "name": "Pipeline", "project_id": "p1", "shared": true, "config": ["layout": "board", "group_by": "status", "filter": [:] as JSON, "visible": NSNull()]]]])
        case "save_view": return (200, i.merging(["id": "v2", "project_id": i["project"]!]) { $1 })
        case "inbox":
            return (200, ["notifications": [["id": 2, "kind": "mention", "task_id": "acme-1", "task_title": "Pick a venue for the spring launch", "actor": Self.leo, "excerpt": "can we keep it walkable from the station?", "read": false, "at": Self.time(50)],
                                            ["id": 1, "kind": "agent_done", "task_id": "acme-4", "task_title": "Draft the announcement", "actor": Self.bot, "read": true, "at": Self.time(1500)]], "unread": 1])
        case "list_notes": return (200, ["notes": [note]])
        case "get_note": return (200, ["note": note, "events": []])
        case "create_note": note = ["id": "n2", "title": i["title"]!, "project": "Launch", "project_id": "p1", "created_by": Self.ana, "updated_at": Self.time(0)]; return (200, ["note": note])
        case "update_note": for k in ["title", "body"] { if let v = i[k] { note[k] = v } }; return (200, ["note": note])
        case "search": return (200, ["tasks": (tool("search_tasks", i).1 as! JSON)["tasks"]!, "notes": [note], "people": [Self.leo], "projects": []])
        case "list_attachments": return (200, ["attachments": id.isEmpty && i["task"] as? String == "acme-1" ? [["id": "f1", "name": "Floor plan.pdf", "content_type": "application/pdf", "size": 184_000, "created_by": Self.leo, "created_at": Self.time(70)]] : []])
        case "list_automation_runs":
            return (200, ["runs": [["id": "r1", "task": ["id": "acme-6", "title": "Write the weekly summary"], "agent": Self.bot, "trigger": "schedule", "started_at": Self.time(3000), "ended_at": Self.time(2997), "status": "done",
                                    "steps": [["type": "tool", "text": "Read this week's closed tasks"], ["type": "write", "text": "Posted the summary"]], "touched": []]]])
        case "run_automation": return (200, ["message": "Scout is on it"])
        case "get_assistant": return (200, ["enabled": true, "agent": Self.bot])
        case "assistant_chat": return (200, ["reply": "One task is overdue: [Reply to the press questions](/tasks/acme-3), due two days ago.", "changed": false, "steps": [["type": "tool", "tool": "search_tasks", "summary": "Looked for overdue tasks"]]])
        case "list_approvals": return (200, ["approvals": []])
        case "watch_task": return (200, ["here": []])
        default: return (200, [:] as JSON)
        }
    }

    // ---- HTTP ----

    private func accept(_ c: NWConnection) {
        c.start(queue: queue)
        read(c, Data())
    }

    private func read(_ c: NWConnection, _ got: Data) {
        c.receive(minimumIncompleteLength: 1, maximumLength: 1 << 20) { [weak self] data, _, done, error in
            guard let self else { return }
            let all = got + (data ?? Data())
            guard let end = all.range(of: Data("\r\n\r\n".utf8)) else {
                if done || error != nil { c.cancel() } else { read(c, all) }
                return
            }
            let head = String(decoding: all[..<end.lowerBound], as: UTF8.self)
            let length = head.split(separator: "\r\n").first { $0.lowercased().hasPrefix("content-length:") }.flatMap { Int($0.split(separator: ":")[1].trimmingCharacters(in: .whitespaces)) } ?? 0
            let body = all[end.upperBound...]
            if body.count < length, !done, error == nil { read(c, all); return }
            answer(c, head, Data(body))
        }
    }

    private func answer(_ c: NWConnection, _ head: String, _ body: Data) {
        if down { c.cancel(); return }
        let path = String(head.split(separator: " ")[1])
        let signedIn = head.contains("handoff_session=good")
        let input = (try? JSONSerialization.jsonObject(with: body)) as? JSON ?? [:]
        var code = 200, out: Any = [:] as JSON
        switch path {
        case "/api/me":
            out = ["org": ["name": "Acme", "slug": "acme"], "member": signedIn ? ["id": "ana", "name": "Ana Ruiz", "email": "ana@example.com", "role": role] as Any : NSNull()] as JSON
        case "/api/app/redeem":
            if input["code"] as? String == "GOOD-CODE" { out = ["token": "good", "member": ["id": "ana", "name": "Ana Ruiz"]] as JSON } else { code = 400; out = ["error": "invalid or expired code"] }
        case "/api/app/push": out = ["fcm": NSNull(), "apns": false] as JSON
        case "/api/live" where signedIn:
            live.append(c)
            c.send(content: Data("HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\n\r\nretry: 3000\n\n".utf8), completion: .idempotent)
            return
        case _ where !signedIn: code = path.hasPrefix("/api/") ? 401 : 200; out = ["error": "sign in first"]
        case _ where path.hasPrefix("/api/tools/"): (code, out) = tool(String(path.dropFirst(11)), input)
        default: code = 404
        }
        let json = (try? JSONSerialization.data(withJSONObject: out)) ?? Data()
        c.send(content: Data("HTTP/1.1 \(code) X\r\nContent-Type: application/json\r\nContent-Length: \(json.count)\r\nConnection: close\r\n\r\n".utf8) + json, completion: .contentProcessed { _ in c.cancel() })
    }

    private func tell(_ m: JSON) {
        guard let json = try? JSONSerialization.data(withJSONObject: m) else { return }
        for c in live { c.send(content: Data("data: ".utf8) + json + Data("\n\n".utf8), completion: .idempotent) }
    }
}

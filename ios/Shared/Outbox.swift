import Foundation

// Pending is a task written on this phone that the server hasn't confirmed yet.
struct Pending: Codable, Identifiable {
    var id: String // its external_id: sending it twice still makes one task
    var base: String
    var member: String
    var title: String
    var due: String?
    var input: Data
    var created = Date()
    var error: String? // the server refused it; it waits for the person to drop it

    init(_ parsed: QuickParsed, body: String? = nil, session: SavedSession, id: String = "ios-\(UUID().uuidString)") {
        self.id = id
        base = session.base
        member = session.member?.id ?? ""
        title = parsed.title
        due = parsed.due
        var t: [String: Any] = ["title": parsed.title, "external_id": id]
        if let body, !body.isEmpty { t["body"] = body }
        if let v = parsed.due { t["due"] = v }
        if let v = parsed.assignee { t["assignee"] = v.id }
        if let v = parsed.project { t["project"] = v.id }
        if let v = parsed.priority { t["priority"] = v }
        if let v = parsed.repeat { t["repeat"] = v }
        input = (try? JSONSerialization.data(withJSONObject: t)) ?? Data()
    }
}

enum AddResult { case added(Task), queued }

// Outbox holds a file per pending task, so the app, the share sheet and Siri can all add to it at once.
enum Outbox {
    static var dir: URL { Storage.root.appendingPathComponent("outbox") }
    private static func file(_ id: String) -> URL { dir.appendingPathComponent(id + ".json") }

    static func save(_ p: Pending) throws { try Storage.write(try JSONEncoder().encode(p), to: file(p.id)) }
    static func remove(_ id: String) { try? FileManager.default.removeItem(at: file(id)) }

    // Only what this person wrote in this workspace: someone else may be signed in now.
    static func all(_ s: SavedSession) -> [Pending] {
        let files = (try? FileManager.default.contentsOfDirectory(at: dir, includingPropertiesForKeys: nil)) ?? []
        return files.compactMap { (try? Data(contentsOf: $0)).flatMap { try? JSONDecoder().decode(Pending.self, from: $0) } }
            .filter { $0.base == s.base && $0.member == s.member?.id }
            .sorted { $0.created < $1.created }
    }

    // add keeps the task before sending it, so nothing is lost if the send is cut short.
    static func add(_ p: Pending, _ s: SavedSession) async throws -> AddResult {
        try save(p)
        do {
            guard let t = try await send(p, s) else { return .queued }
            return .added(t)
        } catch {
            remove(p.id) // refused: the person is still looking at the form and can change it
            throw error
        }
    }

    // flush sends what waits, oldest first, and says how many went. It stops at the first that can't reach the server.
    static func flush(_ s: SavedSession) async -> Int {
        var sent = 0
        for var p in all(s) where p.error == nil {
            do {
                guard try await send(p, s) != nil else { return sent }
                sent += 1
            } catch {
                p.error = error.localizedDescription
                try? save(p)
            }
        }
        return sent
    }

    // send returns nil when the task has to wait (offline, signed out, a server error) and throws when it was refused.
    private static func send(_ p: Pending, _ s: SavedSession) async throws -> Task? {
        guard let c = s.client, let t = try JSONSerialization.jsonObject(with: p.input) as? [String: Any] else { return nil }
        do {
            let out: CreateTasksOut = try await c.tool("create_tasks", ["tasks": [t]])
            remove(p.id)
            return out.tasks.first
        } catch let e as APIError where (400..<500).contains(e.status) && ![401, 408, 429].contains(e.status) {
            throw e
        } catch {
            return nil
        }
    }
}

// quickAdd adds a task from outside the app: the share sheet, Siri, a shortcut or the Action Button.
func quickAdd(_ text: String, body: String? = nil, id: String = "ios-\(UUID().uuidString)") async throws -> (parsed: QuickParsed, result: AddResult) {
    guard let s = SavedSession.load(), s.member != nil, s.member?.role != "guest" else { throw APIError(status: 401, message: "Open Handoff and sign in first.") }
    let refs = cachedRefs()
    let parsed = parseQuickAdd(text, members: refs.members, projects: refs.projects)
    guard !parsed.title.isEmpty else { throw APIError(status: 400, message: "Say what the task is.") }
    return (parsed, try await Outbox.add(Pending(parsed, body: body, session: s, id: id), s))
}

// The names quick add understands, from the last time they were read.
func cachedRefs() -> (members: [QuickRef], projects: [QuickRef]) {
    let m: MembersOut? = Cache.read("list_members"), p: ProjectsOut? = Cache.read("list_projects")
    return (quickRefs(m), quickRefs(p))
}
func quickRefs(_ m: MembersOut?) -> [QuickRef] { people(m).map { QuickRef(id: $0.id, name: $0.name) } }
func quickRefs(_ p: ProjectsOut?) -> [QuickRef] { (p?.projects ?? []).map { QuickRef(id: $0.id, name: $0.name) } }
// The members work can be given to.
func people(_ m: MembersOut?) -> [MemberRef] { (m?.members ?? []).filter { $0.status != "removed" && $0.status != "revoked" }.map(\.ref) }

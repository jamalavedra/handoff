import SwiftUI
import WebKit
import WidgetKit

struct Toast: Identifiable, Equatable {
    let id = UUID()
    var text: String
    var undo: ((Client) async throws -> Void)?
    static func == (a: Toast, b: Toast) -> Bool { a.id == b.id }
}

// Session is who is signed in and what every screen shares: the workspace's people and projects, what
// changed elsewhere, tasks waiting to be sent, and messages with Undo.
@MainActor
final class Session: ObservableObject {
    // client exists once a workspace host is picked; signedIn once the session is verified.
    @Published var client: Client?
    @Published private(set) var me: Me?
    @Published private(set) var signedIn = false
    @Published private(set) var offline = false
    @Published private(set) var pending: [Pending] = []
    @Published private(set) var people: [MemberRef] = []
    @Published private(set) var projects: [Project] = []
    @Published private(set) var inbox = InboxOut(notifications: [], unread: 0)
    // Screens reload when these change: everything, or one task's page when only who's on it changed.
    @Published private(set) var version = 0
    @Published private var presence: [String: Int] = [:]
    // The agent at work right now, by task and by the assistant's turn.
    @Published private(set) var trails: [String: Trail] = [:]
    @Published var toast: Toast?
    let assistant = AssistantChat()
    let push = Push()

    private var live: Job<Void, Never>?
    private var refresh: Job<Void, Never>?

    var guest: Bool { me?.member?.role == "guest" }
    var meID: String? { me?.member?.id }
    var saved: SavedSession? { client.map { SavedSession(base: $0.base.absoluteString, token: $0.cookie, member: me?.member) } }
    func project(_ id: String?) -> Project? { projects.first { $0.id == id } }
    func taskVersion(_ id: String) -> Int { version + presence[id, default: 0] }

    init() {
        #if DEBUG
        // UI tests start from a phone nobody has signed in on.
        if ProcessInfo.processInfo.arguments.contains("-reset") { Keychain.clear(); Cache.clear(); try? FileManager.default.removeItem(at: Outbox.dir) }
        #endif
        guard let s = SavedSession.load(), let c = s.client else { return }
        client = c
        guard let member = s.member else { return }
        // Open on what was there last time; the server is asked right after, and may be out of reach.
        me = Cache.read("me") ?? Me(member: member)
        signedIn = true
        people = Handoff.people(Cache.read("list_members"))
        projects = Cache.read("list_projects", as: ProjectsOut.self)?.projects ?? []
        pending = Outbox.all(s)
    }

    // ---- signing in and out ----

    func chooseWorkspace(_ base: URL) { client = Client(base: base) }

    func didSignIn(token: String) async {
        guard let c = client else { return }
        client = Client(base: c.base, cookie: token)
        await verify()
        if signedIn { start() }
    }

    private func verify() async {
        guard let c = client, !c.cookie.isEmpty else { return }
        do {
            let m: Me = try await c.get("/api/me")
            guard client?.cookie == c.cookie else { return }
            guard m.member != nil else { return signOut(serverCall: false) } // the session is over
            me = m
            signedIn = true
            reached(true)
            Cache.write(m, "me")
            saved?.save()
        } catch { _ = explain(error) }
    }

    func signOut(serverCall: Bool = true) {
        stop()
        push.end()
        if serverCall, let c = client {
            let token = push.token
            Job {
                if let token { let _: Ignored? = try? await c.tool("unregister_device", ["token": token]) }
                let _: Ignored? = try? await c.request("POST", "/api/logout")
            }
        }
        // Tasks still waiting to be sent stay on the phone, for when this person signs in again.
        Keychain.clear()
        Cache.clear()
        URLCache.shared.removeAllCachedResponses()
        try? FileManager.default.removeItem(at: Storage.opened)
        client = nil; me = nil; signedIn = false
        people = []; projects = []; pending = []; trails = [:]
        inbox = InboxOut(notifications: [], unread: 0)
        assistant.reset()
        RemoteImage.cache.removeAllObjects()
        WidgetCenter.shared.reloadAllTimelines()
        // Drop the web sign-in cookie too so the next login starts clean.
        WKWebsiteDataStore.default().removeData(ofTypes: [WKWebsiteDataTypeCookies], modifiedSince: .distantPast) {}
    }

    // reached notes whether the server answers. Publishing only real changes keeps an open menu from being redrawn under a finger.
    fileprivate func reached(_ yes: Bool) { if offline == yes { offline = !yes } }

    // ---- while the app is open ----

    func start() {
        guard signedIn, live == nil else { return }
        live = Job { [weak self] in
            await self?.verify()
            await self?.push.refresh(self)
            await self?.listen()
        }
    }

    func stop() {
        live?.cancel()
        live = nil
        WidgetCenter.shared.reloadAllTimelines()
    }

    // changed makes every open screen read again.
    func changed() { version += 1 }

    // listen follows /api/live, which says what changed; it reconnects for as long as the app is open.
    private func listen() async {
        var lost = false
        while !Job<Never, Never>.isCancelled {
            var connected = false
            if let c = client, let req = try? c.urlRequest("GET", "/api/live", timeout: 60) {
                do {
                    let (bytes, res) = try await URLSession.shared.bytes(for: req)
                    let code = (res as? HTTPURLResponse)?.statusCode ?? -1
                    guard code == 200 else { throw APIError(status: code, message: "live updates: \(code)") }
                    connected = true
                    reached(true)
                    await flush()
                    if lost { changed() }
                    for try await line in bytes.lines where line.hasPrefix("data:") {
                        if let m = try? JSONDecoder().decode(LiveMessage.self, from: Data(line.dropFirst(5).utf8)) { hear(m) }
                    }
                } catch {
                    // A stream that ends says nothing about the connection; failing to open one does.
                    if !connected { _ = explain(error) }
                }
            }
            lost = true
            if !trails.isEmpty { trails = [:] }
            try? await Job.sleep(for: .seconds(3))
        }
    }

    private func hear(_ m: LiveMessage) {
        switch m.kind {
        case "progress":
            for key in [m.task, m.turn].compactMap({ $0 }) where !key.isEmpty { trails[key] = advance(trails[key], m) }
        case "presence":
            if let t = m.task, !t.isEmpty { presence[t, default: 0] += 1 }
        default:
            refresh?.cancel()
            refresh = Job {
                try? await Job.sleep(for: .milliseconds(150))
                if !Job<Never, Never>.isCancelled { changed() }
            }
        }
    }

    // loadShared reads what several screens use. Guests may ask for none of it.
    func loadShared() async {
        guard let c = client, signedIn, !guest else { return }
        async let members = try? c.tool("list_members") as MembersOut
        async let list = try? c.tool("list_projects") as ProjectsOut
        async let mail = try? c.tool("inbox", ["limit": 200]) as InboxOut
        let got = await (members: members, list: list, mail: mail)
        guard client?.cookie == c.cookie else { return } // signed out meanwhile
        if let m = got.members { Cache.write(m, "list_members"); if people != Handoff.people(m) { people = Handoff.people(m) } }
        if let p = got.list { Cache.write(p, "list_projects"); if projects != p.projects { projects = p.projects } }
        if let i = got.mail { Cache.write(i, "inbox"); if inbox != i { inbox = i } } else if inbox.notifications.isEmpty { inbox = Cache.read("inbox") ?? inbox }
    }

    // ---- tasks written here ----

    func add(_ p: Pending) async throws {
        guard let s = saved else { return }
        let result = try await Outbox.add(p, s)
        pending = Outbox.all(s)
        if case .queued = result { toast = Toast(text: "Saved on this phone. It's sent when you're back online.") }
        changed()
    }
    func flush() async {
        guard let s = saved, s.member != nil else { return }
        let sent = await Outbox.flush(s)
        pending = Outbox.all(s)
        if sent > 0 { changed() }
    }
    func drop(_ p: Pending) {
        Outbox.remove(p.id)
        pending.removeAll { $0.id == p.id }
    }

    // ---- changes ----

    // explain turns an error into what to tell the person, or nil when there's nothing to say.
    func explain(_ error: Error) -> String? {
        if error is CancellationError || (error as? URLError)?.code == .cancelled { return nil }
        if let e = error as? APIError {
            if e.unauthorized { signOut(serverCall: false); return nil }
            return e.message
        }
        if error is URLError { reached(false); return "Can't reach \(client?.base.host ?? "the server"). Check your connection." }
        return error.localizedDescription
    }

    // act makes a change, says why if it fails, and refreshes what's on screen.
    @discardableResult
    func act<T>(_ op: (Client) async throws -> T) async -> T? {
        guard let c = client else { return nil }
        do {
            let out = try await op(c)
            reached(true)
            changed()
            return out
        } catch {
            if let text = explain(error) { toast = Toast(text: text) }
            return nil
        }
    }

    // save changes a task, with Undo putting its old values back.
    @discardableResult
    func save(_ t: Task, _ patch: [String: Any], message: String? = nil) async -> Bool {
        if let status = patch["status"] as? String, status == "done" || status == "cancelled" { return await close(t, status) }
        let back = inversePatch(t, patch)
        guard await act({ c in try await Session.update(c, t.id, patch) }) != nil else { return false }
        toast = Toast(text: message ?? changedText(patch)) { c in try await Session.update(c, t.id, back) }
        return true
    }

    private static func update(_ c: Client, _ id: String, _ patch: [String: Any]) async throws {
        var patch = patch
        if let status = patch["status"] as? String, status == "done" || status == "cancelled" {
            patch["status"] = nil
            if !patch.isEmpty { let _: Ignored = try await c.tool("update_task", patch.merging(["id": id]) { $1 }) }
            let _: Ignored = try await c.tool("close_task", ["id": id, "status": status, "today": isoDate(.now)])
        } else {
            let _: Ignored = try await c.tool("update_task", patch.merging(["id": id]) { $1 })
        }
    }

    @discardableResult
    func close(_ t: Task, _ status: String) async -> Bool {
        guard let out = await act({ c in try await c.tool("close_task", ["id": t.id, "status": status, "today": isoDate(.now)]) as CloseOut }) else { return false }
        let next = out.next?.due.map { " · next \(dueText($0))" } ?? ""
        toast = Toast(text: (status == "done" ? "Task completed" : "Task archived") + next) { c in
            // Reverting reopens the task and takes back the next occurrence, if nobody has touched it.
            let _: Ignored = try await c.tool("revert_change", ["event_id": out.event_id])
        }
        return true
    }

    func toggleDone(_ t: Task) async { if t.closed { await save(t, ["status": "open"], message: "Task reopened") } else { await close(t, "done") } }

    func undo(_ t: Toast) async {
        toast = nil
        guard let undo = t.undo else { return }
        await act(undo)
    }
}

// Loader is one read a screen shows: the last answer at once, then the server's.
@MainActor
final class Loader<T: Codable>: ObservableObject {
    @Published var value: T?
    @Published private(set) var error: String?
    private var key = "", turn = 0

    private func same(_ a: T?, _ b: T) -> Bool {
        let e = JSONEncoder()
        e.outputFormatting = .sortedKeys
        guard let a, let x = try? e.encode(a), let y = try? e.encode(b) else { return false }
        return x == y
    }

    func load(_ session: Session, _ key: String, _ fetch: (Client) async throws -> T) async {
        guard let c = session.client else { return }
        if key != self.key { self.key = key; value = Cache.read(key) }
        turn += 1
        let mine = turn
        do {
            let v = try await fetch(c)
            // A newer read is on its way, or someone signed out while this one was: it's not theirs to keep.
            guard mine == turn, session.client?.cookie == c.cookie else { return }
            session.reached(true)
            if error != nil { error = nil }
            // The same answer again changes nothing on screen.
            if value == nil || !same(value, v) { value = v; Cache.write(v, key) }
        } catch {
            guard mine == turn else { return }
            // The banner says it's offline; what was there stays.
            let text = session.explain(error)
            let shown = error is URLError && value != nil ? nil : text ?? self.error
            if shown != self.error { self.error = shown }
        }
    }
}

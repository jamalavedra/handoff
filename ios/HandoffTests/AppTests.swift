import AppIntents
import Foundation
import Testing
@testable import Handoff

struct PushTests {
    @Test func opensTheTaskItCarries() {
        #expect(pushed(["aps": ["alert": "x"], "task": "acme-1", "kind": "mention"]) == .task("acme-1"))
        #expect(pushed(["task": "", "note": "n1", "kind": "followed"]) == .note("n1"))
        #expect(pushed(["task": "", "kind": "a new kind"]) == nil)
        #expect(pushed([:]) == nil)
    }
}

@MainActor struct RouterTests {
    @Test func opensOverWhateverShows() {
        let r = Router()
        r.sheet = .more
        r.open(.task("a"))
        r.open(.task("a")) // a second tap on the same notification
        #expect(r.sheet == nil && r.paths[.tasks] == [.task("a")])
        r.tab = .inbox
        r.open(.today)
        #expect(r.tab == .tasks && r.paths[.tasks] == [] && r.today == 1)
        r.open(.add)
        #expect(r.sheet == .add)
    }
}

// In the same suite as the outbox: they share the fake network and the phone's one session.
extension OutboxTests {
    @Test func siriAddsATaskWithTheSharedSession() async throws {
        let before = Keychain.load()
        defer { if let before { Keychain.save(before) } else { Keychain.clear() } }
        Keychain.clear()
        await #expect(throws: APIError.self) { try await quickAdd("Call Bo") }

        ana.save()
        #expect(SavedSession.load()?.member?.id == "ana") // the keychain group every part of the app reads
        Cache.write(ProjectsOut(projects: [Project(id: "p1", name: "Sales", open_tasks: 0)]), "list_projects")
        nonisolated(unsafe) var sent: [String: Any] = [:]
        FakeNet.answer = { _, body in
            sent = (body["tasks"] as? [[String: Any]])?.first ?? [:]
            return .success((200, #"{"tasks":[{"id":"a","title":"T","status":"open","priority":2,"project":"Sales","ready":true}],"created":1}"#))
        }
        let intent = AddTaskIntent()
        intent.text = "Call Bo tomorrow #sales"
        _ = try await intent.perform()
        #expect(sent["title"] as? String == "Call Bo" && sent["project"] as? String == "p1")
        #expect(sent["due"] as? String == isoDate(addDays(.now, 1)))

        FakeNet.answer = { _, _ in .failure(URLError(.notConnectedToInternet)) }
        guard case .queued = try await quickAdd("Later").result else { Issue.record("should wait"); return }
        #expect(Outbox.all(ana).map(\.title) == ["Later"])
    }
}

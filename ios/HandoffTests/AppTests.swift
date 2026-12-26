import Foundation
import Testing
@testable import Handoff

struct PushTests {
    @Test func opensTheTaskItCarries() {
        #expect(pushedTask(["aps": ["alert": "x"], "task": "acme-1", "kind": "mention"]) == "acme-1")
        #expect(pushedTask(["task": ""]) == nil)
        #expect(pushedTask([:]) == nil)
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

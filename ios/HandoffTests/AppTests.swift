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

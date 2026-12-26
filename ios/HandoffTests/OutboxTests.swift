import Foundation
import Testing
@testable import Handoff

// FakeNet answers for http://outbox.test.
final class FakeNet: URLProtocol {
    nonisolated(unsafe) static var answer: (URLRequest, [String: Any]) -> Result<(Int, String), URLError> = { _, _ in .failure(URLError(.notConnectedToInternet)) }
    override class func canInit(with r: URLRequest) -> Bool { r.url?.host == "outbox.test" }
    override class func canonicalRequest(for r: URLRequest) -> URLRequest { r }
    override func stopLoading() {}
    override func startLoading() {
        var body = Data()
        if let s = request.httpBodyStream {
            s.open()
            var buf = [UInt8](repeating: 0, count: 4096)
            while case let n = s.read(&buf, maxLength: buf.count), n > 0 { body.append(contentsOf: buf[0..<n]) }
        }
        switch Self.answer(request, (try? JSONSerialization.jsonObject(with: body)) as? [String: Any] ?? [:]) {
        case .failure(let e): client?.urlProtocol(self, didFailWithError: e)
        case .success(let (code, text)):
            client?.urlProtocol(self, didReceive: HTTPURLResponse(url: request.url!, statusCode: code, httpVersion: nil, headerFields: nil)!, cacheStoragePolicy: .notAllowed)
            client?.urlProtocol(self, didLoad: Data(text.utf8))
            client?.urlProtocolDidFinishLoading(self)
        }
    }
}

@Suite(.serialized) final class OutboxTests {
    let ana = SavedSession(base: "http://outbox.test", token: "t", member: Member(id: "ana", name: "Ana"))
    let root = Storage.root

    init() {
        Storage.root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        URLProtocol.registerClass(FakeNet.self)
    }
    deinit {
        try? FileManager.default.removeItem(at: Storage.root)
        Storage.root = root
    }

    private func pending(_ title: String, _ who: SavedSession? = nil) -> Pending {
        Pending(QuickParsed(title: title, due: "2026-10-13"), session: who ?? ana)
    }
    private static let made = #"{"tasks":[{"id":"acme-1","title":"T","status":"open","priority":2,"project":"Inbox","ready":true}],"created":1}"#

    @Test func keepsATaskWrittenOfflineAndSendsItOnce() async throws {
        FakeNet.answer = { _, _ in .failure(URLError(.notConnectedToInternet)) }
        let p = pending("Buy milk")
        guard case .queued = try await Outbox.add(p, ana) else { Issue.record("should wait"); return }
        #expect(await Outbox.flush(ana) == 0)
        #expect(Outbox.all(ana).map(\.title) == ["Buy milk"])

        nonisolated(unsafe) var sent: [[String: Any]] = []
        FakeNet.answer = { r, body in
            #expect(r.url?.path == "/api/tools/create_tasks" && r.value(forHTTPHeaderField: "Cookie") == "handoff_session=t")
            sent += body["tasks"] as? [[String: Any]] ?? []
            return .success((200, Self.made))
        }
        #expect(await Outbox.flush(ana) == 1)
        #expect(await Outbox.flush(ana) == 0)
        #expect(sent.count == 1 && sent[0]["external_id"] as? String == p.id && sent[0]["due"] as? String == "2026-10-13")
        #expect(Outbox.all(ana).isEmpty)
    }

    @Test(arguments: [401, 429, 500, 503]) func waitsWhenTheServerCantTakeIt(_ code: Int) async throws {
        FakeNet.answer = { _, _ in .success((code, "{}")) }
        guard case .queued = try await Outbox.add(pending("x"), ana) else { Issue.record("should wait"); return }
        #expect(Outbox.all(ana).count == 1)
    }

    @Test func saysWhyATaskWasRefused() async throws {
        FakeNet.answer = { _, _ in .success((400, #"{"error":"no project \"Gone\""}"#)) }
        await #expect(throws: APIError.self) { try await Outbox.add(self.pending("x"), self.ana) }
        #expect(Outbox.all(ana).isEmpty) // still on the form
        try Outbox.save(pending("refused"))
        FakeNet.answer = { _, body in
            let title = ((body["tasks"] as? [[String: Any]])?.first?["title"] as? String)
            return title == "refused" ? .success((400, #"{"error":"no project \"Gone\""}"#)) : .success((200, Self.made))
        }
        try await Job.sleep(for: .milliseconds(5))
        try Outbox.save(pending("fine"))
        #expect(await Outbox.flush(ana) == 1) // one refusal doesn't hold up the rest
        #expect(Outbox.all(ana).map(\.error) == [#"no project "Gone""#])
        Outbox.remove(Outbox.all(ana)[0].id)
        #expect(Outbox.all(ana).isEmpty)
    }

    @Test func someoneElseNeverSendsOrSeesIt() async throws {
        try Outbox.save(pending("Ana's"))
        FakeNet.answer = { _, _ in .success((200, Self.made)) }
        for other in [SavedSession(base: ana.base, token: "t", member: Member(id: "bo", name: "Bo")), SavedSession(base: "http://other.test", token: "t", member: ana.member)] {
            #expect(Outbox.all(other).isEmpty)
            #expect(await Outbox.flush(other) == 0)
        }
        #expect(Outbox.all(ana).count == 1)
    }

    @Test func cacheKeepsTheLastAnswer() {
        Cache.write(TasksOut(tasks: [makeTask("a")]), "k")
        #expect(Cache.read("k", as: TasksOut.self)?.tasks.map(\.id) == ["a"])
        #expect(Cache.read("other", as: TasksOut.self) == nil)
        #expect(Cache.read("k", as: InboxOut.self) == nil) // a different shape reads as nothing
        Cache.clear()
        #expect(Cache.read("k", as: TasksOut.self) == nil)
    }
}

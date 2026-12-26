import CryptoKit
import Foundation

struct APIError: LocalizedError {
    var status: Int
    var message: String
    var errorDescription: String? { message }
    var unauthorized: Bool { status == 401 } // 403 is a permission error, not an expired session
}

// Thin wrapper over the JSON API the web app uses: session cookie + X-Handoff CSRF header.
struct Client {
    var base: URL
    var cookie = ""

    func urlRequest(_ method: String, _ path: String, timeout: TimeInterval = 30) throws -> URLRequest {
        // The session only ever goes to the workspace itself, whatever address a message holds.
        guard let url = URL(string: path, relativeTo: base), url.host == base.host, url.port == base.port, url.scheme == base.scheme else {
            throw URLError(.badURL)
        }
        var req = URLRequest(url: url, timeoutInterval: timeout)
        req.httpMethod = method
        req.httpShouldHandleCookies = false
        req.setValue("1", forHTTPHeaderField: "X-Handoff")
        if !cookie.isEmpty { req.setValue("handoff_session=\(cookie)", forHTTPHeaderField: "Cookie") }
        return req
    }

    func data(_ req: URLRequest) async throws -> Data {
        let (data, res) = try await URLSession.shared.data(for: req)
        let code = (res as? HTTPURLResponse)?.statusCode ?? -1
        guard (200...299).contains(code) else {
            let msg = (try? JSONSerialization.jsonObject(with: data)) as? [String: Any]
            throw APIError(status: code, message: msg?["error"] as? String ?? HTTPURLResponse.localizedString(forStatusCode: code))
        }
        return data
    }

    func request<T: Decodable>(_ method: String, _ path: String, _ body: [String: Any]? = nil, timeout: TimeInterval = 30) async throws -> T {
        var req = try urlRequest(method, path, timeout: timeout)
        if let body {
            req.setValue("application/json", forHTTPHeaderField: "Content-Type")
            req.httpBody = try JSONSerialization.data(withJSONObject: body)
        }
        return try JSONDecoder().decode(T.self, from: try await data(req))
    }

    func get<T: Decodable>(_ path: String) async throws -> T { try await request("GET", path) }
    func tool<T: Decodable>(_ name: String, _ input: [String: Any] = [:], timeout: TimeInterval = 30) async throws -> T {
        try await request("POST", "/api/tools/\(name)", input, timeout: timeout)
    }

    // Every page of a task list: the server returns at most 500 at a time.
    func allTasks(_ input: [String: Any]) async throws -> TasksOut {
        var all: [Task] = []
        while true {
            let page: TasksOut = try await tool("search_tasks", input.merging(["limit": 500, "offset": all.count]) { $1 })
            all += page.tasks
            if page.tasks.count < 500 { return TasksOut(tasks: all) }
        }
    }

    func upload(_ parent: [String: String], name: String, data body: Data) async throws -> Attachment {
        var q = URLComponents()
        q.path = "/api/uploads"
        q.queryItems = parent.map { URLQueryItem(name: $0.key, value: $0.value) } + [URLQueryItem(name: "name", value: name)]
        // URLComponents leaves "+" alone, which the server reads as a space.
        let path = (q.string ?? "").replacingOccurrences(of: "+", with: "%2B")
        var req = try urlRequest("POST", path, timeout: 120)
        req.httpBody = body
        req.setValue("application/octet-stream", forHTTPHeaderField: "Content-Type")
        return try JSONDecoder().decode(Attachment.self, from: try await data(req))
    }
}

let appGroup = "group.app.handoff.ios"

// SavedSession is who is signed in, shared with the widgets, the share sheet and Siri.
struct SavedSession: Codable {
    var base: String
    var token: String
    var member: Member?
    var client: Client? { URL(string: base).map { Client(base: $0, cookie: token) } }

    static func load() -> SavedSession? {
        Keychain.load().flatMap { try? JSONDecoder().decode(SavedSession.self, from: $0) }
    }
    func save() { if let d = try? JSONEncoder().encode(self) { Keychain.save(d) } }
}

enum Keychain {
    private static let query: [String: Any] = [
        kSecClass as String: kSecClassGenericPassword,
        kSecAttrService as String: "app.handoff.ios",
        kSecAttrAccount as String: "session",
        kSecAttrAccessGroup as String: appGroup,
    ]
    static func save(_ data: Data) {
        SecItemDelete(query as CFDictionary)
        var q = query
        q[kSecValueData as String] = data
        // Widgets refresh while the phone is locked; the session never leaves this device.
        q[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
        SecItemAdd(q as CFDictionary, nil)
    }
    static func load() -> Data? {
        var q = query
        q[kSecReturnData as String] = true
        var out: CFTypeRef?
        guard SecItemCopyMatching(q as CFDictionary, &out) == errSecSuccess else { return nil }
        return out as? Data
    }
    static func clear() { SecItemDelete(query as CFDictionary) }
}

// Where the app and its extensions keep files. Tests point it elsewhere.
enum Storage {
    static var root: URL = FileManager.default.containerURL(forSecurityApplicationGroupIdentifier: appGroup)
        ?? FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]

    // Files someone opened to look at. They go when the person signs out.
    static let opened = FileManager.default.temporaryDirectory.appendingPathComponent("opened")

    static func write(_ data: Data, to url: URL) throws {
        try FileManager.default.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
        #if os(iOS)
        try data.write(to: url, options: [.atomic, .completeFileProtectionUntilFirstUserAuthentication])
        #else
        try data.write(to: url, options: .atomic)
        #endif
    }
}

// Cache keeps the last answer to each read, so lists show at once and offline. The system may empty it.
enum Cache {
    static var dir: URL { Storage.root.appendingPathComponent("Library/Caches/answers") }
    private static func file(_ key: String) -> URL {
        dir.appendingPathComponent(SHA256.hash(data: Data(key.utf8)).map { String(format: "%02x", $0) }.joined())
    }
    static func write<T: Encodable>(_ value: T, _ key: String) {
        if let d = try? JSONEncoder().encode(value) { try? Storage.write(d, to: file(key)) }
    }
    static func read<T: Decodable>(_ key: String, as _: T.Type = T.self) -> T? {
        (try? Data(contentsOf: file(key))).flatMap { try? JSONDecoder().decode(T.self, from: $0) }
    }
    static func clear() { try? FileManager.default.removeItem(at: dir) }
}

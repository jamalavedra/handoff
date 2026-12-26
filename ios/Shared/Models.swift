import Foundation

// `Task` is Handoff's own; this is Swift's.
typealias Job = _Concurrency.Task

// JSON mirrors web/src/lib.ts: the server speaks snake_case.
struct MemberRef: Codable, Hashable, Identifiable { var id, name, kind: String; var emoji: String?; var guest: Bool? }
struct Todo: Codable, Identifiable, Equatable { var id, text: String; var done: Bool; var result: String?; var position: Int }
struct TodoProgress: Codable, Equatable { var done, total: Int }
struct TaskRef: Codable, Hashable, Identifiable { var id, title: String; var status: String? }

// What a task can hold for a project's own property (a person as who they are).
enum PropValue: Codable, Equatable {
    case text(String), number(Double), list([String]), member(MemberRef)

    init(from decoder: Decoder) throws {
        let c = try decoder.singleValueContainer()
        if let v = try? c.decode(String.self) { self = .text(v) }
        else if let v = try? c.decode(Double.self) { self = .number(v) }
        else if let v = try? c.decode([String].self) { self = .list(v) }
        else { self = .member(try c.decode(MemberRef.self)) }
    }
    func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        switch self {
        case .text(let v): try c.encode(v)
        case .number(let v): try c.encode(v)
        case .list(let v): try c.encode(v)
        case .member(let v): try c.encode(v)
        }
    }
    // As update_task takes it.
    var raw: Any {
        switch self {
        case .text(let v): v
        case .number(let v): v
        case .list(let v): v
        case .member(let v): v.id
        }
    }
    // The values a filter or a group compares.
    var keys: [String] {
        switch self {
        case .text(let v): [v]
        case .number(let v): [v.formatted(.number.grouping(.never))]
        case .list(let v): v
        case .member(let v): [v.id]
        }
    }
}

struct Property: Codable, Identifiable, Equatable { var id, name, type: String; var options: [String]? }

struct Task: Codable, Identifiable, Equatable {
    var id: String
    var title: String
    var body: String?
    var status: String
    var priority: Int
    var project: String
    var project_id: String?
    var assignee: MemberRef?
    var due: String?
    var labels: [String]?
    var claimed_by: MemberRef?
    var waiting_on: MemberRef?
    var agent_note: String?
    var created_at: String?
    var updated_at: String?
    var deleted_at: String?
    var blocked_by: [String]?
    var related: [TaskRef]?
    var ready: Bool
    var unseen: Bool?
    var triage: String?
    var `repeat`: String?
    var run_at: String?
    var paused: Bool?
    var todos: [Todo]?
    var todo_progress: TodoProgress?
    var props: [String: PropValue]?

    var closed: Bool { status == "done" || status == "cancelled" }
    var agentWorking: Bool { !closed && deleted_at == nil && (claimed_by?.kind == "agent" || triage == "pending") }
}

struct Project: Codable, Identifiable, Equatable {
    var id, name: String
    var emoji: String?
    var open_tasks: Int
    var visibility: String?
    var properties: [Property]?
    var label: String { [emoji, name].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " ") }
}

struct ActivityStep: Codable, Equatable {
    var type, text: String
    var tool, source, query, error: String?
    var tasks: [TaskRef]?
}
struct Reaction: Codable, Equatable { var emoji: String; var count: Int; var mine: Bool?; var by: [String] }
struct ReplyRef: Codable, Equatable { var id: String; var author: MemberRef?; var excerpt: String; var deleted: Bool? }
struct BlockImage: Codable, Equatable { var src, page, host: String; var caption: String? }
struct Block: Codable, Equatable {
    var type: String
    var images: [BlockImage]
    enum Keys: String, CodingKey { case type, data }
    enum DataKeys: String, CodingKey { case images }
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: Keys.self)
        type = try c.decode(String.self, forKey: .type)
        images = (try? c.nestedContainer(keyedBy: DataKeys.self, forKey: .data).decodeIfPresent([BlockImage].self, forKey: .images)) ?? []
    }
    func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: Keys.self)
        try c.encode(type, forKey: .type)
        var d = c.nestedContainer(keyedBy: DataKeys.self, forKey: .data)
        try d.encode(images, forKey: .images)
    }
}
// The part of the task's text a message is about; changed when the text doesn't say it any more.
struct Passage: Codable, Equatable { var text: String; var changed: Bool? }
struct Comment: Codable, Identifiable, Equatable {
    var id: String
    var author: MemberRef?
    var on_behalf_of: MemberRef?
    var body: String
    var created_at: String
    var edited_at: String?
    var reactions: [Reaction]?
    var activity: [ActivityStep]?
    var options: [String]?
    var blocks: [Block]?
    var reply_to: ReplyRef?
    var passage: Passage?
}
struct Here: Codable, Equatable { var member: MemberRef; var typing: Bool? }
struct TaskDetail: Codable { var task: Task; var comments: [Comment]; var here: [Here]? }
struct TasksOut: Codable { var tasks: [Task] }
struct CloseOut: Codable { var task: Task; var next: Task?; var event_id: Int64 }
struct TodosOut: Codable { var todos: [Todo] }
struct ProjectsOut: Codable { var projects: [Project] }
struct CreateTasksOut: Codable { var tasks: [Task]; var created: Int }
struct Org: Codable, Equatable { var name, slug: String }
struct Member: Codable, Equatable { var id, name: String; var email: String?; var role: String? }
struct Me: Codable { var apex: Bool?; var org: Org?; var member: Member? }
struct MembersOut: Codable { var members: [MemberRow] }
struct MemberRow: Codable, Identifiable {
    var id, name, kind: String
    var emoji, status: String?
    var ref: MemberRef { MemberRef(id: id, name: name, kind: kind, emoji: emoji) }
}
struct Attachment: Codable, Identifiable, Equatable {
    var id, name, content_type: String
    var size: Int64
    var created_by: MemberRef?
    var created_at: String
    var isImage: Bool { content_type.hasPrefix("image/") }
    var path: String { "/api/files/\(id)" }
}
struct AttachmentsOut: Codable { var attachments: [Attachment] }

struct Note: Codable, Identifiable, Equatable {
    var id, title: String
    var body: String?
    var project, project_id: String
    var created_by, on_behalf_of, updated_by: MemberRef?
    var updated_at: String
    var deleted_at: String?
}
struct NotesOut: Codable { var notes: [Note] }
struct NoteOut: Codable { var note: Note }
struct SearchOut: Codable { var tasks: [Task]; var notes: [Note]; var people: [MemberRef]; var projects: [Project] }

struct Notification: Codable, Identifiable, Equatable {
    var id: Int64
    var kind: String
    var task_id: String // empty when it's about a note
    var note_id: String?
    var task_title: String
    var actor: MemberRef?
    var excerpt: String?
    var read: Bool
    var at: String
}
struct InboxOut: Codable, Equatable { var notifications: [Notification]; var unread: Int }

struct Run: Codable, Identifiable {
    var id: String
    var task: TaskRef
    var agent: MemberRef?
    var trigger, started_at: String
    var ended_at: String?
    var status: String
    var note: String?
    var steps: [ActivityStep]
    var touched: [TaskRef]
}
struct RunsOut: Codable { var runs: [Run] }

struct Approval: Codable, Identifiable { var id: String; var agent: MemberRef?; var action: String; var task: TaskRef?; var reason: String? }
struct ApprovalsOut: Codable { var approvals: [Approval] }

struct SidebarItem: Codable, Equatable { var kind, id: String }
struct SidebarSection: Codable, Equatable, Identifiable { var id, name: String; var collapsed: Bool; var items: [SidebarItem] }
struct Sidebar: Codable, Equatable { var pins: [SidebarItem]; var sections: [SidebarSection] }

struct AssistantStatus: Codable { var enabled: Bool; var agent: MemberRef? }
struct AssistantLookup: Codable, Equatable { var source, tool: String; var query: String? }
struct AssistantStep: Codable, Equatable {
    var type: String?
    var tool, summary: String
    var tasks: [TaskRef]?
    var error: String?
    var lookup: AssistantLookup?
}
struct AssistantReply: Codable { var reply: String; var steps: [AssistantStep]?; var blocks: [Block]?; var changed: Bool; var error: String? }

// POST /api/app/redeem: a code made in web Settings → Pair a device.
struct RedeemOut: Codable { var token: String; var member: Member }
// GET /api/app/push: which push services this server can send through.
struct PushOut: Codable { var apns: Bool }
// Answers whose content the app doesn't use.
struct Ignored: Codable { init() {}; init(from _: Decoder) throws {}; func encode(to _: Encoder) throws {} }
struct MessageOut: Codable { var message: String? }

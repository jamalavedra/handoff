import Foundation

// InboxRow is a notification with the unread updates about the same task folded into it (web/src/inbox.ts).
struct InboxRow: Identifiable {
    var first: Notification
    var all: [Notification]
    var id: Int64 { first.id }
}

func foldInbox(_ items: [Notification]) -> [InboxRow] {
    let ownRow: Set = ["mention", "assigned", "approval"]
    var rows: [InboxRow] = [], open: [String: Int] = [:]
    for n in items { // newest first
        let folds = !n.read && !ownRow.contains(n.kind)
        let about = n.note_id ?? n.task_id
        if folds, let i = open[about] { rows[i].all.append(n); continue }
        rows.append(InboxRow(first: n, all: [n]))
        if folds { open[about] = rows.count - 1 }
    }
    return rows
}

// subject is the page a notification or a push is about, if it names one.
func subject(task: String?, note: String?) -> Route? {
    if let note, !note.isEmpty { return .note(note) }
    if let task, !task.isEmpty { return .task(task) }
    return nil
}

func inboxText(_ row: InboxRow) -> String {
    let verbs = ["mention": "mentioned you in", "assigned": "assigned you", "approval": "needs your approval on", "agent_done": "finished", "followed": "changed", "due": "says it's due:"]
    var order: [String] = [], by: [String: [String]] = [:]
    for n in row.all {
        let verb = verbs[n.kind] ?? "updated", name = n.actor?.name ?? "Someone"
        if by[verb] == nil { order.append(verb) }
        if by[verb]?.contains(name) != true { by[verb, default: []].append(name) }
    }
    let list = { (xs: [String]) in xs.count < 3 ? xs.joined(separator: " and ") : "\(xs.prefix(2).joined(separator: ", ")) and \(xs.count - 2) more" }
    return order.map { "\(list(by[$0]!)) \($0)" }.joined(separator: ", ") + " \(row.first.task_title)"
}

extension Sidebar {
    func isPinned(_ id: String) -> Bool { pins.contains { $0.id == id } }
    mutating func togglePin(_ id: String) {
        if isPinned(id) { pins.removeAll { $0.id == id } } else { pins.append(SidebarItem(kind: "project", id: id)) }
    }
    // nudge moves a project one place among the ones shown around it: the pins, or its section's unpinned ones.
    mutating func nudge(_ id: String, by n: Int) {
        func shift(_ xs: [SidebarItem]) -> [SidebarItem] {
            guard let i = xs.firstIndex(where: { $0.id == id }), xs.indices.contains(i + n) else { return xs }
            var xs = xs
            xs.swapAt(i, i + n)
            return xs
        }
        if isPinned(id) { pins = shift(pins); return }
        guard let s = sections.firstIndex(where: { $0.items.contains { $0.id == id } }) else { return }
        sections[s].items = shift(sections[s].items.filter { !isPinned($0.id) }) + sections[s].items.filter { isPinned($0.id) }
    }
    // shown is what to draw: a pinned project only among the pins, and what isn't there left out.
    func shown(_ projects: [Project]) -> (pins: [Project], sections: [(section: SidebarSection, projects: [Project])]) {
        let look = { (xs: [SidebarItem]) in xs.compactMap { x in projects.first { $0.id == x.id } } }
        return (look(pins), sections.map { s in (s, look(s.items.filter { !isPinned($0.id) })) })
    }
}

// ProjectLine is a title or a project on the Projects page. They're one list, so a project keeps its row
// when the sidebar arrives or changes: a row that's replaced under a finger loses the tap.
struct ProjectLine: Identifiable, Equatable {
    var title: String?
    var project: Project?
    var id: String
}

func projectLines(_ sidebar: Sidebar?, _ projects: [Project]) -> [ProjectLine] {
    let row = { (p: Project) in ProjectLine(project: p, id: p.id) }
    guard let s = sidebar?.shown(projects) else { return projects.map(row) }
    var out = s.pins.isEmpty ? [] : [ProjectLine(title: "Pinned", id: "pinned")] + s.pins.map(row)
    for (section, projects) in s.sections where !projects.isEmpty {
        if !s.pins.isEmpty || s.sections.count > 1 { out.append(ProjectLine(title: section.name, id: "section:\(section.id)")) }
        out += projects.map(row)
    }
    return out
}

enum Tone { case good, plain, warn, bad }

func runStatus(_ r: Run) -> (label: String, tone: Tone) {
    let hook = r.trigger == "webhook"
    switch r.status {
    case "running": return (hook ? "Calling" : "Running", .plain)
    case "done": return (hook ? "Delivered" : "Finished", .good)
    case "asked_person": return ("Asked a person", .warn)
    case "stopped": return ("Stopped at the limit", .warn)
    default: return (hook ? "Not delivered" : "Failed", .bad)
    }
}

func runLine(_ r: Run, now: Date = .now) -> String {
    let trigger = ["schedule": "On schedule", "run_now": "Run now", "assigned": "Handed over", "webhook": "Webhook"][r.trigger] ?? r.trigger
    var took: String?
    if let end = r.ended_at.flatMap(isoTime), let start = isoTime(r.started_at) {
        let min = Int((end.timeIntervalSince(start) / 60).rounded())
        took = min < 1 ? "under a minute" : min < 60 ? "\(min) min" : "\(min / 60) h \(min % 60) min"
    }
    return [trigger, ago(r.started_at, now: now), took, r.agent?.name].compactMap { $0 }.joined(separator: " · ")
}

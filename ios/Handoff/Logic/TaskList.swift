import Foundation

// How a project's tasks are shown: a port of web/src/tasklist.ts, in the shape a saved view keeps (core.ViewConfig).
struct ViewFilter: Codable, Equatable {
    var status: [String] = []
    var priority: [Int] = []
    var due: [String] = []
    var props: [String: [String]] = [:]

    init() {}
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        status = try c.decodeIfPresent([String].self, forKey: .status) ?? []
        priority = try c.decodeIfPresent([Int].self, forKey: .priority) ?? []
        due = try c.decodeIfPresent([String].self, forKey: .due) ?? []
        props = try c.decodeIfPresent([String: [String]].self, forKey: .props) ?? [:]
    }
    subscript(prop id: String) -> [String] {
        get { props[id] ?? [] }
        set { props[id] = newValue.isEmpty ? nil : newValue }
    }
    var count: Int { status.count + priority.count + due.count + props.values.reduce(0) { $0 + $1.count } }
}

struct ViewConfig: Codable, Equatable {
    var layout = "list"
    var group_by = ""
    var sort = "manual"
    var filter = ViewFilter()
    var visible: [String]?
    var columns: [String] = []
    var show_done = false

    enum CodingKeys: String, CodingKey { case layout, group_by, sort, filter, visible, columns, show_done }
    init() {}
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        layout = try c.decodeIfPresent(String.self, forKey: .layout) ?? "list"
        group_by = try c.decodeIfPresent(String.self, forKey: .group_by) ?? ""
        sort = try c.decodeIfPresent(String.self, forKey: .sort).flatMap { $0.isEmpty ? nil : $0 } ?? "manual"
        filter = try c.decodeIfPresent(ViewFilter.self, forKey: .filter) ?? ViewFilter()
        visible = try c.decodeIfPresent([String].self, forKey: .visible)
        columns = try c.decodeIfPresent([String].self, forKey: .columns) ?? []
        show_done = try c.decodeIfPresent(Bool.self, forKey: .show_done) ?? false
    }
    func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(layout, forKey: .layout)
        try c.encode(group_by, forKey: .group_by)
        try c.encode(sort, forKey: .sort)
        try c.encode(filter, forKey: .filter)
        try c.encode(visible, forKey: .visible) // null means the layout's own, unlike none
        try c.encode(columns, forKey: .columns)
        try c.encode(show_done, forKey: .show_done)
    }
    // As save_view takes it.
    var json: Any { (try? JSONSerialization.jsonObject(with: JSONEncoder().encode(self))) ?? [:] }
}

struct SavedView: Codable, Identifiable, Equatable {
    var id, name: String
    var project_id: String?
    var shared: Bool
    var page: Bool?
    var config: ViewConfig
}
struct ViewsOut: Codable { var views: [SavedView] }

let sortLabels = [("manual", "Manual"), ("title", "Title"), ("status", "Status"), ("due", "Due date"), ("created", "Date added"), ("updated", "Last edited")]
let dueFilterLabels = [("today", "Today and overdue"), ("tomorrow", "Tomorrow"), ("this_week", "This week"), ("next_week", "Next week"), ("overdue", "Overdue"), ("none", "No date")]
let priorityLabels = ["Urgent", "High", "Normal", "Low", "Someday"]
func statusLabel(_ s: String) -> String {
    ["open": "Open", "in_progress": "In progress", "done": "Done", "cancelled": "Archived"][s] ?? s
}

func groupChoices(_ properties: [Property]) -> [(key: String, label: String)] {
    [("", "None"), ("status", "Status"), ("assignee", "Assignee"), ("due", "Due date")]
        + properties.filter { ["select", "person", "date"].contains($0.type) }.map { ($0.id, $0.name) }
}

struct ListContext {
    var properties: [Property] = []
    var people: [MemberRef] = []
    var now = Date()
    var weekStart = Calendar.current.firstWeekday // 1 is Sunday
}

private func weekOf(_ d: Date, _ first: Int) -> Date {
    let day = gregorian.startOfDay(for: d)
    return addDays(day, -((gregorian.component(.weekday, from: day) - first + 7) % 7))
}

func filterTasks(_ tasks: [Task], _ f: ViewFilter, _ ctx: ListContext = ListContext(), query: String = "") -> [Task] {
    let day = { (n: Int) in isoDate(addDays(ctx.now, n)) }
    let week = weekOf(ctx.now, ctx.weekStart)
    let dueIn = { (range: String, due: String?) -> Bool in
        guard let due else { return range == "none" }
        switch range {
        case "overdue": return due < day(0)
        case "today": return due <= day(0)
        case "tomorrow": return due == day(1)
        case "this_week": return due >= isoDate(week) && due < isoDate(addDays(week, 7))
        case "next_week": return due >= isoDate(addDays(week, 7)) && due < isoDate(addDays(week, 14))
        default: return false
        }
    }
    let words = query.lowercased().split(whereSeparator: \.isWhitespace)
    let props = ctx.properties.filter { f.props[$0.id]?.isEmpty == false }
    return tasks.filter { t in
        (f.status.isEmpty || t.closed || f.status.contains(t.status))
            && (f.priority.isEmpty || f.priority.contains(t.priority))
            && (f.due.isEmpty || f.due.contains { dueIn($0, t.due) })
            && props.allSatisfy { p in (t.props?[p.name]?.keys ?? [""]).contains { f.props[p.id]!.contains($0) } }
            && words.allSatisfy { t.title.lowercased().contains($0) }
    }
}

func sortTasks(_ tasks: [Task], _ sort: String) -> [Task] {
    let rank = ["in_progress": 0, "open": 1, "done": 2, "cancelled": 3]
    switch sort {
    case "title": return stable(tasks) { $0.title.localizedStandardCompare($1.title) == .orderedAscending }
    case "status": return stable(tasks) { rank[$0.status, default: 9] < rank[$1.status, default: 9] }
    case "due": return stable(tasks) { ($0.due ?? "~", $0.priority) < ($1.due ?? "~", $1.priority) }
    case "created": return stable(tasks) { ($0.created_at ?? "") > ($1.created_at ?? "") }
    case "updated": return stable(tasks) { ($0.updated_at ?? "") > ($1.updated_at ?? "") }
    default: return tasks
    }
}

// set is the change that puts a task in the group; a group without one takes no drops.
struct TaskGroup: Identifiable {
    var key, title: String
    var tasks: [Task] = []
    var set: [String: Any]?
    var id: String { key }
}

// groupTasks gives every option and person a group, even an empty one, so a board can take a card there.
func groupTasks(_ tasks: [Task], _ groupBy: String, _ ctx: ListContext = ListContext()) -> [TaskGroup] {
    let parts = groupBy.split(separator: ":", maxSplits: 1).map(String.init)
    let key = parts.first ?? "", unit = parts.count > 1 ? parts[1] : nil
    func put(_ groups: [TaskGroup], _ of: (Task) -> String) -> [TaskGroup] {
        let by = Dictionary(grouping: tasks, by: of)
        return groups.map { g in var g = g; g.tasks = by[g.key] ?? []; return g }
    }
    func byPerson(_ none: String, _ of: (Task) -> MemberRef?, _ set: (String) -> [String: Any]) -> [TaskGroup] {
        // Someone who has left still has a group while tasks name them.
        var all: [MemberRef] = []
        for m in ctx.people + tasks.compactMap(of) where !all.contains(where: { $0.id == m.id }) { all.append(m) }
        return put([TaskGroup(key: "", title: none, set: set(""))] + all.map { TaskGroup(key: $0.id, title: $0.name, set: set($0.id)) }) { of($0)?.id ?? "" }
    }
    func byDate(_ unit: String, _ none: String, _ of: (Task) -> String?, _ set: (String) -> [String: Any]) -> [TaskGroup] {
        let start = { (iso: String) -> Date? in
            guard let d = isoDay(iso) else { return nil }
            switch unit {
            case "week": return weekOf(d, ctx.weekStart)
            case "month": return gregorian.date(from: gregorian.dateComponents([.year, .month], from: d))
            default: return d
            }
        }
        let keyOf = { (t: Task) in of(t).flatMap(start).map(isoDate) ?? "" }
        let title = { (k: String) -> String in
            guard let d = isoDay(k) else { return k }
            return unit == "month" ? DateFormatter.monthYear.string(from: d) : unit == "week" ? "Week of \(DateFormatter.monthDayYear.string(from: d))" : DateFormatter.weekdayDate.string(from: d)
        }
        let keys = Set(tasks.map(keyOf)).subtracting([""]).sorted()
        return put([TaskGroup(key: "", title: none, set: set(""))] + keys.map { TaskGroup(key: $0, title: title($0), set: set($0)) }, keyOf)
    }

    if let p = ctx.properties.first(where: { $0.id == key }) {
        let set = { (v: String) -> [String: Any] in ["props": [p.name: v.isEmpty ? NSNull() : v as Any]] }
        let value = { (t: Task) in t.props?[p.name] }
        switch p.type {
        case "select":
            return put([TaskGroup(key: "", title: "No \(p.name)", set: set(""))] + (p.options ?? []).map { TaskGroup(key: $0, title: $0, set: set($0)) }) { value($0)?.keys.first ?? "" }
        case "person":
            return byPerson("No \(p.name)", { if case .member(let m)? = value($0) { return m }; return nil }, set)
        case "date":
            return byDate(unit ?? "week", "No \(p.name)", { value($0)?.keys.first }, set)
        default: break
        }
    }
    if key == "assignee" { return byPerson("Unassigned", \.assignee) { ["assignee": $0] } }
    if key == "due", let unit { return byDate(unit, "No date", \.due) { ["due": $0] } }
    let today = isoDate(ctx.now)
    if key == "due" {
        return put([
            TaskGroup(key: "overdue", title: "Overdue"),
            TaskGroup(key: "today", title: "Today", set: ["due": today]),
            TaskGroup(key: "upcoming", title: "Upcoming"),
            TaskGroup(key: "none", title: "No date", set: ["due": ""]),
        ]) { t in t.due.map { $0 < today ? "overdue" : $0 == today ? "today" : "upcoming" } ?? "none" }
    }
    // By status, and by anything that's gone (a deleted property): claimed work is being worked on.
    return put([
        TaskGroup(key: "open", title: "To do", set: ["status": "open"]),
        TaskGroup(key: "in_progress", title: "Working", set: ["status": "in_progress"]),
        TaskGroup(key: "done", title: "Done", set: ["status": "done"]),
    ]) { t in t.closed ? "done" : t.status == "in_progress" || t.claimed_by != nil ? "in_progress" : "open" }
}

// orderGroups applies the order people gave the groups; ones they haven't seen go last.
func orderGroups(_ groups: [TaskGroup], _ order: [String]) -> [TaskGroup] {
    stable(groups) { (order.firstIndex(of: $0.key) ?? order.count) < (order.firstIndex(of: $1.key) ?? order.count) }
}

// arrange filters, sorts and splits a list; a list drops empty groups and a board keeps them.
func arrange(_ tasks: [Task], _ v: ViewConfig, _ ctx: ListContext = ListContext(), query: String = "") -> [TaskGroup] {
    let shown = sortTasks(filterTasks(tasks, v.filter, ctx, query: query), v.sort)
    let board = v.layout == "board"
    if v.group_by.isEmpty && !board { return shown.isEmpty ? [] : [TaskGroup(key: "all", title: "", tasks: shown)] }
    let groups = orderGroups(groupTasks(shown, v.group_by.isEmpty ? "status" : v.group_by, ctx), v.columns)
    return board ? groups : groups.filter { !$0.tasks.isEmpty }
}

func propText(_ type: String, _ v: PropValue?) -> String {
    switch v {
    case nil: ""
    case .list(let xs): xs.joined(separator: ", ")
    case .member(let m): m.name
    case .number(let n): n.formatted()
    case .text(let s): type == "date" ? isoDay(s).map { DateFormatter.monthDayYear.string(from: $0) } ?? s : s
    }
}

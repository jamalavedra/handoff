import Foundation

// caretAfter finds where someone just typed, which SwiftUI's text field doesn't say: the end of what changed.
func caretAfter(_ old: String, _ new: String) -> Int {
    let a = Array(old), b = Array(new)
    let most = min(a.count, b.count)
    var head = 0
    while head < most, a[head] == b[head] { head += 1 }
    var tail = 0
    while tail < most - head, a[a.count - 1 - tail] == b[b.count - 1 - tail] { tail += 1 }
    return b.count - tail
}

private func isWord(_ c: Character) -> Bool { c.isLetter || c.isNumber || c == "." || c == "_" }

// mentionQuery is the "@partial" being typed just before the caret, if any (web/src/quickadd.ts).
func mentionQuery(_ text: String, _ caret: Int) -> (start: Int, query: String)? {
    let before = Array(text.prefix(max(caret, 0)))
    guard let at = before.lastIndex(of: "@"), at == 0 || !isWord(before[at - 1]) else { return nil }
    let query = String(before[(at + 1)...])
    if query.count > 30 || query.contains("\n") || query.contains("  ") { return nil }
    return (at, query)
}

// matchMembers ranks names starting with the query (or a word in them) above other matches.
func matchMembers(_ members: [MemberRef], _ query: String, limit: Int = 5) -> [MemberRef] {
    let q = query.trimmingCharacters(in: .whitespaces).lowercased()
    if q.isEmpty { return Array(members.prefix(limit)) }
    let rank = { (m: MemberRef) -> Int in
        let n = m.name.lowercased()
        return n.hasPrefix(q) ? 0 : n.split(separator: " ").contains { $0.hasPrefix(q) } ? 1 : n.contains(q) ? 2 : 3
    }
    return Array(stable(members.filter { rank($0) < 3 }) { rank($0) < rank($1) }.prefix(limit))
}

func replaceQuery(_ text: String, start: Int, caret: Int, with insert: String) -> String {
    String(text.prefix(start)) + insert + String(text.dropFirst(caret))
}

func taskMention(_ t: Task) -> String {
    let title = oneLine(t.title.replacingOccurrences(of: "([\\[\\]\\\\])", with: "\\\\$1", options: .regularExpression))
    return "[\(title.isEmpty ? t.id : title)](/tasks/\(t.id)) "
}

// snippet is the start of a message as plain text.
func snippet(_ md: String, max: Int = 140) -> String {
    let plain = oneLine(md.replacingOccurrences(of: "!?\\[([^\\]]*)\\]\\([^)]*\\)", with: "$1", options: .regularExpression)
        .replacingOccurrences(of: "[#*_`>~]", with: "", options: .regularExpression))
    return plain.count > max ? plain.prefix(max - 1) + "…" : plain
}

// Trail is what the agent has done in one turn so far (web/src/activity.ts).
struct Trail: Equatable {
    var turn: String?
    var agent: MemberRef?
    var steps: [ActivityStep] = []
}

// LiveMessage is one line of /api/live.
struct LiveMessage: Decodable {
    var kind: String
    var task, note, turn: String?
    var agent: MemberRef?
    var step: ActivityStep?
    var done: Bool?
}

// advance adds a message to a trail. A new turn starts afresh; done clears it, since the reply carries its own.
func advance(_ t: Trail?, _ m: LiveMessage) -> Trail? {
    if m.done == true { return m.turn == t?.turn || t?.turn == nil ? nil : t }
    guard let step = m.step else { return t }
    let steps = m.turn == t?.turn ? t?.steps ?? [] : []
    return Trail(turn: m.turn, agent: m.agent ?? t?.agent, steps: (steps + [step]).suffix(60))
}

func stepLine(_ s: ActivityStep) -> String {
    guard s.type == "lookup", let source = s.source, !source.isEmpty else { return s.text }
    if let q = s.query, !q.isEmpty { return "\(source) · “\(q)”" }
    return "\(source) · \((s.tool ?? "").replacingOccurrences(of: "^ext_.*?__", with: "", options: .regularExpression))"
}

func stepSummary(_ steps: [ActivityStep]) -> (headline: String, label: String) {
    let n = steps.filter { $0.type != "thought" }.count
    let failed = steps.filter { $0.error?.isEmpty == false }.count
    var sources: [String] = []
    for s in steps where s.type == "lookup" { if let x = s.source, !x.isEmpty, !sources.contains(x) { sources.append(x) } }
    let ok = { (s: ActivityStep) in s.error?.isEmpty != false }
    let headline = steps.contains { $0.tool == "ask_person" && ok($0) } ? "Needs your input"
        : steps.contains { $0.tool?.hasPrefix("ext_apps__") == true && $0.text.hasPrefix("Prepared:") && ok($0) } ? "Ready for your approval"
        : !sources.isEmpty ? "Looked up \(sources.joined(separator: ", "))"
        : steps.contains { $0.type == "write" && ok($0) } ? "Made changes"
        : n == 0 ? "Thought it through" : "Checked the tasks"
    return (headline, (n == 0 ? "reasoning" : n == 1 ? "1 step" : "\(n) steps") + (failed > 0 ? " · \(failed) failed" : ""))
}

// AssistantMessage is one message of the private assistant (web/src/assistant-history.ts).
struct AssistantMessage: Identifiable {
    var id = UUID()
    var mine: Bool
    var text: String
    var steps: [ActivityStep] = []
    var blocks: [Block] = []
    var failed = false
    var turn: String? // the id a message was sent with, so trying again resumes that turn instead of repeating it
}

func activitySteps(_ steps: [AssistantStep]) -> [ActivityStep] {
    steps.map { s in
        let type = s.lookup != nil ? "lookup" : s.type ?? (["create_tasks", "update_task", "close_task", "comment"].contains(s.tool) ? "write" : "tool")
        return ActivityStep(type: type, text: s.summary, tool: s.lookup?.tool ?? s.tool, source: s.lookup?.source, query: s.lookup?.query, error: s.error, tasks: s.tasks)
    }
}

func clipBytes(_ text: String, _ max: Int) -> String {
    if text.utf8.count <= max { return text }
    var used = 0
    return String(text.prefix { used += $0.utf8.count; return used <= max })
}

// forServer is a message as the model reads it: only text, so the ids of tasks it changed travel as a note.
func forServer(_ m: AssistantMessage) -> [String: Any] {
    var ids: [String] = []
    if !m.mine {
        for s in m.steps where s.error == nil && s.tool != "get_task" && s.tool != "search_tasks" {
            for t in s.tasks ?? [] where !ids.contains(t.id) { ids.append(t.id) }
        }
    }
    let note = ids.isEmpty ? "" : "\n\n(Tasks I changed: \(ids.prefix(10).joined(separator: ", "))\(ids.count > 10 ? ", and \(ids.count - 10) more" : ""))"
    return ["role": m.mine ? "user" : "assistant", "content": clipBytes(m.text, 8000 - note.utf8.count) + note]
}

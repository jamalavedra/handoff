import Foundation

// inversePatch is the update_task input that puts back what `patch` changes on `t` (web/src/undo.ts).
func inversePatch(_ t: Task, _ patch: [String: Any]) -> [String: Any] {
    let was: [String: Any] = [
        "title": t.title, "status": t.status, "priority": t.priority, "assignee": t.assignee?.id ?? "", "due": t.due ?? "",
        "labels": t.labels ?? [], "repeat": t.repeat ?? "", "project": t.project_id ?? t.project, "paused": t.paused ?? false, "run_at": t.run_at ?? "",
    ]
    var back = was.filter { patch[$0.key] != nil }
    if let props = patch["props"] as? [String: Any] {
        back["props"] = Dictionary(uniqueKeysWithValues: props.keys.map { ($0, t.props?[$0]?.raw ?? NSNull()) })
    }
    if patch["body"] != nil { back.merge(["body": t.body ?? "", "body_mode": "replace", "confirm": true]) { $1 } }
    return back
}

// changedText names what a patch changes, for the undo message.
func changedText(_ patch: [String: Any]) -> String {
    let names = patch.keys.filter { $0 != "body_mode" && $0 != "confirm" }.sorted().flatMap { k in
        k == "body" ? ["text"] : k == "props" ? ((patch[k] as? [String: Any])?.keys.sorted() ?? []) : [k == "due" ? "due date" : k]
    }
    return "Changed \(names.joined(separator: ", "))"
}

func oneLine(_ s: String) -> String { s.split(whereSeparator: \.isWhitespace).joined(separator: " ") }

// moveTodo puts a todo at index `to` (clamped), as the server does.
func moveTodo(_ todos: [Todo], _ id: String, to: Int) -> [Todo] {
    guard let t = todos.first(where: { $0.id == id }) else { return todos }
    var rest = todos.filter { $0.id != id }
    rest.insert(t, at: min(max(to, 0), rest.count))
    return rest.enumerated().map { i, x in var x = x; x.position = i; return x }
}

func sizeText(_ bytes: Int64) -> String {
    bytes < 1000 ? "\(bytes) B" : bytes < 999_500 ? "\(Int((Double(bytes) / 1000).rounded())) KB" : String(format: "%.1f MB", Double(bytes) / 1_000_000)
}

let maxFileBytes = 10 * 1024 * 1024 // the server's cap

// withFiles is a message with the files it carries after its text: an image shows in it, anything else is a link.
func withFiles(_ body: String, _ files: [Attachment]) -> String {
    let links = files.map { f in
        let label = f.name.replacingOccurrences(of: "[", with: "(").replacingOccurrences(of: "]", with: ")").replacingOccurrences(of: "\\", with: "")
        return "\(f.isImage ? "!" : "")[\(label)](\(f.path))"
    }
    return ([body.trimmingCharacters(in: .whitespacesAndNewlines)] + links).filter { !$0.isEmpty }.joined(separator: "\n\n")
}

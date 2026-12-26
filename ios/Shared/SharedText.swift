import Foundation

// sharedTask makes a task of what was shared: a short first line is its title, the rest and the links its text.
func sharedTask(said: [String], links: [String]) -> (title: String, body: String) {
    let text = said.map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty && !links.contains($0) }
    let first = text.first?.split(separator: "\n", omittingEmptySubsequences: true).first.map { $0.trimmingCharacters(in: .whitespaces) } ?? ""
    let title = first.count > 120 ? first.prefix(119) + "…" : first
    // Text that's all in the title isn't said twice.
    let rest = text.joined(separator: "\n\n")
    return (title, ([rest == title ? "" : rest] + links).filter { !$0.isEmpty }.joined(separator: "\n\n"))
}

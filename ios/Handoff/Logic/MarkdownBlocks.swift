import Foundation

// The markdown people and agents write, split into the blocks the app draws.
enum MdBlock: Equatable {
    case heading(Int, String)
    case text(String)
    case item(indent: Int, marker: String, text: String) // marker: "•", "3." or a checkbox, "[ ]" / "[x]"
    case quote(String)
    case code(String)
    case table([[String]])
    case image(name: String, path: String)
    case rule
}

private func groups(_ pattern: String, _ s: String) -> [String]? {
    guard let re = try? NSRegularExpression(pattern: pattern), let m = re.firstMatch(in: s, range: NSRange(s.startIndex..., in: s)) else { return nil }
    return (0..<m.numberOfRanges).map { Range(m.range(at: $0), in: s).map { String(s[$0]) } ?? "" }
}

func markdownBlocks(_ source: String) -> [MdBlock] {
    var out: [MdBlock] = [], para: [String] = []
    let lines = source.replacingOccurrences(of: "\r\n", with: "\n").components(separatedBy: "\n")
    func flush() {
        if !para.isEmpty { out += withImages(para.joined(separator: "\n")) }
        para = []
    }
    var i = 0
    while i < lines.count {
        let line = lines[i], t = line.trimmingCharacters(in: .whitespaces)
        i += 1
        if t.hasPrefix("```") {
            flush()
            var code: [String] = []
            while i < lines.count, !lines[i].trimmingCharacters(in: .whitespaces).hasPrefix("```") { code.append(lines[i]); i += 1 }
            i += 1
            out.append(.code(code.joined(separator: "\n")))
        } else if t.isEmpty {
            flush()
        } else if let g = groups("^(#{1,6})\\s+(.*?)\\s*#*$", t) {
            flush()
            out.append(.heading(g[1].count, g[2]))
        } else if groups("^([-*_])(\\s*\\1){2,}$", t) != nil {
            flush()
            out.append(.rule)
        } else if let g = groups("^(\\s*)([-*+]|\\d{1,9}[.)])\\s+(.*)$", line) {
            flush()
            let indent = min(g[1].replacingOccurrences(of: "\t", with: "    ").count / 2, 4)
            let box = groups("^\\[([ xX])\\]\\s+(.*)$", g[3])
            let marker = box.map { $0[1] == " " ? "[ ]" : "[x]" } ?? (g[2].first!.isNumber ? g[2] : "•")
            out.append(.item(indent: indent, marker: marker, text: box?[2] ?? g[3]))
        } else if t.hasPrefix(">") {
            flush()
            let text = String(t.dropFirst()).trimmingCharacters(in: .whitespaces)
            if case .quote(let q)? = out.last, i > 1, lines[i - 2].trimmingCharacters(in: .whitespaces).hasPrefix(">") {
                out[out.count - 1] = .quote(q + "\n" + text)
            } else { out.append(.quote(text)) }
        } else if t.contains("|"), i < lines.count, groups("^\\|?\\s*:?-+:?\\s*(\\|\\s*:?-+:?\\s*)*\\|?$", lines[i].trimmingCharacters(in: .whitespaces)) != nil {
            flush()
            var rows = [cells(t)]
            i += 1
            while i < lines.count, lines[i].contains("|") { rows.append(cells(lines[i])); i += 1 }
            let width = rows[0].count
            out.append(.table(rows.map { r in (0..<width).map { $0 < r.count ? r[$0] : "" } }))
        } else {
            para.append(line)
        }
    }
    flush()
    return out
}

private func cells(_ row: String) -> [String] {
    var s = row.trimmingCharacters(in: .whitespaces)
    if s.hasPrefix("|") { s.removeFirst() }
    if s.hasSuffix("|"), !s.hasSuffix("\\|") { s.removeLast() }
    return s.replacingOccurrences(of: "\\|", with: "\u{1}").components(separatedBy: "|")
        .map { $0.replacingOccurrences(of: "\u{1}", with: "|").trimmingCharacters(in: .whitespaces) }
}

// Only the workspace's own files show as pictures; a picture from elsewhere stays a link, so opening a
// message never contacts another site.
private func withImages(_ text: String) -> [MdBlock] {
    guard let re = try? NSRegularExpression(pattern: "!\\[([^\\]]*)\\]\\((/api/(?:files|image)[^)\\s]*)\\)") else { return [.text(text)] }
    var out: [MdBlock] = [], at = text.startIndex
    func add(_ s: Substring) {
        let t = s.trimmingCharacters(in: .whitespacesAndNewlines)
        if !t.isEmpty { out.append(.text(t)) }
    }
    for m in re.matches(in: text, range: NSRange(text.startIndex..., in: text)) {
        guard let r = Range(m.range, in: text), let name = Range(m.range(at: 1), in: text), let path = Range(m.range(at: 2), in: text) else { continue }
        add(text[at..<r.lowerBound])
        out.append(.image(name: String(text[name]), path: String(text[path])))
        at = r.upperBound
    }
    add(text[at...])
    return out
}

// mentionRanges finds "@Name" for known names, longest first, where it isn't part of a longer word.
func mentionRanges(_ s: String, _ names: [String]) -> [Range<String.Index>] {
    var out: [Range<String.Index>] = []
    for name in names.filter({ !$0.isEmpty }).sorted(by: { $0.count > $1.count }) {
        var from = s.startIndex
        while let r = s.range(of: "@" + name, options: .caseInsensitive, range: from..<s.endIndex) {
            from = r.upperBound
            let before = r.lowerBound > s.startIndex ? s[s.index(before: r.lowerBound)] : " "
            let after = r.upperBound < s.endIndex ? s[r.upperBound] : " "
            let word = { (c: Character) in c.isLetter || c.isNumber || c == "_" }
            if !word(before), !word(after), !out.contains(where: { $0.overlaps(r) }) { out.append(r) }
        }
    }
    return out
}

// inAppRoute is the screen a link opens, if it's one of the workspace's own pages.
enum Route: Hashable { case task(String), project(String), note(String), automations, search, assistant, today, add }
func route(for url: URL, base: URL?) -> Route? {
    var parts = url.pathComponents.filter { $0 != "/" }
    if url.scheme == "handoff" { if let h = url.host { parts.insert(h, at: 0) } }
    else if url.host != nil, url.host != base?.host || url.port != base?.port { return nil }
    switch (parts.first, parts.count) {
    case ("tasks", 2): return .task(parts[1])
    case ("projects", 2): return .project(parts[1])
    case ("notes", 2): return .note(parts[1])
    case ("automations", 1): return .automations
    case ("today", 1): return .today
    case ("add", 1) where url.scheme == "handoff": return .add
    default: return nil
    }
}

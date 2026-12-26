import SwiftUI

// Bottom sheet quick add: the same text grammar as the web (web/src/quickadd.ts). Works offline.
struct QuickAddView: View {
    var project: Project? // the one on screen, unless the text names another
    @EnvironmentObject var session: Session
    @Environment(\.dismiss) private var dismiss
    @State private var text = ""
    @State private var id = "ios-\(UUID().uuidString)" // kept across tries, so a retry never makes two
    @State private var error: String?
    @State private var busy = false
    @FocusState private var focused: Bool

    private var parsed: QuickParsed {
        var p = parseQuickAdd(text, members: session.people.map { QuickRef(id: $0.id, name: $0.name) }, projects: session.projects.map { QuickRef(id: $0.id, name: $0.name) })
        if p.project == nil, let project { p.project = QuickRef(id: project.id, name: project.name) }
        return p
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            TextField("Fix the redirect loop tomorrow @marta #Sales !1", text: $text, axis: .vertical)
                .font(.body).lineLimit(1...4).focused($focused).submitLabel(.done).autocorrectionDisabled()
                .padding(.horizontal, 14).padding(.vertical, 12)
                .background(Color.hAccent, in: RoundedRectangle(cornerRadius: 12))
                .accessibilityLabel("New task")
                .onChange(of: text) { if text.contains("\n") { text = text.replacingOccurrences(of: "\n", with: ""); create() } }
            QuickChips(parsed: parsed)
            HStack {
                ErrorText(text: error)
                Spacer()
                Button("Create") { create() }
                    .font(.subheadline.weight(.semibold)).foregroundStyle(Color.hBg)
                    .padding(.horizontal, 18).frame(minHeight: 40).background(Color.hFg, in: Capsule())
                    .disabled(parsed.title.isEmpty || busy).opacity(parsed.title.isEmpty || busy ? 0.4 : 1)
            }
            Spacer(minLength: 0)
        }
        .padding(16).padding(.top, 8).background(Color.hBg)
        .onAppear { focused = true }
    }

    private func create() {
        guard let s = session.saved, !parsed.title.isEmpty, !busy else { return }
        busy = true
        Job {
            defer { busy = false }
            do { try await session.add(Pending(parsed, session: s, id: id)); dismiss() } catch { self.error = session.explain(error) }
        }
    }
}

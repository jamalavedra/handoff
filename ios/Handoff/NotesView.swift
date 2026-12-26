import SwiftUI

struct NoteRow: View {
    var note: Note
    var body: some View {
        NavigationLink(value: Route.note(note.id)) {
            HStack(spacing: 12) {
                Image(systemName: "doc.text").foregroundStyle(Color.hMutedFg)
                VStack(alignment: .leading, spacing: 2) {
                    Text(note.title).font(.subheadline.weight(.medium)).foregroundStyle(Color.hFg).lineLimit(1)
                    Text("\(note.updated_by?.name ?? note.created_by?.name ?? "Someone") · \(ago(note.updated_at))").font(.caption).foregroundStyle(Color.hMutedFg)
                }
                Spacer()
            }
            .frame(minHeight: 56).padding(.horizontal, 12).card().accessibilityElement(children: .combine)
        }
        .buttonStyle(.whole)
    }
}

struct NoteView: View {
    let id: String
    @EnvironmentObject var session: Session
    @Environment(\.dismiss) private var dismiss
    @StateObject private var note = Loader<NoteOut>()
    @State private var title = ""
    @FocusState private var editingTitle: Bool
    @State private var editing = false

    var body: some View {
        ScrollView {
            if let n = note.value?.note {
                let locked = n.deleted_at != nil
                VStack(alignment: .leading, spacing: 14) {
                    if locked { Label("In the trash", systemImage: "trash").font(.subheadline.weight(.medium)).foregroundStyle(Color.hDestructive) }
                    TextField("Title", text: $title, axis: .vertical).font(.title2.weight(.semibold)).focused($editingTitle).submitLabel(.done).disabled(locked)
                        .onChange(of: title) { if title.contains("\n") { title = title.replacingOccurrences(of: "\n", with: ""); editingTitle = false } }
                        .onChange(of: editingTitle) { _, on in if !on { commit(n) } }
                    Text("\(n.created_by?.name ?? "Someone")\(n.on_behalf_of.map { " for \($0.name)" } ?? "") · updated \(ago(n.updated_at))").font(.footnote).foregroundStyle(Color.hMutedFg)
                    if let body = n.body, !body.isEmpty {
                        MarkdownView(text: body, mentions: session.people.map(\.name), font: .callout).textSelection(.enabled)
                    } else if !locked { Button("Write the note…") { editing = true }.font(.callout).foregroundStyle(Color.hMutedFg).frame(minHeight: 44) }
                    Attachments(parent: ["note": id], locked: locked)
                }
                .padding(16)
            } else if note.error == nil { ProgressView().padding(60) }
            ErrorText(text: note.error).padding(.horizontal, 16)
        }
        .background(Color.hBg)
        .navigationTitle(note.value?.note.project ?? "Note").navigationBarTitleDisplayMode(.inline)
        .toolbar {
            if let n = note.value?.note {
                ToolbarItemGroup(placement: .topBarTrailing) {
                    if n.deleted_at == nil { Button("Edit") { editing = true } }
                    Menu {
                        if let base = session.client?.base { ShareLink("Share link", item: base.appendingPathComponent("notes/\(id)")) }
                        if n.deleted_at != nil {
                            Button("Restore", systemImage: "arrow.uturn.backward") { Job { await session.act { c in try await c.tool("restore_note", ["id": id]) as Ignored } } }
                        } else {
                            Button("Move to trash", systemImage: "trash", role: .destructive) {
                                Job {
                                    guard await session.act({ c in try await c.tool("trash_note", ["id": id]) as Ignored }) != nil else { return }
                                    session.toast = Toast(text: "Moved to trash") { c in let _: Ignored = try await c.tool("restore_note", ["id": id]) }
                                    dismiss()
                                }
                            }
                        }
                    } label: { Image(systemName: "ellipsis") }.accessibilityLabel("More actions")
                }
            }
        }
        .reloads(session.version) { await note.load(session, "note:\(id)") { try await $0.tool("get_note", ["id": id]) } }
        .onChange(of: note.value?.note.title, initial: true) { _, new in
            guard !editingTitle, let new else { return }
            title = new
            if new == "Untitled", note.value?.note.body?.isEmpty != false { title = ""; editingTitle = true }
        }
        .onAppear { AppDelegate.showing = .note(id) }
        .onDisappear { if AppDelegate.showing == .note(id) { AppDelegate.showing = nil } }
        .sheet(isPresented: $editing) {
            TextSheet(title: "Edit note", text: note.value?.note.body ?? "") { await save(["body": $0]) }
        }
    }

    private func commit(_ n: Note) {
        let new = oneLine(title)
        if new.isEmpty || new == n.title { title = n.title; return }
        Job { if !(await save(["title": new])) { title = n.title } }
    }
    private func save(_ patch: [String: Any]) async -> Bool {
        guard let out: NoteOut = await session.act({ c in try await c.tool("update_note", patch.merging(["id": id]) { $1 }) }) else { return false }
        note.value = out
        return true
    }
}

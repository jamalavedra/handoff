import SwiftUI

// Search finds tasks, notes, people and projects at once.
struct SearchView: View {
    @EnvironmentObject var session: Session
    @EnvironmentObject var router: Router
    @State private var query = ""
    @State private var found: SearchOut?
    @State private var error: String?
    @State private var active = true
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 6) {
                ErrorText(text: error)
                if let f = found {
                    if !f.tasks.isEmpty { SectionTitle(text: "Tasks"); ForEach(f.tasks) { TaskRow(t: $0) } }
                    if !f.notes.isEmpty { SectionTitle(text: "Notes"); ForEach(f.notes) { NoteRow(note: $0) } }
                    if !f.projects.isEmpty {
                        SectionTitle(text: "Projects")
                        ForEach(f.projects) { p in
                            NavigationLink(value: Route.project(p.id)) { Text(p.label).font(.subheadline.weight(.medium)).frame(maxWidth: .infinity, minHeight: 48, alignment: .leading).padding(.horizontal, 12).card() }.buttonStyle(.whole)
                        }
                    }
                    if !f.people.isEmpty {
                        SectionTitle(text: "People and agents")
                        ForEach(f.people) { m in HStack(spacing: 12) { Avatar(member: m); Text(m.name).font(.subheadline.weight(.medium)); Spacer() }.frame(minHeight: 48).padding(.horizontal, 12).card() }
                    }
                    if f.tasks.isEmpty && f.notes.isEmpty && f.projects.isEmpty && f.people.isEmpty { EmptyText(text: "Nothing matches “\(query)”.") }
                } else if error == nil { EmptyText(text: "Find tasks, notes, people and projects. Typos are fine.") }
            }
            .padding(.horizontal, 12).padding(.bottom, 150)
        }
        .background(Color.hBg)
        .searchable(text: $query, isPresented: $active, placement: .navigationBarDrawer(displayMode: .always))
        .onChange(of: active) { if !active, router.top == .search { dismiss() } } // closing the field leaves; opening a result doesn't
        .navigationTitle("Search").navigationBarTitleDisplayMode(.inline)
        .task(id: "\(query) \(session.version)") {
            let q = query.trimmingCharacters(in: .whitespaces)
            guard !q.isEmpty, let c = session.client else { found = nil; error = nil; return }
            try? await Job.sleep(for: .milliseconds(200))
            if Job<Never, Never>.isCancelled { return }
            do { found = try await c.tool("search", ["query": q, "limit": 20]); error = nil } catch { if let text = session.explain(error) { self.error = text } }
        }
    }
}

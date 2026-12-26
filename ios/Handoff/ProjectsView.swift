import SwiftUI

// Projects in the order of the person's own sidebar: what they pinned, then their sections.
struct ProjectsView: View {
    @EnvironmentObject var session: Session
    @StateObject private var sidebar = Loader<Sidebar>()

    var body: some View {
        Screen(title: "Projects") {
            if let s = sidebar.value?.shown(session.projects) {
                if !s.pins.isEmpty { SectionTitle(text: "Pinned") }
                ForEach(s.pins) { row($0) }
                ForEach(s.sections, id: \.section.id) { section, projects in
                    if !projects.isEmpty {
                        if s.pins.isEmpty && s.sections.count == 1 { EmptyView() } else { SectionTitle(text: section.name) }
                        ForEach(projects) { row($0) }
                    }
                }
            } else { ForEach(session.projects) { row($0) } }
            if session.projects.isEmpty { EmptyText(text: "No projects yet.") }
        }
        .reloads(session.version) {
            async let shared: Void = session.loadShared()
            await sidebar.load(session, "get_sidebar") { try await $0.tool("get_sidebar") }
            await shared
        }
    }

    private func row(_ p: Project) -> some View {
        NavigationLink(value: Route.project(p.id)) {
            HStack(spacing: 12) {
                if let e = p.emoji, !e.isEmpty { Text(e) } else { Image(systemName: "folder").foregroundStyle(Color.hMutedFg) }
                Text(p.name).font(.subheadline.weight(.medium)).foregroundStyle(Color.hFg)
                if p.visibility == "private" { Image(systemName: "lock").font(.caption2).foregroundStyle(Color.hMutedFg).accessibilityLabel("Private") }
                Spacer()
                Text("\(p.open_tasks)").font(.footnote.weight(.medium)).monospacedDigit().foregroundStyle(Color.hMutedFg).accessibilityLabel("\(p.open_tasks) open tasks")
                Image(systemName: "chevron.right").font(.caption2).foregroundStyle(Color.hMutedFg.opacity(0.5)).accessibilityHidden(true)
            }
            .frame(minHeight: 52).padding(.horizontal, 12).card()
            .accessibilityElement(children: .combine)
        }
        .buttonStyle(.whole)
        .contextMenu {
            if let s = sidebar.value {
                Button(s.isPinned(p.id) ? "Unpin" : "Pin to the top", systemImage: s.isPinned(p.id) ? "pin.slash" : "pin") { change { $0.togglePin(p.id) } }
                Button("Move up", systemImage: "arrow.up") { change { $0.nudge(p.id, by: -1) } }
                Button("Move down", systemImage: "arrow.down") { change { $0.nudge(p.id, by: 1) } }
            }
        }
    }

    private func change(_ edit: (inout Sidebar) -> Void) {
        guard var s = sidebar.value else { return }
        let was = s
        edit(&s)
        sidebar.value = s
        Job {
            let body = try JSONSerialization.jsonObject(with: JSONEncoder().encode(s)) as? [String: Any] ?? [:]
            if await session.act({ c in try await c.tool("set_sidebar", body) as Sidebar }) == nil { sidebar.value = was }
        }
    }
}

// ProjectView is a project's tasks, as a list or a board, through its saved views, and its notes.
struct ProjectView: View {
    var id: String
    @EnvironmentObject var session: Session
    @EnvironmentObject var router: Router
    @StateObject private var tasks = Loader<TasksOut>()
    @StateObject private var views = Loader<ViewsOut>()
    @StateObject private var notes = Loader<NotesOut>()
    @State private var tab = "" // "", a view's id, or "notes"
    @State private var edits: [String: ViewConfig] = [:] // changes not saved to their view
    @State private var naming = false
    @State private var name = ""
    @State private var everyone = false

    private var project: Project? { session.project(id) }
    private var saved: [SavedView] { (views.value?.views ?? []).filter { $0.project_id == id && $0.page != true } }
    private var base: ViewConfig { saved.first { $0.id == tab }?.config ?? ViewConfig() }
    private var config: ViewConfig { edits[tab] ?? base }
    private var context: ListContext { ListContext(properties: project?.properties ?? [], people: session.people) }
    private func change(_ edit: (inout ViewConfig) -> Void) {
        var v = config
        edit(&v)
        edits[tab] = v == base ? nil : v
    }

    var body: some View {
        Screen(title: project?.label ?? "Project") {
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 6) {
                    choice("All tasks", "")
                    ForEach(saved) { choice($0.name, $0.id) }
                    choice("Notes", "notes")
                }
            }
            if tab == "notes" { notesList } else { taskList }
        }
        .toolbar { if tab != "notes" { ToolbarItem(placement: .topBarTrailing) { options } } }
        .reloads("\(session.version) \(config.show_done)") {
            let done = config.show_done
            async let a: Void = tasks.load(session, "project:\(id):\(done)") { try await $0.allTasks(["project": id, "include_done": done]) }
            async let b: Void = views.load(session, "views:\(id)") { try await $0.tool("list_views", ["project": id]) }
            async let c: Void = notes.load(session, "notes:\(id)") { try await $0.tool("list_notes", ["project": id, "limit": 200]) }
            _ = await (a, b, c)
        }
        .alert("Save as a view", isPresented: $naming) {
            TextField("Name", text: $name)
            Button("Save for me") { saveView(shared: false) }
            Button("Save for everyone") { saveView(shared: true) }
            Button("Cancel", role: .cancel) {}
        }
    }

    private func choice(_ label: String, _ value: String) -> some View {
        Button(label) { tab = value }.buttonStyle(.whole)
            .foregroundStyle(tab == value ? Color.hBg : Color.hFg.opacity(0.8)).pill(tab == value ? .hFg : .hAccent)
            .frame(minHeight: 44).accessibilityAddTraits(tab == value ? .isSelected : [])
    }

    @ViewBuilder private var taskList: some View {
        ErrorText(text: tasks.error)
        if let list = tasks.value?.tasks {
            // Archived work is out of the lists; done shows only when asked for.
            let groups = arrange(list.filter { $0.status != "cancelled" }, config, context)
            if config.layout == "board" { Board(groups: groups) } else {
                TaskSections(groups: groups)
                if groups.isEmpty { EmptyText(text: config.filter.count > 0 ? "No tasks match the filter." : "Nothing here yet.") }
            }
        } else if tasks.error == nil { ProgressView().frame(maxWidth: .infinity).padding(40) }
    }

    private var options: some View {
        Menu {
            Picker("Layout", selection: Binding { config.layout == "board" ? "board" : "list" } set: { v in change { $0.layout = v } }) {
                Label("List", systemImage: "list.bullet").tag("list")
                Label("Board", systemImage: "rectangle.split.3x1").tag("board")
            }
            Picker("Group by", selection: Binding { config.group_by } set: { v in change { $0.group_by = v; $0.columns = [] } }) {
                ForEach(groupChoices(project?.properties ?? []), id: \.key) { Text($0.label).tag($0.key) }
            }
            .pickerStyle(.menu)
            Picker("Sort", selection: Binding { config.sort } set: { v in change { $0.sort = v } }) {
                ForEach(sortLabels, id: \.0) { Text($0.1).tag($0.0) }
            }
            .pickerStyle(.menu)
            Menu("Filter") {
                filter("Status", ["open", "in_progress"].map { ($0, statusLabel($0)) }, \.status)
                filter("Due", dueFilterLabels, \.due)
                Menu("Priority") { ForEach(0..<5) { p in Toggle(priorityLabels[p], isOn: on(\.priority, p)) } }
                ForEach((project?.properties ?? []).filter { ["select", "multi_select"].contains($0.type) }) { p in
                    filter(p.name, (p.options ?? []).map { ($0, $0) }, \.[prop: p.id])
                }
                if config.filter.count > 0 { Button("Clear filters") { change { $0.filter = ViewFilter() } } }
            }
            Toggle("Show done", isOn: Binding { config.show_done } set: { v in change { $0.show_done = v } })
            Divider()
            if edits[tab] != nil { Button("Reset") { edits[tab] = nil } }
            Button("Save as a view…") { name = ""; naming = true }
        } label: { Image(systemName: config.filter.count > 0 ? "line.3.horizontal.decrease.circle.fill" : "line.3.horizontal.decrease.circle") }
            .accessibilityLabel("View options")
    }
    private func on<V: Equatable>(_ key: WritableKeyPath<ViewFilter, [V]>, _ v: V) -> Binding<Bool> {
        Binding { config.filter[keyPath: key].contains(v) } set: { yes in
            change { c in c.filter[keyPath: key].removeAll { $0 == v }; if yes { c.filter[keyPath: key].append(v) } }
        }
    }
    private func filter(_ title: String, _ choices: [(String, String)], _ key: WritableKeyPath<ViewFilter, [String]>) -> some View {
        Menu(title) { ForEach(choices, id: \.0) { Toggle($0.1, isOn: on(key, $0.0)) } }
    }

    private func saveView(shared: Bool) {
        let config = config, was = tab, name = oneLine(name)
        guard !name.isEmpty else { return }
        Job {
            guard let v = await session.act({ c in try await c.tool("save_view", ["project": id, "name": name, "shared": shared, "config": config.json]) as SavedView }) else { return }
            views.value?.views.append(v)
            edits[was] = nil
            tab = v.id
        }
    }

    @ViewBuilder private var notesList: some View {
        ErrorText(text: notes.error)
        Button {
            Job {
                if let n = await session.act({ c in try await c.tool("create_note", ["project": id, "title": "Untitled"]) as NoteOut }) { router.open(.note(n.note.id)) }
            }
        } label: { Label("New note", systemImage: "plus").font(.subheadline).frame(minHeight: 44) }
        ForEach(notes.value?.notes ?? []) { NoteRow(note: $0) }
        if notes.value?.notes.isEmpty == true {
            EmptyText(text: "No notes yet. Notes are this project's context: decisions, preferences, references. The agent reads them whenever it works on a task here.")
        }
    }
}

// Board shows a column per group. A card moves by dragging it or from its menu.
struct Board: View {
    var groups: [TaskGroup]
    @EnvironmentObject var session: Session

    var body: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(alignment: .top, spacing: 12) {
                ForEach(groups) { g in
                    VStack(alignment: .leading, spacing: 8) {
                        SectionTitle(text: g.title, count: g.tasks.count).padding(.top, -8)
                        ForEach(g.tasks) { t in
                            TaskRow(t: t, compact: true)
                                .draggable(t.id)
                                .contextMenu {
                                    ForEach(groups.filter { $0.set != nil && $0.key != g.key }) { to in
                                        Button("Move to \(to.title)") { move(t, to) }
                                    }
                                }
                        }
                        if g.tasks.isEmpty { EmptyText(text: "Nothing here") }
                    }
                    .padding(8).containerRelativeFrame(.horizontal) { w, _ in min(w * 0.82, 320) }
                    .background(Color.hAccent, in: RoundedRectangle(cornerRadius: 16))
                    .dropDestination(for: String.self) { ids, _ in
                        let moved = groups.filter { $0.key != g.key }.flatMap(\.tasks).filter { ids.contains($0.id) }
                        guard g.set != nil, !moved.isEmpty else { return false }
                        moved.forEach { move($0, g) }
                        return true
                    }
                }
            }
            .scrollTargetLayout()
        }
        .scrollTargetBehavior(.viewAligned)
        .contentMargins(.horizontal, 12, for: .scrollContent).padding(.horizontal, -12) // columns run off the screen's edge, not the page's
    }

    private func move(_ t: Task, _ to: TaskGroup) {
        guard let set = to.set else { return }
        Job {
            // Work someone has claimed counts as Working until it's given back.
            if set["status"] as? String == "open", t.claimed_by != nil {
                guard await session.act({ c in try await c.tool("release_task", ["id": t.id]) as Ignored }) != nil else { return }
                if t.status != "open" { return } // giving it back reopened it
            }
            if set["status"] as? String == t.status { return }
            await session.save(t, set, message: "Moved to \(to.title)")
        }
    }
}

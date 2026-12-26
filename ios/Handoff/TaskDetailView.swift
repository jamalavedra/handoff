import SwiftUI

// A task on one page: what it is, its text and todos, its files, and the way into its chat.
struct TaskDetailView: View {
    let id: String
    @EnvironmentObject var session: Session
    @EnvironmentObject var router: Router
    @Environment(\.dismiss) private var dismiss
    @Environment(\.scenePhase) private var phase
    @StateObject private var detail = Loader<TaskDetail>()
    @State private var title = ""
    @FocusState private var editingTitle: Bool
    @State private var editingText = false
    @State private var picking: Sheet?
    @State private var chat = false

    enum Sheet: Identifiable { case due, related; var id: Self { self } }

    var body: some View {
        ScrollView {
            if let t = detail.value?.task {
                page(t, locked: t.deleted_at != nil || session.guest)
            } else if detail.error == nil { ProgressView().padding(60) }
            ErrorText(text: detail.error).padding(.horizontal, 16)
        }
        .scrollDismissesKeyboard(.interactively)
        .background(Color.hBg)
        .navigationTitle(detail.value?.task.project ?? "Task").navigationBarTitleDisplayMode(.inline)
        .toolbar { if let t = detail.value?.task { ToolbarItem(placement: .topBarTrailing) { menu(t) } } }
        .safeAreaInset(edge: .bottom) { if let d = detail.value, !editingTitle { chatBar(d) } }
        .reloads(session.taskVersion(id)) { await load() }
        .task(id: phase) { await stay() }
        .onAppear { AppDelegate.showing = .task(id) }
        .onDisappear { if AppDelegate.showing == .task(id) { AppDelegate.showing = nil } }
        .onChange(of: detail.value?.task.title, initial: true) { _, new in if !editingTitle { title = new ?? "" } }
        .onChange(of: router.opened) { chat = false; picking = nil }
        .sheet(isPresented: $chat) { TaskChatView(id: id, detail: detail) }
        .sheet(item: $picking) { s in
            if let t = detail.value?.task {
                switch s {
                case .due: DaySheet(title: "Due date", value: t.due) { day in change(t, ["due": day]) }
                case .related: RelatedPicker(skip: [id] + (t.related ?? []).map(\.id)) { link($0, remove: false) }
                }
            }
        }
        .sheet(isPresented: $editingText) {
            let t = detail.value?.task
            TextSheet(title: "Task text", text: t?.body ?? "") { text in
                guard let t else { return false }
                return await session.save(t, ["body": text, "body_mode": "replace", "confirm": true])
            }
        }
    }

    private func load() async { await detail.load(session, "task:\(id)") { try await $0.tool("get_task", ["id": id]) } }

    // stay tells others this task is open here, and reads its notifications, until it's left.
    private func stay() async {
        guard phase == .active, let c = session.client else { return }
        if !session.guest { let _: Ignored? = try? await c.tool("mark_read", ["task": id]); await session.loadShared() }
        while !Job<Never, Never>.isCancelled {
            let _: Ignored? = try? await c.tool("watch_task", ["id": id])
            try? await Job.sleep(for: .seconds(10))
            if !Job<Never, Never>.isCancelled { await load() } // nothing announces that someone left or stopped typing
        }
    }

    private func change(_ t: Task, _ patch: [String: Any]) { Job { await session.save(t, patch) } }

    // ---- the page ----

    private func page(_ t: Task, locked: Bool) -> some View {
        VStack(alignment: .leading, spacing: 14) {
            if t.deleted_at != nil { Label("In the trash", systemImage: "trash").font(.subheadline.weight(.medium)).foregroundStyle(Color.hDestructive) }
            ScrollView(.horizontal, showsIndicators: false) { pills(t, locked: locked).padding(.horizontal, 16) }.padding(.horizontal, -16)
            HStack(alignment: .firstTextBaseline, spacing: 4) {
                Button { Job { await session.toggleDone(t) } } label: { StatusCircle(task: t, size: 22).frame(width: 36, height: 36) }
                    .buttonStyle(.plain).disabled(locked).accessibilityLabel(t.closed ? "Reopen" : "Complete")
                    .alignmentGuide(.firstTextBaseline) { $0[VerticalAlignment.center] + 8 }
                TextField("Title", text: $title, axis: .vertical)
                    .font(.title2.weight(.semibold)).foregroundStyle(t.closed ? Color.hMutedFg : Color.hFg)
                    .focused($editingTitle).submitLabel(.done).disabled(locked).accessibilityIdentifier("task-title")
                    .onChange(of: title) { if title.contains("\n") { title = title.replacingOccurrences(of: "\n", with: ""); editingTitle = false } }
                    .onChange(of: editingTitle) { _, on in if !on { commitTitle(t) } }
            }
            .padding(.leading, -7)
            Properties(task: t, properties: session.project(t.project_id)?.properties ?? [], locked: locked) { change(t, ["props": $0]) }
            banners(t)
            if let body = t.body, !body.isEmpty {
                MarkdownView(text: body, mentions: session.people.map(\.name), font: .callout)
                    .contentShape(Rectangle()).onTapGesture { if !locked { editingText = true } }
                    .accessibilityAction(named: "Edit text") { if !locked { editingText = true } }
            } else if !locked {
                Button("Add details…") { editingText = true }.font(.callout).foregroundStyle(Color.hMutedFg).frame(minHeight: 36)
            }
            Todos(task: id, todos: Binding { detail.value?.task.todos ?? [] } set: { detail.value?.task.todos = $0 }, locked: locked)
            if !session.guest { Attachments(parent: ["task": id], locked: locked) }
            links(t, locked: locked)
        }
        .padding(16)
    }

    private func commitTitle(_ t: Task) {
        let new = oneLine(title)
        if new.isEmpty || new == t.title { title = t.title; return }
        Job { if !(await session.save(t, ["title": new])) { title = t.title } }
    }

    private func pills(_ t: Task, locked: Bool) -> some View {
        HStack(spacing: 8) {
            Menu {
                ForEach(["open", "in_progress", "done"], id: \.self) { s in
                    Button { if s != t.status { change(t, ["status": s]) } } label: { if s == t.status { Label(statusLabel(s), systemImage: "checkmark") } else { Text(statusLabel(s)) } }
                }
            } label: {
                Text(statusLabel(t.status)).foregroundStyle(t.status == "done" ? Color.hGreen : t.status == "in_progress" ? Color.hAmberFg : Color.hFg.opacity(0.8))
                    .pill(t.status == "done" ? Color.hGreen.opacity(0.12) : t.status == "in_progress" ? Color.hAmber.opacity(0.14) : .hAccent)
            }
            .accessibilityLabel("Status: \(statusLabel(t.status))")
            Button { picking = .due } label: {
                let late = !t.closed && (t.due.map { $0 < isoDate(.now) } ?? false)
                Label(t.due.map { dueText($0) } ?? "No date", systemImage: "calendar").foregroundStyle(late ? Color.hDestructive : Color.hFg.opacity(0.8)).pill(late ? Color.hDestructive.opacity(0.12) : .hAccent)
            }
            .accessibilityLabel("Due: \(t.due.map { dueText($0) } ?? "no date")")
            if !session.guest {
                Menu { assignees(t) } label: { Label(t.assignee?.name ?? "Unassigned", systemImage: t.assignee?.kind == "agent" ? "cpu" : "person").foregroundStyle(t.assignee?.kind == "agent" ? Color.hViolet : Color.hFg.opacity(0.8)).pill() }
                    .accessibilityLabel("Assignee: \(t.assignee?.name ?? "nobody")")
                Menu { projects(t) } label: { Label(t.project, systemImage: "folder").foregroundStyle(Color.hFg.opacity(0.8)).pill() }
                    .accessibilityLabel("Project: \(t.project)")
                if t.priority != 2 { Menu { priorities(t) } label: { Label(priorityLabels[min(max(t.priority, 0), 4)], systemImage: "flag").foregroundStyle(t.priority == 0 ? Color.hDestructive : Color.hFg.opacity(0.8)).pill() } }
                if let r = t.repeat { Menu { repeats(t) } label: { Label(scheduleLabel(r, due: t.due), systemImage: "repeat").foregroundStyle(Color.hFg.opacity(0.8)).pill() } }
            }
        }
        .buttonStyle(.plain).disabled(locked).frame(minHeight: 44)
    }

    private func option(_ label: String, on: Bool, _ pick: @escaping () -> Void) -> some View {
        Button { if !on { pick() } } label: { if on { Label(label, systemImage: "checkmark") } else { Text(label) } }
    }
    @ViewBuilder private func assignees(_ t: Task) -> some View {
        option("Unassigned", on: t.assignee == nil) { change(t, ["assignee": ""]) }
        ForEach(session.people) { m in option(m.kind == "agent" ? "\(m.name) (agent)" : m.name, on: m.id == t.assignee?.id) { change(t, ["assignee": m.id]) } }
    }
    private func projects(_ t: Task) -> some View {
        ForEach(session.projects) { p in option(p.label, on: p.id == t.project_id) { change(t, ["project": p.id]) } }
    }
    private func priorities(_ t: Task) -> some View {
        ForEach(0..<5) { p in option(priorityLabels[p], on: p == t.priority) { change(t, ["priority": p]) } }
    }
    @ViewBuilder private func repeats(_ t: Task) -> some View {
        option("Doesn't repeat", on: t.repeat == nil) { change(t, ["repeat": ""]) }
        ForEach(["daily", "weekdays", "weekly", "biweekly", "monthly", "yearly"], id: \.self) { r in option(repeatLabel[r] ?? r, on: r == t.repeat) { change(t, ["repeat": r]) } }
    }

    private func menu(_ t: Task) -> some View {
        Menu {
            if let base = session.client?.base { ShareLink("Share link", item: base.appendingPathComponent("tasks/\(id)")) }
            if session.guest { EmptyView() } else if t.deleted_at != nil {
                Button("Restore", systemImage: "arrow.uturn.backward") { Job { await session.act { c in try await c.tool("restore_task", ["id": id]) as Ignored } } }
            } else {
                Menu("Priority") { priorities(t) }
                Menu("Repeat") { repeats(t) }
                Button("Add related task…", systemImage: "link") { picking = .related }
                if t.status == "cancelled" { Button("Unarchive", systemImage: "tray.and.arrow.up") { change(t, ["status": "open"]) } }
                else if !t.closed { Button("Archive", systemImage: "archivebox") { Job { await session.close(t, "cancelled") } } }
                Button("Move to trash", systemImage: "trash", role: .destructive) { trash() }
            }
        } label: { Image(systemName: "ellipsis") }.accessibilityLabel("More actions")
    }

    private func trash() {
        Job {
            guard await session.act({ c in try await c.tool("trash_task", ["id": id]) as Ignored }) != nil else { return }
            session.toast = Toast(text: "Moved to trash") { c in let _: Ignored = try await c.tool("restore_task", ["id": id]) }
            dismiss()
        }
    }

    @ViewBuilder private func banners(_ t: Task) -> some View {
        if let c = t.claimed_by, !t.closed {
            banner(c.kind == "agent" ? "sparkles" : "hammer", "\(c.name) is working on this", c.kind == "agent" ? .hViolet : .hAmberFg)
        }
        if let w = t.waiting_on, !t.closed {
            Button { chat = true } label: {
                banner("questionmark.bubble", w.id == session.meID ? "Your input is needed to go on: answer in the chat" : "Waiting on \(w.name): answer in the chat", .hAmberFg)
            }
            .buttonStyle(.plain)
        }
        if !session.guest { Approvals(task: id) }
    }
    private func banner(_ icon: String, _ text: String, _ tone: Color) -> some View {
        Label(text, systemImage: icon).font(.subheadline).foregroundStyle(tone)
            .frame(maxWidth: .infinity, alignment: .leading).padding(12).background(tone.opacity(0.1), in: RoundedRectangle(cornerRadius: 12))
    }

    // ---- other tasks ----

    @ViewBuilder private func links(_ t: Task, locked: Bool) -> some View {
        if !session.guest {
            ForEach(t.blocked_by ?? [], id: \.self) { b in
                HStack {
                    NavigationLink(value: Route.task(b)) { Label("Waits on \(b)", systemImage: "lock").font(.subheadline).foregroundStyle(Color.hAmberFg).frame(maxWidth: .infinity, minHeight: 44, alignment: .leading) }
                    if !locked {
                        Button("Remove") {
                            Job {
                                let set = { (c: Client, remove: Bool) async throws in let _: Ignored = try await c.tool("link_tasks", ["blocker": b, "blocked": id, "remove": remove]) }
                                if await session.act({ c in try await set(c, true) }) != nil { session.toast = Toast(text: "No longer waits on \(b)") { c in try await set(c, false) } }
                            }
                        }
                        .font(.footnote).frame(minHeight: 44)
                    }
                }
                .buttonStyle(.plain).padding(.horizontal, 12).background(Color.hAmber.opacity(0.1), in: RoundedRectangle(cornerRadius: 12))
            }
        }
        if let related = t.related, !related.isEmpty {
            VStack(alignment: .leading, spacing: 0) {
                SectionTitle(text: "Related")
                ForEach(related) { r in
                    HStack {
                        NavigationLink(value: Route.task(r.id)) {
                            Label(r.title, systemImage: "checkmark.square").font(.subheadline).lineLimit(1)
                                .strikethrough(r.status == "done" || r.status == "cancelled").frame(maxWidth: .infinity, minHeight: 44, alignment: .leading).contentShape(Rectangle())
                        }
                        if !locked { Button { link(r, remove: true) } label: { Image(systemName: "xmark").font(.caption).foregroundStyle(Color.hMutedFg).frame(width: 44, height: 44) }.accessibilityLabel("Unlink \(r.title)") }
                    }
                    .buttonStyle(.plain)
                }
            }
        }
    }

    private func link(_ other: TaskRef, remove: Bool) {
        let set = { (c: Client, remove: Bool) async throws in
            let _: Ignored = try await c.tool("link_tasks", ["blocker": id, "blocked": other.id, "type": "related", "remove": remove])
        }
        Job {
            guard await session.act({ c in try await set(c, remove) }) != nil else { return }
            session.toast = Toast(text: "\(remove ? "Unlinked" : "Linked") “\(other.title)”") { c in try await set(c, !remove) }
        }
    }

    // ---- the chat's way in ----

    private func chatBar(_ d: TaskDetail) -> some View {
        let step = session.trails[id]?.steps.last.map(stepLine)
        let typing = (d.here ?? []).filter { $0.typing == true }.map(\.member.name)
        return Button { chat = true } label: {
            HStack(spacing: 10) {
                Image(systemName: step == nil ? "bubble.left" : "sparkles").foregroundStyle(step == nil ? Color.hMutedFg : Color.hViolet)
                Group {
                    if let step { Text(step).foregroundStyle(Color.hMutedFg) }
                    else if !typing.isEmpty { Text("\(typing.joined(separator: " and ")) typing…").foregroundStyle(Color.hMutedFg) }
                    else if let last = d.comments.last { Text("\(Text(last.author?.name ?? "Someone").fontWeight(.medium)): \(snippet(last.body))") }
                    else { Text(d.task.assignee?.kind == "agent" ? "Message \(d.task.assignee!.name)…" : "Message…").foregroundStyle(Color.hMutedFg) }
                }
                .font(.subheadline).lineLimit(1).frame(maxWidth: .infinity, alignment: .leading)
                if !d.comments.isEmpty { Text("\(d.comments.count)").font(.caption).monospacedDigit().foregroundStyle(Color.hMutedFg).padding(.horizontal, 8).padding(.vertical, 2).background(Color.hAccent, in: Capsule()) }
                Image(systemName: "arrow.up").font(.subheadline.weight(.semibold)).foregroundStyle(Color.hBg).frame(width: 34, height: 34).background(Color.hFg, in: Circle())
            }
            .padding(6).padding(.leading, 8).card().shadow(color: .black.opacity(0.1), radius: 10, y: 3)
        }
        .buttonStyle(.plain).padding(.horizontal, 12).padding(.bottom, 8)
        .accessibilityLabel("Open chat, \(d.comments.count) messages").accessibilityIdentifier("open-chat")
    }
}

// Todos is the task's steps: tick, rename in place, add at the end, move and remove.
struct Todos: View {
    var task: String
    @Binding var todos: [Todo]
    var locked: Bool
    @EnvironmentObject var session: Session
    @State private var adding = ""
    @FocusState private var focus: String? // a todo's id, or "new"

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ForEach(todos) { td in
                TodoRow(todo: td, locked: locked, focus: $focus) { patch in
                    run(td, patch)
                } remove: { remove(td) }
                    .contextMenu {
                        if !locked {
                            let i = todos.firstIndex { $0.id == td.id } ?? 0
                            if i > 0 { Button("Move up", systemImage: "arrow.up") { run(td, ["position": i - 1]) } }
                            if i < todos.count - 1 { Button("Move down", systemImage: "arrow.down") { run(td, ["position": i + 1]) } }
                            Button("Remove", systemImage: "trash", role: .destructive) { remove(td) }
                        }
                    }
            }
            if !locked {
                HStack(spacing: 12) {
                    Image(systemName: "plus").font(.subheadline).foregroundStyle(Color.hMutedFg).frame(width: 22)
                    TextField("Add a todo…", text: $adding).font(.callout).focused($focus, equals: "new").submitLabel(.done).onSubmit(add).accessibilityIdentifier("add-todo")
                }
                .frame(minHeight: 44)
            }
        }
    }

    private func run(_ td: Todo, _ patch: [String: Any]) {
        let was = todos
        if let i = patch["position"] as? Int { todos = moveTodo(todos, td.id, to: i) }
        else if let i = todos.firstIndex(where: { $0.id == td.id }) {
            if let v = patch["done"] as? Bool { todos[i].done = v }
            if let v = patch["text"] as? String { todos[i].text = v }
        }
        Job {
            guard let out: TodosOut = await session.act({ c in try await c.tool("update_todo", patch.merging(["id": td.id]) { $1 }) }) else { todos = was; return }
            todos = out.todos
            if patch["text"] != nil {
                session.toast = Toast(text: "Changed “\(td.text)”") { c in let _: Ignored = try await c.tool("update_todo", ["id": td.id, "text": td.text]) }
            }
        }
    }

    private func remove(_ td: Todo) {
        let was = todos, at = todos.firstIndex { $0.id == td.id } ?? 0
        todos.removeAll { $0.id == td.id }
        Job {
            guard await session.act({ c in try await c.tool("remove_todo", ["id": td.id]) as Ignored }) != nil else { todos = was; return }
            session.toast = Toast(text: "Removed “\(td.text)”") { c in
                let out: TodosOut = try await c.tool("add_todos", ["task": task, "items": [td.text]])
                guard let new = out.todos.last else { return }
                let _: Ignored = try await c.tool("update_todo", ["id": new.id, "position": at, "done": td.done, "result": td.result ?? ""])
            }
        }
    }

    private func add() {
        let text = oneLine(adding)
        guard !text.isEmpty else { return }
        adding = ""
        focus = "new" // ready for the next one
        Job {
            if let out: TodosOut = await session.act({ c in try await c.tool("add_todos", ["task": task, "items": [text]]) }) { todos = out.todos } else { adding = text }
        }
    }
}

struct TodoRow: View {
    var todo: Todo
    var locked: Bool
    var focus: FocusState<String?>.Binding
    var update: ([String: Any]) -> Void
    var remove: () -> Void
    @State private var text = ""

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 6) {
            Button { update(["done": !todo.done]) } label: {
                Image(systemName: todo.done ? "checkmark.square.fill" : "square").font(.body)
                    .foregroundStyle(todo.done ? Color.hFg : Color.hFg.opacity(0.45)).frame(width: 28, height: 40)
            }
            .buttonStyle(.plain).padding(.leading, -3)
            .accessibilityLabel(todo.done ? "Mark \(todo.text) not done" : "Mark \(todo.text) done")
            VStack(alignment: .leading, spacing: 2) {
                TextField("Todo", text: $text, axis: .vertical).font(.callout).strikethrough(todo.done && focus.wrappedValue != todo.id)
                    .foregroundStyle(todo.done ? Color.hMutedFg : Color.hFg).focused(focus, equals: todo.id).submitLabel(.done)
                    .onChange(of: text) { if text.contains("\n") { text = text.replacingOccurrences(of: "\n", with: ""); focus.wrappedValue = nil } }
                if let r = todo.result, !r.isEmpty { Text("→ \(r)").font(.footnote).foregroundStyle(Color.hMutedFg) }
            }
            .padding(.vertical, 6)
        }
        .disabled(locked)
        .onChange(of: todo.text, initial: true) { if focus.wrappedValue != todo.id { text = todo.text } }
        .onChange(of: focus.wrappedValue) { was, now in
            guard was == todo.id, now != todo.id else { return }
            let new = oneLine(text)
            if new.isEmpty { remove() } else if new != todo.text { update(["text": new]) } else { text = todo.text }
        }
    }
}

// Properties are the fields a project adds to its tasks.
struct Properties: View {
    var task: Task
    var properties: [Property]
    var locked: Bool
    var save: ([String: Any]) -> Void
    @EnvironmentObject var session: Session
    @State private var day: Property?

    var body: some View {
        if !properties.isEmpty {
            VStack(spacing: 0) {
                ForEach(properties) { p in
                    HStack(spacing: 12) {
                        Text(p.name).font(.subheadline).foregroundStyle(Color.hMutedFg).frame(width: 110, alignment: .leading).lineLimit(1)
                        field(p, task.props?[p.name]).frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .frame(minHeight: 44)
                }
            }
            .disabled(locked)
            .sheet(item: $day) { p in DaySheet(title: p.name, value: task.props?[p.name]?.keys.first) { v in save([p.name: v.isEmpty ? NSNull() : v as Any]) } }
        }
    }

    @ViewBuilder private func field(_ p: Property, _ v: PropValue?) -> some View {
        switch p.type {
        case "select", "multi_select", "person":
            let many = p.type == "multi_select", chosen = v?.keys ?? []
            let choices = p.type == "person" ? session.people.map { ($0.id, $0.name) } : (p.options ?? []).map { ($0, $0) }
            Menu {
                ForEach(choices, id: \.0) { value, name in
                    Toggle(name, isOn: Binding { chosen.contains(value) } set: { on in
                        if many { save([p.name: on ? chosen + [value] : chosen.filter { $0 != value }]) } else { save([p.name: on ? value : NSNull() as Any]) }
                    })
                }
            } label: { shown(p, v) }.buttonStyle(.plain)
        case "date": Button { day = p } label: { shown(p, v) }.buttonStyle(.plain)
        default: PropertyText(property: p, value: v) { save([p.name: $0]) }
        }
    }
    private func shown(_ p: Property, _ v: PropValue?) -> some View {
        let text = propText(p.type, v)
        return Text(text.isEmpty ? "Empty" : text).font(.subheadline).foregroundStyle(text.isEmpty ? Color.hMutedFg.opacity(0.7) : Color.hFg)
            .lineLimit(2).multilineTextAlignment(.leading).frame(maxWidth: .infinity, minHeight: 44, alignment: .leading).contentShape(Rectangle())
            .accessibilityLabel("\(p.name): \(text.isEmpty ? "empty" : text)")
    }
}

struct PropertyText: View {
    var property: Property
    var value: PropValue?
    var save: (Any) -> Void
    @State private var text = ""
    @FocusState private var focused: Bool

    // A number is written the way this phone writes numbers.
    private var stored: String {
        switch value { case .number(let n): n.formatted(.number.grouping(.never)); case .text(let s): s; default: "" }
    }
    var body: some View {
        TextField("Empty", text: $text).font(.subheadline).focused($focused).keyboardType(property.type == "number" ? .numbersAndPunctuation : .default)
            .accessibilityLabel(property.name).submitLabel(.done)
            .onChange(of: stored, initial: true) { if !focused { text = stored } }
            .onChange(of: focused) { _, on in
                let new = text.trimmingCharacters(in: .whitespaces)
                if on || new == stored { return }
                if new.isEmpty { save(NSNull()) }
                else if property.type == "number" { if let n = try? Double(new, format: .number) { save(n) } else { text = stored } }
                else { save(new) }
            }
    }
}

// Approvals shows an agent's request on the task it's about, to decide in place.
struct Approvals: View {
    var task: String
    @EnvironmentObject var session: Session
    @StateObject private var all = Loader<ApprovalsOut>()
    var body: some View {
        VStack(spacing: 8) {
            ForEach((all.value?.approvals ?? []).filter { $0.task?.id == task }) { a in
                VStack(alignment: .leading, spacing: 8) {
                    Text("\(a.agent?.name ?? "An agent") wants to \(a.action == "trash" || a.action == "delete" ? "move this task to the trash" : a.action)\(a.reason.map { ": \($0)" } ?? ".")").font(.subheadline)
                    HStack {
                        Button("Approve") { decide(a, true) }.buttonStyle(.borderedProminent).foregroundStyle(Color.hBg)
                        Button("Deny") { decide(a, false) }.buttonStyle(.bordered)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading).padding(12).background(Color.hAmber.opacity(0.12), in: RoundedRectangle(cornerRadius: 12))
            }
        }
        .task(id: session.version) { await all.load(session, "approvals") { try await $0.tool("list_approvals") } }
    }
    private func decide(_ a: Approval, _ yes: Bool) {
        Job { if await session.act({ c in try await c.tool("decide_approval", ["id": a.id, "approve": yes]) as Ignored }) != nil { session.toast = Toast(text: yes ? "Approved" : "Request declined") } }
    }
}

struct RelatedPicker: View {
    var skip: [String]
    var pick: (TaskRef) -> Void
    @EnvironmentObject var session: Session
    @Environment(\.dismiss) private var dismiss
    @StateObject private var found = Loader<TasksOut>()
    @State private var query = ""

    var body: some View {
        NavigationStack {
            List((found.value?.tasks ?? []).filter { !skip.contains($0.id) }) { t in
                Button { pick(TaskRef(id: t.id, title: t.title)); dismiss() } label: {
                    HStack { Text(t.title).lineLimit(1); Spacer(); Text(t.project).font(.footnote).foregroundStyle(Color.hMutedFg) }
                }
            }
            .listStyle(.plain)
            .overlay { if let e = found.error { ErrorText(text: e) } else if found.value?.tasks.isEmpty == true { EmptyText(text: "No matches.") } }
            .searchable(text: $query, placement: .navigationBarDrawer(displayMode: .always), prompt: "Find a task")
            .navigationTitle("Add related task").navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } } }
            .task(id: query) {
                try? await Job.sleep(for: .milliseconds(query.isEmpty ? 0 : 200))
                if Job<Never, Never>.isCancelled { return }
                await found.load(session, "related") { try await $0.tool("search_tasks", query.isEmpty ? ["sort": "recent", "limit": 12] : ["query": query, "include_done": true, "limit": 12]) }
            }
        }
    }
}

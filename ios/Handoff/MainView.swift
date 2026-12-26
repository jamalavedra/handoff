import SwiftUI

// Signed-in shell: a navigation stack per tab under the web's floating bottom tab bar.
struct MainView: View {
    @EnvironmentObject var session: Session
    @EnvironmentObject var router: Router

    var body: some View {
        NavigationStack(path: Binding { router.paths[router.tab] ?? [] } set: { router.paths[router.tab] = $0 }) {
            Group {
                switch router.tab {
                case .tasks: TasksView()
                case .inbox: InboxView()
                case .projects: ProjectsView()
                }
            }
            .navigationDestination(for: Route.self) { r in
                switch r {
                case .task(let id): TaskDetailView(id: id).id(id)
                case .project(let id): ProjectView(id: id).id(id)
                case .note(let id): NoteView(id: id).id(id)
                case .search: SearchView()
                case .automations: AutomationsView()
                case .assistant, .today, .add: EmptyView() // these open as sheets or tabs
                }
            }
        }
        .id(router.tab)
        .overlay(alignment: .bottom) {
            if router.showsBars { bars.ignoresSafeArea(.keyboard) }
        }
        .sheet(item: $router.sheet) { s in
            switch s {
            case .add: QuickAddView(project: session.project(router.project)).presentationDetents([.height(280), .medium])
            case .assistant: AssistantView()
            case .more: MoreView()
            }
        }
        .task(id: session.version) { await session.loadShared() }
        .onChange(of: session.inbox.unread, initial: true) { UNUserNotificationCenter.current().setBadgeCount(session.inbox.unread) }
    }

    private var bars: some View {
        VStack(alignment: .trailing, spacing: 12) {
            Button { router.sheet = .assistant } label: {
                Image(systemName: "sparkles").font(.system(size: 19)).foregroundStyle(Color.hViolet)
                    .frame(width: 48, height: 48).background(Color.hCard, in: Circle())
                    .overlay(Circle().strokeBorder(Color.hBorder, lineWidth: 0.5))
                    .shadow(color: .black.opacity(0.12), radius: 8, y: 3)
            }
            .accessibilityLabel("Assistant")
            .padding(.trailing, 4)
            HStack(spacing: 4) {
                item(.tasks, "checklist", "Tasks")
                item(.inbox, "bell", "Inbox", badge: session.inbox.unread)
                item(.projects, "folder", "Projects")
                Button { router.sheet = .more } label: { label("ellipsis", "More", active: false) }
            }
            .padding(5)
            .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 16))
            .overlay(RoundedRectangle(cornerRadius: 16).strokeBorder(Color.hBorder, lineWidth: 0.5))
            .shadow(color: .black.opacity(0.15), radius: 12, y: 4)
        }
        .buttonStyle(.whole)
        .padding(.horizontal, 12).padding(.bottom, 8)
        .dynamicTypeSize(...DynamicTypeSize.xxLarge) // four labels have to fit side by side
    }

    private func item(_ t: Router.Tab, _ icon: String, _ name: String, badge: Int = 0) -> some View {
        Button {
            if router.tab == t { router.paths[t] = [] } else { router.tab = t }
        } label: { label(icon, name, active: router.tab == t, badge: badge) }
            .accessibilityLabel(badge > 0 ? "\(name), \(badge) unread" : name)
            .accessibilityAddTraits(router.tab == t ? .isSelected : [])
    }

    private func label(_ icon: String, _ name: String, active: Bool, badge: Int = 0) -> some View {
        VStack(spacing: 3) {
            Image(systemName: icon).font(.system(size: 19)).frame(height: 22)
                .overlay(alignment: .topTrailing) {
                    if badge > 0 {
                        Text("\(min(badge, 99))").font(.system(size: 10, weight: .bold)).monospacedDigit().fixedSize()
                            .foregroundStyle(.black).padding(.horizontal, 4).padding(.vertical, 1)
                            .background(Color.hUnseen, in: Capsule()).offset(x: 10, y: -5)
                    }
                }
            Text(name).font(.caption2.weight(.medium))
        }
        .foregroundStyle(active ? Color.hFg : Color.hMutedFg)
        .frame(maxWidth: .infinity).padding(.vertical, 7)
        .background(active ? Color.hAccent : .clear, in: RoundedRectangle(cornerRadius: 12))
        .contentShape(Rectangle())
    }
}

// Screen is a scrolling page with the search and new-task buttons every tab has.
struct Screen<Content: View>: View {
    @EnvironmentObject var router: Router
    var title: String
    @ViewBuilder var content: Content
    var body: some View {
        ScrollView {
            // PROBE: temporary
            let stack = probe == "eager" ? AnyLayout(VStackLayout(alignment: .leading, spacing: 6)) : nil
            if let stack { stack { OfflineBar(); content }.padding(.horizontal, 12).padding(.bottom, 150) } else {
            LazyVStack(alignment: .leading, spacing: 6) {
                OfflineBar()
                content
            }
            .padding(.horizontal, 12).padding(.bottom, 150) // clear of the floating bars
            }
        }
        .background(Color.hBg)
        .navigationTitle(title).navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItemGroup(placement: .topBarTrailing) {
                Button { router.open(.search) } label: { Image(systemName: "magnifyingglass") }.accessibilityLabel("Search")
                Button { router.sheet = .add } label: { Image(systemName: "plus") }.accessibilityLabel("New task")
            }
        }
    }
}

// Notifications, with updates about one task folded together (web/src/pages/notifications.tsx).
struct InboxView: View {
    @EnvironmentObject var session: Session

    var body: some View {
        Screen(title: "Inbox") {
            PushPrompt(push: session.push)
            if session.inbox.unread > 0 {
                Button("Mark all read") { Job { await session.act { c in try await c.tool("mark_read", ["all": true]) as Ignored } } }
                    .font(.subheadline).frame(minHeight: 44).frame(maxWidth: .infinity, alignment: .trailing)
            }
            ForEach(foldInbox(session.inbox.notifications)) { n in
                if let r = subject(task: n.first.task_id, note: n.first.note_id) { NavigationLink(value: r) { row(n) }.buttonStyle(.whole) } else { row(n) }
            }
            if session.inbox.notifications.isEmpty {
                EmptyText(text: "Nothing yet. When someone @mentions you, gives you a task or needs your approval, or an agent finishes something you asked for, it shows up here.")
            }
        }
        .refreshable { await session.loadShared() }
    }

    private func row(_ r: InboxRow) -> some View {
        HStack(alignment: .top, spacing: 12) {
            Avatar(member: r.first.actor, size: 32)
            VStack(alignment: .leading, spacing: 3) {
                Text(inboxText(r)).font(.subheadline).foregroundStyle(Color.hFg).lineLimit(3)
                if let x = r.first.excerpt, !x.isEmpty, r.first.kind != "assigned" {
                    Text(snippet(x)).font(.footnote).foregroundStyle(Color.hMutedFg).lineLimit(2)
                }
                Text(ago(r.first.at) + (r.all.count > 1 ? " · \(r.all.count) updates" : "")).font(.caption).foregroundStyle(Color.hMutedFg)
            }
            Spacer(minLength: 4)
            if !r.first.read { Circle().fill(Color.hUnseen).frame(width: 8, height: 8).padding(.top, 6).accessibilityLabel("Unread") }
        }
        .padding(12).frame(maxWidth: .infinity, alignment: .leading).card()
        .accessibilityElement(children: .combine)
    }
}

// PushPrompt offers notifications in the app first, so iOS's one question isn't wasted.
struct PushPrompt: View {
    @ObservedObject var push: Push
    var body: some View {
        if push.canAsk {
            HStack(spacing: 12) {
                Image(systemName: "bell.badge").foregroundStyle(Color.hMutedFg)
                Text("Hear about mentions, new tasks and agents that need you.").font(.subheadline)
                Spacer()
                Button("Turn on") { Job { await push.ask() } }.font(.subheadline.weight(.semibold)).frame(minHeight: 44)
            }
            .padding(.horizontal, 12).padding(.vertical, 4).card()
        }
    }
}

struct MoreView: View {
    @EnvironmentObject var session: Session
    @EnvironmentObject var router: Router
    @AppStorage("appearance") private var appearance = "system"

    var body: some View {
        NavigationStack {
            List {
                Section {
                    row("Today", "sun.max", .today)
                    row("Automations", "bolt", .automations)
                    row("Assistant", "sparkles", .assistant)
                    row("Search", "magnifyingglass", .search)
                }
                Section { Picker("Appearance", selection: $appearance) { Text("Match device").tag("system"); Text("Light").tag("light"); Text("Dark").tag("dark") } }
                AccountSection()
            }
            .navigationTitle(session.me?.org?.name ?? "More").navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { router.sheet = nil } } }
        }
        .presentationDetents([.medium, .large])
    }
    private func row(_ name: String, _ icon: String, _ r: Route) -> some View {
        Button { router.open(r) } label: { Label(name, systemImage: icon) }
    }
}

struct AccountSection: View {
    @EnvironmentObject var session: Session
    @State private var asking = false
    var body: some View {
        Section {
            if let m = session.me?.member {
                HStack(spacing: 12) {
                    Avatar(member: MemberRef(id: m.id, name: m.name, kind: "human"), size: 36)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(m.name).font(.body.weight(.medium))
                        Text([m.email, session.client?.base.host].compactMap { $0 }.joined(separator: " · ")).font(.footnote).foregroundStyle(Color.hMutedFg)
                    }
                }
            }
            Button("Sign out", role: .destructive) { asking = true }
                .confirmationDialog("Sign out of Handoff?", isPresented: $asking, titleVisibility: .visible) {
                    Button("Sign out", role: .destructive) { session.signOut() }
                } message: {
                    if !session.pending.isEmpty { Text("Tasks that haven't been sent stay on this phone until you sign in again.") }
                }
        }
    }
}

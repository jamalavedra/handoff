import SwiftUI

// All a guest gets: the tasks shared with them. The server refuses them everything else.
struct GuestView: View {
    @EnvironmentObject var session: Session
    @EnvironmentObject var router: Router
    @StateObject private var tasks = Loader<TasksOut>()

    var body: some View {
        NavigationStack(path: Binding { router.paths[.tasks] ?? [] } set: { router.paths[.tasks] = $0 }) {
            List {
                PushPrompt(push: session.push)
                if session.offline { Label("You're offline. This is what was here last time.", systemImage: "wifi.slash").font(.footnote).foregroundStyle(Color.hMutedFg) }
                Section("Shared with you") {
                    ForEach(tasks.value?.tasks ?? []) { t in
                        NavigationLink(value: Route.task(t.id)) {
                            HStack { Text(t.title).font(.subheadline.weight(.medium)).lineLimit(2); Spacer(); DuePill(task: t); Text(statusLabel(t.status)).font(.caption).foregroundStyle(Color.hMutedFg) }.frame(minHeight: 44)
                        }
                    }
                    if tasks.value?.tasks.isEmpty == true { EmptyText(text: "No task is shared with you right now.") }
                    ErrorText(text: tasks.error)
                }
                AccountSection()
            }
            .navigationTitle(session.me?.org?.name ?? "Handoff").navigationBarTitleDisplayMode(.inline)
            .navigationDestination(for: Route.self) { r in if case .task(let id) = r { TaskDetailView(id: id).id(id) } }
            .reloads(session.version) { await tasks.load(session, "shared_tasks") { try await $0.tool("shared_tasks") } }
        }
    }
}

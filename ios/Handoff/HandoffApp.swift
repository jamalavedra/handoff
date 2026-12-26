import SwiftUI

@main
struct HandoffApp: App {
    @UIApplicationDelegateAdaptor(AppDelegate.self) private var delegate
    @StateObject private var session = Session()
    @StateObject private var router = Router()
    @Environment(\.scenePhase) private var phase
    @AppStorage("appearance") private var appearance = "system"

    var body: some Scene {
        WindowGroup {
            RootView()
                .environmentObject(session)
                .environmentObject(router)
                .tint(.hFg)
                .preferredColorScheme(appearance == "light" ? .light : appearance == "dark" ? .dark : nil)
                .environment(\.openURL, OpenURLAction { url in
                    if let r = route(for: url, base: session.client?.base) { router.open(r); return .handled }
                    let whole = url.scheme == nil ? URL(string: url.relativeString, relativeTo: session.client?.base)?.absoluteURL : url
                    guard let whole, ["http", "https", "mailto", "tel"].contains(whole.scheme) else { return .discarded }
                    return .systemAction(whole)
                })
                .onOpenURL { url in if url.scheme == "handoff", let r = route(for: url, base: nil) { router.open(r) } }
                .onReceive(delegate.$opened) { if let r = $0 { router.open(r); delegate.opened = nil } }
                .onReceive(delegate.$token) { session.push.received($0, session) }
                .onChange(of: phase, initial: true) {
                    if phase == .active { session.start(); session.changed() } else if phase == .background { session.stop() }
                }
        }
    }
}

// Router is which screen shows: a tab, what's open on top of it, and the sheet over both.
@MainActor
final class Router: ObservableObject {
    enum Tab: Hashable { case tasks, inbox, projects }
    enum Sheet: Identifiable { case add, assistant, more; var id: Self { self } }
    @Published var tab = Tab.tasks
    @Published var paths: [Tab: [Route]] = [:]
    @Published var sheet: Sheet?
    @Published var today = 0
    // Counts openings, so a sheet with a link in it knows to get out of the way.
    @Published private(set) var opened = 0

    var top: Route? { paths[tab]?.last }
    var project: String? { if case .project(let id)? = top { id } else { nil } }

    // Like the web on a phone, an open task or note has the whole screen, without the floating bars. Search needs the room for its keyboard.
    var showsBars: Bool {
        switch top { case .task, .note, .search: false; default: true }
    }

    func open(_ r: Route) {
        sheet = nil
        opened += 1
        switch r {
        case .add: sheet = .add
        case .assistant: sheet = .assistant
        case .today: tab = .tasks; paths[.tasks] = []; today += 1
        default: if top != r { paths[tab, default: []].append(r) }
        }
    }
}

struct RootView: View {
    @EnvironmentObject var session: Session
    var body: some View {
        Group {
            if !session.signedIn { SignInView() } else if session.guest { GuestView() } else { MainView() }
        }
        .toasts()
    }
}

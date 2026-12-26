import SwiftUI

// AssistantChat is the private conversation with the workspace's agent. It lasts until the app quits or the person signs out.
@MainActor
final class AssistantChat: ObservableObject {
    @Published private(set) var messages: [AssistantMessage] = []
    @Published private(set) var turn: String? // the one being answered
    private var chat = 0

    func reset() { chat += 1; messages = []; turn = nil }

    func ask(_ text: String, _ session: Session, about: [String: String]) {
        let t = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !t.isEmpty, turn == nil else { return }
        messages.append(AssistantMessage(mine: true, text: t, turn: UUID().uuidString))
        send(session, about)
    }
    // retry sends the same turn again: the server carries on from what it already did.
    func retry(_ session: Session, about: [String: String]) {
        messages.removeAll(where: \.failed)
        send(session, about)
    }

    private func send(_ session: Session, _ about: [String: String]) {
        let history = messages.filter { !$0.failed }, mine = chat
        guard let c = session.client, let id = history.last?.turn else { return }
        turn = id
        Job {
            var answer: AssistantMessage
            do {
                let r: AssistantReply = try await c.tool("assistant_chat", ["turn": id, "messages": history.map(forServer)].merging(about) { $1 }, timeout: 300)
                answer = AssistantMessage(mine: false, text: r.error ?? r.reply, steps: activitySteps(r.steps ?? []), blocks: r.blocks ?? [], failed: r.error?.isEmpty == false)
                if r.changed { session.changed() }
            } catch { answer = AssistantMessage(mine: false, text: session.explain(error) ?? "Stopped.", failed: true) }
            guard mine == chat else { return } // a new chat started meanwhile
            turn = nil
            messages.append(answer)
        }
    }
}

struct AssistantView: View {
    @EnvironmentObject var session: Session
    var body: some View { AssistantPanel(chat: session.assistant).toasts() }
}

struct AssistantPanel: View {
    @ObservedObject var chat: AssistantChat
    @EnvironmentObject var session: Session
    @EnvironmentObject var router: Router
    @StateObject private var status = Loader<AssistantStatus>()
    @State private var draft = ""
    @FocusState private var focused: Bool

    // What the person has open, so "this" means something.
    private var about: [String: String] {
        switch router.top { case .task(let id): ["task": id]; case .project(let id): ["project": id]; default: [:] }
    }
    private var agent: String { status.value?.agent?.name ?? "Assistant" }

    var body: some View {
        NavigationStack {
            ScrollViewReader { scroll in
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 16) {
                        if status.value?.enabled == false {
                            EmptyText(text: "The assistant isn't set up yet. \(session.me?.member?.role == "admin" ? "Choose an agent and a model on the web, in Admin → Triage." : "Ask an admin to set up triage.")")
                        } else if chat.messages.isEmpty { welcome }
                        ForEach(chat.messages) { message($0) }
                        if let turn = chat.turn { LiveSteps(trail: session.trails[turn] ?? Trail(agent: status.value?.agent)) }
                        if chat.messages.last?.failed == true, chat.turn == nil {
                            Button("Try again", systemImage: "arrow.clockwise") { chat.retry(session, about: about) }.font(.subheadline).frame(minHeight: 44)
                        }
                        Color.clear.frame(height: 1).id("end")
                    }
                    .padding(16)
                }
                .scrollDismissesKeyboard(.interactively)
                .onChange(of: chat.messages.count) { withAnimation { scroll.scrollTo("end", anchor: .bottom) } }
            }
            .background(Color.hBg)
            .safeAreaInset(edge: .bottom) {
                if status.value?.enabled != false {
                    Composer(text: $draft, focused: $focused, placeholder: "Ask or tell the assistant…", busy: chat.turn != nil) { ask(draft); draft = "" } extras: { EmptyView() }
                        .padding(.horizontal, 12).padding(.vertical, 8).background(.bar)
                }
            }
            .navigationTitle(agent).navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Done") { router.sheet = nil } }
                ToolbarItem(placement: .primaryAction) { if !chat.messages.isEmpty { Button { chat.reset() } label: { Image(systemName: "square.and.pencil") }.accessibilityLabel("New chat") } }
            }
        }
        .task { await status.load(session, "get_assistant") { try await $0.tool("get_assistant") } }
    }

    private func ask(_ text: String) { chat.ask(text, session, about: about) }

    private var welcome: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text("How can I help?").font(.title3.weight(.semibold))
            Text("Private to you. Ask about tasks, or have them created, moved, closed or commented on.").font(.subheadline).foregroundStyle(Color.hMutedFg).padding(.bottom, 8)
            suggestion("What's overdue?", "exclamationmark.circle", "What's overdue? Group it by project.")
            suggestion("My week", "calendar", "What's on my plate this week? List my open tasks by due date.")
            Button { draft = "Create tasks for: "; focused = true } label: { row("Plan some work", "text.badge.plus") }.buttonStyle(.whole)
        }
    }
    private func suggestion(_ title: String, _ icon: String, _ prompt: String) -> some View {
        Button { ask(prompt) } label: { row(title, icon) }.buttonStyle(.whole)
    }
    private func row(_ title: String, _ icon: String) -> some View {
        Label(title, systemImage: icon).font(.subheadline.weight(.medium)).frame(maxWidth: .infinity, minHeight: 48, alignment: .leading).padding(.horizontal, 12).card(12)
    }

    @ViewBuilder private func message(_ m: AssistantMessage) -> some View {
        if m.mine {
            Text(m.text).font(.callout).padding(12).background(Color.hAccent, in: RoundedRectangle(cornerRadius: 16)).padding(.leading, 40).frame(maxWidth: .infinity, alignment: .trailing)
        } else {
            VStack(alignment: .leading, spacing: 6) {
                if !m.steps.isEmpty { StepsView(steps: m.steps) }
                if m.failed { Label(m.text, systemImage: "exclamationmark.circle").font(.callout).foregroundStyle(Color.hDestructive) } else { MarkdownView(text: m.text, mentions: session.people.map(\.name), font: .callout).textSelection(.enabled) }
                ForEach(Array(m.blocks.enumerated()), id: \.offset) { BlockView(block: $1, page: "") }
            }
        }
    }
}

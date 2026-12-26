import SwiftUI

// A task's chat with the team and its agents.
struct TaskChatView: View {
    let id: String
    @ObservedObject var detail: Loader<TaskDetail>
    @EnvironmentObject var session: Session
    @Environment(\.dismiss) private var dismiss
    @State private var draft = ""
    @State private var files: [PickedFile] = []
    @State private var reply: Comment?
    @State private var editing: Comment?
    @State private var deleting: Comment?
    @State private var sending = false
    @State private var lastTyping = Date.distantPast
    @FocusState private var focused: Bool

    private var comments: [Comment] { detail.value?.comments ?? [] }
    private var task: Task? { detail.value?.task }
    private var locked: Bool { task == nil || task?.deleted_at != nil }
    private var names: [String] { session.people.map(\.name) }

    var body: some View {
        NavigationStack {
            ScrollViewReader { scroll in
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 16) {
                        ForEach(comments) { message($0) }
                        if comments.isEmpty {
                            EmptyText(text: task?.assignee?.kind == "agent" ? "Ask \(task!.assignee!.name) anything about this task." : session.guest ? "Talk about this task here." : "Talk about this task here. Type @ to mention someone or an agent.")
                        }
                        if let trail = session.trails[id] { LiveSteps(trail: trail) }
                        let typing = (detail.value?.here ?? []).filter { $0.typing == true && $0.member.kind != "agent" }.map(\.member.name)
                        if !typing.isEmpty { Text("\(typing.joined(separator: " and ")) typing…").font(.footnote).foregroundStyle(Color.hMutedFg) }
                        Color.clear.frame(height: 1).id("end")
                    }
                    .padding(16)
                }
                .defaultScrollAnchor(.bottom)
                .scrollDismissesKeyboard(.interactively)
                .onChange(of: comments.count) { withAnimation { scroll.scrollTo("end", anchor: .bottom) } }
                .onChange(of: focused) { if focused { withAnimation { scroll.scrollTo("end", anchor: .bottom) } } }
            }
            .background(Color.hBg)
            .safeAreaInset(edge: .bottom) { if !locked { composer } }
            .navigationTitle("Task chat").navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Done") { dismiss() } } }
            .refreshable { session.changed() }
        }
        .toasts()
        .sheet(item: $editing) { c in
            TextSheet(title: "Edit message", text: c.body) { text in
                guard let d: TaskDetail = await session.act({ api in try await api.tool("edit_comment", ["comment": c.id, "body": text]) }) else { return false }
                detail.value = d
                return true
            }
        }
        .confirmationDialog("Delete this message?", isPresented: Binding { deleting != nil } set: { if !$0 { deleting = nil } }, titleVisibility: .visible, presenting: deleting) { c in
            Button("Delete", role: .destructive) {
                Job { if await session.act({ api in try await api.tool("delete_comment", ["comment": c.id]) as Ignored }) != nil { detail.value?.comments.removeAll { $0.id == c.id } } }
            }
        } message: { _ in Text("It disappears from the chat for everyone and can't be brought back.") }
    }

    // ---- a message ----

    private func message(_ c: Comment) -> some View {
        let mine = c.author?.id == session.meID, agent = c.author?.kind == "agent"
        // The agent's question, while the task waits on me: its answers are a tap away.
        let answers = c.id == comments.last?.id && task?.waiting_on?.id == session.meID && !locked ? c.options ?? [] : []
        return HStack(alignment: .top, spacing: 10) {
            if mine { Spacer(minLength: 36) } else { Avatar(member: c.author, size: 28) }
            VStack(alignment: mine ? .trailing : .leading, spacing: 6) {
                if !mine {
                    Text("\(Text(c.author?.name ?? "Someone").fontWeight(.semibold).foregroundStyle(Color.hFg))\(c.on_behalf_of.map { " for \($0.name)" } ?? "") · \(ago(c.created_at))\(c.edited_at == nil ? "" : " · Edited")").font(.caption).foregroundStyle(Color.hMutedFg)
                }
                if let steps = c.activity, !steps.isEmpty { StepsView(steps: steps) }
                VStack(alignment: .leading, spacing: 8) {
                    if let r = c.reply_to { Quote(author: r.author?.name, text: r.deleted == true ? "Message deleted" : r.excerpt) }
                    if let p = c.passage { Quote(author: p.changed == true ? "From the task's text, which has changed since" : "From the task's text", text: p.text) }
                    MarkdownView(text: c.body, mentions: names, font: .callout)
                    ForEach(Array((c.blocks ?? []).enumerated()), id: \.offset) { BlockView(block: $1, page: "tasks/\(id)") }
                }
                .padding(agent ? 0 : 12)
                .background(agent ? .clear : mine ? Color.hAccent : Color.hCard, in: RoundedRectangle(cornerRadius: 16))
                .overlay { if !agent && !mine { RoundedRectangle(cornerRadius: 16).strokeBorder(Color.hBorder, lineWidth: 0.5) } }
                .contentShape(.contextMenuPreview, RoundedRectangle(cornerRadius: 16))
                .contextMenu { if !locked { actions(c, mine: mine) } }
                if mine { Text(ago(c.created_at) + (c.edited_at == nil ? "" : " · Edited")).font(.caption2).foregroundStyle(Color.hMutedFg) }
                reactions(c)
                if !answers.isEmpty {
                    VStack(alignment: .leading, spacing: 6) {
                        ForEach(answers, id: \.self) { a in
                            Button { send(a, reply: nil, files: []) } label: { Text(a).font(.subheadline.weight(.medium)).multilineTextAlignment(.leading).padding(.horizontal, 14).padding(.vertical, 8).frame(minHeight: 44).card(22) }
                                .buttonStyle(.plain).disabled(sending)
                        }
                    }
                    .accessibilityElement(children: .contain).accessibilityLabel("Quick answers")
                }
            }
            .fixedSize(horizontal: false, vertical: true)
            if !mine { Spacer(minLength: 0) }
        }
        .frame(maxWidth: .infinity, alignment: mine ? .trailing : .leading)
    }

    private static let emoji = ["👍", "✅", "👀", "🎉", "❤️", "🙏", "😄", "🚀"]

    @ViewBuilder private func actions(_ c: Comment, mine: Bool) -> some View {
        ControlGroup { ForEach(Self.emoji.prefix(4), id: \.self) { e in Button(e) { react(c, e) } } }
        Button("Reply", systemImage: "arrowshape.turn.up.left") { reply = c; focused = true }
        Button("Copy", systemImage: "doc.on.doc") { UIPasteboard.general.string = c.body }
        if !session.guest {
            if mine { Button("Edit", systemImage: "pencil") { editing = c } }
            if mine || session.me?.member?.role == "admin" { Button("Delete…", systemImage: "trash", role: .destructive) { deleting = c } }
        }
    }

    @ViewBuilder private func reactions(_ c: Comment) -> some View {
        HStack(spacing: 4) {
            ForEach(c.reactions ?? [], id: \.emoji) { r in
                Button { react(c, r.emoji) } label: {
                    Text("\(r.emoji) \(r.count)").font(.caption).monospacedDigit().padding(.horizontal, 8).frame(minHeight: 28)
                        .background(r.mine == true ? Color.hAccent : .clear, in: Capsule()).overlay(Capsule().strokeBorder(r.mine == true ? Color.hMutedFg : Color.hBorder))
                }
                .accessibilityLabel("\(r.emoji), \(r.count), \(r.by.joined(separator: ", "))").accessibilityHint(r.mine == true ? "Takes yours back" : "Adds yours")
            }
            if !locked {
                Menu { ForEach(Self.emoji, id: \.self) { e in Button(e) { react(c, e) } } } label: { Image(systemName: "face.smiling").font(.footnote).foregroundStyle(Color.hMutedFg).frame(width: 36, height: 32) }
                    .accessibilityLabel("Add a reaction")
                Button { reply = c; focused = true } label: { Image(systemName: "arrowshape.turn.up.left").font(.footnote).foregroundStyle(Color.hMutedFg).frame(width: 36, height: 32) }
                    .accessibilityLabel("Reply")
            }
        }
        .buttonStyle(.plain).disabled(locked)
    }
    private func react(_ c: Comment, _ e: String) { Job { await session.act { api in try await api.tool("react", ["comment": c.id, "emoji": e]) as Ignored } } }

    // ---- writing ----

    private var composer: some View {
        VStack(alignment: .leading, spacing: 8) {
            if let r = reply {
                HStack {
                    Quote(author: r.author?.name, text: snippet(r.body))
                    Spacer()
                    Button { reply = nil } label: { Image(systemName: "xmark").font(.footnote).frame(width: 44, height: 36) }.accessibilityLabel("Don't reply to this")
                }
            }
            ForEach(files) { f in
                HStack {
                    Label(f.name, systemImage: "paperclip").font(.footnote).lineLimit(1)
                    Spacer()
                    Button { files.removeAll { $0.id == f.id } } label: { Image(systemName: "xmark").font(.footnote).frame(width: 44, height: 32) }.accessibilityLabel("Remove \(f.name)").disabled(sending)
                }
            }
            Composer(text: $draft, focused: $focused, placeholder: task?.assignee?.kind == "agent" ? "Message \(task!.assignee!.name)…" : "Message…",
                     mentions: !session.guest, task: id, canSend: !files.isEmpty, busy: sending) { send(draft, reply: reply, files: files) } extras: {
                if !session.guest { FileButton { files += $0 } label: { Image(systemName: "paperclip").frame(width: 38, height: 40) }.accessibilityLabel("Attach files").disabled(sending) }
            }
        }
        .buttonStyle(.plain)
        .padding(.horizontal, 12).padding(.vertical, 8).background(.bar)
        .onChange(of: draft) {
            guard !draft.isEmpty, Date.now.timeIntervalSince(lastTyping) > 3, let c = session.client else { return }
            lastTyping = .now
            Job { let _: Ignored? = try? await c.tool("watch_task", ["id": id, "typing": true]) }
        }
    }

    private func send(_ body: String, reply r: Comment?, files picked: [PickedFile]) {
        sending = true
        Job {
            defer { sending = false }
            let out: TaskDetail? = await session.act { c in
                var sent: [Attachment] = []
                for f in picked {
                    let a = if let done = f.sent { done } else { try await c.upload(["task": id], name: f.name, data: f.data) }
                    if let i = files.firstIndex(where: { $0.id == f.id }) { files[i].sent = a }
                    sent.append(a)
                }
                var input: [String: Any] = ["id": id, "body": withFiles(body, sent)]
                if let r { input["reply_to"] = r.id }
                return try await c.tool("comment", input)
            }
            guard let out else { return }
            detail.value = out
            if draft == body { draft = "" } // what was typed since stays
            files.removeAll { f in picked.contains { $0.id == f.id } }
            reply = nil
            lastTyping = .distantPast
        }
    }
}

struct Quote: View {
    var author: String?
    var text: String
    var body: some View {
        VStack(alignment: .leading, spacing: 1) {
            if let author { Text(author).font(.caption.weight(.semibold)) }
            Text(text).font(.caption).lineLimit(2)
        }
        .foregroundStyle(Color.hMutedFg).padding(.leading, 8)
        .overlay(alignment: .leading) { Rectangle().fill(Color.hMutedFg.opacity(0.5)).frame(width: 2) }
        .accessibilityElement(children: .combine)
    }
}

// BlockView shows what an agent attached to its message. Kinds the app has no view for open on the web.
struct BlockView: View {
    var block: Block
    var page: String
    @EnvironmentObject var session: Session
    var body: some View {
        if !block.images.isEmpty {
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 8) {
                    ForEach(Array(block.images.enumerated()), id: \.offset) { _, i in
                        VStack(alignment: .leading, spacing: 4) {
                            RemoteImage(path: i.src, name: i.caption ?? i.host, fill: true).frame(width: 176, height: 128).clipped()
                            if let url = URL(string: i.page) { Link(i.caption ?? i.host, destination: url).font(.caption).lineLimit(1).padding(.horizontal, 8).padding(.bottom, 8) }
                        }
                        .frame(width: 176).card(12).clipShape(RoundedRectangle(cornerRadius: 12))
                    }
                }
            }
        } else if block.type != "images", let base = session.client?.base {
            let name = ["map": "map", "route": "route", "reminder": "reminder", "people": "people", "action": "action waiting for you"][block.type] ?? "attachment"
            // The system's own opener: in the app, this address is the task that's already open.
            Button { UIApplication.shared.open(base.appendingPathComponent(page)) } label: { Label("Open the \(name) on the web", systemImage: "arrow.up.right.square").font(.footnote).padding(10).card(12) }.buttonStyle(.plain)
        }
    }
}

// StepsView is an agent's steps folded to one line; a tap opens them.
struct StepsView: View {
    var steps: [ActivityStep]
    @State private var open = false
    var body: some View {
        let s = stepSummary(steps)
        VStack(alignment: .leading, spacing: 6) {
            Button { withAnimation(.snappy) { open.toggle() } } label: {
                Text("\(s.headline) · \(s.label) \(Image(systemName: open ? "chevron.up" : "chevron.down"))").font(.footnote).foregroundStyle(Color.hMutedFg).multilineTextAlignment(.leading).frame(minHeight: 32).contentShape(Rectangle())
            }
            .buttonStyle(.plain).accessibilityHint(open ? "Hides the steps" : "Shows the steps")
            if open { StepRows(steps: steps) }
        }
    }
}

struct StepRows: View {
    var steps: [ActivityStep]
    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            ForEach(Array(steps.enumerated()), id: \.offset) { _, s in
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    Image(systemName: s.error?.isEmpty == false ? "exclamationmark.triangle" : ["thought": "text.bubble", "lookup": "magnifyingglass", "write": "pencil"][s.type] ?? "checklist").font(.caption2).frame(width: 14)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(stepLine(s)).font(.footnote)
                        if let e = s.error, !e.isEmpty { Text(e).font(.caption).foregroundStyle(Color.hDestructive) }
                        ForEach(s.tasks ?? []) { t in
                            if let url = URL(string: "/tasks/\(t.id)") { Link(t.title, destination: url).font(.footnote).underline().lineLimit(1) }
                        }
                    }
                }
            }
        }
        .foregroundStyle(Color.hMutedFg).padding(.leading, 10).overlay(alignment: .leading) { Rectangle().fill(Color.hBorder).frame(width: 1) }
    }
}

struct LiveSteps: View {
    var trail: Trail
    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) { ProgressView().controlSize(.small); Text("\(trail.agent?.name ?? "The agent") is working on it…").font(.footnote).foregroundStyle(Color.hViolet) }
            StepRows(steps: trail.steps)
        }
        .accessibilityElement(children: .combine)
    }
}

// Composer is where a message is written, by typing or by voice, with the @ menu over it.
struct Composer<Extras: View>: View {
    @Binding var text: String
    var focused: FocusState<Bool>.Binding
    var placeholder: String
    var mentions = false
    var task: String?
    var canSend = false // there is something besides text
    var busy: Bool
    var send: () -> Void
    @ViewBuilder var extras: Extras
    @EnvironmentObject var session: Session
    @StateObject private var dictation = Dictation()
    @State private var caret = 0
    @State private var found: [Task] = []

    private var query: (start: Int, query: String)? { mentions && !dictation.listening ? mentionQuery(text, caret) : nil }
    private var empty: Bool { text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && !canSend }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            if let q = query { menu(q) }
            if let p = dictation.problem { Text(p).font(.footnote).foregroundStyle(Color.hDestructive) }
            HStack(alignment: .bottom, spacing: 2) {
                extras
                TextField(placeholder, text: $text, axis: .vertical).lineLimit(1...6).font(.body).focused(focused)
                    .padding(.horizontal, 6).frame(minHeight: 40).accessibilityIdentifier("composer")
                    .onChange(of: text) { old, new in caret = caretAfter(old, new) }
                Button { dictation.toggle(text) { text = $0 } } label: {
                    Image(systemName: dictation.listening ? "waveform" : "mic").symbolEffect(.variableColor, isActive: dictation.listening)
                        .foregroundStyle(dictation.listening ? Color.hDestructive : Color.hMutedFg).frame(width: 38, height: 40)
                }
                .accessibilityLabel(dictation.listening ? "Stop dictating" : "Dictate")
                Button { dictation.stop(); send() } label: {
                    Image(systemName: "arrow.up").font(.subheadline.weight(.semibold)).foregroundStyle(Color.hBg).frame(width: 34, height: 34)
                        .background(Color.hFg.opacity(empty || busy ? 0.25 : 1), in: Circle()).frame(width: 40, height: 40)
                }
                .disabled(empty || busy).accessibilityLabel("Send")
            }
            .foregroundStyle(Color.hMutedFg).padding(4).card(20)
        }
        .buttonStyle(.plain)
        .onDisappear { dictation.stop() }
    }

    private func menu(_ q: (start: Int, query: String)) -> some View {
        let members = matchMembers(session.people, q.query)
        let insert = { (s: String) in
            text = replaceQuery(text, start: q.start, caret: caret, with: s)
            caret = text.count
        }
        return ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 6) {
                ForEach(members) { m in
                    Button { insert("@\(m.name) ") } label: { HStack(spacing: 6) { Avatar(member: m, size: 20); Text(m.name) }.pill().frame(minHeight: 44) }.accessibilityLabel("Mention \(m.name)")
                }
                ForEach(found) { t in
                    Button { insert(taskMention(t)) } label: { Label(t.title, systemImage: "checkmark.square").frame(maxWidth: 200).pill().frame(minHeight: 44) }.accessibilityLabel("Link \(t.title)")
                }
            }
        }
        .foregroundStyle(Color.hFg)
        .task(id: q.query) {
            try? await Job.sleep(for: .milliseconds(150))
            guard !Job<Never, Never>.isCancelled, let c = session.client else { return }
            let out: TasksOut? = try? await c.tool("search_tasks", q.query.isEmpty ? ["sort": "recent", "limit": 4] : ["query": q.query, "limit": 5])
            if let out { found = out.tasks.filter { $0.id != task } }
        }
    }
}

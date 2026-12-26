import SwiftUI

// Automations are repeating tasks, usually an agent's: run one now, pause it, and see how its runs went.
struct AutomationsView: View {
    @EnvironmentObject var session: Session
    @StateObject private var tasks = Loader<TasksOut>()

    private var list: [Task]? {
        tasks.value.map { stable($0.tasks.filter { $0.repeat != nil }) { ($0.paused == true ? 1 : 0, $0.due ?? "~") < ($1.paused == true ? 1 : 0, $1.due ?? "~") } }
    }
    var body: some View {
        Screen(title: "Automations") {
            ErrorText(text: tasks.error)
            if let list {
                ForEach(list) { AutomationRow(t: $0) }
                if list.isEmpty { EmptyText(text: "Automations are tasks that repeat on a schedule, usually handed to an agent. Add one with a new task like “Write the weekly summary every Friday @agent”.") }
            } else if tasks.error == nil { ProgressView().frame(maxWidth: .infinity).padding(40) }
        }
        .reloads(session.version) { await tasks.load(session, "automations") { try await $0.allTasks(["repeating": true]) } }
    }
}

struct AutomationRow: View {
    var t: Task
    @EnvironmentObject var session: Session
    @State private var open = false
    @State private var busy = false
    private var agent: Bool { t.assignee?.kind == "agent" }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            NavigationLink(value: Route.task(t.id)) {
                VStack(alignment: .leading, spacing: 4) {
                    HStack {
                        Text(t.title).font(.subheadline.weight(.medium)).lineLimit(2).multilineTextAlignment(.leading)
                        Spacer()
                        if t.paused == true { Text("Paused").font(.caption.weight(.medium)).foregroundStyle(Color.hMutedFg).padding(.horizontal, 8).padding(.vertical, 2).background(Color.hAccent, in: Capsule()) } else { DuePill(task: t) }
                    }
                    Text("\(Image(systemName: "repeat")) \(scheduleLabel(t.repeat ?? "", due: t.due))\(t.run_at.map { " at \($0)" } ?? "") · \(t.project) · \(t.assignee?.name ?? "Unassigned")")
                        .font(.footnote).foregroundStyle(Color.hMutedFg)
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            HStack(spacing: 8) {
                if agent { action("Run now", "play") { await run() } }
                action(t.paused == true ? "Turn on" : "Pause", t.paused == true ? "repeat" : "pause") { await pause(t.paused != true) }
                if agent { action("Runs", open ? "chevron.up" : "clock.arrow.circlepath") { open.toggle() } }
            }
            if open { Divider(); Runs(task: t.id) }
        }
        .padding(12).card()
    }

    private func action(_ name: String, _ icon: String, _ go: @escaping () async -> Void) -> some View {
        Button { Job { busy = true; await go(); busy = false } } label: { Label(name, systemImage: icon).pill().frame(minHeight: 44).contentShape(Rectangle()) }
            .buttonStyle(.plain).disabled(busy).accessibilityLabel("\(name): \(t.title)")
    }
    private func run() async {
        if let r: MessageOut = await session.act({ c in try await c.tool("run_automation", ["id": t.id]) }) { session.toast = Toast(text: r.message ?? "Started"); open = true }
    }
    private func pause(_ on: Bool) async {
        // An agent's automation keeps its place while paused. A person's has no start to hold back: pausing it stops the repeat.
        await session.save(t, agent ? ["paused": on] : ["repeat": on ? "" : t.repeat ?? ""], message: "\(on ? "Paused" : "Turned on") “\(t.title)”")
    }
}

struct Runs: View {
    var task: String
    @EnvironmentObject var session: Session
    @StateObject private var runs = Loader<RunsOut>()

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            ErrorText(text: runs.error)
            ForEach(runs.value?.runs ?? []) { r in
                VStack(alignment: .leading, spacing: 6) {
                    let s = runStatus(r)
                    Label { Text(s.label).font(.footnote.weight(.medium)) } icon: { Circle().fill(color(s.tone)).frame(width: 7, height: 7) }
                    Text(runLine(r)).font(.caption).foregroundStyle(Color.hMutedFg)
                    if let n = r.note, !n.isEmpty { Text(n).font(.footnote) }
                    if !r.steps.isEmpty { StepsView(steps: r.steps) }
                    ForEach([r.task] + r.touched.filter { $0.id != r.task.id }) { t in
                        NavigationLink(value: Route.task(t.id)) { Text(t.title).font(.footnote).underline().lineLimit(1).frame(minHeight: 32) }.buttonStyle(.plain)
                    }
                }
            }
            if runs.value?.runs.isEmpty == true { Text("No runs yet. They show up here once an agent runs this.").font(.footnote).foregroundStyle(Color.hMutedFg) }
        }
        .task(id: session.version) { await runs.load(session, "runs:\(task)") { try await $0.tool("list_automation_runs", ["id": task]) } }
    }
    private func color(_ t: Tone) -> Color { switch t { case .good: .hGreen; case .plain: .hMutedFg; case .warn: .hAmber; case .bad: .hDestructive } }
}

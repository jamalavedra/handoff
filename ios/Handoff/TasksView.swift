import SwiftUI

// The reader's work: Today (due or overdue), everything that's theirs, or the whole workspace's.
struct TasksView: View {
    @EnvironmentObject var session: Session
    @EnvironmentObject var router: Router
    @StateObject private var tasks = Loader<TasksOut>()
    @AppStorage("taskScope") private var scope = "today"

    private var input: [String: Any] {
        switch scope {
        case "today": ["assignee": "me", "due_before": isoDate(addDays(.now, 1))]
        case "all": [:]
        default: ["assignee": "me"]
        }
    }

    var body: some View {
        Screen(title: scope == "today" ? "Today" : scope == "mine" ? "My tasks" : "All tasks") {
            Picker("Show", selection: $scope) { Text("Today").tag("today"); Text("My tasks").tag("mine"); Text("Everyone").tag("all") }
                .pickerStyle(.segmented).padding(.vertical, 4)
            ErrorText(text: tasks.error)
            if let list = tasks.value?.tasks {
                TaskSections(groups: groupByDue(list).map { TaskGroup(key: $0.key, title: $0.title, tasks: $0.tasks) })
                if list.isEmpty {
                    EmptyText(text: scope == "today" ? "Nothing due today." : scope == "mine" ? "Nothing assigned to you. Agents can assign tasks to you too." : "No open tasks.")
                }
            } else if tasks.error == nil { ProgressView().frame(maxWidth: .infinity).padding(40) }
        }
        .reloads("\(session.version) \(scope)") { await tasks.load(session, "tasks:\(scope)") { try await $0.allTasks(input) } }
        .onChange(of: router.today) { scope = "today" }
    }
}

struct TaskSections: View {
    var groups: [TaskGroup]
    var body: some View {
        ForEach(groups) { g in
            if !g.title.isEmpty { SectionTitle(text: g.title, count: g.tasks.count, tone: g.key == "overdue" ? .hDestructive : .hMutedFg) }
            ForEach(g.tasks) { TaskRow(t: $0) }
        }
    }
}

// TaskRow mirrors pages/tasks.tsx: status circle | title cluster | right cluster.
struct TaskRow: View {
    @EnvironmentObject var session: Session
    var t: Task
    var compact = false // on a board card, what's on the right goes under the title

    var body: some View {
        HStack(spacing: 0) {
            Button { Job { await session.toggleDone(t) } } label: { StatusCircle(task: t).frame(width: 44, height: 44) }
                .accessibilityLabel(t.closed ? "Reopen \(t.title)" : "Complete \(t.title)")
            NavigationLink(value: Route.task(t.id)) {
                HStack(spacing: 8) {
                    VStack(alignment: .leading, spacing: 3) {
                        HStack(spacing: 6) {
                            if t.unseen == true { Circle().fill(Color.hUnseen).frame(width: 8, height: 8).accessibilityLabel("Changed") }
                            Text(t.title).font(.subheadline.weight(.medium)).lineLimit(compact ? 3 : 2).strikethrough(t.closed)
                                .foregroundStyle(t.closed ? Color.hMutedFg : Color.hFg).multilineTextAlignment(.leading)
                            if t.priority <= 1 {
                                Image(systemName: "flag.fill").font(.caption2).foregroundStyle(t.priority == 0 ? Color.hDestructive : .orange)
                                    .accessibilityLabel(priorityLabels[max(t.priority, 0)])
                            }
                        }
                        // Who it waits on, or who's on it, sits under the title, which needs the width.
                        HStack(spacing: 6) {
                            who
                            if let note = t.agent_note, !note.isEmpty, !t.closed {
                                Text("\(Image(systemName: "sparkles")) \(snippet(note))").font(.footnote).lineLimit(1).foregroundStyle(Color.hMutedFg)
                            }
                        }
                        if compact { HStack(spacing: 6) { cluster } }
                    }
                    Spacer(minLength: 4)
                    if !compact { cluster }
                }
                .padding(.vertical, compact ? 0 : 8).frame(minHeight: 56).contentShape(Rectangle())
            }
            .accessibilityElement(children: .combine)
        }
        .buttonStyle(.whole)
        .padding(.leading, 2).padding(.trailing, 12).padding(.vertical, compact ? 6 : 0)
        .card()
        .overlay { if t.agentWorking { RoundedRectangle(cornerRadius: 16).strokeBorder(Color.hViolet.opacity(0.45), lineWidth: 1.25) } }
    }

    @ViewBuilder private var who: some View {
        if let w = t.waiting_on, !t.closed {
            Text(w.id == session.meID ? "Needs you" : "Needs \(first(w.name))")
                .font(.caption.weight(.medium)).lineLimit(1).fixedSize().foregroundStyle(Color.hAmberFg)
                .padding(.horizontal, 8).padding(.vertical, 3).background(Color.hAmber.opacity(0.12), in: Capsule())
        } else if let c = t.claimed_by, !t.closed {
            HStack(spacing: 5) {
                Circle().fill(c.kind == "agent" ? Color.hViolet : Color.hAmber).frame(width: 6, height: 6)
                Text(c.kind == "agent" ? "on it" : first(c.name))
            }
            .font(.caption.weight(.medium)).lineLimit(1).fixedSize().foregroundStyle(Color.hFg.opacity(0.8))
            .padding(.horizontal, 8).padding(.vertical, 3).background(Color.hAccent, in: Capsule())
        }
    }

    @ViewBuilder private var cluster: some View {
        if let a = t.assignee, a.id != session.meID, a.id != t.claimed_by?.id { Avatar(member: a).accessibilityLabel(a.name) }
        if t.repeat != nil, !t.closed { Image(systemName: "repeat").font(.caption).foregroundStyle(Color.hMutedFg).accessibilityLabel("Repeats") }
        if let p = t.todo_progress, p.total > 0 {
            Text("\(Image(systemName: "checklist")) \(p.done)/\(p.total)").font(.caption.weight(.medium)).monospacedDigit().fixedSize()
                .foregroundStyle(p.done == p.total ? Color.hGreen : Color.hMutedFg)
                .accessibilityLabel("\(p.done) of \(p.total) todos done")
        }
        DuePill(task: t)
    }
    private func first(_ name: String) -> String { name.split(separator: " ").first.map(String.init) ?? name }
}

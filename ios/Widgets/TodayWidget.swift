import SwiftUI
import WidgetKit

struct TodayEntry: TimelineEntry {
    var date: Date
    var tasks: [Task]
    var signedIn = true
}

// Today's list as the app last saw it, asked for again whenever iOS lets the widget refresh.
struct TodayProvider: TimelineProvider {
    private static let sample = TodayEntry(date: .now, tasks: [
        Task(id: "1", title: "Send the contract", status: "open", priority: 1, project: "Sales", due: isoDate(.now), ready: true),
        Task(id: "2", title: "Book the venue", status: "in_progress", priority: 2, project: "Launch", due: isoDate(.now), ready: true),
    ])

    func placeholder(in _: Context) -> TodayEntry { Self.sample }
    func getSnapshot(in context: Context, completion: @escaping (TodayEntry) -> Void) {
        if context.isPreview { completion(Self.sample) } else { Job { completion(await Self.load()) } }
    }
    func getTimeline(in _: Context, completion: @escaping (Timeline<TodayEntry>) -> Void) {
        Job {
            let e = await Self.load()
            // At midnight what's due today changes even if nothing else does.
            let midnight = addDays(gregorian.startOfDay(for: .now), 1)
            completion(Timeline(entries: [e], policy: .after(min(midnight, .now + 30 * 60))))
        }
    }

    private static func load() async -> TodayEntry {
        // A guest has no list of their own.
        guard let s = SavedSession.load(), s.member != nil, s.member?.role != "guest", let c = s.client else { return TodayEntry(date: .now, tasks: [], signedIn: false) }
        let fresh = try? await c.allTasks(["assignee": "me", "due_before": isoDate(addDays(.now, 1))])
        if let fresh, SavedSession.load()?.token == s.token { Cache.write(fresh, "tasks:today") }
        let tasks = (fresh ?? Cache.read("tasks:today"))?.tasks ?? []
        return TodayEntry(date: .now, tasks: groupByDue(tasks).filter { $0.key == "overdue" || $0.key == "today" }.flatMap(\.tasks))
    }
}

struct TodayWidgetView: View {
    var entry: TodayEntry
    @Environment(\.widgetFamily) private var family

    private var count: String { entry.tasks.isEmpty ? "Nothing due" : "\(entry.tasks.count) due" }
    private var rows: Int { family == .systemLarge ? 9 : 3 }

    var body: some View {
        Group {
            switch family {
            case .accessoryInline: Label(entry.signedIn ? "\(count) today" : "Sign in to Handoff", systemImage: "checklist")
            case .accessoryCircular:
                ZStack {
                    AccessoryWidgetBackground()
                    VStack(spacing: 0) { Image(systemName: "checklist").font(.caption); Text("\(entry.tasks.count)").font(.title3.weight(.semibold)).privacySensitive() }
                }
                .accessibilityLabel("\(count) today")
            case .accessoryRectangular:
                VStack(alignment: .leading, spacing: 1) {
                    Text(entry.signedIn ? "\(count) today" : "Sign in to Handoff").font(.caption.weight(.semibold))
                    ForEach(entry.tasks.prefix(2)) { Text($0.title).font(.caption).lineLimit(1).privacySensitive() }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            default: home
            }
        }
        .containerBackground(for: .widget) { Color.hBg }
        .widgetURL(URL(string: "handoff://today"))
    }

    private var home: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack {
                Text("Today").font(.footnote.weight(.semibold)).foregroundStyle(Color.hMutedFg)
                if !entry.tasks.isEmpty { Text("\(entry.tasks.count)").font(.footnote).foregroundStyle(Color.hMutedFg) }
                Spacer()
                if entry.signedIn, family != .systemSmall, let url = URL(string: "handoff://add") { Link(destination: url) { Image(systemName: "plus.circle.fill").font(.title3) }.accessibilityLabel("New task") }
            }
            if entry.tasks.isEmpty {
                Spacer()
                Text(entry.signedIn ? "Nothing due today." : "Open Handoff to sign in.").font(.subheadline).foregroundStyle(Color.hMutedFg)
            }
            ForEach(entry.tasks.prefix(rows)) { t in
                Link(destination: URL(string: "handoff://tasks/\(t.id)") ?? URL(string: "handoff://today")!) {
                    HStack(spacing: 8) {
                        StatusCircle(task: t, size: 14)
                        Text(t.title).font(.footnote.weight(.medium)).lineLimit(family == .systemSmall ? 2 : 1).privacySensitive()
                        Spacer(minLength: 0)
                        if family != .systemSmall, let due = t.due, due < isoDate(.now) { Text(dueText(due)).font(.caption2).foregroundStyle(Color.hDestructive) }
                    }
                }
            }
            Spacer(minLength: 0)
        }
        .foregroundStyle(Color.hFg).frame(maxWidth: .infinity, alignment: .leading)
    }
}

@main
struct TodayWidget: Widget {
    var body: some WidgetConfiguration {
        StaticConfiguration(kind: "today", provider: TodayProvider()) { TodayWidgetView(entry: $0) }
            .configurationDisplayName("Today").description("Your tasks due today or overdue.")
            .supportedFamilies([.systemSmall, .systemMedium, .systemLarge, .accessoryInline, .accessoryCircular, .accessoryRectangular])
    }
}

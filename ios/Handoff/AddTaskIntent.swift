import AppIntents

// "Add a task" for Siri, Shortcuts, Spotlight and the Action Button, with quick add's own words for dates, people and projects.
struct AddTaskIntent: AppIntent {
    static let title: LocalizedStringResource = "Add a task"
    static let description = IntentDescription("Adds a task to Handoff. Words like “tomorrow”, “@marta”, “#Sales” and “!1” set its date, person, project and priority.")

    @Parameter(title: "Task", requestValueDialog: "What's the task?")
    var text: String

    static var parameterSummary: some ParameterSummary { Summary("Add \(\.$text) to Handoff") }

    func perform() async throws -> some IntentResult & ProvidesDialog {
        do {
            let (parsed, result) = try await quickAdd(text)
            let when = parsed.due.map { ", due \(dueText($0))" } ?? ""
            if case .queued = result { return .result(dialog: "Saved “\(parsed.title)”\(when). It's sent when you're back online.") }
            return .result(dialog: "Added “\(parsed.title)”\(when).")
        } catch { return .result(dialog: "\(error.localizedDescription)") }
    }
}

struct HandoffShortcuts: AppShortcutsProvider {
    static var appShortcuts: [AppShortcut] {
        AppShortcut(intent: AddTaskIntent(), phrases: ["Add a task in \(.applicationName)", "Add a task to \(.applicationName)", "New \(.applicationName) task"], shortTitle: "Add a task", systemImageName: "plus.circle")
    }
}

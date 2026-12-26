import SwiftUI
import UniformTypeIdentifiers

// The share sheet's "Handoff": what's shared becomes a task, with its link in the text.
@objc(ShareViewController)
final class ShareViewController: UIViewController {
    override func viewDidLoad() {
        super.viewDidLoad()
        let host = UIHostingController(rootView: ShareView(items: extensionContext?.inputItems as? [NSExtensionItem] ?? []) { [weak self] in
            self?.extensionContext?.completeRequest(returningItems: nil)
        })
        addChild(host)
        host.view.frame = view.bounds
        host.view.autoresizingMask = [.flexibleWidth, .flexibleHeight]
        view.addSubview(host.view)
        host.didMove(toParent: self)
    }
}

struct ShareView: View {
    var items: [NSExtensionItem]
    var close: () -> Void
    @State private var text = ""
    @State private var details = ""
    @State private var error: String?
    @State private var busy = false
    @State private var id = "ios-\(UUID().uuidString)"
    @FocusState private var focused: Bool
    private let refs = cachedRefs()

    var body: some View {
        let parsed = parseQuickAdd(text, members: refs.members, projects: refs.projects)
        NavigationStack {
            Form {
                Section {
                    TextField("What needs doing?", text: $text, axis: .vertical).focused($focused).accessibilityLabel("New task")
                    if parsed.due != nil || parsed.assignee != nil || parsed.project != nil || parsed.priority != nil { QuickChips(parsed: parsed) }
                } footer: { Text("“tomorrow”, @name, #project and !1 work here.") }
                Section("Details") { TextField("Details", text: $details, axis: .vertical).lineLimit(1...8).font(.subheadline) }
                if let error { Text(error).foregroundStyle(Color.hDestructive) }
            }
            .navigationTitle("New task").navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel", action: close) }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Add") {
                        busy = true
                        Job {
                            do { _ = try await quickAdd(text, body: details, id: id); close() } catch { self.error = error.localizedDescription }
                            busy = false
                        }
                    }
                    .disabled(busy || parsed.title.isEmpty)
                }
            }
        }
        .task { await read(); focused = true }
    }

    private func read() async {
        if SavedSession.load()?.member == nil { error = "Open Handoff and sign in first." }
        var links: [String] = [], said: [String] = []
        for item in items {
            for p in item.attachments ?? [] {
                if p.hasItemConformingToTypeIdentifier(UTType.url.identifier), let u = try? await p.loadItem(forTypeIdentifier: UTType.url.identifier) as? URL { if !u.isFileURL { links.append(u.absoluteString) } }
                else if p.hasItemConformingToTypeIdentifier(UTType.plainText.identifier), let s = try? await p.loadItem(forTypeIdentifier: UTType.plainText.identifier) as? String { said.append(s) }
            }
            if let t = item.attributedTitle?.string ?? item.attributedContentText?.string, !t.isEmpty, !said.contains(t) { said.insert(t, at: 0) }
        }
        let shared = sharedTask(said: said, links: links)
        text = shared.title
        details = shared.body
    }
}

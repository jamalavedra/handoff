import SwiftUI

// The web's card: hairline border, soft corners.
extension View {
    func card(_ radius: CGFloat = 16) -> some View {
        background(Color.hCard, in: RoundedRectangle(cornerRadius: radius))
            .overlay(RoundedRectangle(cornerRadius: radius).strokeBorder(Color.hBorder, lineWidth: 0.5))
    }
    func pill(_ fill: Color = .hAccent) -> some View {
        font(.footnote.weight(.medium)).lineLimit(1).padding(.horizontal, 10).frame(minHeight: 28).background(fill, in: Capsule())
    }
    // A screen that reads again when something changes, and when pulled down.
    func reloads<ID: Equatable>(_ id: ID, _ load: @escaping () async -> Void) -> some View {
        Group { if probe == "norefresh" { task(id: id) { await load() } } else { task(id: id) { await load() }.refreshable { await load() } } } // PROBE
    }
    func toasts() -> some View { modifier(Toasts()) }
}

// WholeButton takes a tap anywhere in its frame. The plain style takes one only where something is drawn,
// so a hollow circle or a small icon misses most of them.
struct WholeButton: ButtonStyle {
    @Environment(\.isEnabled) private var enabled
    func makeBody(configuration c: Configuration) -> some View {
        c.label.contentShape(Rectangle()).opacity(c.isPressed ? 0.6 : enabled ? 1 : 0.5)
    }
}
extension ButtonStyle where Self == WholeButton { static var whole: WholeButton { WholeButton() } }

struct Toasts: ViewModifier {
    @EnvironmentObject var session: Session
    @EnvironmentObject var router: Router
    func body(content: Content) -> some View {
        content.overlay(alignment: .bottom) {
            if let t = session.toast {
                HStack(spacing: 12) {
                    Text(t.text).font(.subheadline).lineLimit(3)
                    Spacer(minLength: 0)
                    if t.undo != nil {
                        Button("Undo") { Job { await session.undo(t) } }.font(.subheadline.weight(.semibold)).frame(minHeight: 44)
                    }
                }
                .foregroundStyle(Color.hBg)
                .padding(.horizontal, 16).padding(.vertical, t.undo == nil ? 12 : 2)
                .background(Color.hFg, in: RoundedRectangle(cornerRadius: 14))
                .padding(.horizontal, 16).padding(.bottom, router.showsBars && router.sheet == nil ? 148 : 84) // above the assistant button, or the chat bar
                .transition(.move(edge: .bottom).combined(with: .opacity))
                .task(id: t.id) {
                    UIAccessibility.post(notification: .announcement, argument: t.text)
                    // Long enough to reach Undo with VoiceOver on.
                    try? await Job.sleep(for: .seconds(UIAccessibility.isVoiceOverRunning ? 20 : 5))
                    if !Job<Never, Never>.isCancelled, session.toast == t { session.toast = nil }
                }
            }
        }
        .animation(.snappy, value: session.toast)
    }
}

let probe = UserDefaults.standard.string(forKey: "probe") ?? "" // PROBE

struct ErrorText: View {
    var text: String?
    var body: some View { if let text { Text(text).font(.subheadline).foregroundStyle(Color.hDestructive).padding(.vertical, 8) } }
}

struct EmptyText: View {
    var text: String
    var body: some View {
        Text(text).font(.subheadline).foregroundStyle(Color.hMutedFg).multilineTextAlignment(.center).frame(maxWidth: .infinity).padding(24)
    }
}

struct SectionTitle: View {
    var text: String
    var count: Int?
    var tone = Color.hMutedFg
    var body: some View {
        HStack(spacing: 6) {
            Text(text).font(.footnote.weight(.semibold)).foregroundStyle(tone)
            if let count { Text("\(count)").font(.caption).foregroundStyle(Color.hMutedFg.opacity(0.7)) }
        }
        .padding(.top, 14).padding(.bottom, 2).padding(.horizontal, 4)
        .accessibilityElement(children: .combine).accessibilityAddTraits(.isHeader)
    }
}

// OfflineBar says the lists are from last time, and what is waiting to be sent.
struct OfflineBar: View {
    @EnvironmentObject var session: Session
    var body: some View {
        if session.offline {
            Label("You're offline. This is what was here last time.", systemImage: "wifi.slash")
                .font(.footnote).foregroundStyle(Color.hMutedFg)
                .frame(maxWidth: .infinity, alignment: .leading).padding(.horizontal, 12).padding(.vertical, 8)
                .background(Color.hAccent, in: RoundedRectangle(cornerRadius: 10))
        }
        ForEach(session.pending) { p in
            HStack(spacing: 12) {
                Image(systemName: p.error == nil ? "clock.arrow.circlepath" : "exclamationmark.circle")
                    .foregroundStyle(p.error == nil ? Color.hMutedFg : Color.hDestructive).frame(width: 20)
                VStack(alignment: .leading, spacing: 2) {
                    Text(p.title).font(.subheadline.weight(.medium)).lineLimit(1)
                    Text(p.error ?? "Waiting to be sent").font(.footnote).foregroundStyle(Color.hMutedFg)
                }
                Spacer()
                if p.error != nil {
                    Button { session.drop(p) } label: { Image(systemName: "xmark").frame(width: 44, height: 44) }
                        .accessibilityLabel("Remove \(p.title)")
                }
            }
            .padding(.horizontal, 12).frame(minHeight: 56).card()
        }
    }
}

// DaySheet picks a day, or none.
struct DaySheet: View {
    var title: String
    var value: String?
    var pick: (String) -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var day = Date.now

    var body: some View {
        NavigationStack {
            ScrollView {
                HStack(spacing: 8) {
                    quick("Today", isoDate(.now))
                    quick("Tomorrow", isoDate(addDays(.now, 1)))
                    quick("Next week", parseQuickAdd("next week", members: [], projects: []).due ?? "")
                    if value != nil { quick("No date", "") }
                }
                .padding(.top, 8)
                DatePicker(title, selection: $day, displayedComponents: .date).datePickerStyle(.graphical).padding(.horizontal)
            }
            .background(Color.hBg)
            .navigationTitle(title).navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) { Button("Set") { done(isoDate(day)) } }
            }
        }
        .onAppear { day = value.flatMap(isoDay) ?? .now }
        .presentationDetents([.height(540), .large])
    }
    private func quick(_ label: String, _ v: String) -> some View {
        Button(label) { done(v) }.buttonStyle(.whole).pill().frame(minHeight: 44)
    }
    private func done(_ v: String) {
        dismiss()
        if v != value ?? "" { pick(v) }
    }
}

// TextSheet edits a longer text (a task's, a note's) as markdown. It stays open until the save goes through.
struct TextSheet: View {
    var title: String
    var text: String
    var save: (String) async -> Bool
    @Environment(\.dismiss) private var dismiss
    @State private var draft = ""
    @State private var saving = false
    @State private var asking = false
    @FocusState private var focused: Bool

    var body: some View {
        NavigationStack {
            TextEditor(text: $draft)
                .font(.body).scrollContentBackground(.hidden).focused($focused)
                .padding(.horizontal, 12).background(Color.hBg)
                .accessibilityLabel(title)
                .navigationTitle(title).navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .cancellationAction) { Button("Cancel") { if draft == text { dismiss() } else { asking = true } } }
                    ToolbarItem(placement: .confirmationAction) {
                        Button("Save") {
                            saving = true
                            Job { if draft == text { dismiss() } else if await save(draft) { dismiss() }; saving = false }
                        }
                        .disabled(saving)
                    }
                }
                .confirmationDialog("Discard your changes?", isPresented: $asking, titleVisibility: .visible) {
                    Button("Discard", role: .destructive) { dismiss() }
                }
        }
        .toasts()
        .interactiveDismissDisabled(draft != text)
        .onAppear { draft = text; focused = true }
    }
}

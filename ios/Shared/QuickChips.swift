import SwiftUI

// QuickChips shows what quick add understood.
struct QuickChips: View {
    var parsed: QuickParsed
    var body: some View {
        let p = parsed
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                if let r = p.repeat { chip(scheduleLabel(r, due: p.due), "repeat") }
                if let d = p.due { chip(dueText(d), "calendar") }
                if let a = p.assignee { chip(a.name, "at") }
                if let pr = p.project { chip(pr.name, "number") }
                if let pri = p.priority { chip("p\(pri)", "flag.fill") }
            }
        }
        .frame(minHeight: 24)
    }
    private func chip(_ label: String, _ icon: String) -> some View {
        Label(label, systemImage: icon).font(.caption.weight(.medium)).foregroundStyle(Color.hMutedFg)
            .padding(.horizontal, 8).padding(.vertical, 4).background(Color.hAccent, in: Capsule())
    }
}

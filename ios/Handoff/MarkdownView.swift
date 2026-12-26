import SwiftUI

// MarkdownView draws what people and agents write: headings, lists, tables, code, links, mentions and the
// workspace's own pictures.
struct MarkdownView: View {
    var text: String
    var mentions: [String] = []
    var font = Font.body

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            ForEach(Array(markdownBlocks(text).enumerated()), id: \.offset) { _, b in block(b) }
        }
        .font(font)
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    @ViewBuilder private func block(_ b: MdBlock) -> some View {
        switch b {
        case .heading(let n, let s):
            Text(inline(s)).font(n == 1 ? .title3.weight(.semibold) : n == 2 ? .headline : .subheadline.weight(.semibold)).padding(.top, 4).accessibilityAddTraits(.isHeader)
        case .text(let s): Text(inline(s))
        case .item(let indent, let marker, let s):
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                if marker == "[x]" || marker == "[ ]" {
                    Image(systemName: marker == "[x]" ? "checkmark.square.fill" : "square").foregroundStyle(Color.hMutedFg).accessibilityLabel(marker == "[x]" ? "Done" : "Not done")
                } else { Text(marker).foregroundStyle(Color.hMutedFg).monospacedDigit() }
                Text(inline(s))
            }
            .padding(.leading, CGFloat(indent) * 16)
        case .quote(let s):
            Text(inline(s)).foregroundStyle(Color.hMutedFg).padding(.leading, 10)
                .overlay(alignment: .leading) { Rectangle().fill(Color.hBorder).frame(width: 2) }
        case .code(let s):
            ScrollView(.horizontal, showsIndicators: false) { Text(s).font(.footnote.monospaced()).padding(10) }
                .background(Color.hAccent, in: RoundedRectangle(cornerRadius: 10))
        case .table(let rows):
            ScrollView(.horizontal, showsIndicators: false) {
                Grid(alignment: .leading, horizontalSpacing: 14, verticalSpacing: 6) {
                    ForEach(Array(rows.enumerated()), id: \.offset) { i, row in
                        GridRow { ForEach(Array(row.enumerated()), id: \.offset) { _, c in Text(inline(c)).font(.footnote.weight(i == 0 ? .semibold : .regular)).frame(maxWidth: 220, alignment: .leading) } }
                        if i == 0 { Divider() }
                    }
                }
                .padding(10)
            }
            .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(Color.hBorder))
        case .image(let name, let path): RemoteImage(path: path, name: name).frame(maxHeight: 260, alignment: .leading)
        case .rule: Divider()
        }
    }

    private func inline(_ s: String) -> AttributedString {
        let options = AttributedString.MarkdownParsingOptions(interpretedSyntax: .inlineOnlyPreservingWhitespace, failurePolicy: .returnPartiallyParsedIfPossible)
        var a = (try? AttributedString(markdown: s, options: options)) ?? AttributedString(s)
        // A picture from elsewhere is a link to it.
        for r in a.runs where r.imageURL != nil { a[r.range].link = r.imageURL; a[r.range].imageURL = nil }
        let plain = String(a.characters)
        if let links = try? NSDataDetector(types: NSTextCheckingResult.CheckingType.link.rawValue) {
            for m in links.matches(in: plain, range: NSRange(plain.startIndex..., in: plain)) {
                guard let url = m.url, url.scheme == "https" || url.scheme == "http", let r = Range(m.range, in: plain),
                      plain[r].lowercased().hasPrefix("http"), let at = Range(r, in: a), a[at].link == nil else { continue }
                a[at].link = url
            }
        }
        for r in a.runs where r.link != nil { a[r.range].underlineStyle = .single }
        for r in mentionRanges(plain, mentions) { if let at = Range(r, in: a) { a[at].font = font.weight(.semibold); a[at].foregroundColor = .hToday } }
        return a
    }
}

// RemoteImage is a picture behind the session; a tap opens it whole.
struct RemoteImage: View {
    var path: String
    var name: String
    var fill = false
    @EnvironmentObject var session: Session
    @State private var image: UIImage?
    @State private var failed = false
    @State private var open = false
    static let cache = NSCache<NSString, UIImage>()

    var body: some View {
        Button { open = image != nil } label: {
            if let image {
                if fill { Image(uiImage: image).resizable().scaledToFill() } else { Image(uiImage: image).resizable().scaledToFit().clipShape(RoundedRectangle(cornerRadius: 10)) }
            } else {
                RoundedRectangle(cornerRadius: 10).fill(Color.hAccent).frame(minWidth: fill ? 0 : 160, minHeight: fill ? 0 : 100)
                    .overlay { if failed { Image(systemName: "photo").foregroundStyle(Color.hMutedFg) } else { ProgressView() } }
            }
        }
        .buttonStyle(.whole)
        .accessibilityLabel(failed ? "\(name), couldn't load" : "Open \(name.isEmpty ? "image" : name)")
        .task(id: path) { await load() }
        .fullScreenCover(isPresented: $open) { if let image { ImageViewer(image: image, name: name) } }
    }

    private func load() async {
        if let hit = Self.cache.object(forKey: path as NSString) { image = hit; return }
        guard let c = session.client, let req = try? c.urlRequest("GET", path) else { failed = true; return }
        guard let data = try? await c.data(req), let got = UIImage(data: data) else { failed = !Job<Never, Never>.isCancelled; return }
        // Drawn at screen size at most: a chat full of photos would run the phone out of memory.
        let side = max(got.size.width, got.size.height), scale = min(1, 2400 / max(side, 1))
        let small = await got.byPreparingThumbnail(ofSize: CGSize(width: got.size.width * scale, height: got.size.height * scale)) ?? got
        Self.cache.setObject(small, forKey: path as NSString)
        image = small
    }
}

struct ImageViewer: View {
    var image: UIImage
    var name: String
    @Environment(\.dismiss) private var dismiss
    @State private var zoom = 1.0
    @GestureState private var pinch = 1.0

    var body: some View {
        NavigationStack {
            GeometryReader { g in
                ScrollView([.horizontal, .vertical], showsIndicators: false) {
                    Image(uiImage: image).resizable().scaledToFit()
                        .frame(width: g.size.width * zoom * pinch, height: g.size.height * zoom * pinch)
                        .accessibilityLabel(name)
                }
                .gesture(MagnifyGesture().updating($pinch) { v, s, _ in s = v.magnification }.onEnded { zoom = min(max(zoom * $0.magnification, 1), 5) })
                .onTapGesture(count: 2) { zoom = zoom > 1 ? 1 : 2.5 }
            }
            .background(Color.hBg)
            .navigationTitle(name).navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Done") { dismiss() } }
                ToolbarItem(placement: .primaryAction) { ShareLink(item: Image(uiImage: image), preview: SharePreview(name, image: Image(uiImage: image))) }
            }
        }
    }
}

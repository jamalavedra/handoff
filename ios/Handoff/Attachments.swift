import PhotosUI
import QuickLook
import SwiftUI
import UniformTypeIdentifiers

struct PickedFile: Identifiable {
    let id = UUID()
    var name: String
    var data: Data
    var sent: Attachment? // what it became, so sending again after a failure doesn't attach it twice

    // photo makes a JPEG under the server's limit: browsers can't show the iPhone's own format.
    static func photo(_ image: UIImage) -> PickedFile? {
        for quality in [0.9, 0.7, 0.4] {
            if let d = image.jpegData(compressionQuality: quality), d.count <= maxFileBytes {
                return PickedFile(name: "Photo \(isoDate(.now)) \(DateFormatter.time.string(from: .now).replacingOccurrences(of: ":", with: ".")).jpg", data: d)
            }
        }
        return nil
    }
}

// FileButton offers the photo library, the camera and Files.
struct FileButton<L: View>: View {
    var picked: ([PickedFile]) -> Void
    @ViewBuilder var label: L
    @EnvironmentObject var session: Session
    @State private var photos: [PhotosPickerItem] = []
    @State private var showPhotos = false
    @State private var showCamera = false
    @State private var showFiles = false

    var body: some View {
        Menu {
            Button("Photo library", systemImage: "photo.on.rectangle") { showPhotos = true }
            if UIImagePickerController.isSourceTypeAvailable(.camera) { Button("Take a photo", systemImage: "camera") { showCamera = true } }
            Button("Choose a file", systemImage: "folder") { showFiles = true }
        } label: { label }
            .photosPicker(isPresented: $showPhotos, selection: $photos, maxSelectionCount: 10, matching: .images)
            .onChange(of: photos) {
                guard !photos.isEmpty else { return }
                let items = photos
                photos = []
                Job {
                    var out: [PickedFile] = []
                    for i in items {
                        guard let d = try? await i.loadTransferable(type: Data.self) else { continue }
                        // A GIF or PNG goes as it is; anything else becomes a JPEG.
                        if let type = i.supportedContentTypes.first(where: { $0 == .png || $0 == .gif }), d.count <= maxFileBytes {
                            out.append(PickedFile(name: "Image.\(type.preferredFilenameExtension ?? "png")", data: d))
                        } else if let p = UIImage(data: d).flatMap(PickedFile.photo) { out.append(p) }
                    }
                    if out.count < items.count { session.toast = Toast(text: "Some photos couldn't be read") }
                    picked(out)
                }
            }
            .fullScreenCover(isPresented: $showCamera) {
                Camera { if let p = PickedFile.photo($0) { picked([p]) } }.ignoresSafeArea()
            }
            .fileImporter(isPresented: $showFiles, allowedContentTypes: [.item], allowsMultipleSelection: true) { result in
                var out: [PickedFile] = []
                for url in (try? result.get()) ?? [] {
                    let scoped = url.startAccessingSecurityScopedResource()
                    defer { if scoped { url.stopAccessingSecurityScopedResource() } }
                    let size = (try? url.resourceValues(forKeys: [.fileSizeKey]))?.fileSize ?? 0
                    guard size <= maxFileBytes else { session.toast = Toast(text: "\(url.lastPathComponent) is over 10 MB"); continue }
                    guard let d = try? Data(contentsOf: url) else { session.toast = Toast(text: "Couldn't read \(url.lastPathComponent)"); continue }
                    if ["heic", "heif"].contains(url.pathExtension.lowercased()), let p = UIImage(data: d).flatMap(PickedFile.photo) {
                        out.append(PickedFile(name: url.deletingPathExtension().lastPathComponent + ".jpg", data: p.data))
                    } else { out.append(PickedFile(name: url.lastPathComponent, data: d)) }
                }
                picked(out)
            }
    }
}

struct Camera: UIViewControllerRepresentable {
    var took: (UIImage) -> Void
    @Environment(\.dismiss) private var dismiss
    func makeCoordinator() -> Coordinator { Coordinator(self) }
    func makeUIViewController(context: Context) -> UIImagePickerController {
        let c = UIImagePickerController()
        c.sourceType = .camera
        c.delegate = context.coordinator
        return c
    }
    func updateUIViewController(_: UIImagePickerController, context _: Context) {}
    final class Coordinator: NSObject, UIImagePickerControllerDelegate, UINavigationControllerDelegate {
        let parent: Camera
        init(_ parent: Camera) { self.parent = parent }
        func imagePickerController(_: UIImagePickerController, didFinishPickingMediaWithInfo info: [UIImagePickerController.InfoKey: Any]) {
            parent.dismiss()
            if let i = info[.originalImage] as? UIImage { parent.took(i) }
        }
        func imagePickerControllerDidCancel(_: UIImagePickerController) { parent.dismiss() }
    }
}

// Attachments is the files of a task or a note: open, share, delete, add.
struct Attachments: View {
    var parent: [String: String] // ["task": id] or ["note": id]
    var locked: Bool
    @EnvironmentObject var session: Session
    @StateObject private var files = Loader<AttachmentsOut>()
    @State private var uploading: [PickedFile] = []
    @State private var preview: URL?
    @State private var opening: String?
    @State private var deleting: Attachment?

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            ErrorText(text: files.error)
            ForEach(files.value?.attachments ?? []) { row($0) }
            ForEach(uploading) { f in
                HStack { ProgressView(); Text("Uploading \(f.name)…").font(.subheadline).foregroundStyle(Color.hMutedFg) }.frame(minHeight: 44)
            }
            if !locked {
                FileButton { upload($0) } label: {
                    Label("Attach files", systemImage: "paperclip").font(.subheadline).foregroundStyle(Color.hMutedFg).frame(minHeight: 44)
                }
            }
        }
        .task(id: session.version) { await files.load(session, "files:\(parent)") { try await $0.tool("list_attachments", parent) } }
        .quickLookPreview($preview)
        .confirmationDialog("Delete \(deleting?.name ?? "this file")?", isPresented: Binding { deleting != nil } set: { if !$0 { deleting = nil } }, titleVisibility: .visible, presenting: deleting) { f in
            Button("Delete", role: .destructive) { Job { await session.act { c in try await c.tool("delete_attachment", ["id": f.id]) as Ignored } } }
        } message: { _ in Text("It's deleted for everyone and can't be brought back.") }
    }

    private func row(_ f: Attachment) -> some View {
        HStack(spacing: 12) {
            Group {
                if f.isImage { RemoteImage(path: f.path, name: f.name, fill: true) } else { Image(systemName: opening == f.id ? "arrow.down.circle" : "doc").foregroundStyle(Color.hMutedFg) }
            }
            .frame(width: 40, height: 40).background(Color.hAccent).clipShape(RoundedRectangle(cornerRadius: 8))
            Button { open(f) } label: {
                VStack(alignment: .leading, spacing: 2) {
                    Text(f.name).font(.subheadline.weight(.medium)).lineLimit(1)
                    Text("\(sizeText(f.size)) · \(f.created_by?.name ?? "Someone") · \(ago(f.created_at))").font(.caption).foregroundStyle(Color.hMutedFg).lineLimit(1)
                }
                .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading).contentShape(Rectangle())
            }
            .buttonStyle(.whole).disabled(opening != nil)
            if !locked, f.created_by?.id == session.meID || session.me?.member?.role == "admin" {
                Button { deleting = f } label: { Image(systemName: "trash").font(.footnote).foregroundStyle(Color.hMutedFg).frame(width: 44, height: 44) }.buttonStyle(.whole).accessibilityLabel("Delete \(f.name)")
            }
        }
    }

    private func open(_ f: Attachment) {
        opening = f.id
        Job {
            defer { opening = nil }
            guard let c = session.client else { return }
            do {
                let data = try await c.data(try c.urlRequest("GET", f.path, timeout: 120))
                guard session.client?.cookie == c.cookie else { return } // signed out meanwhile
                // The name comes from whoever uploaded it: only its last part names a file here.
                let dir = Storage.opened.appendingPathComponent(f.id)
                let url = dir.appendingPathComponent((f.name as NSString).lastPathComponent)
                try Storage.write(data, to: url)
                preview = url
            } catch { if let text = session.explain(error) { session.toast = Toast(text: text) } }
        }
    }

    private func upload(_ picked: [PickedFile]) {
        uploading += picked
        Job {
            for f in picked {
                await session.act { c in try await c.upload(parent, name: f.name, data: f.data) }
                uploading.removeAll { $0.id == f.id }
            }
        }
    }
}

import SwiftUI

struct ImageDetail: View {
  let image: UIImage
  @State private var fullScreen = false

  var body: some View {
    Button { fullScreen = true } label: {
      Image(uiImage: image).resizable().scaledToFit().clipShape(RoundedRectangle(cornerRadius: 20))
    }.buttonStyle(.plain).accessibilityIdentifier("detail-image").accessibilityLabel("Image")
      .fullScreenCover(isPresented: $fullScreen) {
        ZStack(alignment: .topTrailing) {
          ZoomView(image: image).ignoresSafeArea()
          Button { fullScreen = false } label: {
            Glyph("x", 22).frame(width: 44, height: 44).floatingGlass()
          }.accessibilityLabel("Close").padding()
        }.background(.black).preferredColorScheme(.dark)
          .accessibilityAction(.escape) { fullScreen = false }
      }
  }
}

private struct ZoomView: UIViewRepresentable {
  let image: UIImage
  func makeUIView(context: Context) -> ImageScroll {
    let view = ImageScroll()
    view.picture.image = image
    view.addSubview(view.picture)
    view.delegate = view
    view.maximumZoomScale = 6
    view.contentInsetAdjustmentBehavior = .never
    view.showsVerticalScrollIndicator = false
    view.showsHorizontalScrollIndicator = false
    let tap = UITapGestureRecognizer(target: view, action: #selector(ImageScroll.doubleTap))
    tap.numberOfTapsRequired = 2
    view.addGestureRecognizer(tap)
    return view
  }
  func updateUIView(_ view: ImageScroll, context: Context) {}

  final class ImageScroll: UIScrollView, UIScrollViewDelegate {
    let picture = UIImageView()
    private var viewport = CGSize.zero
    override func layoutSubviews() {
      super.layoutSubviews()
      guard let size = picture.image?.size, size.width > 0, size.height > 0 else { return }
      if viewport != bounds.size {
        viewport = bounds.size
        setZoomScale(1, animated: false)
        let fit = min(bounds.width / size.width, bounds.height / size.height)
        picture.frame = CGRect(x: 0, y: 0, width: size.width * fit, height: size.height * fit)
        contentSize = picture.bounds.size
      }
      picture.center = CGPoint(x: max(bounds.width, contentSize.width) / 2,
                               y: max(bounds.height, contentSize.height) / 2)
    }
    func viewForZooming(in scrollView: UIScrollView) -> UIView? { picture }
    @objc func doubleTap(_ gesture: UITapGestureRecognizer) {
      let animated = !UIAccessibility.isReduceMotionEnabled
      if zoomScale > 1 { setZoomScale(1, animated: animated); return }
      let point = gesture.location(in: picture)
      let size = CGSize(width: bounds.width / 2.5, height: bounds.height / 2.5)
      zoom(to: CGRect(x: point.x - size.width / 2, y: point.y - size.height / 2,
                      width: size.width, height: size.height), animated: animated)
    }
  }
}

struct FolderListing: View {
  private struct Folder: Decodable {
    struct Entry: Decodable {
      let path: String
      let directory: Bool
      let size: Int64
    }
    let entries: [Entry]
    let truncated: Bool
  }
  let clip: Clip
  @EnvironmentObject private var state: AppState
  @State private var folder: Folder?
  @State private var failed = false
  var body: some View {
    VStack(alignment: .leading, spacing: 12) {
      Text(ux("history.media.folderContents")).font(.headline)
      if let folder {
        if folder.entries.isEmpty { Text(ux("history.media.folderEmpty")) }
        ForEach(folder.entries, id: \.path) { item in
          HStack {
            Label(item.path, systemImage: item.directory ? "folder" : "doc").lineLimit(2)
            Spacer()
            if !item.directory { Text(ByteCountFormatter.string(fromByteCount: item.size, countStyle: .file)).foregroundStyle(.secondary) }
          }.font(.footnote)
        }
        if folder.truncated { Text(ux("history.media.folderTruncated")) }
      } else { Text(ux(failed ? "history.media.folderUnavailable" : "history.media.folderLoading")) }
    }.task(id: clip.id) {
      failed = false
      folder = nil
      do {
        let result = try await state.host.withEngine { engine in
          try decode(Folder.self, callGoString { engine.listHistoryFolder(clip.id, limit: 200, error: $0) })
        }
        if !Task.isCancelled { folder = result }
      } catch { if !Task.isCancelled { failed = true } }
    }
  }
}

struct SaveAction: View {
  let clip: Clip
  @EnvironmentObject private var state: AppState
  @State private var busy = false
  @State private var saved = false
  var body: some View {
    let photos = clip.displayKind == .image
    Button {
      guard !busy else { return }
      busy = true
      state.perform {
        defer { busy = false }
        saved = try await state.host.save(clip.id, photos: photos)
      }
    } label: {
      Image(systemName: saved ? "checkmark" : "square.and.arrow.down")
        .font(.system(size: 20)).frame(width: 44, height: 44)
    }.disabled(busy).accessibilityLabel(ux(photos ? "history.menu.saveImage" : "history.menu.saveFile"))
      .accessibilityIdentifier(photos ? "detail-quick-saveImage" : "detail-quick-saveFile")
      .task(id: saved) {
        guard saved else { return }
        try? await Task.sleep(nanoseconds: 1_200_000_000)
        if !Task.isCancelled { saved = false }
      }
  }
}

import ImageIO
import SwiftUI
import UniformTypeIdentifiers

// Serialize bitmap decoding outside the main and Engine queues. A fast scroll
// can enqueue several large originals before the first card finishes drawing.
actor HistoryImageDecoder {
  static let shared = HistoryImageDecoder()

  enum Target: Equatable {
    case card, detail, zoom(displayedEdge: Int)
  }

  func thumbnail(sourceFile: HistoryPreview, width: Int, target: Target) -> UIImage? {
    defer { withExtendedLifetime(sourceFile) {} }
    let path = sourceFile.path
    guard width > 0, !Task.isCancelled,
          let source = CGImageSourceCreateWithURL(URL(fileURLWithPath: path) as CFURL,
            [kCGImageSourceShouldCache: false] as CFDictionary) else { return nil }
    let index = CGImageSourceGetPrimaryImageIndex(source)
    guard !sourceFile.temporary || CGImageSourceGetStatus(source) == .statusComplete else { return nil }
    var copyable = false
    var edge = width
    if let properties = CGImageSourceCopyPropertiesAtIndex(source, index, nil) as? [CFString: Any],
       let sourceWidth = properties[kCGImagePropertyPixelWidth] as? Int,
       let sourceHeight = properties[kCGImagePropertyPixelHeight] as? Int, min(sourceWidth, sourceHeight) > 0 {
      // Square cards crop the long axis. Bound the extra pixels for panoramas.
      let orientation = properties[kCGImagePropertyOrientation] as? Int ?? 1
      let displayWidth = (5...8).contains(orientation) ? sourceHeight : sourceWidth
      let targetAxis = target == .card ? min(sourceWidth, sourceHeight) : displayWidth
      let originalEdge = max(sourceWidth, sourceHeight)
      let ratio = min(2, Double(originalEdge) / Double(targetAxis))
      edge = min(originalEdge, Int(ceil(Double(width) * ratio)))
      if sourceFile.temporary {
        // Match internal/imagepreview source limits without disabling large previews.
        if originalEdge <= 8192, sourceWidth <= 20_000_000 / sourceHeight,
           let type = CGImageSourceGetType(source) as String?,
           let mime = UTType(type)?.preferredMIMEType {
          // TIFFConfig rejects high-depth TIFF even when Image I/O can render it.
          let depth = properties[kCGImagePropertyDepth] as? Int
          copyable = IOSClipboardFormats.images.contains(mime) &&
            (mime != "image/tiff" || depth.map { $0 <= 8 } == true)
        }
        // Bound file preview bitmaps even for extreme zoom factors.
        let aspect = Double(originalEdge) / Double(min(sourceWidth, sourceHeight))
        edge = min(edge, Int((16_000_000 * aspect).squareRoot()))
      }
      if case .zoom(let displayedEdge) = target {
        // Beyond 1:1 the scroll view can reuse the original pixels.
        guard edge != displayedEdge else { return nil }
        // Keep Image I/O subsampling for reductions of 2:1 or more and
        // let it handle rotation and mirroring.
        if orientation == 1, edge > originalEdge / 2,
           let image = zoomBitmap(source, index: index, edge: edge) {
          return image
        }
      }
    }
    let options: [CFString: Any] = [
      kCGImageSourceCreateThumbnailFromImageAlways: true,
      kCGImageSourceCreateThumbnailWithTransform: true,
      kCGImageSourceThumbnailMaxPixelSize: edge,
      kCGImageSourceShouldCacheImmediately: true
    ]
    guard !Task.isCancelled,
          let image = CGImageSourceCreateThumbnailAtIndex(source, index, options as CFDictionary)
    else { return nil }
    if target == .card || target == .detail { sourceFile.recordDecodedFile(copyable: copyable) }
    return UIImage(cgImage: image)
  }

  // Near native size, a separate Image I/O resize buffer can be as large as
  // the output. Draw once at the requested resolution, preserving RGB depth.
  private func zoomBitmap(_ source: CGImageSource, index: Int, edge: Int) -> UIImage? {
    guard !Task.isCancelled,
          let image = CGImageSourceCreateImageAtIndex(source, index,
            [kCGImageSourceShouldCache: false] as CFDictionary),
          let space = image.colorSpace, space.model == .rgb,
          image.bitsPerComponent == 8 || image.bitsPerComponent == 16,
          !image.bitmapInfo.contains(.floatComponents) else { return nil }
    let order: CGBitmapInfo = image.bitsPerComponent == 16 ? .byteOrder16Little : .byteOrder32Big
    let originalEdge = max(image.width, image.height)
    let scale = Double(edge) / Double(originalEdge)
    let width = max(1, Int((Double(image.width) * scale).rounded()))
    let height = max(1, Int((Double(image.height) * scale).rounded()))
    guard !Task.isCancelled, let context = CGContext(
      data: nil, width: width, height: height, bitsPerComponent: image.bitsPerComponent,
      bytesPerRow: 0, space: space,
      bitmapInfo: order.rawValue | CGImageAlphaInfo.premultipliedLast.rawValue
    ) else { return nil }
    context.setBlendMode(.copy)
    context.interpolationQuality = edge == originalEdge ? .none : .high
    context.draw(image, in: CGRect(x: 0, y: 0, width: width, height: height))
    guard let result = context.makeImage() else { return nil }
    return UIImage(cgImage: result)
  }
}

struct ImageDetail: View {
  let clip: Clip
  @EnvironmentObject private var state: AppState
  @State private var source: HistoryPreview?
  @State private var unavailable = false
  @Environment(\.displayScale) private var scale
  @State private var preview: UIImage?
  @State private var fullScreen = false
  @State private var renderedWidth = 0

  var body: some View {
    Group {
      if let preview {
        Button { fullScreen = true } label: {
          Image(uiImage: preview).resizable().scaledToFit().clipShape(RoundedRectangle(cornerRadius: 20))
        }.buttonStyle(.plain).accessibilityIdentifier("detail-image").accessibilityLabel("Image")
#if UNIC_UI_GATE && targetEnvironment(simulator)
        .background(PixelAnchor(.image, "preview"))
#endif
      } else if unavailable {
        FileDetailCard(clip: clip)
      } else {
        Color.card.frame(maxWidth: .infinity, minHeight: 160).clipShape(RoundedRectangle(cornerRadius: 20))
      }
    }
    .preference(key: PreviewedImageID.self, value: preview == nil ? nil : clip.id)
    .background {
      GeometryReader { geo in
        let pixels = Int(ceil(geo.size.width * scale))
        Color.clear.task(id: state.active ? pixels : 0) {
          guard state.active, pixels > 0 else { source = nil; return }
          guard source == nil || renderedWidth != pixels else { return }
          historyEvent("detailImage")
          let candidate: HistoryPreview?
          if let source {
            candidate = source
          } else {
            candidate = try? await HistoryPreview.load(clip, state: state)
          }
          let image = await candidate?.thumbnail(width: pixels, target: .detail)
          guard !Task.isCancelled else { return }
          unavailable = image == nil
          renderedWidth = pixels
          source = unavailable ? nil : candidate
          preview = image
        }
      }
    }
#if UNIC_UI_GATE && targetEnvironment(simulator)
    .pixelCommand("zoom") { fullScreen = $0 && source != nil }
#endif
    .fullScreenCover(isPresented: $fullScreen, onDismiss: { historyEvent("zoomDismissed") }, content: {
      ZStack(alignment: .topTrailing) {
        if let source {
          ZoomView(source: source, preview: preview).ignoresSafeArea()
#if UNIC_UI_GATE && targetEnvironment(simulator)
            .background(PixelAnchor(.page, "zoom"))
#endif
        }
        Button { fullScreen = false } label: {
          Glyph("x", 22).controlTarget().floatingGlass()
        }.accessibilityLabel("Close").accessibilityIdentifier("history-zoom-close").padding()
      }.background(.black).preferredColorScheme(.dark)
        .accessibilityAction(.escape) { fullScreen = false }
    })
  }
}

private struct ZoomView: UIViewRepresentable {
  let source: HistoryPreview
  let preview: UIImage?
  func makeUIView(context: Context) -> ImageScroll {
    let view = ImageScroll()
    view.picture.isAccessibilityElement = true
    view.picture.accessibilityLabel = String(localized: "Image")
    view.picture.accessibilityIdentifier = "history-zoom-image"
    view.source = source
    view.picture.image = preview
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
  static func dismantleUIView(_ view: ImageScroll, coordinator: ()) {
    view.decode?.cancel()
  }

  final class ImageScroll: UIScrollView, UIScrollViewDelegate {
    let picture = UIImageView()
    var source: HistoryPreview?
    var decode: Task<Void, Never>?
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
        updateResolution()
      }
      picture.center = CGPoint(x: max(bounds.width, contentSize.width) / 2,
                               y: max(bounds.height, contentSize.height) / 2)
    }
    func viewForZooming(in scrollView: UIScrollView) -> UIView? { picture }
    func scrollViewDidEndZooming(_ scrollView: UIScrollView, with view: UIView?, atScale scale: CGFloat) {
      updateResolution()
    }

    // Keep the existing pixels during the gesture. Replace just the bitmap
    // once the scale settles, without resetting the zoom or scroll position.
    private func updateResolution() {
      decode?.cancel()
      let width = Int(ceil(picture.frame.width * traitCollection.displayScale))
      guard width > 0, let source, let current = picture.image?.cgImage, width != current.width else { return }
      let edge = max(current.width, current.height)
      decode = Task { [weak self] in
        let image = await source.thumbnail(width: width, target: .zoom(displayedEdge: edge))
        guard !Task.isCancelled, let self, let image else { return }
        picture.image = image
        if let bitmap = image.cgImage, max(bitmap.width, bitmap.height) > edge { historyEvent("zoomUpgrade") }
      }
    }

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
  private struct Entry: Decodable {
    let path: String
    let directory: Bool
    let size: Int64
  }
  private struct Folder: Decodable {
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
            if !item.directory {
              Text(ByteCountFormatter.string(fromByteCount: item.size, countStyle: .file)).foregroundStyle(
                .secondary)
            }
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
        .font(.system(size: 20)).controlTarget()
    }.disabled(busy).accessibilityLabel(ux(photos ? "history.menu.saveImage" : "history.menu.saveFile"))
      .accessibilityIdentifier(photos ? "detail-quick-saveImage" : "detail-quick-saveFile")
      .task(id: saved) {
        guard saved else { return }
        try? await Task.sleep(nanoseconds: 1_200_000_000)
        if !Task.isCancelled { saved = false }
      }
  }
}

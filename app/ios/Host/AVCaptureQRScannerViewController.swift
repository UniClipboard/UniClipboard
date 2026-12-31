@preconcurrency import AVFoundation
import UIKit

@MainActor
final class AVCaptureQRScannerViewController: UIViewController, AVCaptureMetadataOutputObjectsDelegate {
  private let cancelLabel: String
  private let hint: String
  private let onResult: (String?) -> Void
  private let onError: (String, String) -> Void
  private let session = AVCaptureSession()
  private let sessionQueue = DispatchQueue(label: "app.uniclipboard.qrscanner")
  private var previewLayer: AVCaptureVideoPreviewLayer?
  private var completed = false

  init(
    cancelLabel: String,
    hint: String,
    onResult: @escaping (String?) -> Void,
    onError: @escaping (String, String) -> Void
  ) {
    self.cancelLabel = cancelLabel
    self.hint = hint
    self.onResult = onResult
    self.onError = onError
    super.init(nibName: nil, bundle: nil)
  }

  @available(*, unavailable)
  required init?(coder: NSCoder) {
    fatalError("init(coder:) has not been implemented")
  }

  override func viewDidLoad() {
    super.viewDidLoad()
    view.backgroundColor = .black

    #if targetEnvironment(simulator)
    if emptyScannerPreview {
      addOverlay()
      return
    }
    #endif

    guard let videoDevice = AVCaptureDevice.default(for: .video),
          let videoInput = try? AVCaptureDeviceInput(device: videoDevice),
          session.canAddInput(videoInput) else {
      fail(code: "unsupported", message: "QR scanning is unavailable on this device")
      return
    }
    session.addInput(videoInput)

    let metadataOutput = AVCaptureMetadataOutput()
    guard session.canAddOutput(metadataOutput) else {
      fail(code: "unsupported", message: "QR scanning is unavailable on this device")
      return
    }
    session.addOutput(metadataOutput)
    metadataOutput.setMetadataObjectsDelegate(self, queue: .main)
    if metadataOutput.availableMetadataObjectTypes.contains(.qr) {
      metadataOutput.metadataObjectTypes = [.qr]
    } else {
      fail(code: "unsupported", message: "QR scanning is unavailable on this device")
      return
    }

    let preview = AVCaptureVideoPreviewLayer(session: session)
    preview.videoGravity = .resizeAspectFill
    preview.frame = view.bounds
    view.layer.addSublayer(preview)
    previewLayer = preview
    addOverlay()

    let captureSession = session
    sessionQueue.async {
      captureSession.startRunning()
    }
  }

  private func addOverlay() {
    PairingQRScanner.installOverlay(
      in: view,
      buttonContainer: view,
      cancelLabel: cancelLabel,
      hint: hint,
      cancel: (self, #selector(cancel))
    )
  }

  override func viewDidLayoutSubviews() {
    super.viewDidLayoutSubviews()
    previewLayer?.frame = view.bounds
  }

  override func viewDidDisappear(_ animated: Bool) {
    super.viewDidDisappear(animated)
    stopSession()
    if isBeingDismissed && !completed {
      completed = true
      onResult(nil)
    }
  }

  @objc private func cancel() {
    finish(with: nil)
  }

  private func stopSession() {
    let captureSession = session
    sessionQueue.async {
      if captureSession.isRunning {
        captureSession.stopRunning()
      }
    }
  }

  private func finish(with value: String?) {
    guard !completed else { return }
    completed = true
    stopSession()
    if presentingViewController != nil {
      dismiss(animated: true) {
        self.onResult(value)
      }
    } else {
      onResult(value)
    }
  }

  private func fail(code: String, message: String) {
    guard !completed else { return }
    completed = true
    stopSession()
    if presentingViewController != nil {
      dismiss(animated: true) {
        self.onError(code, message)
      }
    } else {
      onError(code, message)
    }
  }

  nonisolated func metadataOutput(
    _ output: AVCaptureMetadataOutput,
    didOutput metadataObjects: [AVMetadataObject],
    from connection: AVCaptureConnection
  ) {
    guard let readable = metadataObjects.first as? AVMetadataMachineReadableCodeObject,
          readable.type == .qr,
          let value = readable.stringValue else {
      return
    }
    Task { @MainActor in
      self.finish(with: value)
    }
  }
}

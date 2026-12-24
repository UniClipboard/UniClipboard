package app.uniclipboard.engine

import android.Manifest
import android.app.Activity
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.Color
import android.graphics.ImageFormat
import android.graphics.Matrix
import android.graphics.RectF
import android.graphics.SurfaceTexture
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.hardware.camera2.CameraAccessException
import android.hardware.camera2.CameraCaptureSession
import android.hardware.camera2.CameraCharacteristics
import android.hardware.camera2.CameraDevice
import android.hardware.camera2.CameraManager
import android.hardware.camera2.CameraMetadata
import android.hardware.camera2.CaptureRequest
import android.media.Image
import android.media.ImageReader
import android.os.Bundle
import android.os.Handler
import android.os.HandlerThread
import android.os.SystemClock
import android.util.Size
import android.util.TypedValue
import android.view.Gravity
import android.view.Surface
import android.view.TextureView
import android.view.View
import android.view.ViewGroup
import android.view.WindowInsets
import android.widget.FrameLayout
import android.widget.TextView
import com.google.zxing.BarcodeFormat
import com.google.zxing.BinaryBitmap
import com.google.zxing.DecodeHintType
import com.google.zxing.PlanarYUVLuminanceSource
import com.google.zxing.ReaderException
import com.google.zxing.common.HybridBinarizer
import com.google.zxing.qrcode.QRCodeReader
import java.util.concurrent.atomic.AtomicBoolean
import kotlin.math.abs

/**
 * Lightweight full-screen QR scanner backed by Android Camera2 and ZXing Core.
 *
 * Avoids proprietary ML Kit / CameraX native libraries so both standard Android
 * and F-Droid builds share the same low-footprint, open-source scanner.
 */
class PairingQRScannerActivity : Activity() {
  private lateinit var textureView: TextureView
  private lateinit var cancelButton: TextView

  private var cameraThread: HandlerThread? = null
  private var cameraHandler: Handler? = null
  private var cameraDevice: CameraDevice? = null
  private var captureSession: CameraCaptureSession? = null
  private var imageReader: ImageReader? = null
  private var previewSize: Size? = null
  private var yPlaneBuffer: ByteArray? = null

  private val delivered = AtomicBoolean(false)
  private val decoding = AtomicBoolean(false)
  @Volatile private var closed = false
  @Volatile private var lastDecodeAtMs = 0L

  private val qrReader = QRCodeReader()
  private val decodeHints: Map<DecodeHintType, Any> = mapOf(
    DecodeHintType.POSSIBLE_FORMATS to listOf(BarcodeFormat.QR_CODE),
    DecodeHintType.CHARACTER_SET to "UTF-8",
    DecodeHintType.TRY_HARDER to true,
  )

  private val emptyScannerPreview: Boolean
    get() = packageName == "app.uniclipboard.shell" &&
      mobileLaunchOverride(this, "UNIC_E2E_EMPTY_SCANNER") == "1"

  override fun onCreate(savedInstanceState: Bundle?) {
    super.onCreate(savedInstanceState)

    val cancelLabel = intent.getStringExtra(EXTRA_CANCEL_LABEL)?.takeIf { it.isNotBlank() } ?: "Cancel"
    val hint = intent.getStringExtra(EXTRA_HINT).orEmpty()

    val root = FrameLayout(this).apply {
      setBackgroundColor(Color.BLACK)
      layoutParams = ViewGroup.LayoutParams(
        ViewGroup.LayoutParams.MATCH_PARENT,
        ViewGroup.LayoutParams.MATCH_PARENT,
      )
    }

    textureView = TextureView(this).apply {
      layoutParams = FrameLayout.LayoutParams(
        ViewGroup.LayoutParams.MATCH_PARENT,
        ViewGroup.LayoutParams.MATCH_PARENT,
      )
    }
    root.addView(textureView)

    val reticleSizePx = dp(240).coerceAtMost((minOf(resources.displayMetrics.widthPixels, resources.displayMetrics.heightPixels) * 0.65f).toInt())
    val reticle = View(this).apply {
      isClickable = false
      isFocusable = false
      background = GradientDrawable().apply {
        shape = GradientDrawable.RECTANGLE
        cornerRadius = dp(18).toFloat()
        setColor(Color.TRANSPARENT)
        setStroke(dp(3), Color.WHITE)
      }
      layoutParams = FrameLayout.LayoutParams(reticleSizePx, reticleSizePx, Gravity.CENTER).apply {
        bottomMargin = dp(30)
      }
    }
    root.addView(reticle)

    val hintView = TextView(this).apply {
      text = hint
      setTextColor(Color.WHITE)
      setTextSize(TypedValue.COMPLEX_UNIT_SP, 15f)
      typeface = Typeface.create(Typeface.DEFAULT, Typeface.NORMAL)
      gravity = Gravity.CENTER
      maxLines = 2
      setShadowLayer(6f, 0f, 2f, Color.argb(180, 0, 0, 0))
      layoutParams = FrameLayout.LayoutParams(
        ViewGroup.LayoutParams.MATCH_PARENT,
        ViewGroup.LayoutParams.WRAP_CONTENT,
        Gravity.CENTER,
      ).apply {
        topMargin = (reticleSizePx / 2) + dp(28)
        marginStart = dp(24)
        marginEnd = dp(24)
      }
    }
    root.addView(hintView)

    cancelButton = TextView(this).apply {
      text = cancelLabel
      contentDescription = cancelLabel
      setTextColor(Color.WHITE)
      setTextSize(TypedValue.COMPLEX_UNIT_SP, 16f)
      typeface = Typeface.create(Typeface.DEFAULT, Typeface.BOLD)
      gravity = Gravity.CENTER
      minHeight = dp(36)
      setPadding(dp(16), dp(8), dp(16), dp(8))
      background = GradientDrawable().apply {
        shape = GradientDrawable.RECTANGLE
        cornerRadius = dp(999).toFloat()
        setColor(Color.argb(136, 0, 0, 0))
      }
      layoutParams = FrameLayout.LayoutParams(
        ViewGroup.LayoutParams.WRAP_CONTENT,
        ViewGroup.LayoutParams.WRAP_CONTENT,
        Gravity.TOP or Gravity.START,
      ).apply {
        topMargin = dp(12)
        marginStart = dp(20)
      }
      setOnClickListener { cancelScan() }
    }
    root.addView(cancelButton)

    root.setOnApplyWindowInsetsListener { _, insets ->
      val bars = insets.getInsets(WindowInsets.Type.systemBars() or WindowInsets.Type.displayCutout())
      (cancelButton.layoutParams as? FrameLayout.LayoutParams)?.let { lp ->
        lp.topMargin = bars.top + dp(12)
        lp.marginStart = bars.left + dp(20)
        cancelButton.layoutParams = lp
      }
      insets
    }

    setContentView(root)
  }

  override fun onStart() {
    super.onStart()
    AndroidUiLifecycle.activityStarted(scanner = true)
  }

  override fun onStop() {
    AndroidUiLifecycle.activityStopped()
    super.onStop()
  }

  override fun onResume() {
    super.onResume()
    closed = false
    if (emptyScannerPreview) return
    startCameraThread()
    if (textureView.isAvailable) {
      openCamera(textureView.width, textureView.height)
    } else {
      textureView.surfaceTextureListener = surfaceListener
    }
  }

  override fun onPause() {
    closed = true
    closeCamera()
    stopCameraThread()
    super.onPause()
  }

  @Deprecated("Deprecated in Java")
  override fun onBackPressed() {
    cancelScan()
  }

  private val surfaceListener = object : TextureView.SurfaceTextureListener {
    override fun onSurfaceTextureAvailable(surface: SurfaceTexture, width: Int, height: Int) {
      openCamera(width, height)
    }

    override fun onSurfaceTextureSizeChanged(surface: SurfaceTexture, width: Int, height: Int) {
      configureTransform(width, height)
    }

    override fun onSurfaceTextureDestroyed(surface: SurfaceTexture): Boolean = true

    override fun onSurfaceTextureUpdated(surface: SurfaceTexture) = Unit
  }

  private fun startCameraThread() {
    if (cameraThread != null) return
    val thread = HandlerThread("UnicQRScanner").apply { start() }
    cameraThread = thread
    cameraHandler = Handler(thread.looper)
  }

  private fun stopCameraThread() {
    val thread = cameraThread ?: return
    cameraThread = null
    cameraHandler = null
    thread.quitSafely()
    runCatching { thread.join(1000) }
  }

  private fun openCamera(viewWidth: Int, viewHeight: Int) {
    if (closed || delivered.get()) return
    if (checkSelfPermission(Manifest.permission.CAMERA) != PackageManager.PERMISSION_GRANTED) {
      failScan("permission_denied", "camera access denied")
      return
    }
    val manager = getSystemService(Context.CAMERA_SERVICE) as? CameraManager
    if (manager == null) {
      failScan("unsupported", "QR scanning is unavailable on this device")
      return
    }
    val cameraId = selectCameraId(manager)
    if (cameraId == null) {
      failScan("unsupported", "QR scanning is unavailable on this device")
      return
    }
    try {
      val chars = manager.getCameraCharacteristics(cameraId)
      val map = chars.get(CameraCharacteristics.SCALER_STREAM_CONFIGURATION_MAP)
      if (map == null) {
        failScan("unsupported", "QR scanning is unavailable on this device")
        return
      }
      val previewChoices = map.getOutputSizes(SurfaceTexture::class.java)
      val analysisChoices = map.getOutputSizes(ImageFormat.YUV_420_888)
      if (previewChoices.isNullOrEmpty() || analysisChoices.isNullOrEmpty()) {
        failScan("unsupported", "QR scanning is unavailable on this device")
        return
      }
      val chosenPreview = choosePreviewSize(previewChoices, viewWidth, viewHeight)
      val chosenAnalysis = chooseAnalysisSize(analysisChoices)
      previewSize = chosenPreview
      runOnUiThread { configureTransform(viewWidth, viewHeight) }

      val reader = ImageReader.newInstance(
        chosenAnalysis.width,
        chosenAnalysis.height,
        ImageFormat.YUV_420_888,
        2,
      )
      reader.setOnImageAvailableListener(::onImageAvailable, cameraHandler)
      imageReader = reader

      val afMode = chooseAutofocusMode(chars)
      manager.openCamera(
        cameraId,
        object : CameraDevice.StateCallback() {
          override fun onOpened(camera: CameraDevice) {
            if (closed || delivered.get() || isFinishing || isDestroyed) {
              camera.close()
              return
            }
            cameraDevice = camera
            createCaptureSession(camera, chosenPreview, reader, afMode)
          }

          override fun onDisconnected(camera: CameraDevice) {
            camera.close()
            if (cameraDevice === camera) cameraDevice = null
          }

          override fun onError(camera: CameraDevice, error: Int) {
            camera.close()
            if (cameraDevice === camera) cameraDevice = null
            failScan("internal", "camera failed to open (error $error)")
          }
        },
        cameraHandler,
      )
    } catch (error: SecurityException) {
      failScan("permission_denied", error.message ?: "camera access denied")
    } catch (error: CameraAccessException) {
      failScan("unsupported", error.message ?: "QR scanning is unavailable on this device")
    } catch (error: Exception) {
      failScan("internal", error.message ?: "camera failed to initialize")
    }
  }

  private fun createCaptureSession(
    camera: CameraDevice,
    preview: Size,
    reader: ImageReader,
    afMode: Int?,
  ) {
    val surfaceTexture = textureView.surfaceTexture ?: run {
      failScan("internal", "camera preview surface unavailable")
      return
    }
    surfaceTexture.setDefaultBufferSize(preview.width, preview.height)
    val previewSurface = Surface(surfaceTexture)
    val analysisSurface = reader.surface

    try {
      val requestBuilder = camera.createCaptureRequest(CameraDevice.TEMPLATE_PREVIEW).apply {
        addTarget(previewSurface)
        addTarget(analysisSurface)
        if (afMode != null) {
          set(CaptureRequest.CONTROL_AF_MODE, afMode)
        }
        set(CaptureRequest.CONTROL_AE_MODE, CaptureRequest.CONTROL_AE_MODE_ON)
      }
      @Suppress("DEPRECATION")
      camera.createCaptureSession(
        listOf(previewSurface, analysisSurface),
        object : CameraCaptureSession.StateCallback() {
          override fun onConfigured(session: CameraCaptureSession) {
            if (closed || delivered.get() || cameraDevice !== camera) {
              session.close()
              return
            }
            captureSession = session
            try {
              session.setRepeatingRequest(requestBuilder.build(), null, cameraHandler)
            } catch (error: Exception) {
              failScan("internal", error.message ?: "failed to start camera preview")
            }
          }

          override fun onConfigureFailed(session: CameraCaptureSession) {
            failScan("internal", "camera session configuration failed")
          }
        },
        cameraHandler,
      )
    } catch (error: Exception) {
      failScan("internal", error.message ?: "failed to create camera session")
    }
  }

  private fun onImageAvailable(reader: ImageReader) {
    val image = try {
      reader.acquireLatestImage()
    } catch (_: Exception) {
      null
    } ?: return

    try {
      if (closed || delivered.get()) return
      val now = SystemClock.elapsedRealtime()
      if (now - lastDecodeAtMs < DECODE_INTERVAL_MS) return
      if (!decoding.compareAndSet(false, true)) return
      try {
        lastDecodeAtMs = now
        val decoded = decodeQRCode(image)
        if (!decoded.isNullOrEmpty()) {
          deliverSuccess(decoded)
        }
      } finally {
        decoding.set(false)
      }
    } finally {
      image.close()
    }
  }

  private fun decodeQRCode(image: Image): String? {
    val width = image.width
    val height = image.height
    if (width <= 0 || height <= 0) return null
    val plane = image.planes.firstOrNull() ?: return null
    val needed = width * height
    val data = yPlaneBuffer?.takeIf { it.size == needed } ?: ByteArray(needed).also { yPlaneBuffer = it }
    copyYPlane(plane, width, height, data)

    val source = PlanarYUVLuminanceSource(data, width, height, 0, 0, width, height, false)
    decodeLuminance(source)?.let { return it }
    return decodeLuminance(source.invert())
  }

  private fun decodeLuminance(source: com.google.zxing.LuminanceSource): String? {
    val bitmap = BinaryBitmap(HybridBinarizer(source))
    return try {
      qrReader.decode(bitmap, decodeHints).text
    } catch (_: ReaderException) {
      null
    } finally {
      qrReader.reset()
    }
  }

  private fun copyYPlane(plane: Image.Plane, width: Int, height: Int, dest: ByteArray) {
    val buffer = plane.buffer
    buffer.rewind()
    val rowStride = plane.rowStride
    val pixelStride = plane.pixelStride
    if (pixelStride == 1 && rowStride == width) {
      buffer.get(dest, 0, width * height)
      return
    }
    val row = ByteArray(rowStride)
    for (y in 0 until height) {
      val toRead = minOf(rowStride, buffer.remaining())
      if (toRead <= 0) break
      buffer.get(row, 0, toRead)
      if (pixelStride == 1) {
        System.arraycopy(row, 0, dest, y * width, minOf(width, toRead))
      } else {
        var col = 0
        var src = 0
        val dstRow = y * width
        while (col < width && src < toRead) {
          dest[dstRow + col] = row[src]
          col++
          src += pixelStride
        }
      }
    }
  }

  private fun configureTransform(viewWidth: Int, viewHeight: Int) {
    val size = previewSize ?: return
    if (viewWidth <= 0 || viewHeight <= 0) return
    val rotation = display?.rotation ?: Surface.ROTATION_0
    val matrix = Matrix()
    val viewRect = RectF(0f, 0f, viewWidth.toFloat(), viewHeight.toFloat())
    val centerX = viewRect.centerX()
    val centerY = viewRect.centerY()

    if (rotation == Surface.ROTATION_90 || rotation == Surface.ROTATION_270) {
      val bufferRect = RectF(0f, 0f, size.height.toFloat(), size.width.toFloat())
      bufferRect.offset(centerX - bufferRect.centerX(), centerY - bufferRect.centerY())
      matrix.setRectToRect(viewRect, bufferRect, Matrix.ScaleToFit.FILL)
      val scale = maxOf(viewWidth.toFloat() / size.width, viewHeight.toFloat() / size.height)
      matrix.postScale(scale, scale, centerX, centerY)
      matrix.postRotate(90f * (rotation - 2), centerX, centerY)
    } else {
      val contentW = size.height.toFloat()
      val contentH = size.width.toFloat()
      val scaleX = contentW / viewWidth.toFloat()
      val scaleY = contentH / viewHeight.toFloat()
      val fillScale = maxOf(1f / scaleX, 1f / scaleY)
      matrix.setScale(scaleX * fillScale, scaleY * fillScale, centerX, centerY)
      if (rotation == Surface.ROTATION_180) {
        matrix.postRotate(180f, centerX, centerY)
      }
    }
    textureView.setTransform(matrix)
  }

  private fun closeCamera() {
    runCatching { captureSession?.close() }
    captureSession = null
    runCatching { cameraDevice?.close() }
    cameraDevice = null
    runCatching { imageReader?.close() }
    imageReader = null
  }

  private fun deliverSuccess(value: String) {
    if (!delivered.compareAndSet(false, true)) return
    runOnUiThread {
      setResult(RESULT_OK, Intent().putExtra(EXTRA_QR_VALUE, value))
      finish()
    }
  }

  private fun cancelScan() {
    if (!delivered.compareAndSet(false, true)) return
    setResult(RESULT_CANCELED)
    finish()
  }

  private fun failScan(code: String, message: String) {
    if (!delivered.compareAndSet(false, true)) return
    runOnUiThread {
      setResult(
        RESULT_ERROR,
        Intent()
          .putExtra(EXTRA_ERROR_CODE, code)
          .putExtra(EXTRA_ERROR_MESSAGE, message),
      )
      finish()
    }
  }

  private fun dp(value: Int): Int =
    TypedValue.applyDimension(TypedValue.COMPLEX_UNIT_DIP, value.toFloat(), resources.displayMetrics).toInt()

  companion object {
    const val EXTRA_CANCEL_LABEL = "unic.qr.cancel_label"
    const val EXTRA_HINT = "unic.qr.hint"
    const val EXTRA_QR_VALUE = "unic.qr.value"
    const val EXTRA_ERROR_CODE = "unic.qr.error_code"
    const val EXTRA_ERROR_MESSAGE = "unic.qr.error_message"
    const val RESULT_ERROR = RESULT_FIRST_USER

    private const val DECODE_INTERVAL_MS = 120L

    internal fun hasCamera(context: Context): Boolean {
      if (context.packageName == "app.uniclipboard.shell" &&
        mobileLaunchOverride(context as? Activity, "UNIC_E2E_EMPTY_SCANNER") == "1"
      ) {
        return true
      }
      val manager = context.getSystemService(Context.CAMERA_SERVICE) as? CameraManager ?: return false
      return runCatching { selectCameraId(manager) != null }.getOrDefault(false)
    }

    private fun selectCameraId(manager: CameraManager): String? {
      val ids = manager.cameraIdList
      if (ids.isEmpty()) return null
      for (id in ids) {
        val facing = manager.getCameraCharacteristics(id).get(CameraCharacteristics.LENS_FACING)
        if (facing == CameraCharacteristics.LENS_FACING_BACK) return id
      }
      return ids.first()
    }

    private fun chooseAutofocusMode(chars: CameraCharacteristics): Int? {
      val modes = chars.get(CameraCharacteristics.CONTROL_AF_AVAILABLE_MODES) ?: return null
      return when {
        CameraMetadata.CONTROL_AF_MODE_CONTINUOUS_PICTURE in modes ->
          CameraMetadata.CONTROL_AF_MODE_CONTINUOUS_PICTURE
        CameraMetadata.CONTROL_AF_MODE_CONTINUOUS_VIDEO in modes ->
          CameraMetadata.CONTROL_AF_MODE_CONTINUOUS_VIDEO
        CameraMetadata.CONTROL_AF_MODE_AUTO in modes ->
          CameraMetadata.CONTROL_AF_MODE_AUTO
        else -> null
      }
    }

    private fun choosePreviewSize(choices: Array<Size>, viewWidth: Int, viewHeight: Int): Size {
      val targetLong = maxOf(viewWidth, viewHeight).coerceIn(720, 1920)
      val targetShort = minOf(viewWidth, viewHeight).coerceIn(480, 1080)
      val targetRatio = targetLong.toDouble() / targetShort.toDouble()
      val bounded = choices.filter { maxOf(it.width, it.height) <= 1920 }
      val pool = bounded.ifEmpty { choices.toList() }
      return pool.minBy { size ->
        val longEdge = maxOf(size.width, size.height)
        val shortEdge = minOf(size.width, size.height).coerceAtLeast(1)
        val ratioDiff = abs((longEdge.toDouble() / shortEdge.toDouble()) - targetRatio)
        val sizeDiff = abs(longEdge - targetLong).toDouble() / targetLong.toDouble()
        ratioDiff * 4.0 + sizeDiff
      }
    }

    private fun chooseAnalysisSize(choices: Array<Size>): Size {
      val preferred = choices.filter {
        val longEdge = maxOf(it.width, it.height)
        longEdge in 640..1280
      }
      if (preferred.isNotEmpty()) {
        return preferred.minBy { abs(maxOf(it.width, it.height) - 1080) }
      }
      val bounded = choices.filter { maxOf(it.width, it.height) <= 1280 }
      if (bounded.isNotEmpty()) {
        return bounded.maxBy { it.width * it.height }
      }
      return choices.minBy { it.width * it.height }
    }
  }
}

package app.uniclipboard.engine

import android.net.Uri
import android.widget.Toast
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContracts.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.platform.LocalContext
import androidx.core.content.FileProvider
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import kotlinx.coroutines.*
import kotlinx.coroutines.flow.first
import java.io.File

@Composable
internal fun rememberPicker(actions: SendCoordinator, ready: Boolean): (AddAction) -> Unit {
    val res = androidx.compose.ui.platform.LocalResources.current
    val context = LocalContext.current
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    val scope = rememberCoroutineScope()
    val currentReady by rememberUpdatedState(ready)
    val folder = remember { File(context.cacheDir, "unic-cache/camera") }
    var cameraName by rememberSaveable { mutableStateOf<String?>(null) }
    var pending by rememberSaveable { mutableStateOf<AddAction?>(null) }
    var fromSheet by rememberSaveable { mutableStateOf(false) }

    fun complete(kind: AddAction, uri: Uri?, ok: Boolean = uri != null) {
        if (pending != kind) return
        val file = cameraName?.let { File(folder, it) }
        val source = actions.pickerOwner
        val ids = actions.pickerTargets
        pending = null
        actions.pickerOwner = null
        actions.pickerTargets = emptyList()
        cameraName = null
        if (!ok || (fromSheet && source == null)) {
            file?.delete()
            return
        }
        scope.launch {
            lifecycle.currentStateFlow.first { it.isAtLeast(Lifecycle.State.RESUMED) }
            if (withTimeoutOrNull(8000L) { snapshotFlow { currentReady }.first { it } } == true) {
                actions.submit(source, ids, Pick(kind, uri, file))
            } else {
                file?.delete()
                Toast.makeText(context, res.getString(R.string.not_ready), Toast.LENGTH_SHORT).show()
            }
        }
    }

    val photo = rememberLauncherForActivityResult(PickVisualMedia()) { complete(AddAction.Photo, it) }
    val document = rememberLauncherForActivityResult(OpenDocument()) { complete(AddAction.File, it) }
    val camera = rememberLauncherForActivityResult(TakePicture()) { complete(AddAction.Camera, null, it) }
    return choose@{ kind ->
        if (!ready || pending != null || actions.busy) return@choose
        if (actions.panel?.canPick(kind) == false) return@choose
        fromSheet = actions.panel != null
        actions.pickerOwner = actions.panel
        actions.pickerTargets = if (kind == AddAction.File) actions.panel?.selected.orEmpty().toList() else emptyList()
        pending = kind
        try {
            when (kind) {
                AddAction.Camera -> {
                    folder.mkdirs()
                    val file = File.createTempFile("camera-", ".jpg", folder)
                    cameraName = file.name
                    camera.launch(FileProvider.getUriForFile(context, "${context.packageName}.unic.fileprovider", file))
                }
                AddAction.File -> document.launch(arrayOf("*/*"))
                AddAction.Photo -> photo.launch(PickVisualMediaRequest(PickVisualMedia.ImageOnly))
                AddAction.Clipboard -> complete(kind, null, true)
            }
        } catch (error: Exception) {
            complete(kind, null, false)
            Toast.makeText(context, res.getString(R.string.open_failed, res.getString(kind.label)), Toast.LENGTH_SHORT).show()
        }
    }
}

const {
  AndroidConfig,
  withGradleProperties,
  withMainActivity,
  withMainApplication,
} = require("expo/config-plugins");

function replaceAnchor(contents, anchor, replacement) {
  if (!contents.includes(anchor)) {
    throw new Error(`Expected Expo Android template anchor: ${anchor}`);
  }
  return contents.replace(anchor, replacement);
}

function patchApplication(contents) {
  if (contents.includes("private fun isSyncProcess()")) return contents;

  let next = replaceAnchor(
    contents,
    "import android.app.Application",
    `import android.app.Application
import android.os.Build
import java.io.File`,
  );
  next = replaceAnchor(
    next,
    "  override val reactHost: ReactHost by lazy {",
    `  private fun isSyncProcess(): Boolean {
    val processName = if (Build.VERSION.SDK_INT >= 28) {
      Application.getProcessName()
    } else {
      File("/proc/self/cmdline").inputStream().use { stream ->
        val bytes = ByteArray(256)
        val count = stream.read(bytes)
        if (count > 0) String(bytes, 0, count, Charsets.UTF_8).substringBefore('\\u0000') else ""
      }
    }
    return processName == "\$packageName:sync"
  }

  override val reactHost: ReactHost by lazy {
    check(!isSyncProcess()) { "React Native is only available in the application process" }`,
  );
  next = replaceAnchor(next, "    super.onCreate()", "    super.onCreate()\n    if (isSyncProcess()) return");
  return replaceAnchor(
    next,
    "    ApplicationLifecycleDispatcher.onConfigurationChanged(this, newConfig)",
    "    if (!isSyncProcess()) ApplicationLifecycleDispatcher.onConfigurationChanged(this, newConfig)",
  );
}

function patchActivity(contents) {
  if (contents.includes("private val uiLifecycle")) return contents;

  let next = replaceAnchor(
    contents,
    "import android.os.Build",
    `import android.content.Intent
import android.os.Build
import app.uniclipboard.engine.AndroidUiLifecycle`,
  );
  return replaceAnchor(
    next,
    "class MainActivity : ReactActivity() {",
    `class MainActivity : ReactActivity() {
  private val uiLifecycle by lazy { AndroidUiLifecycle(this) { reactHost } }

  override fun onStart() {
    super.onStart()
    uiLifecycle.onStart()
  }

  override fun onStop() {
    super.onStop()
    uiLifecycle.onStop()
  }

  override fun onDestroy() {
    uiLifecycle.onDestroy()
    super.onDestroy()
  }

  override fun onWindowFocusChanged(hasFocus: Boolean) {
    uiLifecycle.onWindowFocusChanged(hasFocus)
    super.onWindowFocusChanged(hasFocus)
  }

  override fun startActivityForResult(intent: Intent, requestCode: Int, options: Bundle?) {
    super.startActivityForResult(intent, requestCode, options)
    uiLifecycle.onExternalActivityStarted(intent, requestCode)
  }

  override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
    super.onActivityResult(requestCode, resultCode, data)
    uiLifecycle.onExternalActivityResult(requestCode)
  }

  override fun onNewIntent(intent: Intent) {
    if (!uiLifecycle.deferIntentUntilRecreated(intent)) super.onNewIntent(intent)
  }
`,
  );
}

module.exports = (config) => {
  config = withGradleProperties(config, (mod) => {
    const setProperty = AndroidConfig.BuildProperties.updateAndroidBuildProperty;
    setProperty(mod.modResults, "android.enableMinifyInReleaseBuilds", "true");
    return mod;
  });
  config = withMainApplication(config, (mod) => {
    if (mod.modResults.language !== "kt") throw new Error("Expected a Kotlin Android application");
    mod.modResults.contents = patchApplication(mod.modResults.contents);
    return mod;
  });
  return withMainActivity(config, (mod) => {
    if (mod.modResults.language !== "kt") throw new Error("Expected a Kotlin Android activity");
    mod.modResults.contents = patchActivity(mod.modResults.contents);
    return mod;
  });
};

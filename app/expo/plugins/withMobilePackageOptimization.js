const {
  AndroidConfig,
  withAppBuildGradle,
  withGradleProperties,
  withXcodeProject,
} = require("expo/config-plugins");

const RESOURCE_CONFIGS_MARKER = "// unic-resource-configurations";
const RESOURCE_CONFIGS_SNIPPET = `        ${RESOURCE_CONFIGS_MARKER}
        resourceConfigurations += ["en", "de", "pt", "pt-rBR", "ru", "zh", "zh-rCN", "zh-rHK", "zh-rTW"]`;

const DEX_PACKAGING_MARKER = "// unic-dex-legacy-packaging";
const DEX_PACKAGING_SNIPPET = `        ${DEX_PACKAGING_MARKER}
        dex {
            def enableLegacyPackaging = findProperty('expo.useLegacyPackaging') ?: 'false'
            useLegacyPackaging enableLegacyPackaging.toBoolean()
        }`;

const IOS_SOURCEMAP_MARKER = "# unic-ios-release-sourcemap";

function patchAndroidBuildGradle(contents) {
  let next = contents;
  if (!next.includes(RESOURCE_CONFIGS_MARKER)) {
    const defaultConfig = /(\bdefaultConfig\s*\{)/;
    if (!defaultConfig.test(next)) {
      throw new Error("Expected Android defaultConfig block in build.gradle");
    }
    next = next.replace(defaultConfig, `$1\n${RESOURCE_CONFIGS_SNIPPET}`);
  }
  if (!next.includes(DEX_PACKAGING_MARKER)) {
    const packaging = /(packagingOptions\s*\{\s*jniLibs\s*\{[\s\S]*?\}\s*)(\})/;
    if (!packaging.test(next)) {
      throw new Error("Expected Android packagingOptions.jniLibs block in build.gradle");
    }
    next = next.replace(packaging, `$1${DEX_PACKAGING_SNIPPET}\n    $2`);
  }
  return next;
}

function patchIosBundlePhase(project) {
  const phases = project.hash.project.objects.PBXShellScriptBuildPhase ?? {};
  let patched = false;
  for (const [key, phase] of Object.entries(phases)) {
    if (key.endsWith("_comment") || !phase || typeof phase !== "object") continue;
    if (typeof phase.shellScript !== "string") continue;
    if (!phase.shellScript.includes("react-native-xcode.sh")) continue;
    if (phase.shellScript.includes(IOS_SOURCEMAP_MARKER)) {
      patched = true;
      continue;
    }
    const anchor = '`\\"$NODE_BINARY\\" --print \\"require(\'path\').dirname(require.resolve(\'react-native/package.json\')) + \'/scripts/react-native-xcode.sh\'\\"`';
    if (!phase.shellScript.includes(anchor)) {
      throw new Error("Expected Expo iOS react-native-xcode.sh anchor in Bundle React Native phase");
    }
    const injection = [
      IOS_SOURCEMAP_MARKER,
      'if [[ \\"$CONFIGURATION\\" != *Debug* && -z \\"${SOURCEMAP_FILE:-}\\" ]]; then',
      '  mkdir -p \\"$DERIVED_FILE_DIR\\"',
      '  export SOURCEMAP_FILE=\\"$DERIVED_FILE_DIR/main.jsbundle.map\\"',
      "fi",
      "",
      anchor,
    ].join("\\n");
    phase.shellScript = phase.shellScript.replace(anchor, injection);
    patched = true;
  }
  if (!patched) {
    throw new Error("Expected Bundle React Native shell script phase in iOS Xcode project");
  }
  return project;
}

module.exports = (config) => {
  config = withGradleProperties(config, (mod) => {
    AndroidConfig.BuildProperties.updateAndroidBuildProperty(
      mod.modResults,
      "android.enableShrinkResourcesInReleaseBuilds",
      "true",
    );
    return mod;
  });

  config = withAppBuildGradle(config, (mod) => {
    if (mod.modResults.language !== "groovy") {
      throw new Error("Expected Groovy Android app/build.gradle");
    }
    mod.modResults.contents = patchAndroidBuildGradle(mod.modResults.contents);
    return mod;
  });

  config = withXcodeProject(config, (mod) => {
    mod.modResults = patchIosBundlePhase(mod.modResults);
    return mod;
  });

  return config;
};

const {
  AndroidConfig,
  withAppBuildGradle,
  withGradleProperties,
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

  return config;
};

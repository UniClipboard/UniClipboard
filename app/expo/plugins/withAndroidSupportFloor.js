const { AndroidConfig, withGradleProperties } = require("expo/config-plugins");

module.exports = (config) =>
  withGradleProperties(config, (mod) => {
    AndroidConfig.BuildProperties.updateAndroidBuildProperty(
      mod.modResults,
      "android.minSdkVersion",
      "30",
    );
    return mod;
  });

const { withSettingsGradle } = require("expo/config-plugins");

module.exports = (config) => withSettingsGradle(config, (mod) => {
  const useExpoModules = /^expoAutolinking\.useExpoModules\(\)$/m;
  if (mod.modResults.language !== "groovy" || !useExpoModules.test(mod.modResults.contents)) {
    throw new Error("Expected Expo Android settings autolinking template");
  }
  const excludeCamera = "expoAutolinking.exclude = ['expo-camera']";
  if (!mod.modResults.contents.includes(excludeCamera)) {
    mod.modResults.contents = mod.modResults.contents.replace(useExpoModules, `${excludeCamera}\n$&`);
  }
  return mod;
});

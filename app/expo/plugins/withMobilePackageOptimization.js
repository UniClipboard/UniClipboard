const { withXcodeProject } = require("expo/config-plugins");

const IOS_SOURCEMAP_MARKER = "# unic-ios-release-sourcemap";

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
  config = withXcodeProject(config, (mod) => {
    mod.modResults = patchIosBundlePhase(mod.modResults);
    return mod;
  });

  return config;
};

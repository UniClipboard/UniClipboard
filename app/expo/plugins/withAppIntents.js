const fs = require("node:fs");
const path = require("node:path");
const { withDangerousMod, withMod, createRunOncePlugin } = require("expo/config-plugins");
const { PBXBuildFile, PBXFileReference, PBXNativeTarget } = require("@bacons/xcode");

const INTENT_FILE_NAME = "UnicAppIntents.swift";

function copyAppIntentsSource(config) {
  return withDangerousMod(config, [
    "ios",
    async (cfg) => {
      const projectRoot = cfg.modRequest.projectRoot;
      const iosRoot = cfg.modRequest.platformProjectRoot;
      const projectName = cfg.modRequest.projectName;
      const srcPath = path.join(projectRoot, "ios-intents", INTENT_FILE_NAME);
      const destDir = path.join(iosRoot, projectName);
      const destPath = path.join(destDir, INTENT_FILE_NAME);

      if (!fs.existsSync(srcPath)) {
        throw new Error(`withAppIntents: missing source file at ${srcPath}`);
      }
      fs.mkdirSync(destDir, { recursive: true });
      fs.copyFileSync(srcPath, destPath);
      return cfg;
    },
  ]);
}

function addAppIntentsToMainTarget(project, projectName) {
  const targets = project.rootObject?.props?.targets ?? [];
  const appTarget = targets.find(
    (t) =>
      PBXNativeTarget.is(t) &&
      t.props.productType === "com.apple.product-type.application",
  );
  if (!appTarget) {
    return project;
  }

  const mainGroup = project.rootObject.props.mainGroup;
  const appGroup =
    mainGroup.props.children.find(
      (child) =>
        child?.props?.name === projectName || child?.props?.path === projectName,
    ) ?? mainGroup;

  const relPath = `${projectName}/${INTENT_FILE_NAME}`;
  let fileRef = appGroup.props.children.find(
    (child) =>
      PBXFileReference.is(child) &&
      (child.props.name === INTENT_FILE_NAME || child.props.path === relPath || child.props.path === INTENT_FILE_NAME),
  );
  if (!fileRef) {
    fileRef = PBXFileReference.create(project, {
      lastKnownFileType: "sourcecode.swift",
      name: INTENT_FILE_NAME,
      path: relPath,
      sourceTree: "<group>",
    });
    appGroup.props.children.push(fileRef);
  } else {
    fileRef.props.path = relPath;
  }

  const sourcesPhase = appTarget.getSourcesBuildPhase();
  if (!sourcesPhase.getBuildFile(fileRef)) {
    const buildFile = PBXBuildFile.create(project, { fileRef });
    sourcesPhase.props.files.push(buildFile);
  }

  return project;
}

function withAppIntentsXcode(config) {
  return withMod(config, {
    platform: "ios",
    mod: "xcodeProjectBeta2",
    action: (cfg) => {
      cfg.modResults = addAppIntentsToMainTarget(
        cfg.modResults,
        cfg.modRequest.projectName,
      );
      return cfg;
    },
  });
}

const withAppIntents = (config) => {
  config = copyAppIntentsSource(config);
  config = withAppIntentsXcode(config);
  return config;
};

module.exports = createRunOncePlugin(withAppIntents, "withAppIntents", "1.0.0");

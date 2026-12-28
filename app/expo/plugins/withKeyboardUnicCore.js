const { withMod, createRunOncePlugin } = require("expo/config-plugins");
const { PBXBuildFile, PBXFileReference, PBXNativeTarget } = require("@bacons/xcode");

const EXTENSION_TARGETS = ["UniClipboardKeyboard", "UniClipboardShare"];
const FRAMEWORK_REL_PATH = "../modules/unic-engine/ios/Frameworks/UnicCore.xcframework";
const IOS_MODULE = "../modules/unic-engine/ios";

function appendSetting(current, additions) {
  const list = Array.isArray(current)
    ? [...current]
    : typeof current === "string" && current.trim().length > 0
      ? current.split(/\s+/).filter(Boolean)
      : ["$(inherited)"];
  for (const item of additions) {
    if (!list.includes(item)) {
      list.push(item);
    }
  }
  return list;
}

function reference(project, group, path, type) {
  const existing = group.props.children.find(
    (child) => PBXFileReference.is(child) && child.props.path === path,
  );
  if (existing) return existing;
  const file = PBXFileReference.create(project, {
    lastKnownFileType: type,
    name: path.split("/").pop(),
    path,
    sourceTree: "<group>",
  });
  group.props.children.push(file);
  return file;
}

function addToPhase(project, phase, fileRef) {
  if (!phase.getBuildFile(fileRef)) {
    phase.props.files.push(PBXBuildFile.create(project, { fileRef }));
  }
}

function linkExtensionEngines(project) {
  const { mainGroup, targets } = project.rootObject.props;
  const frameworks = mainGroup.props.children.find((child) => child?.props?.name === "Frameworks") ?? mainGroup;
  const core = reference(project, frameworks, FRAMEWORK_REL_PATH, "wrapper.xcframework");
  for (const name of EXTENSION_TARGETS) {
    const target = targets.find((t) =>
      PBXNativeTarget.is(t) && (t.props.name === name || t.props.productName === name),
    );
    if (!target) throw new Error(`Missing iOS extension target ${name}`);
    // The containing app embeds the only copy of this dynamic framework.
    addToPhase(project, target.getFrameworksBuildPhase(), core);
    const sources = [
      "MobileAppGroup.swift", "IOSClipboardFormats.swift", "LANBrowserHost.swift",
      "Extensions/ExtensionEngine.swift", "Extensions/ExtensionDevice.swift",
      "Extensions/ExtensionSender.swift", "Extensions/SendOperation.swift",
    ];
    if (name === "UniClipboardKeyboard") sources.push("IOSClipboard.swift", "KeyboardHistory.swift");
    if (name === "UniClipboardShare") sources.push("ShareDraft.swift");
    for (const file of sources) {
      const ref = reference(project, mainGroup, `${IOS_MODULE}/${file}`, "sourcecode.swift");
      addToPhase(project, target.getSourcesBuildPhase(), ref);
    }
    for (const config of target.props.buildConfigurationList.props.buildConfigurations) {
      const settings = config.props.buildSettings;
      settings.LD_RUNPATH_SEARCH_PATHS = appendSetting(settings.LD_RUNPATH_SEARCH_PATHS, [
        "$(inherited)", "@executable_path/../../Frameworks",
      ]);
      settings.FRAMEWORK_SEARCH_PATHS = appendSetting(settings.FRAMEWORK_SEARCH_PATHS, [
        "$(inherited)", "$(SRCROOT)/../modules/unic-engine/ios/Frameworks",
      ]);
      settings.APPLICATION_EXTENSION_API_ONLY = "YES";
    }
  }
  return project;
}

const withKeyboardUnicCore = (config) =>
  withMod(config, {
    platform: "ios",
    mod: "xcodeProjectBeta2",
    action: (cfg) => {
      cfg.modResults = linkExtensionEngines(cfg.modResults);
      return cfg;
    },
  });

module.exports = createRunOncePlugin(withKeyboardUnicCore, "withKeyboardUnicCore", "1.0.0");

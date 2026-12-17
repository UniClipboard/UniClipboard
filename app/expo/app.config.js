const { execFileSync } = require("node:child_process");
const { resolve } = require("node:path");

module.exports = ({ config }) => {
  const variant = process.env.UNIC_MOBILE_VARIANT ?? "test";
  const platform = process.env.UNIC_MOBILE_RELEASE_PLATFORM;
  const fdroid = process.env.EXPO_PUBLIC_UNIC_FDROID === "1";
  if (fdroid && (variant !== "production" || platform !== "android")) {
    throw new Error("F-Droid requires production Android configuration");
  }
  if (variant === "test") {
    if (process.env.UNIC_MDNS_E2E !== "1") return config;
    const infoPlist = config.ios?.infoPlist ?? {};
    return {
      ...config,
      ios: {
        ...config.ios,
        infoPlist: {
          ...infoPlist,
          NSLocalNetworkUsageDescription: "Discover nearby devices during a local network test.",
          NSBonjourServices: [...new Set([...(infoPlist.NSBonjourServices ?? []), "_uniclip._tcp"])],
        },
      },
    };
  }
  if (variant !== "production") throw new Error("Invalid UNIC_MOBILE_VARIANT");

  const python =
    process.env.UNIC_PYTHON ||
    (process.env.pythonLocation ? resolve(process.env.pythonLocation, "bin/python3") : "python3");
  const { android, ios } = JSON.parse(execFileSync(python, [
    resolve(__dirname, "../../tools/release/mobile.py"), "config",
  ], { encoding: "utf8" }));
  if (platform !== "ios" && platform !== "android") {
    throw new Error("Production configuration requires UNIC_MOBILE_RELEASE_PLATFORM=ios or android");
  }

  const plugins = [...config.plugins, "./plugins/withUnsignedAndroidRelease.js"];
  if (fdroid) {
    const cameraIndex = plugins.findIndex((plugin) => Array.isArray(plugin) && plugin[0] === "expo-camera");
    if (cameraIndex === -1) throw new Error("Expected expo-camera config plugin");
    plugins.splice(cameraIndex, 1, "./plugins/withFdroidAndroid.js");
  }

  return {
    ...config,
    name: "UniClipboard",
    scheme: "uniclipboard",
    version: platform === "ios" ? ios.version : android.version,
    ios: {
      ...config.ios,
      bundleIdentifier: ios.application_id,
      buildNumber: String(ios.build_number),
      entitlements: {
        ...config.ios.entitlements,
        "com.apple.security.application-groups": [
          `group.${ios.application_id}.incoming-share`,
          `group.${ios.application_id}`,
        ],
        "keychain-access-groups": [`$(AppIdentifierPrefix)${ios.application_id}`],
      },
      infoPlist: {
        ...config.ios.infoPlist,
        NSLocalNetworkUsageDescription: "Discover your devices and sync clipboard content over your local network.",
        NSPhotoLibraryUsageDescription: "Choose an image to add to clipboard history.",
        NSFaceIDUsageDescription: "Unlock an existing backup when a compatible credential is available.",
      },
    },
    android: {
      ...config.android,
      package: android.application_id,
      versionCode: android.build_number,
      ...(fdroid && {
        permissions: [...(config.android.permissions ?? []), "android.permission.CAMERA"],
        blockedPermissions: [
          ...(config.android.blockedPermissions ?? []),
          "android.permission.RECORD_AUDIO",
          "android.permission.REQUEST_INSTALL_PACKAGES",
        ],
      }),
    },
    plugins,
  };
};

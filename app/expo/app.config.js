const { execFileSync } = require("node:child_process");
const { resolve } = require("node:path");

module.exports = ({ config }) => {
  const variant = process.env.UNIC_MOBILE_VARIANT ?? "test";
  const platform = process.env.UNIC_MOBILE_RELEASE_PLATFORM;
  const fdroid = process.env.EXPO_PUBLIC_UNIC_FDROID === "1";
  if (fdroid && (variant !== "production" || platform !== "android")) {
    throw new Error("F-Droid requires production Android configuration");
  }
  if (fdroid || process.env.EXPO_PUBLIC_UNIC_PLAY === "1") {
    config.android = {
      ...config.android,
      blockedPermissions: [
        ...(config.android?.blockedPermissions ?? []),
        ...(fdroid ? ["android.permission.RECORD_AUDIO"] : []),
        "android.permission.REQUEST_INSTALL_PACKAGES",
      ],
    };
  }
  const infoPlist = config.ios?.infoPlist ?? {};
  config = {
    ...config,
    ios: {
      ...config.ios,
      entitlements: {
        ...config.ios?.entitlements,
        "com.apple.developer.networking.multicast": true,
      },
      infoPlist: {
        ...infoPlist,
        NSLocalNetworkUsageDescription: "Discover your devices and sync clipboard content over your local network.",
        NSBonjourServices: [...new Set([...(infoPlist.NSBonjourServices ?? []), "_uniclip._tcp"])],
      },
    },
  };
  if (variant === "test") {
    config.icon = "./assets/icon-dev.png";
    config.android = {
      ...config.android,
      adaptiveIcon: {
        foregroundImage: "./assets/adaptive-icon-dev.png",
        backgroundColor: "#39DCC0",
        monochromeImage: "./assets/adaptive-icon-dev-mono.png",
      },
    };
    return config;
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
        NSPhotoLibraryUsageDescription: "Choose an image to add to clipboard history.",
        NSFaceIDUsageDescription: "Unlock an existing backup when a compatible credential is available.",
      },
    },
    android: {
      ...config.android,
      package: android.application_id,
      versionCode: android.build_number,
    },
    plugins,
  };
};

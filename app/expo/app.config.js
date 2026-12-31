const { execFileSync } = require("node:child_process");
const { resolve } = require("node:path");

module.exports = ({ config }) => {
  const variant = process.env.UNIC_MOBILE_VARIANT ?? "test";
  const platform = process.env.UNIC_MOBILE_RELEASE_PLATFORM;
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
    return config;
  }
  if (variant !== "production") throw new Error("Invalid UNIC_MOBILE_VARIANT");

  const python =
    process.env.UNIC_PYTHON ||
    (process.env.pythonLocation ? resolve(process.env.pythonLocation, "bin/python3") : "python3");
  const { ios } = JSON.parse(execFileSync(python, [
    resolve(__dirname, "../../tools/release/mobile.py"), "config",
  ], { encoding: "utf8" }));
  if (platform !== "ios") {
    throw new Error("Production configuration requires UNIC_MOBILE_RELEASE_PLATFORM=ios");
  }

  return {
    ...config,
    name: "UniClipboard",
    scheme: "uniclipboard",
    version: ios.version,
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
  };
};

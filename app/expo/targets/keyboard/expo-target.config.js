module.exports = (config) => ({
  type: "keyboard",
  name: "UniClipboardKeyboard",
  displayName: "Unic",
  bundleIdentifier: ".Keyboard",
  deploymentTarget: "16.4",
  exportJs: false,
  entitlements: {
    "com.apple.developer.networking.multicast": true,
    "com.apple.security.application-groups": (
      config.ios.entitlements["com.apple.security.application-groups"] ?? []
    ).filter((group) => group === "group.app.uniclipboard.UniClipboard.dev" || group.endsWith(".incoming-share")),
  },
});

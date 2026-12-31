const { withInfoPlist } = require("expo/config-plugins");

module.exports = (config, options = {}) => {
  const displayName = typeof options === "string" ? options : options.displayName;
  if (!displayName) {
    throw new Error("withAppDisplayName requires a non-empty displayName");
  }

  config = withInfoPlist(config, (mod) => {
    mod.modResults.CFBundleDisplayName = displayName;
    return mod;
  });

  return config;
};

const { AndroidConfig, withStringsXml } = require("expo/config-plugins");

module.exports = (config, options = {}) => {
  const displayName = typeof options === "string" ? options : options.displayName;
  if (!displayName) {
    throw new Error("withAppDisplayName requires a non-empty displayName");
  }

  config = withStringsXml(config, (mod) => {
    mod.modResults = AndroidConfig.Strings.setStringItem(
      [{ $: { name: "app_name", translatable: "false" }, _: displayName }],
      mod.modResults,
    );
    return mod;
  });

  return config;
};

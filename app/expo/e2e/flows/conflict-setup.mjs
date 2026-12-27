import preferences from "./ios-transfer-set-prefs.mjs";

export const title = "Enable automatic clipboard sync and isolated Relay";

export default async function run(ctx) {
  const { app, screen, expect, secrets, platform, id, text, tapSwitch } = ctx;
  await expect(id("setup-start-clean")).toBeVisible({ timeout: 60000 });
  await id("setup-start-clean").tap();
  await expect(id("onboarding-telemetry-decline")).toBeVisible({ timeout: 20000 });
  await id("onboarding-telemetry-decline").tap();
  if (platform === "ios") {
    const allow = text(/^(Allow Paste|允许粘贴)$/);
    await expect(allow.or(id("home-add-menu")).first()).toBeVisible({ timeout: 60000 });
    if (await allow.isVisible()) await allow.tap();
    await expect(id("home-add-menu")).toBeVisible({ timeout: 60000 });
    await preferences(ctx, true, true);
    if (ctx.param("DIRECT_ONLY") === "1") {
      await text(/^(Devices|设备)$/).tap();
      await expect(id("devices-join")).toBeVisible({ timeout: 15000 });
      return;
    }
    await text(/^(Settings|设置)$/).tap();
  }
  if (platform === "android") {
    await expect(id("main-tab-Preferences")).toBeVisible({ timeout: 60000 });
    await id("main-tab-Preferences").tap();
    if (await id("auto-apply").isVisible() && await id("auto-apply").isChecked() === false) {
      await tapSwitch(id("auto-apply"));
    }
    if (await id("auto-push").isVisible() && await id("auto-push").isChecked() === false) {
      await tapSwitch(id("auto-push"));
    }
    await expect(id("auto-apply")).toBeVisible();
    await expect(id("auto-apply")).toBeChecked();
    await expect(id("auto-push")).toBeVisible();
    await expect(id("auto-push")).toBeChecked();
  }
  // SwiftUI also exposes an SF Symbol named "network". Match the settings
  // row by its localized title, then use the row button for the Relay URL.
  const network = platform === "ios" ? text(/^(Advanced network|高级网络)$/) : id("network");
  const relayURL = platform === "ios" ? id("relay-url").first() : id("relay-url");
  await screen.scrollUntilVisible(network, { direction: "down" });
  if (platform === "ios") await ctx.settle(2500);
  await network.tap();
  if (platform === "ios") await expect(id("network-runtime").first()).toBeVisible({ timeout: 15000 });
  await screen.scrollUntilVisible(relayURL, { direction: "down" });
  await relayURL.tap();
  await id("relay-url-input").tap();
  await id("relay-url-input").clear();
  await id("relay-url-input").fill(secrets.get("RELAY_URL"));
  await id("setting-save").tap();
  await expect(id("relay-enabled")).toBeVisible();
  if (!(await id("relay-enabled").isChecked())) await tapSwitch(id("relay-enabled"));
  await expect(id("relay-enabled")).toBeChecked();
  await app.screenshot("conflict-relay-settings");
  if (platform === "ios") {
    await id("BackButton").tap();
    await expect(text(/^Devices$|^设备$/)).toBeVisible({ timeout: 15000 });
    await text(/^Devices$|^设备$/).tap();
    await expect(id("devices-join")).toBeVisible({ timeout: 15000 });
  }
  if (platform === "android") {
    await id("settings-back").tap();
    await expect(id("main-tab-Devices")).toBeVisible({ timeout: 15000 });
  }
}

export const title = "Enable automatic clipboard sync and isolated Relay";

export default async function run(ctx) {
  const { app, screen, expect, secrets, platform, id, text, tapSwitch } = ctx;
  await expect(id("setup-start-clean")).toBeVisible({ timeout: 60000 });
  await id("setup-start-clean").tap();
  await expect(id("onboarding-telemetry-decline")).toBeVisible({ timeout: 20000 });
  await id("onboarding-telemetry-decline").tap();
  if (await text(/Allow Paste|允许粘贴/).isVisible()) await text(/Allow Paste|允许粘贴/).tap();
  if (platform === "ios") {
    await expect(text(/Settings|设置/)).toBeVisible({ timeout: 60000 });
    await text(/Settings|设置/).tap();
    if (await id("settings-auto-apply").isVisible() && await id("settings-auto-apply").isChecked() === false) {
      await tapSwitch(id("settings-auto-apply"));
    }
    if (await id("settings-auto-push").isVisible() && await id("settings-auto-push").isChecked() === false) {
      await tapSwitch(id("settings-auto-push"));
    }
    await expect(id("settings-auto-apply")).toBeVisible();
    await expect(id("settings-auto-apply")).toBeChecked();
    await expect(id("settings-auto-push")).toBeVisible();
    await expect(id("settings-auto-push")).toBeChecked();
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
  await screen.scrollUntilVisible(id("network"), { direction: "down" });
  await id("network").tap();
  await screen.scrollUntilVisible(id("relay-url"), { direction: "down" });
  await id("relay-url").tap();
  await id("relay-url-input").tap();
  await id("relay-url-input").clear();
  await id("relay-url-input").fill(secrets.get("RELAY_URL"));
  await id("setting-save").tap();
  if (await id("relay-enabled").isVisible() && await id("relay-enabled").isChecked() === false) {
    await tapSwitch(id("relay-enabled"));
  }
  await expect(id("relay-enabled")).toBeVisible();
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

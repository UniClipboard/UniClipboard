export const title = "Live Engine devices and diagnostics";

export default async function run(ctx) {
  const { app, device, screen, expect, platform, id, text, tapSwitch, settle } = ctx;
  if (platform === "ios") {
    await device.closeApp();
    await app.restart();
  }
  await expect(id("setup-start-clean")).toBeHidden();
  if (platform === "ios") {
    await text(/Devices|设备/).tap();
  }
  if (platform === "android") {
    await id("main-tab-Devices").tap();
  }
  await expect(id("devices-local-identity").first()).toBeVisible();
  await expect(id("devices-join")).toBeVisible();
  await app.screenshot("live-devices");
  await id("devices-join").tap();
  const input = id("devices-join-input");
  await expect(input).toBeVisible();
  await input.tap();
  await input.fill("1");
  await expect(id("devices-approve-confirm")).toBeHidden();
  await id(platform === "ios" ? "devices-pairing-close" : "pairing-flow-close").tap();
  await expect(input).toBeHidden();
  await expect(id("devices-join")).toBeVisible();
  await expect(id(/^device-.+/).first()).toBeHidden();
  await app.screenshot("live-pair-cancelled");
  const settings = platform === "ios" ? text(/^(Settings|设置)$/) : id("main-tab-Preferences");
  const autoApply = id(platform === "ios" ? "settings-auto-apply" : "auto-apply");
  await settings.tap();
  await expect(autoApply).toBeVisible();
  const original = await autoApply.isChecked();
  const check = enabled => enabled ? expect(autoApply).toBeChecked() : expect(autoApply).not.toBeChecked();
  await tapSwitch(autoApply);
  await check(!original);
  await app.restart();
  await expect(settings).toBeVisible({ timeout: 30000 });
  await settings.tap();
  await expect(autoApply).toBeVisible();
  await check(!original);
  await app.screenshot("live-auto-apply-restart");
  await tapSwitch(autoApply);
  await check(original);
  await screen.scrollUntilVisible(id(platform === "android" ? "about" : "diagnostics"), { direction: "down" });
  await id("diagnostics").tap();
  await expect(id("diagnostics-telemetry")).toBeVisible({ timeout: 20000 });
  await expect(id("diagnostics-telemetry")).not.toBeChecked();
  await tapSwitch(id("diagnostics-telemetry"));
  await expect(id("diagnostics-telemetry")).toBeChecked();
  await tapSwitch(id("diagnostics-telemetry"));
  await expect(id("diagnostics-telemetry")).not.toBeChecked();
  await expect(id("diagnostics-export")).toBeVisible();
  await app.screenshot("live-diagnostics");
  if (platform === "ios") {
    await id("diagnostics-export").tap();
    await expect(text(/^Unic$/)).toBeVisible({ timeout: 30000 });
    await settle(3000);
    await screen.tapAt({ x: "39%", y: "75%" });
    await expect(id("send-close")).toBeVisible({ timeout: 20000 });
    await expect(text(/^unic-diagnostics-.*\.zip$/)).toBeVisible();
    await app.screenshot("live-diagnostics-send-to");
    await id("send-close").tap();
    await expect(id("send-close")).toBeHidden();
  }
}

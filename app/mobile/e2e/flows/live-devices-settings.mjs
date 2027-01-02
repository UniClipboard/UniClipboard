export const title = "Live Engine devices and diagnostics";

export default async function run(ctx) {
  const { app, device, screen, expect, platform, id, text, tapSwitch, retry } = ctx;
  if (platform === "ios") {
    await device.closeApp();
    await app.restart();
    await expect(text(/^(Devices|设备)$/)).toBeVisible({ timeout: 30000 });
  }
  await expect(id("setup-start-clean")).toBeHidden();
  if (platform === "ios") {
    await text(/^(Devices|设备)$/).tap();
  }
  if (platform === "android") {
    await id("main-tab-Devices").tap();
  }
  await expect(id("devices-local-identity").first()).toBeVisible();
  await expect(id("devices-join")).toBeVisible();
  await app.screenshot("live-devices");
  await id("devices-join").tap();
  await expect(id("devices-other-enter")).toBeVisible({ timeout: 15000 });
  await id("devices-other-enter").tap();
  const input = id("devices-join-input");
  await expect(input).toBeVisible();
  if (platform === "android") {
    // The entry sheet assigns focus after mounting. Its keyboard can
    // still move the field after it first becomes visible.
    await expect(input).toBeFocused();
    await ctx.settle(2000);
  }
  await input.tap();
  await input.fill("1");
  if (platform === "android") await expect(input).toHaveValue("1");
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
  await retry(1, async () => {
    if (await autoApply.isChecked() === !original) await tapSwitch(autoApply);
    await check(original);
  });
  await screen.scrollUntilVisible(id(platform === "android" ? "about" : "diagnostics"), { direction: "down" });
  await id("diagnostics").tap();
  await expect(id("diagnostics-telemetry")).toBeVisible({ timeout: 20000 });
  await expect(id("diagnostics-telemetry")).not.toBeChecked();
  await tapSwitch(id("diagnostics-telemetry"));
  await expect(id("diagnostics-telemetry")).toBeChecked();
  await tapSwitch(id("diagnostics-telemetry"));
  await expect(id("diagnostics-telemetry")).not.toBeChecked();
  if (platform === "ios") {
    const report = id("diagnostics-report");
    await screen.scrollUntilVisible(report, { direction: "down" });
    // SwiftUI exposes the toolbar identifier on multiple accessibility nodes.
    const cancel = screen.getByRole("button", { name: /^(Cancel|取消)$/ });
    const openPreview = async () => {
      await report.tap();
      await expect(id("support-report-summary")).toBeVisible({ timeout: 20000 });
      await expect(id("support-report-upload")).toBeVisible();
      await expect(cancel).toBeVisible();
      await expect(id("support-report-id")).toBeHidden();
    };
    await openPreview();
    await app.screenshot("live-support-report-preview");
    await cancel.tap();
    await expect(id("support-report-close")).toBeHidden();
    await expect(report).toBeVisible();
    await openPreview();
    await cancel.tap();
    await expect(id("support-report-close")).toBeHidden();
    await screen.scrollUntilVisible(id("diagnostics-export"), { direction: "down" });
  }
  await expect(id("diagnostics-export")).toBeVisible();
  await app.screenshot("live-diagnostics");
  if (platform === "ios") {
    await id("diagnostics-export").tap();
    await chooseUnic(ctx);
    await expect(id("send-close")).toBeVisible({ timeout: 20000 });
    await app.screenshot("live-diagnostics-send-to");
    await id("send-close").tap();
    await expect(id("send-close")).toBeHidden();
  }
}

export async function chooseUnic({ app, screen, expect, id, settle }, screenshot) {
  const shareToUnic = screen.getByRole("listitem", { name: /^Unic$/ });
  await expect(shareToUnic).toBeVisible({ timeout: 30000 });
  await settle(2000);
  if (screenshot) await app.screenshot(screenshot);
  const sheet = await id("ShareSheet.RemoteContainerView").boundingBox();
  const activity = id("UIActivityContentView");
  // Mixed-provider sheets can omit the intermediate content view. Their
  // accessibility frames already start at the remote container's origin.
  const content = await activity.isVisible() ? await activity.boundingBox() : { x: 0, y: 0 };
  const cell = await shareToUnic.boundingBox();
  if (!sheet || !content || !cell) throw new Error("Could not locate the iOS share target");
  // UIKit can report the remote share cells relative to their content view.
  // Use the host container to place the selected icon on the device screen.
  await screen.tapAt({
    x: sheet.x + cell.x - content.x + cell.width / 2,
    y: sheet.y + cell.y - content.y + cell.height / 3,
  });
}

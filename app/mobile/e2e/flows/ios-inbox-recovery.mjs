import { tapIOSEdge, withIOSInboxFault } from "../../../../e2e/mobile/device.mjs";
import clipboard from "./ios-clipboard-fixture.mjs";

export const only = "ios";
export const title = "Native iOS incoming share recovery and manual clipboard probe";
export const recordVideo = true;

// Run after the settings flow on the same clean gestures installation.
export default async function run(ctx) {
  const { app, device, bundleId, expect, id, text, settle } = ctx;
  const close = id("send-close");
  const prompt = id("home-read-detected-clipboard");
  await app.restart();
  await expect(id("main-tab-Preferences")).toBeVisible({ timeout: 20000 });
  await id("main-tab-Preferences").tap();
  await expect(id("settings-auto-push")).not.toBeChecked();
  await ctx.tapSwitch(id("settings-auto-push"));
  await expect(id("settings-auto-push")).toBeChecked();
  await clipboard(ctx, "clipboard-fixture-permission");
  await withIOSInboxFault(device.unstable_raw.deviceId, async fixture => {
    await app.restart();
    await expect(close).toBeVisible({ timeout: 20000 });
    await expect(id("transfer-dock")).toBeHidden();
    await app.screenshot("saved-before-cleanup");
    await close.tap();
    await expect(prompt).toBeVisible({ timeout: 10000 });
    await expect(close).toBeHidden();
    await expect(text(/^Recovery first$/)).toBeVisible();
    await expect(text(/Unic Mobile Permission E2E/)).toBeHidden();
    await expect(text(/^(Allow Paste|允许粘贴)$/)).toBeHidden();
    await app.screenshot("manual-after-fault");
    fixture.repair();
    await device.home();
    await device.openApp(bundleId);
    await expect(close).toBeVisible({ timeout: 20000 });
    // On resume the accessibility tree exposes Close during presentation.
    await settle(1200);
    await app.screenshot("repaired-share");
    await close.tap();
    await expect(close).toBeHidden();
    await expect(prompt).toBeVisible({ timeout: 10000 });
    await expect(text(/^Recovery repaired$/)).toBeVisible();
    await settle(700);
    if (fixture.pending()) throw new Error("Inbox cleanup did not recover");
    await expect(close).toBeHidden();
    await tapIOSEdge(ctx, "home-dismiss-detected-clipboard");
    await expect(prompt).toBeHidden();
    await expect(text(/^(Allow Paste|允许粘贴)$/)).toBeHidden();
    await expect(text(/Unic Mobile Permission E2E/)).toBeHidden();
    await id("history-search-open").tap();
    await id("history-search-input").fill("Recovery");
    await expect(id("history-search-result-count")).toHaveText(/^2\s/);
    await app.screenshot("two-distinct-shares");
  });
}

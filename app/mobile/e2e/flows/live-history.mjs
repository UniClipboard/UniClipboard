import { waitForSearchInput } from "./shell.mjs";
import clipboard from "./ios-clipboard-fixture.mjs";
import allowPaste, { openClipboardSettings } from "./live-paste-access.mjs";
export const title = "Live Engine history intake and search";

export default async function run(ctx) {
  const { app, device, screen, expect, platform, bundleId, id, text, tapSwitch } = ctx;
  if (platform === "ios") {
    await allowPaste(ctx);
    await clipboard(ctx, "clipboard-fixture-confirmed");
    await device.openApp(bundleId);
    await expect(id("home-read-detected-clipboard")).toBeVisible({ timeout: 25000 });
    await expect(text(/.*Unic Mobile Confirmed E2E.*/)).toBeHidden();
    await id("home-read-detected-clipboard").tap();
    await expect(text(/^(Allow Paste|允许粘贴)$|.*Unic Mobile Confirmed E2E.*/)).toBeVisible({ timeout: 25000 });
    if (await text(/^(Allow Paste|允许粘贴)$/).isVisible()) await text(/^(Allow Paste|允许粘贴)$/).tap();
    await expect(text(/.*Unic Mobile Confirmed E2E.*/)).toBeVisible({ timeout: 25000 });
    await app.screenshot("live-history-clipboard-confirmed");
    await text(/Settings|设置/).tap();
    await tapSwitch(id("settings-auto-push"));
    await expect(id("settings-auto-push")).toBeVisible();
    await expect(id("settings-auto-push")).toBeChecked();
    await text(/^(Clipboard|剪贴板)$/).tap();
    await clipboard(ctx, "clipboard-fixture-automatic");
    await device.openApp(bundleId);
    await expect(text(/^(Allow Paste|允许粘贴)$|.*Unic Mobile E2E.*/)).toBeVisible({ timeout: 25000 });
    if (await text(/^(Allow Paste|允许粘贴)$/).isVisible()) await text(/^(Allow Paste|允许粘贴)$/).tap();
    await expect(text(/.*Unic Mobile E2E.*/)).toBeVisible({ timeout: 25000 });
    await expect(id("home-read-detected-clipboard")).toBeHidden();
    await app.screenshot("live-history-clipboard-automatic");
    await openClipboardSettings(ctx);
    await screen.scrollUntilVisible(text(/^(Read clipboard|读取剪贴板)$/), { direction: "down" });
    await expect(text(/^(Permission required|需要权限)$/)).toBeHidden();
    await app.screenshot("live-history-clipboard-access");
    await app.restart();
  }
  if (platform === "android") {
    await expect(text(/^(No devices yet|暂无设备)$/)).toBeVisible({ timeout: 25000 });
    await expect(id("incoming-share-save")).toBeHidden();
    await expect(id(/^(send-all-available|send-resend-item)$/).first()).toBeHidden();
    await id("send-close").tap();
    await device.closeApp();
    await app.restart();
  }
  await expect(text(/.*Unic Mobile E2E.*/)).toBeVisible({ timeout: 25000 });
  await id("history-search-open").tap();
  const input = await waitForSearchInput(ctx);
  // iOS focuses the field while the keyboard moves it above the input view.
  if (platform === "android") await input.tap();
  await input.fill("Unic Mobile E2E");
  await expect(id(/history-card-.*/).first()).toBeVisible({ timeout: 20000 });
  await app.screenshot("live-history-search");
  await id(/history-card-.*/).first().tap();
  await id("detail-quick-sendTo").tap();
  await expect(text(/^(No devices yet|暂无设备)$/)).toBeVisible();
  await expect(id(/^(send-all-available|send-resend-item)$/).first()).toBeHidden();
  await app.screenshot("live-history-send");
  await id("send-close").tap();
  await expect(id("detail-back")).toBeVisible();
  if (platform === "android") {
    await id("detail-back").tap();
    await id("history-search-close").tap();
  }
}

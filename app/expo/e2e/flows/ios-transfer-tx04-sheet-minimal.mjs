import { beginTransfer, signal } from "./ios-transfer-set-prefs.mjs";

export const only = "ios";
export const title = "TX-04: Floating dock opens minimalist in-flight Transfer Sheet without in-grid placeholder and auto-closes";

export default async function run(ctx) {
  await beginTransfer(ctx, true, true);
  const { app, expect, id, text, screen, literal } = ctx;
  const last = id(/^history-card-[a-f0-9]+$/i).filter({ hasText: new RegExp(literal("LAST_FILLER")) });
  await expect(last).toBeVisible({ timeout: 90000 });
  signal(ctx, "grid-ready");
  const dock = id("home-transfer-dock");
  await expect(dock).toBeVisible({ timeout: 30000 });
  await expect(dock).toHaveAccessibleName(/^(Receiving|正在接收) · /);
  await expect(id("history-receiving-placeholder")).toBeHidden();
  await screen.swipe({ from: { x: "50%", y: "76%" }, to: { x: "50%", y: "29%" }, duration: 400 });
  await expect(dock).toBeVisible();
  await expect(dock).toHaveAccessibleName(/^(Receiving|正在接收) · /);
  await app.screenshot("tx04-scrolled-receive-dock");
  await dock.tap();
  await expect(id("transfer-sheet")).toBeVisible({ timeout: 10000 });
  await expect(id("transfer-sheet-title")).toBeVisible();
  const row = id(/^transfer-sheet-row-/);
  await expect(row).toHaveCount(1);
  await expect(row.filter({ hasText: /^(From |来自 )/ })).toBeVisible();
  await expect(row.getByTestId(/^transfer-sheet-cancel-/)).toBeVisible();
  await expect(id("transfer-retry")).toBeHidden();
  await expect(id("transfer-tab-all")).toBeHidden();
  await expect(id("transfer-tab-send")).toBeHidden();
  await expect(id("transfer-tab-recv")).toBeHidden();
  await expect(id("transfer-sheet-auto-apply")).toBeHidden();
  await expect(id("transfer-sheet-recent")).toBeHidden();
  await expect(id("transfer-continue-background")).toBeHidden();
  await expect(text(/^(后台继续|后台接收|Continue in background|接收偏好|最近完成)$/)).toBeHidden();
  await app.screenshot("tx04-minimal-transfer-sheet");
  await expect(id("transfer-sheet")).toBeHidden({ timeout: 90000 });
  await expect(dock).toBeHidden();
  const file = id(/^history-card-[a-f0-9]+$/i).filter({ hasText: new RegExp(literal("FILE_STEM")) });
  if (!await file.isVisible()) {
    await screen.swipe({ from: { x: "50%", y: "25%" }, to: { x: "50%", y: "82%" }, duration: 180 });
  }
  await expect(file).toBeVisible({ timeout: 15000 });
  await app.screenshot("tx04-sheet-auto-closed");
}

export const only = "android";
export const title = "Android Send To from incoming share sheet";

// Both platforms use the same single-tap Send sheet. Never retry the tap.
export async function sendToDesktop(ctx, screenshot) {
  const { app, expect, id, param } = ctx;
  const tile = id(`send-device-tile-${param("TARGET_DEVICE_ID")}`);
  await expect(tile).toBeVisible({ timeout: 25000 });
  await expect(tile).toHaveAccessibleName(/, (Connected|已连接)$/, { timeout: 30000 });
  // SwiftUI exposes the tile while the sheet is still sliding into place.
  if (ctx.platform === "ios") await ctx.settle(3000);
  await tile.tap();
  await expect(tile).toHaveAccessibleName(/, (Sent|已发送)$/, { timeout: 75000 });
  await app.screenshot(screenshot);
  await id("send-close").tap();
  await expect(id("send-close")).toBeHidden();
}

export default async function run(ctx) {
  await sendToDesktop(ctx, ctx.param("SCREENSHOT_NAME"));
}

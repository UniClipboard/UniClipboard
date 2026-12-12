import { beginTransfer, checkpoint } from "./ios-transfer-set-prefs.mjs";

export const only = "ios";
export const title = "TX-05: Auto-send ON delivers captured text without Quick Send";

export default async function run(ctx) {
  await beginTransfer(ctx, true, true);
  const { app, expect, id, text, literal } = ctx;
  const read = id("home-read-detected-clipboard-cta");
  const allow = text(/^(Allow Paste|允许粘贴)$/);
  const item = id(/^history-card-[a-f0-9]+$/i).filter({ hasText: new RegExp(literal("LOCAL_TEXT")) });
  await expect(read.or(allow).or(item).first()).toBeVisible({ timeout: 25000 });
  if (await allow.isVisible()) {
    await allow.tap();
    await expect(read.or(item).first()).toBeVisible({ timeout: 25000 });
  }
  const prompted = await read.isVisible();
  if (prompted) {
    await expect(read).toHaveAccessibleName(/^(读取并发送|Read & Send)$/);
    await app.screenshot("tx05-auto-send-on-prompt");
    await read.tap();
    await expect(allow.or(item).first()).toBeVisible({ timeout: 25000 });
    if (await allow.isVisible()) await allow.tap();
    // Only the explicit read action calls notifyLocalRead in HomeView.
    await expect(id("home-transfer-feedback-pill")).toBeVisible();
    await expect(text(/^(Read & auto-sent|已读取并自动发送)$/)).toBeVisible();
    await app.screenshot("tx05-auto-send-on-sent-pill");
  }
  await expect(item).toBeVisible({ timeout: 25000 });
  await expect(id("home-transfer-feedback-send")).toBeHidden();
  if (!prompted) await app.screenshot("tx05-auto-captured");
  await expect(id("home-transfer-feedback-pill")).toBeHidden({ timeout: 8000 });
  await checkpoint(ctx, "sent", "verified", 45000);
}

import { beginTransfer } from "./ios-transfer-set-prefs.mjs";

export const only = "ios";
export const title = "TX-01: Auto-copy ON receives text with pure-info pill and no Copy button";

export default async function run(ctx) {
  await beginTransfer(ctx, true, true);
  const { app, expect, id, text, literal } = ctx;
  await expect(text(new RegExp(".*" + literal("RECEIVED_TEXT") + ".*"))).toBeVisible({ timeout: 30000 });
  await expect(id("home-transfer-feedback-pill")).toBeVisible({ timeout: 10000 });
  await expect(text(new RegExp(".*(已收到并自动复制|Auto-copied|Received & copied).*" + literal("DEVICE_NAME") + ".*|.*" + literal("DEVICE_NAME") + ".*(已收到并自动复制|Auto-copied).*"))).toBeVisible();
  await expect(id("home-transfer-feedback-copy")).toBeHidden();
  await expect(id("history-card-copy-cta")).toBeHidden();
  await app.screenshot("tx01-auto-copy-on-pill");
  await expect(id("home-transfer-feedback-pill")).toBeHidden({ timeout: 8000 });
  await app.screenshot("tx01-auto-copy-on-dismissed");
}

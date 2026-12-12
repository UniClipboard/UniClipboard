import { beginTransfer, checkpoint } from "./ios-transfer-set-prefs.mjs";

export const only = "ios";
export const title = "TX-06: Auto-send OFF reads locally and offers optional quick Send CTA";

export default async function run(ctx) {
  await beginTransfer(ctx, true, false);
  const { app, expect, id, text, literal } = ctx;
  await expect(id("home-read-detected-clipboard")).toBeVisible({ timeout: 25000 });
  await expect(text(/^(读取|Read)$/)).toBeVisible();
  await expect(text(/^(读取并发送|Read & Send)$/)).toBeHidden();
  await app.screenshot("tx06-auto-send-off-prompt");
  await id("home-read-detected-clipboard-cta").tap();
  const allow = text(/^(Allow Paste|允许粘贴)$/);
  const item = id(/^history-card-[a-f0-9]+$/i).filter({ hasText: new RegExp(literal("LOCAL_TEXT")) });
  await expect(allow.or(item).first()).toBeVisible({ timeout: 25000 });
  if (await allow.isVisible()) await allow.tap();
  await expect(item).toBeVisible({ timeout: 25000 });
  await expect(id("home-transfer-feedback-send")).toBeVisible({ timeout: 10000 });
  await app.screenshot("tx06-auto-send-off-saved-local");
  await checkpoint(ctx, "before-send", "open-send");
  await id("home-transfer-feedback-send").tap();
  // Quick Send opens the picker. The tile tap dispatches the actual send.
  const peer = id(/^send-device-tile-/);
  await expect(peer).toHaveCount(1);
  await expect(peer).toHaveAccessibleName(/, (Connected|已连接)$/, { timeout: 30000 });
  await checkpoint(ctx, "before-target", "send");
  await peer.tap();
  await expect(peer).toHaveAccessibleName(/, (Sent|已发送)$/, { timeout: 30000 });
  await app.screenshot("tx06-auto-send-off-manual-sent");
  await id("send-close").tap();
  await expect(id("send-close")).toBeHidden();
  await expect(id("home-transfer-feedback-send")).toBeHidden();
  await checkpoint(ctx, "sent", "verified", 45000);
}

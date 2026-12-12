import { beginTransfer, checkpoint } from "./ios-transfer-set-prefs.mjs";

export const only = "ios";
export const title = "TX-02: Auto-copy OFF receives text with Copy button and applies on tap";

export default async function run(ctx) {
  await beginTransfer(ctx, false, false);
  const { app, expect, id, text, literal } = ctx;
  await expect(text(new RegExp(".*" + literal("RECEIVED_TEXT") + ".*"))).toBeVisible({ timeout: 30000 });
  // Dismiss the local sentinel prompt without reading it. It hides the feedback pill.
  const dismiss = id("home-dismiss-detected-clipboard");
  const copy = id("home-transfer-feedback-copy");
  await expect(dismiss.or(copy).first()).toBeVisible();
  if (await dismiss.isVisible()) await dismiss.tap();
  await expect(copy).toBeVisible();
  await expect(id("history-card-copy-cta")).toBeVisible();
  await expect(id("history-card-auto-copied")).toBeHidden();
  await app.screenshot("tx02-auto-copy-off-before-copy");
  await checkpoint(ctx, "before-copy", "copy");
  await copy.tap();
  await expect(text(/^(Copied to clipboard|已复制到系统剪贴板)$/)).toBeVisible();
  await expect(copy).toBeHidden({ timeout: 8000 });
  await expect(id("history-card-copy-cta")).toBeHidden();
  await app.screenshot("tx02-auto-copy-off-after-copy");
  await expect(id("home-transfer-feedback-pill")).toBeHidden({ timeout: 8000 });
}

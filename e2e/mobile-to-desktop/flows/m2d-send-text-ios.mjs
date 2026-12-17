import { sendFromDetail } from "./m2d-send-png-ios.mjs";

export const only = "ios";
export const title = "iOS Send To text from clipboard";

export async function sendClipboard(ctx, card, screenshot) {
  const { device, expect, bundleId, id, text } = ctx;
  await device.openApp(bundleId);
  await id("home-add-menu").tap();
  await text(/Upload clipboard|上传剪贴板/).tap();
  const allow = text(/^(Allow Paste|允许粘贴)$/);
  await expect(allow.or(card).first()).toBeVisible({ timeout: 25000 });
  if (await allow.isVisible()) await allow.tap();
  await expect(card).toBeVisible({ timeout: 25000 });
  await card.tap();
  await sendFromDetail(ctx, screenshot);
}

export default async function run(ctx) {
  const { id, literal } = ctx;
  const card = id(/^history-card-[a-f0-9]+$/i).filter({ hasText: new RegExp(literal("TEXT_TOKEN")) });
  await sendClipboard(ctx, card, "ios-send-text");
}

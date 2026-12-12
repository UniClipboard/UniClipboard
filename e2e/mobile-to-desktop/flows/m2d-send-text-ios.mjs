import { sendFromDetail } from "./m2d-send-png-ios.mjs";

export const only = "ios";
export const title = "iOS Send To text from clipboard";

export default async function run(ctx) {
  const { device, expect, bundleId, id, text, literal } = ctx;
  await device.openApp(bundleId);
  await id("home-add-menu").tap();
  await text(/Upload clipboard|上传剪贴板/).tap();
  const allow = text(/Allow Paste|允许粘贴/);
  const card = id(/^history-card-[a-f0-9]+$/i).filter({ hasText: new RegExp(literal("TEXT_TOKEN")) });
  await expect(allow.or(card).first()).toBeVisible({ timeout: 25000 });
  if (await allow.isVisible()) await allow.tap();
  await expect(card).toBeVisible({ timeout: 25000 });
  await card.tap();
  await sendFromDetail(ctx, "ios-send-text");
}

import { sendToDesktop } from "./m2d-send-android.mjs";

export const only = "ios";
export const title = "iOS Send To top history PNG item";

export async function sendFromDetail(ctx, screenshot) {
  const { expect, id } = ctx;
  await expect(id("detail-quick-sendTo")).toBeVisible({ timeout: 15000 });
  await id("detail-quick-sendTo").tap();
  await sendToDesktop(ctx, screenshot);
  await id("detail-back").tap();
  await expect(id("home-add-menu")).toBeVisible();
}

export default async function run(ctx) {
  const { device, expect, bundleId, id } = ctx;
  await device.openApp(bundleId);
  const card = id(/^history-card-[a-f0-9]+$/i).first();
  await expect(card).toBeVisible({ timeout: 20000 });
  await card.tap();
  await sendFromDetail(ctx, "ios-send-png");
}

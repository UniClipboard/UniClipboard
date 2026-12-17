import { sendToDesktop } from "./m2d-send-android.mjs";

export const only = "ios";
export const title = "Read the detected iOS clipboard image and send it to Desktop";

export default async function run(ctx) {
  const { device, bundleId, text, expect, id } = ctx;
  await device.openApp(bundleId);
  const allow = text(/^(Allow Paste|允许粘贴)$/);
  if (await allow.isVisible()) await allow.tap();
  const read = id("home-read-detected-clipboard");
  await expect(read).toBeVisible({ timeout: 15000 });
  await read.tap();
  if (await allow.isVisible()) await allow.tap();
  // Send the just-read image, even when earlier matrix cases are in history.
  const send = id("home-transfer-feedback-send");
  await expect(send).toBeVisible({ timeout: 10000 });
  await send.tap();
  await sendToDesktop(ctx, "ios-send-image");
}

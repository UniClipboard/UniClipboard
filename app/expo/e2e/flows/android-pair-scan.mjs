import { setTimeout as delay } from "node:timers/promises";
import { androidEngineRuntime } from "../../../../e2e/mobile/device.mjs";

export const only = "android";
export const title = "Android pairing scanner keeps the Engine active until Home";
export const recordVideo = true;

export default async function run({ app, device, expect, id, text }) {
  const runtime = () => androidEngineRuntime(device.unstable_raw.deviceId);
  const scan = id("devices-scan");
  const hint = text(/^(Place the QR code inside the frame|将二维码放入框内)$/);
  await id("main-tab-Devices").tap();
  await expect(scan).toBeVisible();
  if (runtime() !== "active") throw new Error("Engine inactive before scanning");
  await scan.tap();
  await expect(hint).toBeVisible();
  const end = Date.now() + 2000;
  do {
    if (runtime() !== "active") throw new Error("Scanner suspended the Engine");
    await delay(200);
  } while (Date.now() < end);
  await expect(hint).toBeVisible();
  await app.screenshot("android-scan-active");
  await text(/^(Cancel|取消)$/).tap();
  await expect(scan).toBeVisible();
  if (runtime() !== "active") throw new Error("Engine inactive after cancellation");
  await app.screenshot("android-scan-cancelled");

  await scan.tap();
  await expect(hint).toBeVisible();
  await device.home();
  const deadline = Date.now() + 10000;
  while (runtime() !== "suspended") {
    if (Date.now() >= deadline) throw new Error("Engine still active after Home");
    await delay(200);
  }
}

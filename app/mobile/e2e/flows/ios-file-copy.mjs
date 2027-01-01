import { setTimeout as delay } from "node:timers/promises";
import { readFileSync } from "node:fs";
import { stageIOSShare } from "../../../../e2e/mobile/device.mjs";
import setup from "./live-setup.mjs";

export const only = "ios";
export const title = "Copy a JPEG file to the iPhone pasteboard without reimport";

// Use a fresh development installation and a synthetic JPEG.
export default async function run(ctx) {
  const { app, id, expect, device, param, settle } = ctx;
  const simulator = device.unstable_raw.deviceId;
  await setup(ctx);
  await device.home();
  stageIOSShare(simulator, { kind: "file", name: "picture.bin", mime: "application/octet-stream" },
    readFileSync(param("IOS_HISTORY_JPEG")));
  await device.openApp(ctx.bundleId);
  await expect(id("send-close")).toBeVisible({ timeout: 20000 });
  await settle(900);
  await id("send-close").tap();
  await expect(id("send-close")).toBeHidden();
  const cards = id(/^history-card-/);
  await expect(cards.first()).toBeVisible();
  // The sheet leaves the accessibility tree before its dismissal animation ends.
  await delay(900);
  await app.screenshot("file-card");
  await cards.first().tap();
  await delay(900);
  await app.screenshot("after-open");
  await expect(id("detail-image")).toBeVisible();
  await expect(id("detail-quick-saveFile")).toBeVisible();
  await expect(id("detail-copy")).toBeEnabled();
  await app.screenshot("image-file");
  await id("detail-copy").tap();
  // The host confirms the PNG bytes and native generation before acknowledging Copy.
  await expect(id("detail-copy")).toHaveText(/^(Copied|已复制)$/);
  await app.screenshot("image-copied");
  await id("detail-back").tap();
  await device.home();
  await device.openApp(ctx.bundleId);
  await expect(cards.first()).toBeVisible();
  await delay(2000);
  await expect(cards.nth(1)).toBeHidden();
  await app.screenshot("after-resume");
  await cards.first().longPress();
  await expect(id("history-action-copy")).toBeEnabled();
  await app.screenshot("resumed-file-copy");
}

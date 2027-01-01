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
  const cards = id(/^history-card-/);
  const openFile = async (name, bytes) => {
    await device.home();
    stageIOSShare(simulator, { kind: "file", name, mime: "application/octet-stream" }, bytes);
    await device.openApp(ctx.bundleId);
    await expect(id("send-close")).toBeVisible({ timeout: 20000 });
    await settle(900);
    await id("send-close").tap();
    await expect(id("send-close")).toBeHidden();
    await expect(cards.first()).toBeVisible();
    // The sheet leaves the accessibility tree before its dismissal animation ends.
    await delay(900);
    // Grid previews hide the filename. Verify it in the menu before opening details.
    await cards.first().longPress();
    await expect(id("history-preview-text")).toHaveText(name);
    await id("history-action-detail").tap();
    await delay(900);
    await expect(id("detail-image")).toBeVisible();
  };
  await openFile("picture.bin", readFileSync(param("IOS_HISTORY_JPEG")));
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
  await id("history-context-close").tap();
  await expect(id("history-context-close")).toBeHidden();

  // Single-row grayscale PNGs immediately below and above the conversion cutoff.
  for (const [width, png] of [
    [8192, "iVBORw0KGgoAAAANSUhEUgAAIAAAAAABCAAAAABTIH+8AAAAH0lEQVR4nO3BAQ0AAADCoPdPbQ43oAAAAAAAAACAewMgAQABPhr3KAAAAABJRU5ErkJggg=="],
    [8193, "iVBORw0KGgoAAAANSUhEUgAAIAEAAAABCAAAAAC84hSCAAAAH0lEQVR4nO3BAQ0AAADCoPdPbQ43oAAAAAAAAACAfwMgAgABp80LZwAAAABJRU5ErkJggg=="],
  ]) {
    await openFile("edge-" + width + ".png", Buffer.from(png, "base64"));
    if (width === 8192) {
      await expect(id("detail-copy")).toBeEnabled();
      await id("detail-copy").tap();
      await expect(id("detail-copy")).toHaveText(/^(Copied|已复制)$/);
    } else {
      await expect(id("detail-copy")).toBeHidden();
    }
    await app.screenshot("width-" + width);
    await id("detail-back").tap();
    await expect(id("detail-back")).toBeHidden();
  }

  // Image I/O previews this 2x2 BMP. The clipboard codec cannot convert it.
  await openFile("preview-only.bmp", Buffer.from(
    "Qk1GAAAAAAAAADYAAAAoAAAAAgAAAAIAAAABABgAAAAAABAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA==", "base64"));
  await expect(id("detail-copy")).toBeHidden();
  await expect(id("detail-quick-saveFile")).toBeVisible();
  await app.screenshot("preview-only-bmp");
  await id("detail-back").tap();
  await expect(id("detail-back")).toBeHidden();

  // Two uncompressed 2x2 grayscale TIFFs with different bits per sample.
  for (const [depth, tiff] of [
    [8, "SUkqAAgAAAAKAAABBAABAAAAAgAAAAEBBAABAAAAAgAAAAIBAwABAAAACAAAAAMBAwABAAAAAQAAAAYBAwABAAAAAQAAABEBBAABAAAAhgAAABUBAwABAAAAAQAAABYBBAABAAAAAgAAABcBBAABAAAABAAAABwBAwABAAAAAQAAAAAAAAAAAAAA"],
    [16, "SUkqAAgAAAAKAAABBAABAAAAAgAAAAEBBAABAAAAAgAAAAIBAwABAAAAEAAAAAMBAwABAAAAAQAAAAYBAwABAAAAAQAAABEBBAABAAAAhgAAABUBAwABAAAAAQAAABYBBAABAAAAAgAAABcBBAABAAAACAAAABwBAwABAAAAAQAAAAAAAAAAAAAAAAAAAA=="],
  ]) {
    await openFile("gray-" + depth + ".tiff", Buffer.from(tiff, "base64"));
    if (depth === 8) {
      await expect(id("detail-copy")).toBeEnabled();
      await id("detail-copy").tap();
      await expect(id("detail-copy")).toHaveText(/^(Copied|已复制)$/);
    } else {
      await expect(id("detail-copy")).toBeHidden();
    }
    await app.screenshot("tiff-" + depth);
    await id("detail-back").tap();
    await expect(id("detail-back")).toBeHidden();
  }
}

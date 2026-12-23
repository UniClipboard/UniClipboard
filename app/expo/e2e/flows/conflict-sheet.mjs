import { sendToDesktop } from "../../../../e2e/mobile-to-desktop/flows/m2d-send-android.mjs";
import { chooseUnic } from "./live-devices-settings.mjs";
import { checkpoint, verifyHistory } from "./conflict-history.mjs";

export const title = "Keep the system share open through Relay delivery or explicit send";
export const fixture = process.env.SHARE_FIXTURE === "1";

async function verifySheet(ctx, screenshot) {
  const { app, expect, id, text, literal } = ctx;
  await expect(id("send-close")).toBeVisible({ timeout: 30000 });
  const preview = process.env.SHARE_FILES === "1" ? /preview\.png/i : new RegExp(literal("SHARED_TEXT"));
  await expect(text(preview)).toBeVisible();
  await expect(text(/Allow Paste|允许粘贴/)).toBeHidden();
  await app.screenshot(screenshot);
}

async function returnAfterCancel({ expect, id, screen, text }) {
  await expect(id("send-close")).toBeHidden();
  // Cancelling an extension can reveal the original UIKit activity sheet.
  const sheet = id("ShareSheet.RemoteContainerView");
  const source = text(/^Share fixture text$/);
  await expect(sheet.or(source).first()).toBeVisible({ timeout: 15000 });
  if (await sheet.isVisible()) {
    const bounds = await sheet.boundingBox();
    if (!bounds || bounds.y <= 0) throw new Error("Missing share sheet backdrop");
    await screen.tapAt({ x: bounds.x + bounds.width / 2, y: bounds.y / 2 });
  }
  await expect(source).toBeVisible({ timeout: 15000 });
}

async function sendFromExtension(ctx) {
  const { app, expect, id, param, text } = ctx;
  const tile = id("send-device-tile-" + param("TARGET_DEVICE_ID"));
  const other = id("send-device-tile-" + param("CONTROL_DEVICE_ID"));
  const send = id("share-send");
  await expect(tile).toBeVisible({ timeout: 30000 });
  await expect(other).toBeVisible({ timeout: 30000 });
  await expect(send).toBeDisabled();
  await tile.tap();
  await expect(send).toBeEnabled();
  await tile.tap();
  await expect(send).toBeDisabled();
  await tile.tap();
  await expect(send).toBeEnabled();
  const retry = process.env.SHARE_RETRY === "1";
  if (retry) await other.tap();
  await app.screenshot("conflict-selected");
  await checkpoint(ctx, "selected");
  await send.tap();
  if (retry) {
    await expect(text(/^(1 of 2 devices received the item|已送达 1\/2 台设备)$/)).toBeVisible({ timeout: 40000 });
    await expect(text(/^(Retry failed transfers|重试失败项)$/)).toBeVisible();
    await app.screenshot("conflict-partial");
    await checkpoint(ctx, "partial");
    await send.tap();
  }
  await expect(id("share-done")).toBeVisible({ timeout: 75000 });
  if (retry) {
    await expect(text(/^(2 of 2 devices received the item|已送达 2\/2 台设备)$/)).toBeVisible();
  } else if (process.env.SHARE_FILES === "1") {
    const count = param("ITEM_COUNT");
    await expect(text(new RegExp("^(Received " + count + " of " + count + "|已收到 " + count + "/" + count + " 项)$"))).toBeVisible();
  } else {
    await expect(text(/^(Received|设备已收到)$/)).toBeVisible();
  }
  await expect(text(/Allow Paste|允许粘贴/)).toBeHidden();
  await app.screenshot("conflict-received");
  await checkpoint(ctx, "received");
  await id("share-continue").tap();
  await expect(text(/Open Unic manually to view history|请打开 Unic 查看历史记录/)).toBeVisible();
  await text(/^(Stay here|留在此处)$/).tap();
  await id("share-done").tap();
}

async function handoff(ctx) {
  const { app, expect, id, text } = ctx;
  await text(/^Share fixture text$/).tap();
  await chooseUnic(ctx);
  await verifySheet(ctx, "handoff-draft");
  await id("share-continue").tap();
  const save = text(/^(Save and finish|保留并完成)$/);
  await expect(save).toBeVisible();
  await app.screenshot("handoff-confirm");
  await text(/^(Stay here|留在此处)$/).tap();
  await expect(id("share-send")).toBeDisabled();
  await id("share-continue").tap();
  await save.tap();
  await expect(text(/^Share fixture text$/)).toBeVisible({ timeout: 15000 });
  await app.screenshot("handoff-back-in-source");
}

async function reviewHistory(ctx, scenario) {
  const { app, expect, id, literal, text } = ctx;
  const paste = text(/^(Allow Paste|允许粘贴)$/);
  await expect(paste.or(id("send-close")).or(id("home-add-menu")).first()).toBeVisible({ timeout: 30000 });
  await expect(paste).toBeHidden();
  if (scenario === "review-cancel") {
    await verifyHistory(ctx, false);
    await expect(text(new RegExp(literal("SHARED_TEXT")))).toBeHidden();
  } else {
    if (scenario === "review-handoff") {
      await verifySheet(ctx, "handoff-host");
      await expect(id("share-continue")).toBeHidden();
      await id("send-close").tap();
    }
    await expect(text(new RegExp(literal("SHARED_TEXT")))).toBeVisible({ timeout: 30000 });
  }
  await expect(id("home-add-menu")).toBeVisible({ timeout: 30000 });
  await expect(id("send-close")).toBeHidden();
  await expect(paste).toBeHidden();
  await app.screenshot(scenario);
}

export default async function run(ctx) {
  const { app, expect, id, param, platform, text } = ctx;
  const scenario = param("CONFLICT_CASE");
  if (scenario === "handoff" && platform === "ios") return handoff(ctx);
  if (scenario.startsWith("review-") && platform === "ios") return reviewHistory(ctx, scenario);
  if (scenario === "uninitialized" && platform === "ios") {
    await text(/^Share fixture text$/).tap();
    await chooseUnic(ctx, "cold-system-share");
    await verifySheet(ctx, "cold-sheet");
    await expect(text(/Open Unic to set up this device first|请先打开 Unic 完成设置/)).toBeVisible();
    await expect(id("share-send")).toBeDisabled();
    await id("send-close").tap();
    return returnAfterCancel(ctx);
  }
  if (!["E2E-01", "E2E-02"].includes(scenario)) throw new Error("Unexpected share scenario");

  await checkpoint(ctx, "launch");
  if (platform === "ios") {
    await text(/^Share fixture text$/).tap();
    await chooseUnic(ctx, "conflict-ios-system-share");
  }
  await verifySheet(ctx, "conflict-send-sheet");
  await checkpoint(ctx, "sheet");

  if (scenario === "E2E-02") {
    if (platform !== "ios") return sendToDesktop(ctx, "conflict-sent");
    await sendFromExtension(ctx);
  } else {
    await checkpoint(ctx, "relay");
    await verifySheet(ctx, "conflict-after-relay-ack");
    await checkpoint(ctx, "after-relay");
    await id("send-close").tap();
    if (platform === "ios") await returnAfterCancel(ctx);
  }
  await expect(id("send-close")).toBeHidden();
  if (platform === "ios") {
    await expect(text(/^Share fixture text$/)).toBeVisible({ timeout: 15000 });
    await app.screenshot("conflict-back-in-source");
    await checkpoint(ctx, "returned");
    return;
  }
  await verifyHistory(ctx, false);
}

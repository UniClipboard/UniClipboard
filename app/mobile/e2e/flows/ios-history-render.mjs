import { appendFileSync, readFileSync } from "node:fs";
import { setTimeout as delay } from "node:timers/promises";
import { doubleTapIOS, observeIOSHistory, stageIOSShare } from "../../../../e2e/mobile/device.mjs";

export const only = "ios";
export const title = "iOS history response, cancellation and interactive return";
export const recordVideo = true;

// Run after gestures on the same disposable simulator. Supply only a synthetic PNG.
export default async function run(ctx) {
  const { app, id, text, expect, device, screen, param } = ctx;
  const simulator = device.unstable_raw.deviceId;
  const record = async action => {
    const events = await observeIOSHistory(simulator, action);
    appendFileSync(param("IOS_RESPONSE_LOG"), JSON.stringify(events) + "\n");
    return events;
  };
  const back = id("detail-back");
  const card = id(/^history-card-/).first();
  await app.restart();
  await expect(id("home-menu")).toBeVisible({ timeout: 20000 });
  await device.home();
  const fixture = readFileSync(param("IOS_HISTORY_PNG"));
  stageIOSShare(simulator, { kind: "file", name: "render.bin", mime: "application/octet-stream" }, fixture);
  await device.openApp(ctx.bundleId);
  await expect(id("send-close")).toBeVisible({ timeout: 20000 });
  await ctx.settle(900);
  await id("send-close").tap();
  await expect(id("send-close")).toBeHidden();
  await expect(id("home-menu")).toBeVisible();
  await id("home-menu").tap();
  await text(/^(Grid|网格)$/).tap();
  await expect(card).toBeVisible();
  await delay(600);
  for (let i = 0; i < 8; i++) {
    const events = await record(() => card.tap());
    const tap = events.find(e => e.event === "tap");
    const detail = events.find(e => e.event === "detail");
    if (!tap || !detail || detail.ms - tap.ms >= 340) throw new Error("Detail response");
    await expect(id("detail-image")).toBeVisible();
    await expect(id("detail-copy")).toBeEnabled();
    if (i === 1) {
      await id("detail-image").tap();
      const close = id("history-zoom-close");
      await expect(close).toBeVisible();
      await ctx.settle(800);
      await app.screenshot("before-zoom");
      const zoom = await observeIOSHistory(simulator, () => doubleTapIOS(device, id("history-zoom-image")));
      if (!zoom.some(e => e.event === "zoomUpgrade")) throw new Error("No higher resolution bitmap");
      await app.screenshot("after-zoom");
      // The button leaves the accessibility tree before UIKit returns input to the detail.
      const dismissal = await observeIOSHistory(simulator, () => close.tap());
      if (!dismissal.some(e => e.event === "zoomDismissed")) throw new Error("Zoom did not dismiss");
      await expect(close).toBeHidden();
      await expect(back).toBeVisible();
    }
    if (i === 0) {
      await screen.swipe({ from: { x: 8, y: 300 }, to: { x: 60, y: 300 }, duration: 450 });
      await delay(350);
      await expect(back).toBeVisible();
      await app.screenshot("interrupted");
    }
    if (i % 2) {
      await screen.swipe({ from: { x: 8, y: 300 }, to: { x: 320, y: 300 }, duration: 350 });
    } else {
      await back.tap();
    }
    await expect(back).toBeHidden();
    await expect(card).toBeVisible();
    await delay(350);
  }
  const events = await record(() => doubleTapIOS(device, card));
  if (!events.some(e => e.event === "double") ||
      events.some(e => ["open", "detail", "detailImage"].includes(e.event)) ||
      events.filter(e => e.event === "copy").length !== 1 ||
      events.filter(e => e.event === "copied").length !== 1) {
    throw new Error("Expected one local image copy without opening detail");
  }
  await app.screenshot("returned");
}

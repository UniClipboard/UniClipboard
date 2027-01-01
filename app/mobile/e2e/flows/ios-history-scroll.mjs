import { setTimeout as delay } from "node:timers/promises";
import { stageIOSShare } from "../../../../e2e/mobile/device.mjs";

export const only = "ios";
export const title = "Scroll history vertically from the row surface in all three layouts";
export const recordVideo = true;

export default async function run(ctx) {
  const { app, device, id, text, expect, screen, settle } = ctx;
  await device.home();
  const count = 22;
  for (let i = 1; i <= count; i++) {
    stageIOSShare(device.unstable_raw.deviceId, { kind: "text", text: "Scroll sample " + i });
  }
  await app.restart();
  const close = id("send-close");
  for (let i = 0; i < count; i++) {
    await expect(close).toBeVisible({ timeout: 20000 });
    await delay(550);
    await close.tap();
    await delay(450);
  }
  await expect(close).toBeHidden();

  const { width, height } = await device.viewport();
  const point = fraction => ({ x: Math.round(width * 0.35), y: Math.round(height * fraction) });
  for (const [layout, label] of [
    ["grid", /^(Grid|网格)$/],
    ["list", /^(List|列表)$/],
    ["compact", /^(Compact list|紧凑列表)$/],
  ]) {
    await id("home-menu").tap();
    await text(label).tap();
    const rows = id(layout === "grid" ? /^history-card-/ : /^history-row-/);
    const newest = rows.filter({ hasText: /Scroll sample 22/ });
    await expect(newest).toBeVisible();
    await settle(600);
    await app.screenshot(layout + "-top");
    for (const up of [true, false]) {
      await screen.swipe({ from: point(up ? 0.7 : 0.3), to: point(up ? 0.3 : 0.7), duration: 500 });
      await delay(900);
      await app.screenshot(layout + (up ? "-scrolled" : "-returned"));
      await expect(id("history-swipe-delete")).toBeHidden();
      await expect(id("detail-back")).toBeHidden();
      if (up) await expect(newest).toBeHidden();
      else await expect(newest).toBeVisible();
    }
  }
}

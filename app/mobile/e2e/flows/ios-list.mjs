import { execFileSync } from "node:child_process";
import clipboard from "./ios-clipboard-fixture.mjs";

export const only = "ios";
export const title = "iPhone grouped list, swipe thresholds and copy after return";
export const recordVideo = true;

// Run after ios-native-history on the same disposable simulator. The only
// record is the fixture, with automatic sending disabled by that flow.
export default async function run(ctx) {
  const { id, text, app, screen, expect, settle, device, bundleId } = ctx;
  await app.restart();
  await expect(id(/^history-card-/).first()).toBeVisible({ timeout: 20000 });
  await id("home-menu").tap();
  const list = text(/^(List|列表)$/);
  await expect(list).toBeVisible();
  await list.tap();
  const row = id(/^history-row-/).first();
  await expect(row).toBeVisible();
  await settle(600);
  await app.screenshot("list-at-rest");
  const box = await row.boundingBox();
  if (!box || box.width < 220) throw new Error("History row has no usable bounds");
  const y = Math.round(box.y + box.height / 2);
  const swipe = async (from, dx) => {
    const x = Math.round(box.x + box.width * from);
    await screen.swipe({ from: { x, y }, to: { x: x + dx, y }, duration: 500 });
    await settle(750);
  };
  await swipe(0.8, -135);
  await expect(id("history-swipe-more")).toBeVisible();
  await expect(id("history-swipe-delete")).toBeVisible();
  await app.screenshot("list-actions");
  await swipe(0.25, 210);
  await expect(id("history-swipe-delete")).toBeHidden();
  await expect(row).toBeVisible();
  await clipboard(ctx, "clipboard-fixture-confirmed");
  await device.openApp(bundleId);
  await expect(id("home-read-detected-clipboard")).toBeVisible({ timeout: 20000 });
  const read = () => execFileSync("xcrun", ["simctl", "pbpaste", device.unstable_raw.deviceId], { encoding: "utf8" });
  await swipe(0.2, 60);
  if (read() !== "Unic Mobile Confirmed E2E") throw new Error("Short swipe changed clipboard");
  await swipe(0.2, 155);
  if (read() !== "Unic Mobile E2E") throw new Error("Committed swipe did not copy the selected fixture");
  await expect(row).toBeVisible();
  await app.screenshot("list-after-copy");
  await swipe(0.9, -Math.floor(box.width * 0.78));
  await expect(row).toBeHidden();
  await expect(id("home-add-menu")).toBeVisible();
  await app.restart();
  await expect(id("home-add-menu")).toBeVisible({ timeout: 20000 });
  await expect(row).toBeHidden();
  await expect(text(/^Unic Mobile E2E$/)).toBeHidden();
  await app.screenshot("list-deleted-restart");
}

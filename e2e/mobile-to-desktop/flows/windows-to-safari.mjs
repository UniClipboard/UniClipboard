import { execFileSync } from "node:child_process";

export const only = "ios";
export const title = "Copy the latest received image and paste into Safari";

export default async function run(ctx) {
  const { app, device, screen, expect, id, text, settle, bundleId } = ctx;
  await device.openApp(bundleId);
  const back = id("detail-back");
  if (await back.isVisible()) await back.tap();
  const card = id(/^history-card-[a-f0-9]+$/i).first();
  await expect(card).toBeVisible({ timeout: 25000 });
  await settle(3000);
  await card.tap();
  const copy = id("detail-copy");
  await expect(copy).toBeVisible();
  await settle(3000);
  await copy.tap();
  await settle(3000);
  await app.screenshot("ios-copy");
  execFileSync("xcrun", ["simctl", "openurl", device.unstable_raw.deviceId, ctx.param("PASTE_URL")],
    { stdio: "ignore", timeout: 15000 });
  await device.openApp("com.apple.mobilesafari");
  await settle(3000);
  // On first launch Safari can show a toolbar tip over the entire web view.
  const tip = text(/View Bookmarks/);
  const page = text(/^Paste an image$/);
  const deadline = Date.now() + 25000;
  while (!(await page.isVisible()) && Date.now() < deadline) {
    if (await tip.isVisible()) {
      await text(/^Close$/).tap();
    }
    await settle(3000);
  }
  await expect(page).toBeVisible();
  const editor = screen.getByRole("textbox", { name: "Image paste area" });
  await expect(editor).toBeVisible();
  await editor.tap();
  await settle(3000);
  await editor.tap({ position: { x: 16, y: 16 } });
  const paste = text(/^(Paste|粘贴)$/);
  await expect(paste).toBeVisible();
  await paste.tap();
  await settle(3000);
  const allow = text(/^(Allow Paste|允许粘贴)$/);
  if (await allow.isVisible()) await allow.tap();
  await expect(text(/^Image pasted$/)).toBeVisible({ timeout: 15000 });
  await app.screenshot("safari-paste");
}

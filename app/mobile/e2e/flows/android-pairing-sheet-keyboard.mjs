export const only = "android";
export const title = "Android pairing code sheet keyboard expansion";

export default async function run(ctx) {
  const { app, device, expect, id, text, settle } = ctx;
  await device.closeApp();
  await app.restart();
  await expect(text(/Not now|暂不|Clipboard|剪贴板/)).toBeVisible({ timeout: 15000 });
  if (await text(/Not now|暂不/).isVisible()) await text(/Not now|暂不/).tap();
  await expect(id("main-tab-Devices")).toBeVisible({ timeout: 15000 });
  await id("main-tab-Devices").tap();
  await expect(id("devices-join")).toBeVisible({ timeout: 15000 });
  await id("devices-join").tap();
  await expect(id("devices-other-enter")).toBeVisible({ timeout: 15000 });
  await id("devices-other-enter").tap();
  await expect(id("devices-join-input")).toBeVisible({ timeout: 10000 });
  await id("devices-join-input").tap();
  await id("devices-join-input").fill("12");
  await settle(3000);
  await app.screenshot("android-pairing-code-sheet-keyboard");
}

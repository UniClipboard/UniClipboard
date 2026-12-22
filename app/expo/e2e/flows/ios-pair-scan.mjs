export const only = "ios";
export const title = "iOS pairing scanner presentation and cancellation";
export const recordVideo = true;

export default async function run({ app, expect, id, text }) {
  await text(/^(Devices|设备)$/).tap();
  const join = id("devices-join");
  const hint = text(/^(Place the QR code inside the frame|将二维码放入框内)$/);
  const cancel = text(/^(Cancel|取消)$/);
  await expect(join).toBeVisible();

  for (const button of ["devices-scan", "devices-other-scan", "devices-switch-scan"]) {
    if (button !== "devices-scan") {
      await join.tap();
      await expect(id("devices-other-scan")).toBeVisible({ timeout: 15000 });
      if (button === "devices-switch-scan") {
        await id("devices-other-enter").tap();
        await expect(id("devices-join-input")).toBeVisible();
      }
    }
    await id(button).tap();
    await expect(hint).toBeVisible();
    // A scanner presented by a closing sheet can appear briefly before it vanishes.
    const end = Date.now() + 2000;
    do {
      if (!(await hint.isVisible()) || !(await cancel.isVisible())) {
        throw new Error("Pairing scanner closed before cancellation");
      }
    } while (Date.now() < end);
    await expect(id("devices-approve-confirm")).toBeHidden();
    await app.screenshot(button + "-waiting");
    await cancel.tap();
    await expect(hint).toBeHidden();
    await expect(join).toBeVisible();
  }

  await join.tap();
  await id("devices-pairing-close").tap();
  await expect(id("devices-pairing-close")).toBeHidden();
  await expect(join).toBeVisible();
  const end = Date.now() + 2000;
  do {
    if (!(await join.isVisible()) || await hint.isVisible()) {
      throw new Error("Closing Add Device unexpectedly opened the scanner");
    }
  } while (Date.now() < end);
}

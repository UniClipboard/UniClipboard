import { tapAndroidBounds } from "../../../../e2e/mobile/device.mjs";

export const only = "android";
export const title = "Android live image deletion survives restart";
export const recordVideo = true;

export default async function run(ctx) {
  const { app, expect, id, text } = ctx;
  await id("send-close").tap();
  // Restart the app without closing the driver session that owns the video.
  await app.restart();
  await expect(id(/history-card-[a-f0-9]+/).filter({ hasText: /.*\[Image\].*/ }).first()).toBeVisible({ timeout: 20000 });
  await id(/history-card-[a-f0-9]+/).filter({ hasText: /.*\[Image\].*/ }).first().longPress();
  // The action is discoverable while its dock is still sliding into place.
  const remove = id("history-action-delete");
  await expect(remove).toBeVisible();
  await ctx.settle(2000);
  // A tree can be readable while the dock is moving. Check the actual hit
  // target again after capture and never repeat either destructive tap.
  const before = await remove.boundingBox();
  await app.screenshot("live-image-delete-menu");
  const after = await remove.boundingBox();
  if (!before || !after || after.width <= 0 || after.height <= 0 ||
      ["x", "y", "width", "height"].some(key => !Number.isFinite(after[key]) || before[key] !== after[key])) {
    throw new Error("Image delete target is not stationary");
  }
  // useCardContextDock restores Send to after three seconds. The driver's
  // post-press wait can consume that window before the next observation.
  const device = ctx.device.unstable_raw.deviceId;
  const deadline = performance.now() + 3000;
  tapAndroidBounds(device, after, deadline);
  const confirm = id("history-action-delete-confirm");
  await expect(confirm).toBeVisible();
  tapAndroidBounds(device, await confirm.boundingBox(), deadline);
  await app.screenshot("live-image-after-delete");
  await expect(text(/.*\[Image\].*/)).toBeHidden({ timeout: 5000 });
  await expect(text(/.*Unic Mobile E2E.*/)).toBeVisible({ timeout: 10000 });
  await app.restart();
  await expect(text(/.*Unic Mobile E2E.*/)).toBeVisible({ timeout: 20000 });
  await expect(text(/.*\[Image\].*/)).toBeHidden();
  await app.screenshot("live-image-delete-after-restart");
}

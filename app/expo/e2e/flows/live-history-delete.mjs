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
  await app.screenshot("live-image-delete-menu");
  await remove.tap();
  await id("history-action-delete-confirm").tap();
  await app.screenshot("live-image-after-delete");
  await expect(text(/.*\[Image\].*/)).toBeHidden({ timeout: 5000 });
  await expect(text(/.*Unic Mobile E2E.*/)).toBeVisible({ timeout: 10000 });
  await app.restart();
  await expect(text(/.*Unic Mobile E2E.*/)).toBeVisible({ timeout: 20000 });
  await expect(text(/.*\[Image\].*/)).toBeHidden();
  await app.screenshot("live-image-delete-after-restart");
}

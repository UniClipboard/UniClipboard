export const only = "android";
export const title = "Android live selection deletion survives restart";

export default async function run(ctx) {
  const { app, device, expect, id, text } = ctx;
  await id("send-close").tap();
  await device.closeApp();
  await app.restart();
  await expect(id(/history-card-[a-f0-9]+/).filter({ hasText: /.*Unic Mobile Delete E2E.*/ }).first()).toBeVisible({ timeout: 20000 });
  await id(/history-card-[a-f0-9]+/).filter({ hasText: /.*Unic Mobile Delete E2E.*/ }).first().longPress();
  await id("history-action-select").tap();
  await expect(id("history-selection-count")).toBeVisible();
  await id("history-batch-delete").tap();
  await app.screenshot("live-text-after-batch-delete");
  await expect(text(/.*Unic Mobile Delete E2E.*/)).toBeHidden({ timeout: 5000 });
  await expect(id("history-selection-count")).toBeHidden();
  await expect(text(/.*Unic Mobile E2E.*/)).toBeVisible();
  await device.closeApp();
  await app.restart();
  await expect(text(/.*Unic Mobile E2E.*/)).toBeVisible({ timeout: 20000 });
  await expect(text(/.*Unic Mobile Delete E2E.*/)).toBeHidden();
  await app.screenshot("live-batch-delete-after-restart");
}

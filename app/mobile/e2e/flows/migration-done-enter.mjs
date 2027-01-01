export const title = "Legacy mobile auto-migration complete and enter history";

export default async function run(ctx) {
  const { expect, platform, id, text } = ctx;
  await expect(id("setup-start-migration")).toBeVisible({ timeout: 45000 });
  await id("setup-start-migration").tap();
  await expect(id("setup-enter-history")).toBeVisible({ timeout: 45000 });
  await id("setup-enter-history").tap();
  if (platform === "ios") {
    await expect(id("home-add-menu")).toBeVisible({ timeout: 30000 });
  }
  if (platform === "android") {
    await expect(id("main-tab-Preferences")).toBeVisible({ timeout: 30000 });
  }
  await expect(text(/.*Legacy mobile migration fixture — pinned.*/)).toBeVisible({ timeout: 20000 });
}

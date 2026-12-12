export const title = "Legacy mobile restart bypasses Setup and preserves history";

export default async function run(ctx) {
  const { expect, platform, id, text } = ctx;
  if (platform === "ios") {
    await expect(id("home-add-menu")).toBeVisible({ timeout: 30000 });
  }
  if (platform === "android") {
    await expect(id("main-tab-Preferences")).toBeVisible({ timeout: 30000 });
  }
  await expect(id("setup-welcome-title")).toBeHidden();
  await expect(text(/.*Legacy mobile migration fixture — pinned.*/)).toBeVisible({ timeout: 20000 });
}

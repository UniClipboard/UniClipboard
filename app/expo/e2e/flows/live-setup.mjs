export const title = "Live Engine first install";

export const recordVideo = true;

export default async function run(ctx) {
  const { app, expect, platform, id } = ctx;
  // An external launch alone does not establish the driver's app session.
  await ctx.device.openApp(ctx.bundleId);
  try {
    await expect(id("setup-start-clean")).toBeVisible({ timeout: 85000 });
  } catch (error) {
    // Record whether a fresh tree is readable without printing its contents.
    await ctx.screen.tree().catch(() => {});
    throw error;
  }
  await id("setup-start-clean").tap();
  await expect(id("onboarding-telemetry-decline")).toBeVisible({ timeout: 20000 });
  await app.screenshot("live-telemetry-consent");
  await id("onboarding-telemetry-decline").tap();
  if (platform === "ios") {
    await expect(id("home-add-menu")).toBeVisible({ timeout: 85000 });
  }
  if (platform === "android") {
    await expect(id("main-tab-Preferences")).toBeVisible({ timeout: 85000 });
  }
}

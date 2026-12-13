export const title = "Live Engine first install";

export default async function run(ctx) {
  const { app, expect, platform, id } = ctx;
  // An external launch alone does not establish the driver's app session.
  await ctx.device.openApp(ctx.bundleId);
  await expect(id("setup-start-clean")).toBeVisible({ timeout: 85000 });
  // Resolve and dispatch once. A timed-out tap may already have reached the app.
  const tapOptions = platform === "ios" ? { timeout: 60000 } : {};
  await id("setup-start-clean").tap(tapOptions);
  await expect(id("onboarding-telemetry-decline")).toBeVisible({ timeout: 20000 });
  await app.screenshot("live-telemetry-consent");
  await id("onboarding-telemetry-decline").tap(tapOptions);
  if (platform === "ios") {
    await expect(id("home-add-menu")).toBeVisible({ timeout: 85000 });
  }
  if (platform === "android") {
    await expect(id("main-tab-Preferences")).toBeVisible({ timeout: 85000 });
  }
}

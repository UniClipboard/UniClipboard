import clipboard from "./ios-clipboard-fixture.mjs";
export const title = "Live Engine first install";

export default async function run(ctx) {
  const { app, expect, platform, id } = ctx;
  if (platform === "ios") {
    await clipboard(ctx, "clipboard-fixture-clear");
    await app.clearState();
  }
  await expect(id("setup-start-clean")).toBeVisible({ timeout: 85000 });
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

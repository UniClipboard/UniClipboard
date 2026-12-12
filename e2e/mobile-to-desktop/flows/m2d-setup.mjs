export const title = "Mobile-to-Desktop first install setup and disable auto-sync";

export default async function run(ctx) {
  const { app, expect, platform, id, text, tapSwitch } = ctx;
  await expect(id("setup-start-clean")).toBeVisible({ timeout: 60000 });
  await id("setup-start-clean").tap();
  await expect(id("onboarding-telemetry-decline")).toBeVisible({ timeout: 20000 });
  await id("onboarding-telemetry-decline").tap();
  if (platform === "ios") {
    await expect(id("home-add-menu")).toBeVisible({ timeout: 60000 });
    await text(/Settings|设置/).tap();
    await expect(id("settings-auto-push")).toBeVisible({ timeout: 20000 });
    await tapSwitch(id("settings-auto-push"));
    if (await id("settings-auto-apply").isVisible()) await tapSwitch(id("settings-auto-apply"));
    await text(/Clipboard|剪贴板|History|历史/).tap();
  }
  if (platform === "android") {
    await expect(id("main-tab-Devices")).toBeVisible({ timeout: 60000 });
  }
  await app.screenshot("mobile-setup-ready");
}

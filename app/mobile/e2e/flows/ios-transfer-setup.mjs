export const only = "ios";
export const title = "iOS Transfer UX first-install setup";

export default async function run(ctx) {
  const { app, expect, id, text } = ctx;
  await expect(id("setup-start-clean")).toBeVisible({ timeout: 60000 });
  await id("setup-start-clean").tap();
  await expect(id("onboarding-telemetry-decline")).toBeVisible({ timeout: 20000 });
  await id("onboarding-telemetry-decline").tap();
  if (await text(/^(Allow Paste|允许粘贴)$/).isVisible()) await text(/^(Allow Paste|允许粘贴)$/).tap();
  await expect(id("home-add-menu")).toBeVisible({ timeout: 60000 });
  await app.screenshot("transfer-ux-setup-ready");
}

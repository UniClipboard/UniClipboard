export const only = "ios";
export const title = "iOS Transfer UX setup and pairing";

export default async function run(ctx) {
  const { app, expect, secrets, id, text, retry } = ctx;
  await expect(id("setup-start-clean")).toBeVisible({ timeout: 60000 });
  await id("setup-start-clean").tap();
  await expect(id("onboarding-telemetry-decline")).toBeVisible({ timeout: 20000 });
  await id("onboarding-telemetry-decline").tap();
  await expect(id("home-add-menu")).toBeVisible({ timeout: 60000 });
  await retry(2, async () => {
    await text(/^(Devices|设备)$/).tap();
    await expect(id("devices-join")).toBeVisible({ timeout: 15000 });
  });
  await id("devices-join").tap();
  await expect(id("devices-other-enter")).toBeVisible({ timeout: 15000 });
  await id("devices-other-enter").tap();
  await expect(id("devices-join-input")).toBeVisible({ timeout: 15000 });
  await id("devices-join-input").tap();
  await id("devices-join-input").fill(secrets.get("TICKET"));
  await id("devices-join-submit").tap();
  await expect(id("devices-approve-confirm")).toBeVisible({ timeout: 45000 });
  await id("devices-approve-confirm").tap();
  await expect(id("devices-approve-done")).toBeVisible({ timeout: 45000 });
  await id("devices-approve-done").tap();
  await expect(text(/^(Clipboard|剪贴板)$/)).toBeVisible({ timeout: 15000 });
  await text(/^(Clipboard|剪贴板)$/).tap();
  await expect(id("home-add-menu")).toBeVisible({ timeout: 15000 });
  await app.screenshot("transfer-ux-paired");
}

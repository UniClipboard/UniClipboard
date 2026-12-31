import setup from "./live-setup.mjs";

export const only = "ios";
export const title = "iOS upgrade keeps capture off, auto-apply on and setup complete";

export default async function run(ctx) {
  const { param, id, text, app, expect, tapSwitch, screen } = ctx;
  const phase = param("UNIC_UPGRADE_PHASE");
  if (!["expo", "swift"].includes(phase)) throw new Error("Select the Expo or Swift build");
  const original = phase === "expo";
  if (original) await setup(ctx);
  await expect(id("home-add-menu")).toBeVisible({ timeout: 30000 });
  await expect(id("setup-start-clean")).toBeHidden();
  await text(/^(Settings|设置)$/).tap();
  const apply = id("settings-auto-apply");
  await expect(apply).toBeVisible();
  if (original) {
    await expect(apply).not.toBeChecked();
    await tapSwitch(apply);
  }
  await expect(apply).toBeChecked();
  await screen.scrollUntilVisible(id("sync"), { direction: "down" });
  await id("sync").tap();
  const capture = id("auto-capture");
  await expect(capture).toBeVisible();
  if (original) {
    await expect(capture).toBeChecked();
    await tapSwitch(capture);
  }
  await expect(capture).not.toBeChecked();
  await app.screenshot("preferences-" + phase);
  await app.restart();
  await expect(id("home-add-menu")).toBeVisible({ timeout: 30000 });
  await expect(id("home-read-detected-clipboard")).toBeHidden();
  if (!original) {
    await text(/^(Settings|设置)$/).tap();
    await expect(apply).toBeChecked();
    await screen.scrollUntilVisible(id("sync"), { direction: "down" });
    await id("sync").tap();
    await expect(capture).not.toBeChecked();
  }
}

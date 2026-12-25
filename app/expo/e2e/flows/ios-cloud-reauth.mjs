export const only = "ios";
export const title = "Settings signals Cloud reauthorization until sign-out";
export const recordVideo = true;

export default async function run({ app, device, bundleId, screen, expect, id, settle }) {
  await device.openApp(bundleId, {
    relaunch: true,
    // The dev shell reads raw arguments. An options object adds plist quoting to JSON.
    launchArguments: [
      "-UNIC_RUNTIME", "demo",
      "-UNIC_DEMO_SCENE", "home",
      "-UNIC_DEMO_LANGUAGE", "zh-CN",
      "-UNIC_DEMO_SEED_JSON", JSON.stringify({
        cloud: { status: { signed_in: false, state: "reauth_required", reauth_required: true } },
      }),
    ],
  });
  const settings = id("main-tab-Preferences");
  await expect(id("history-card-demo-1")).toBeVisible({ timeout: 20000 });
  await expect(settings).toHaveValue("需重新授权");
  await app.screenshot("cloud-reauth-home");
  await settings.tap();
  await expect(id("cloud-account")).toBeVisible();
  await expect(settings).toHaveValue("需重新授权");
  await app.screenshot("cloud-reauth-settings");

  await screen.swipe({ from: { x: "50%", y: "72%" }, to: { x: "50%", y: "40%" }, duration: 450 });
  const expand = id("main-tab-expand");
  await expect(expand).toHaveValue("需重新授权");
  await app.screenshot("cloud-reauth-minimized");
  await expand.tap();
  // A partially visible account row can still sit behind the floating header.
  await screen.scrollTo("top");
  await settle(1500);
  await expect(settings).toHaveValue("需重新授权");
  await id("cloud-account").tap();
  await expect(id("cloud-reauth")).toBeVisible();
  await id("cloud-sign-out").tap();
  // iOS exposes both sign-out buttons while the confirmation group is open.
  const confirmation = screen.getByRole("group", { name: "退出登录？" });
  await expect(confirmation).toBeVisible();
  await confirmation.getByRole("button", { name: "退出登录" }).tap();
  await expect(confirmation).toBeHidden();
  await expect(id("cloud-sign-in")).toBeVisible();
  await expect(settings).toBeVisible();
  await expect(screen.getByDisplayValue("需重新授权")).toBeHidden();
  await app.screenshot("cloud-signed-out");
}

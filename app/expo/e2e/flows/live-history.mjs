import clipboard from "./ios-clipboard-fixture.mjs";
export const title = "Live Engine history intake and search";

export default async function run(ctx) {
  const { app, device, screen, expect, platform, bundleId, id, text, tapSwitch, retry } = ctx;
  if (platform === "ios") {
    const openClipboardSettings = async () => {
      await text(/^(Settings|设置)$/).tap();
      const clipboardSettings = id("clipboard");
      if (!(await clipboardSettings.isVisible())) await screen.scrollTo("top");
      await screen.scrollUntilVisible(clipboardSettings, { direction: "down" });
      await clipboardSettings.tap();
    };
    await text(/Settings|设置/).tap();
    await expect(id("settings-auto-push")).toBeVisible({ timeout: 20000 });
    await retry(1, async () => {
      if (await id("settings-auto-push").isVisible() && await id("settings-auto-push").isChecked() === true) {
        await tapSwitch(id("settings-auto-push"));
      }
      await expect(id("settings-auto-push")).toBeVisible();
      await expect(id("settings-auto-push")).not.toBeChecked();
    });
    await text(/^(Clipboard|剪贴板)$/).tap();
    await clipboard(ctx, "clipboard-fixture-permission");
    await device.openApp(bundleId);
    await expect(id("home-read-detected-clipboard")).toBeVisible({ timeout: 25000 });
    await openClipboardSettings();
    await id("clipboard-access-trigger").tap();
    await expect(text(/^(Allow Paste|允许粘贴|Show it again|再弹一次)$/)).toBeVisible({ timeout: 25000 });
    if (await text(/^(Allow Paste|允许粘贴)$/).isVisible()) await text(/^(Allow Paste|允许粘贴)$/).tap();
    await expect(text(/Show it again|再弹一次/)).toBeVisible();
    const openSettings = id("clipboard-system-settings");
    await screen.scrollUntilVisible(openSettings, { direction: "down" });
    await openSettings.tap();
    // Linking.openSettings can still be switching apps. Only repeat the foreground request.
    try {
      await device.openApp("com.apple.Preferences");
    } catch (error) {
      if (error?.code !== "ACTION_FAILED") throw error;
      await device.openApp("com.apple.Preferences");
    }
    await expect(text(/^(Settings|设置|Unic|UniClipboard|UniClipboard UI Shell|Paste from Other Apps|从其他\s*App\s*粘贴)(?:$|[\s,，、].*)/))
      .toBeVisible({ timeout: 25000 });
    await app.screenshot("ios-paste-settings-entry");
    const settingsSidebar = id("com.apple.settings.sidebar.collectionView");
    if (await settingsSidebar.isVisible()) {
      await settingsSidebar.scrollTo("bottom");
      const apps = id("com.apple.settings.apps");
      await expect(apps).toBeVisible({ timeout: 20000 });
      await apps.tap();
      const appSearch = screen.getByRole("textbox", { name: /^(Search Apps?|搜索\s*App)$/ });
      await expect(appSearch).toBeVisible({ timeout: 20000 });
      await appSearch.fill("Unic");
      const unic = id(bundleId);
      await expect(unic).toBeVisible({ timeout: 20000 });
      await unic.tap();
    }
    await app.screenshot("ios-paste-settings-app");
    const pasteAccess = text(/^(Paste from Other Apps|从其他\s*App\s*粘贴)(?:$|[\s,，、].*)/);
    await screen.scrollUntilVisible(pasteAccess, { direction: "down" });
    await pasteAccess.tap();
    await app.screenshot("ios-paste-settings-options");
    await text(/^(Allow|允许)(?:$|[\s,，、].*)/).tap();
    await app.restart();
    await expect(id("home-read-detected-clipboard")).toBeVisible({ timeout: 25000 });
    await expect(text(/.*Unic Mobile Permission E2E.*/)).toBeHidden();
    await clipboard(ctx, "clipboard-fixture-confirmed");
    await device.openApp(bundleId);
    await expect(id("home-read-detected-clipboard")).toBeVisible({ timeout: 25000 });
    await expect(text(/.*Unic Mobile Confirmed E2E.*/)).toBeHidden();
    await id("home-read-detected-clipboard").tap();
    await expect(text(/^(Allow Paste|允许粘贴)$|.*Unic Mobile Confirmed E2E.*/)).toBeVisible({ timeout: 25000 });
    if (await text(/^(Allow Paste|允许粘贴)$/).isVisible()) await text(/^(Allow Paste|允许粘贴)$/).tap();
    await expect(text(/.*Unic Mobile Confirmed E2E.*/)).toBeVisible({ timeout: 25000 });
    await app.screenshot("live-history-clipboard-confirmed");
    await text(/Settings|设置/).tap();
    await tapSwitch(id("settings-auto-push"));
    await expect(id("settings-auto-push")).toBeVisible();
    await expect(id("settings-auto-push")).toBeChecked();
    await text(/^(Clipboard|剪贴板)$/).tap();
    await clipboard(ctx, "clipboard-fixture-automatic");
    await device.openApp(bundleId);
    await expect(text(/^(Allow Paste|允许粘贴)$|.*Unic Mobile E2E.*/)).toBeVisible({ timeout: 25000 });
    if (await text(/^(Allow Paste|允许粘贴)$/).isVisible()) await text(/^(Allow Paste|允许粘贴)$/).tap();
    await expect(text(/.*Unic Mobile E2E.*/)).toBeVisible({ timeout: 25000 });
    await expect(id("home-read-detected-clipboard")).toBeHidden();
    await app.screenshot("live-history-clipboard-automatic");
    await openClipboardSettings();
    await screen.scrollUntilVisible(text(/^(Read clipboard|读取剪贴板)$/), { direction: "down" });
    await expect(text(/^(Permission required|需要权限)$/)).toBeHidden();
    await app.screenshot("live-history-clipboard-access");
    await app.restart();
  }
  if (platform === "android") {
    await expect(text(/^(No devices yet|暂无设备)$/)).toBeVisible({ timeout: 25000 });
    await expect(id("incoming-share-save")).toBeHidden();
    await expect(id(/^(send-all-available|send-resend-item)$/).first()).toBeHidden();
    await id("send-close").tap();
    await device.closeApp();
    await app.restart();
  }
  await expect(text(/.*Unic Mobile E2E.*/)).toBeVisible({ timeout: 25000 });
  if (platform === "ios") {
    await text(/Search.*|搜索.*/).tap();
  }
  if (platform === "android") {
    await id("history-search-open").tap();
  }
  await id("history-search-input").tap();
  await id("history-search-input").fill("Unic Mobile E2E");
  await expect(id(/history-card-.*/).first()).toBeVisible({ timeout: 20000 });
  await app.screenshot("live-history-search");
  await id(/history-card-.*/).first().tap();
  await id("detail-quick-sendTo").tap();
  await expect(text(/^(No devices yet|暂无设备)$/)).toBeVisible();
  await expect(id(/^(send-all-available|send-resend-item)$/).first()).toBeHidden();
  await app.screenshot("live-history-send");
  await id("send-close").tap();
  await expect(id("detail-back")).toBeVisible();
  if (platform === "android") {
    await id("detail-back").tap();
    await id("history-search-close").tap();
  }
}

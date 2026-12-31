import clipboard from "./ios-clipboard-fixture.mjs";

export const title = "Allow pasting into the isolated iOS shell without importing the sample";
export const only = "ios";

export async function openClipboardSettings({ text, screen, id }) {
  await text(/^(Settings|设置)$/).tap();
  const clipboardSettings = id("clipboard");
  if (!(await clipboardSettings.isVisible())) await screen.scrollTo("top");
  await screen.scrollUntilVisible(clipboardSettings, { direction: "down" });
  await clipboardSettings.tap();
}

export default async function allowPaste(ctx) {
  const { app, device, screen, expect, bundleId, id, text, tapSwitch, retry } = ctx;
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
  await openClipboardSettings(ctx);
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
  const pasteAccess = text(/^(Paste from Other Apps|从其他\s*App\s*粘贴)(?:$|[\s,，、].*)/);
  const appSearch = screen.getByRole("textbox", { name: /^(Search Apps?|搜索\s*App)$/ });
  const settingsSidebar = id("com.apple.settings.sidebar.collectionView");
  const unic = id(bundleId);
  // Settings can resume at the root, the Apps list or the app's own page.
  await expect(text(/^(General|通用|Search Apps?|搜索\s*App|Unic|UniClipboard|UniClipboard UI Shell|Paste from Other Apps|从其他\s*App\s*粘贴)(?:$|[\s,，、].*)/))
    .toBeVisible({ timeout: 25000 });
  await app.screenshot("ios-paste-settings-entry");
  if (!(await pasteAccess.isVisible())) {
    const sidebar = await settingsSidebar.isVisible();
    if (!(await appSearch.isVisible()) && !(await unic.isVisible()) &&
        (sidebar || await text(/^(General|通用)$/).isVisible())) {
      const list = sidebar ? settingsSidebar : screen;
      await list.scrollTo("bottom");
      const apps = sidebar ? id("com.apple.settings.apps") : text(/^(Apps|应用|App)$/);
      await expect(apps).toBeVisible({ timeout: 20000 });
      await apps.tap();
      await expect(appSearch).toBeVisible({ timeout: 20000 });
    }
    if (await appSearch.isVisible() || await unic.isVisible()) {
      if (!(await unic.isVisible())) await appSearch.fill("Unic");
      await expect(unic).toBeVisible({ timeout: 20000 });
      await unic.tap();
    }
  }
  await app.screenshot("ios-paste-settings-app");
  await screen.scrollUntilVisible(pasteAccess, { direction: "down" });
  await pasteAccess.tap();
  await app.screenshot("ios-paste-settings-options");
  await text(/^(Allow|允许)(?:$|[\s,，、].*)/).tap();
  await app.restart();
  await expect(id("home-read-detected-clipboard")).toBeVisible({ timeout: 25000 });
  await expect(text(/.*Unic Mobile Permission E2E.*/)).toBeHidden();
}

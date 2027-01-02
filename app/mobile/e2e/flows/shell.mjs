export const title = "Expo shell navigation and local state";
export const recordVideo = true;

export async function startDemo({ app, expect, platform, id, settle }) {
  await app.clearState();
  // The default seed includes a pending peer. Defer it without changing trust.
  const later = id(platform === "ios" ? "devices-approve-close" : "devices-approve-cancel");
  await expect(later).toBeVisible({ timeout: 20000 });
  // iOS exposes the close button while the approval sheet is still sliding in.
  if (platform === "ios") await settle(1500);
  await later.tap();
  await expect(later).toBeHidden();
  await expect(id("history-card-demo-1")).toBeVisible();
}

// The iPhone search field is visible before the keyboard moves it. The
// input driver resolves fill by point, so only fill after the frame settles.
export async function waitForSearchInput({ id, expect, platform, settle }) {
  const input = id("history-search-input");
  await expect(input).toBeVisible();
  if (platform !== "ios") return input;
  let previous = await input.boundingBox();
  for (let sample = 0; sample < 5; sample++) {
    await settle(500);
    const current = await input.boundingBox();
    if (previous && current && ["x", "y", "width", "height"].every(key => current[key] === previous[key])) {
      return input;
    }
    previous = current;
  }
  throw new Error("Search input did not settle above the keyboard");
}

export async function openSettings({ platform, id, text, expect }) {
  if (platform === "ios") {
    await text(/^(设置|Settings|Einstellungen|Настройки|Configurações)$/).tap();
  } else {
    const expand = id("main-tab-expand");
    if (await expand.isVisible()) await expand.tap();
    await id("main-tab-Preferences").tap();
  }
  await expect(id("cloud-account")).toBeVisible();
}

export async function backToSettings({ platform, screen, id }) {
  if (platform === "ios") {
    // SwiftUI NavigationStack uses the native back gesture. The Settings tab stays visible.
    await screen.swipe({ from: { x: 1, y: "50%" }, to: { x: "85%", y: "50%" }, duration: 350 });
  } else {
    await id("settings-back").tap();
  }
}

async function revealRow({ screen, platform, id, expect }, row) {
  await screen.scrollUntilVisible(row, { direction: "down" });
  if (platform !== "android") return;
  const target = await row.boundingBox();
  const expand = id("main-tab-expand");
  const tab = await (await expand.isVisible() ? expand : id("main-tab-Devices")).boundingBox();
  if (target && tab && target.y + target.height / 2 >= tab.y) {
    await screen.swipe({ from: { x: "50%", y: "72%" }, to: { x: "50%", y: "46%" }, duration: 450 });
    await expect(row).toBeVisible();
  }
}

export default async function run(ctx) {
  const { app, expect, platform, id, text, tapSwitch } = ctx;
  await startDemo(ctx);
  await app.screenshot("home");
  await id("history-card-demo-1").tap();
  await expect(id("detail-back")).toBeVisible();
  await app.screenshot("detail");
  await id("detail-back").tap();
  await expect(id("detail-back")).toBeHidden();

  if (platform === "ios") {
    await text(/^(设备|Devices|Geräte|Устройства|Dispositivos)(?:[,， ].*)?$/).tap();
  } else {
    await id("main-tab-Devices").tap();
  }
  await expect(id("devices-review-now")).toBeVisible();
  const mac = id("device-demo-device-mac");
  await revealRow(ctx, mac);
  const rename = id("devices-rename-input");
  const attempts = platform === "android" ? 5 : 1;
  for (let attempt = 0; attempt < attempts; attempt++) {
    await mac.tap();
    await expect(rename).toBeVisible();
    await expect(rename).toHaveValue("MacBook Pro");
    if (platform === "android") await ctx.settle(400);
    if (attempt === 0) await app.screenshot("device-detail");
    if (platform === "ios") {
      await text(/^(关闭|Close|Schließen|Закрыть|Fechar)$/).tap();
    } else {
      await app.back();
      await expect(id("app-bottom-sheet-handle")).toBeHidden();
    }
    await expect(rename).toBeHidden();
    await expect(mac).toBeVisible();
  }

  await openSettings(ctx);
  const autoApply = id(platform === "ios" ? "settings-auto-apply" : "auto-apply");
  await expect(autoApply).toBeVisible();
  await expect(autoApply).not.toBeChecked();
  await tapSwitch(autoApply);
  await expect(autoApply).toBeChecked();
  await tapSwitch(autoApply);
  await expect(autoApply).not.toBeChecked();

  await revealRow(ctx, id("history"));
  await id("history").tap();
  await expect(id("history-max-items")).toBeVisible();
  await app.screenshot("history-settings");
  await backToSettings(ctx);
  await expect(id("history")).toBeVisible();
  await revealRow(ctx, id("storage"));
  await id("storage").tap();
  await expect(id("storage-total")).toBeVisible();
  await expect(id("storage-received")).toBeVisible();
  await expect(id("storage-database")).toBeVisible();
  // The rows render before the demo inventory replaces the placeholders.
  await expect(text(/\b185\.5 MiB\b/)).toBeVisible();
  await expect(text(/\b76 MiB\b/)).toBeVisible();
  await expect(text(/\b4 MiB\b/)).toBeVisible();
  await app.screenshot("storage-usage");
  await ctx.screen.scrollUntilVisible(id("app-storage-limit"), { direction: "down" });
  await expect(id("app-storage-limit")).toBeVisible();
  await app.screenshot("storage");
  await backToSettings(ctx);
  await expect(id("storage")).toBeVisible();

  if (platform === "ios") {
    await text(/^(剪贴板|Clipboard|Zwischenablage|Буфер обмена|Área de transferência)$/).tap();
  } else {
    await id("main-tab-Clipboard").tap();
  }
  await expect(id("history-card-demo-1")).toBeVisible();
  await app.screenshot("navigation-restored");
  if (platform === "android") await checkFloatingNavigation(ctx);
}

async function checkFloatingNavigation({ app, screen, id, expect, settle }) {
  const expand = id("main-tab-expand");
  const settings = id("main-tab-Preferences");
  const fab = id("home-add-fab");
  const full = await fab.boundingBox();
  const down = { from: { x: "50%", y: "72%" }, to: { x: "50%", y: "40%" }, duration: 450 };
  await screen.swipe(down);
  await expect(expand).toBeVisible();
  await expect(settings).toBeHidden();
  await settle(300);
  const small = await fab.boundingBox();
  if (!small || !full || small.width >= full.width) throw new Error("FAB did not shrink");
  await app.screenshot("home-minimized");

  await expand.tap();
  await expect(settings).toBeVisible();
  await expect(expand).toBeHidden();
  await settle(300);
  await expect(fab).toBeVisible();
  if ((await fab.boundingBox())?.width !== full.width) throw new Error("FAB did not expand");
  await app.screenshot("home-tap-expanded");

  await screen.scrollTo("top");
  await expect(id("history-card-demo-1")).toBeVisible();
  await screen.swipe(down);
  await expect(expand).toBeVisible();
  await screen.swipe({ from: down.to, to: down.from, duration: 350 });
  await expect(settings).toBeVisible();
  await expect(expand).toBeHidden();
  await app.screenshot("home-scroll-expanded");

  await settings.tap();
  await screen.scrollTo("top");
  await expect(id("cloud-account")).toBeVisible();
  await screen.swipe(down);
  await expect(expand).toBeVisible();
  await expect(id("main-tab-Clipboard")).toBeHidden();
  await app.screenshot("settings-minimized");
  await expand.tap();
  await expect(id("main-tab-Clipboard")).toBeVisible();
}

import { withIOSCloudLock, withIOSPreviewCleanupFault, withIOSShortcutTargetFault } from "../../../../e2e/mobile/device.mjs";

export const only = "ios";
export const title = "Native iOS network, storage and extension guides";
export const recordVideo = true;

export default async function run(ctx) {
  const { app, screen, id, text, expect, settle } = ctx;
  // Accessibility reports rows underneath the floating tabs as visible.
  // Scroll before tapping, including after the account page pops.
  async function reveal(entry, direction) {
    await screen.scrollUntilVisible(entry, { direction });
    const { height } = await ctx.device.viewport();
    for (let step = 0; step < 5; step++) {
      const box = await entry.boundingBox();
      if (!box) break;
      if (box.y >= 80 && box.y + box.height <= height - 100) return;
      if (step === 4) break;
      const to = box.y < 80 ? "68%" : "32%";
      await screen.swipe({ from: { x: "50%", y: "50%" }, to: { x: "50%", y: to }, duration: 650 });
      await settle(500);
    }
    throw new Error("Settings row is under a floating bar");
  }
  await withIOSCloudLock(ctx.device.unstable_raw.deviceId, async () => {
    await app.restart();
    await expect(id("main-tab-Preferences")).toBeVisible({ timeout: 20000 });
    await id("main-tab-Preferences").tap();
    await expect(id("cloud-account")).toBeVisible();
  }, async () => {
    await id("cloud-account").tap();
    await expect(id("BackButton")).toBeVisible();
    await settle(500);
    await expect(id("cloud-account-status")).toBeHidden();
    await id("BackButton").tap();
    await expect(id("settings-auto-push")).toBeVisible();
    await settle(500);
    await reveal(id("storage"), "down");
    await id("storage").tap();
    await expect(text(/^(缓存|Cache|Кэш)\D+\d/)).toBeVisible({ timeout: 5000 });
    await app.screenshot("storage-during-cloud-read");
    await id("BackButton").tap();
  });
  await app.restart();
  await expect(id("main-tab-Preferences")).toBeVisible({ timeout: 20000 });
  await id("main-tab-Preferences").tap();
  await expect(id("cloud-sign-in")).toBeVisible();
  await expect(id("settings-auto-push")).toBeVisible();
  // Keep the destination buttons above the floating controls.
  await screen.swipe({ from: { x: "50%", y: "80%" }, to: { x: "50%", y: "32%" }, duration: 510 });
  await settle(800);
  for (const [page, target] of [
    ["storage", "app-storage-limit"], ["network", "relay-enabled"],
    ["keyboard", "keyboard-try-input"], ["share", "share-favorites-guide"],
    ["shortcuts", "shortcuts-primary-action"],
  ]) {
    // The two network symbols also expose "network" as their native image ID.
    const entry = page === "network"
      ? screen.getByRole("button", { name: /^(高级网络|Advanced network|Erweitertes Netzwerk|Rede avançada|Расширенные настройки сети)$/ })
      : page === "keyboard" ? screen.getByRole("button", { name: /^(键盘|Keyboard|Tastatur|Teclado|Клавиатура)$/ }) : id(page);
    await reveal(entry, page === "storage" ? "up" : "down");
    if (page === "storage") {
      await checkPartialCleanup(ctx, entry);
    } else if (page === "shortcuts") {
      await checkShortcutTarget(ctx, entry);
    } else {
      await entry.tap();
    }
    if (page === "share") await screen.scrollUntilVisible(id(target), { direction: "down" });
    await expect(id(target)).toBeVisible();
    if (page === "keyboard") {
      await expect(text(/.*0\s*(?:\/|of|de|из|von)\s*3.*/)).toBeVisible();
      await expect(text(/.*\{\{done\}\}.*/)).toBeHidden();
    }
    if (page === "storage") await expect(id("cross-network-file-limit")).toBeVisible();
    if (page === "network") await expect(id("rendezvous-url").first()).toBeVisible();
    await settle(450);
    await app.screenshot("settings-" + page);
    await id("BackButton").tap();
    await expect(entry).toBeVisible();
    await settle(350);
  }
}

async function checkShortcutTarget({ app, device, id, text, screen, expect, settle }, entry) {
  const picker = id("shortcuts-default-target");
  const all = text(/^(All paired devices|所有已配对设备|Alle gekoppelten Geräte|Все сопряжённые устройства|Todos os dispositivos pareados)$/);
  const previous = /Unknown device|未知设备|Unbekanntes Gerät|Неизвестное устройство|Dispositivo desconhecido/;
  const failure = text(/^(Could not save default target device|无法保存默认目标设备|Standardzielgerät konnte nicht gespeichert werden|Не удалось сохранить устройство по умолчанию|Não foi possível salvar o dispositivo padrão)$/);
  await withIOSShortcutTargetFault(device.unstable_raw.deviceId, async fixture => {
    await entry.tap();
    await screen.scrollUntilVisible(picker, { direction: "down" });
    const selectAll = async () => {
      await expect(picker).toBeVisible();
      await picker.tap();
      await expect(all).toBeVisible();
      await all.tap();
    };
    await selectAll();
    await expect(failure).toBeVisible();
    if (!fixture.unchanged()) throw new Error("Failed write changed shortcut settings");
    await app.screenshot("shortcuts-save-error");
    await text(/^(好|OK|ОК)$/).tap();
    await expect(failure).toBeHidden();
    // SwiftUI exposes the selected title in the button label on iOS 26.
    await expect(screen.getByRole("button", { name: previous })).toBeVisible();
    await settle(400);
    await app.screenshot("shortcuts-preserved");
    fixture.unlock();
    await selectAll();
    await settle(500);
    if (!fixture.savedAll()) throw new Error("Explicit all-devices selection was not saved");
    await expect(failure).toBeHidden();
  });
}

// The clean simulator has less than 10 MB of unrelated caches. The three
// size bands distinguish the initial 48 MB, the 16 MB survivor and the retry.
async function checkPartialCleanup({ app, device, screen, id, text, expect, settle }, entry) {
  const clean = id("clear-previews");
  const confirm = screen.getByRole("button", { name: /^(清理|Clean up|Bereinigen|Limpar|Очистить)$/ });
  const acknowledge = screen.getByRole("button", { name: /^(好|OK|ОК)$/ });
  async function clear() {
    await expect(clean).toBeEnabled();
    await clean.tap();
    await expect(confirm).toBeVisible();
    // iOS exposes the button while the confirmation popover is still moving.
    await settle(700);
    await confirm.tap();
    await expect(confirm).toBeHidden();
  }

  await withIOSPreviewCleanupFault(device.unstable_raw.deviceId, async fixture => {
    await entry.tap();
    await expect(text(/^(缓存|Cache|Кэш)\D+[45]\d\b.*(MB|МБ)/)).toBeVisible();
    await app.screenshot("storage-before-cleanup");
    await clear();
    const failure = /^(无法完成操作|Couldn’t complete the action|Aktion fehlgeschlagen|Não foi possível concluir|Не удалось выполнить действие)/;
    await expect(text(failure)).toBeVisible();
    await expect(acknowledge).toBeVisible();
    if (!fixture.removed() || !fixture.retained()) throw new Error("Expected partial preview removal");
    await app.screenshot("storage-cleanup-error");
    await acknowledge.tap();
    await expect(text(/^(缓存|Cache|Кэш)\D+[12]\d\b.*(MB|МБ)/)).toBeVisible({ timeout: 5000 });
    await app.screenshot("storage-after-partial-cleanup");
    fixture.unlock();
    await clear();
    await expect(text(/^(缓存|Cache|Кэш)\D+(?:\d+.*(KB|КБ)|\d\b.*(MB|МБ))/)).toBeVisible({ timeout: 5000 });
    if (fixture.retained()) throw new Error("Cleanup retry left the retained preview");
    await expect(acknowledge).toBeHidden();
  });
}

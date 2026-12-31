import { withIOSPreviewCleanupFault } from "../../../../e2e/mobile/device.mjs";

export const only = "ios";
export const title = "Native iOS network, storage and extension guides";
export const recordVideo = true;

export default async function run(ctx) {
  const { app, screen, id, text, expect, settle } = ctx;
  await app.restart();
  await expect(id("main-tab-Preferences")).toBeVisible({ timeout: 20000 });
  await id("main-tab-Preferences").tap();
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
    if (!(await entry.isVisible())) {
      await screen.scrollUntilVisible(entry, { direction: page === "storage" ? "up" : "down" });
    }
    if (page === "storage") {
      await checkPartialCleanup(ctx, entry);
    } else {
      await entry.tap();
    }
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

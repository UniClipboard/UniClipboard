export const only = "ios";
export const title = "Native iOS network, storage and extension guides";
export const recordVideo = true;

export default async function run({ app, screen, id, text, expect, settle }) {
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
    await entry.tap();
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

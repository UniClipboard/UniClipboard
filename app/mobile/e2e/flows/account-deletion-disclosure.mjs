import { backToSettings, openSettings, startDemo } from "./shell.mjs";

export const title = "Account deletion is behind a collapsed disclosure";
export const recordVideo = true;

export default async function run(ctx) {
  const { app, screen, expect, id, text } = ctx;
  const account = id("cloud-account");
  const disclosure = text(/^(危险操作|Danger Zone|Achtung|Опасная зона|Zona de perigo)$/);
  const remove = id("cloud-delete-account");
  const footer = text(/^(永久删除你的 Unic 账号|Permanently delete your Unic account|Lösche dein Unic-Konto|Безвозвратно удалите аккаунт Unic|Exclua permanentemente sua conta do Unic)/);
  const first = text(/^(删除账号？|Delete account\?|Konto löschen\?|Удалить аккаунт\?|Excluir conta\?)$/);
  const second = text(/^(永久删除账号？|Permanently delete your account\?|Konto dauerhaft löschen\?|Удалить аккаунт без возможности восстановления\?|Excluir sua conta permanentemente\?)$/);

  async function expectCollapsed() {
    await screen.scrollUntilVisible(disclosure, { direction: "down" });
    await expect(disclosure).toBeVisible();
    await expect(remove).toBeHidden();
    await expect(footer).toBeHidden();
  }

  async function expand() {
    await disclosure.tap();
    await screen.scrollUntilVisible(footer, { direction: "down" });
    await expect(footer).toBeVisible();
    await expect(remove).toBeVisible();
  }

  await startDemo(ctx);
  await openSettings(ctx);
  await account.tap();
  await expectCollapsed();
  await app.screenshot("account-deletion-collapsed");
  await expand();
  await app.screenshot("account-deletion-expanded");

  await remove.tap();
  await expect(first).toBeVisible();
  await text(/^(继续删除|Continue|Weiter|Продолжить|Continuar)$/).tap();
  await expect(second).toBeVisible();
  if (ctx.platform === "ios") await ctx.settle(3000);
  await text(/^(取消|Cancel|Abbrechen|Отменить|Cancelar)$/).tap();
  await expect(second).toBeHidden();
  await expect(remove).toBeVisible();

  await screen.scrollUntilVisible(disclosure, { direction: "up" });
  await disclosure.tap();
  await expectCollapsed();
  await expand();
  await backToSettings(ctx);
  await expect(account).toBeVisible();
  await account.tap();
  await expectCollapsed();
  await app.screenshot("account-deletion-reopened");
}

import { startDemo } from "./shell.mjs";

export const title = "Expo shell selection and demo deletion";
export const recordVideo = true;

export default async function run(ctx) {
  const { app, expect, platform, id, text } = ctx;
  await startDemo(ctx);
  const target = id("history-card-demo-1");
  const neighbor = id("history-card-demo-2");
  const remove = id("history-batch-delete");
  await expect(neighbor).toBeVisible();
  if (platform === "ios") {
    await id("home-menu").tap();
    await id("home-menu-select").tap();
    await expect(id("history-select-done")).toBeVisible();
    await target.tap();
  } else {
    await target.longPress();
    await id("history-action-select").tap();
  }
  await expect(text(/^(已选择 1 项|1 selected|1 ausgewählt|Выбрано: 1|1 selecionados)$/)).toBeVisible();
  await expect(remove).toBeEnabled();
  await app.screenshot("selected");
  await remove.tap();
  await expect(remove).toBeHidden();
  await expect(target).toBeHidden();
  await expect(neighbor).toBeVisible();
  await app.screenshot("demo-deleted");
}

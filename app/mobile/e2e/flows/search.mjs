import { startDemo, waitForSearchInput } from "./shell.mjs";

export const title = "Expo shell search and empty state";
export const recordVideo = true;

export default async function run(ctx) {
  const { app, expect, platform, id, text } = ctx;
  await startDemo(ctx);
  if (platform === "ios") {
    // The system search tab opens the dock on iPhone.
    await text(/^(搜索|Search|Suchen|Suche|Поиск|Pesquisar|Buscar)$/).tap();
  } else {
    await id("history-search-open").tap();
  }
  const input = await waitForSearchInput(ctx);
  const count = id("history-search-result-count");
  const meeting = id("history-card-demo-6");
  await input.fill("Meeting");
  if (platform === "android") await ctx.device.dismissKeyboard();
  await expect(count).toHaveText(/^1\s/);
  await expect(meeting).toBeVisible();
  await expect(id("history-card-demo-1")).toBeHidden();
  await app.screenshot("search-result");

  await input.fill("no-such-demo-record");
  if (platform === "android") await ctx.device.dismissKeyboard();
  await expect(count).toHaveText(/^0\s/);
  await expect(meeting).toBeHidden();
  await expect(text(/^(空空如也|Nothing here yet|Noch nichts vorhanden|Здесь пока пусто|Nada por aqui ainda)$/)).toBeVisible();
  await app.screenshot("search-empty");
  await id("history-search-close").tap();
  await expect(input).toBeHidden();
  await expect(id("history-card-demo-1")).toBeVisible();
  await app.screenshot("search-restored");
}

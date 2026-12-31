export const title = "Smoothness benchmark - Live search typing and filtering";

export default async function run(ctx) {
  const { expect, platform, id, text, settle } = ctx;
  await expect(id(/history-card-.*/).first()).toBeVisible({ timeout: 15000 });
  if (platform === "ios") {
    await text(/搜索|Search|Поиск|Pesquisar|Buscar/).tap();
  }
  if (platform === "android") {
    await id("history-search-open").tap();
  }
  for (let i = 0; i < 3; i++) {
    await id("history-search-input").tap();
    await id("history-search-input").fill("Meeting");
    await settle(1500);
    await id("history-search-input").clear();
    await id("history-search-input").fill("Clipboard");
    await settle(1500);
    await id("history-search-input").clear();
  }
  await id("history-search-close").tap();
  await settle(1500);
}

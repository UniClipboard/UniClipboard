export const title = "Smoothness benchmark - Live search typing and filtering";

export default async function run(ctx) {
  if (ctx.benchmark) {
    await ctx.tap(ctx.ios ? "history-search-open" : "Search");
    for (let attempt = 0; attempt < 3; attempt++) {
      for (const term of ["123", "998"]) {
        await ctx.query(term);
        await ctx.tap(ctx.ios ? "history-search-clear" : "Clear");
      }
    }
    await ctx.tap(ctx.ios ? "history-search-close" : "Back");
    await ctx.home("D2");
    return;
  }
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

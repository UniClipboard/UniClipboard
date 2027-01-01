export const only = "ios";
export const title = "Return from text selection through detail and reopen the same history card";

export default async function run({ app, expect, id }) {
  const cards = id(/^history-card-/);
  const back = id("detail-back");
  const words = id("word-picker-back");
  const select = id("detail-quick-selectText");
  for (let visit = 0; visit < 2; visit++) {
    await expect(cards).toHaveCount(2);
    // The image was imported last. The older text card supports word selection.
    await cards.nth(1).tap();
    await expect(select).toBeVisible();
    await select.tap();
    await expect(id("word-picker-token-1")).toBeVisible();
    await words.tap();
    await expect(words).toBeHidden();
    await expect(back).toBeVisible();
    await back.tap();
    await expect(back).toBeHidden();
    await expect(id("home-menu")).toBeVisible();
    await expect(cards.nth(1)).toBeVisible();
    await app.screenshot("history-return-" + visit);
  }
}

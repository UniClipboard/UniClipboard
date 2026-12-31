export const only = "ios";
export const title = "Open explicit clipboard upload";

export default async function run(ctx) {
  const { app, id, text } = ctx;
  if (await text(/^(Don’t Allow Paste|Don't Allow Paste|不允许粘贴)$/).isVisible()) await text(/^(Don’t Allow Paste|Don't Allow Paste|不允许粘贴)$/).tap();
  await id("home-add-menu").tap();
  await app.screenshot("issue2738-ios-explicit-menu");
}

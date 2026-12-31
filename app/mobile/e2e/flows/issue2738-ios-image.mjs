export const only = "ios";
export const title = "Original image clipboard intake";

export default async function run(ctx) {
  const { app, expect, id, text } = ctx;
  if (await text(/^(Allow Paste|允许粘贴)$/).isVisible()) await text(/^(Allow Paste|允许粘贴)$/).tap();
  if (await id("home-read-detected-clipboard").isVisible()) await id("home-read-detected-clipboard").tap();
  if (await text(/^(Allow Paste|允许粘贴)$/).isVisible()) await text(/^(Allow Paste|允许粘贴)$/).tap();
  await expect(id(/history-card-.*/).first()).toBeVisible({ timeout: 30000 });
  await app.screenshot("issue2738-ios-image-history");
}

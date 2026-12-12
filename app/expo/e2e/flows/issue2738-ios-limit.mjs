export const only = "ios";
export const title = "Oversized encoded image is terminal";

export default async function run(ctx) {
  const { app, expect, id, text } = ctx;
  if (await text(/^(OK|好)$/).isVisible()) await text(/^(OK|好)$/).tap();
  if (await text(/^(Don’t Allow Paste|Don't Allow Paste|不允许粘贴)$/).isVisible()) await text(/^(Don’t Allow Paste|Don't Allow Paste|不允许粘贴)$/).tap();
  await id("home-read-detected-clipboard").tap();
  if (await text(/^(Allow Paste|允许粘贴)$/).isVisible()) await text(/^(Allow Paste|允许粘贴)$/).tap();
  await expect(text(/.*clipboard image exceeds the size limit.*/)).toBeVisible({ timeout: 30000 });
  await expect(id("home-read-detected-clipboard")).toBeVisible();
  await app.screenshot("issue2738-ios-oversized-image");
}

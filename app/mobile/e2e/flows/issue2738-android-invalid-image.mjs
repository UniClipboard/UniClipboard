export const only = "android";
export const title = "Original image selected MIME failure";

export default async function run(ctx) {
  const { app, expect, id, text } = ctx;
  await id("home-add-fab").tap();
  await expect(text(/Upload clipboard/)).toBeVisible();
  await text(/Upload clipboard/).tap();
  await app.screenshot("issue2738-android-invalid-image");
}

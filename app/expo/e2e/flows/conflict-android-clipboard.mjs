export const fixture = true;
export const only = "android";
export const title = "Read the Android system clipboard from a focused application";

export default async function run(ctx) {
  const { app, expect, text, literal } = ctx;
  await expect(text(new RegExp("^Clipboard: " + literal("CLIPBOARD_TEXT") + "$"))).toBeVisible({ timeout: 15000 });
  await app.screenshot("conflict-clipboard");
}

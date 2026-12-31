export const only = "ios";
export const title = "Explicit original image clipboard upload";

export default async function run(ctx) {
  const { app, text } = ctx;
  await text(/^(Upload Clipboard|上传剪贴板)$/).tap();
  if (await text(/^(Allow Paste|允许粘贴)$/).isVisible()) await text(/^(Allow Paste|允许粘贴)$/).tap();
  await app.screenshot("issue2738-ios-explicit-upload");
}

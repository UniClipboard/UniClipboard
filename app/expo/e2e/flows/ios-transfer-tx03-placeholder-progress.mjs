import { beginTransfer } from "./ios-transfer-set-prefs.mjs";

export const only = "ios";
export const title = "TX-03: Receiving large file renders #1 placeholder card progress without duplicate bottom dock";

export default async function run(ctx) {
  const autoCopy = JSON.parse(ctx.param("AUTO_COPY"));
  await beginTransfer(ctx, autoCopy, true);
  const { app, expect, id, text, literal } = ctx;
  await expect(id("history-receiving-placeholder")).toBeVisible({ timeout: 30000 });
  await expect(id("history-receiving-placeholder-progress")).toBeVisible();
  await expect(id("history-receiving-placeholder-cancel")).toBeVisible();
  await expect(text(new RegExp(".*" + literal("DEVICE_NAME") + ".*"))).toBeVisible();
  await expect(id("home-transfer-dock")).toBeHidden();
  await app.screenshot("tx03-placeholder-in-progress");
  await expect(id("history-receiving-placeholder")).toBeHidden({ timeout: 90000 });
  // Grid cards render the file extension separately.
  const file = id(/^history-card-[a-f0-9]+$/i).filter({ hasText: new RegExp(literal("FILE_STEM")) });
  await expect(file).toBeVisible({ timeout: 15000 });
  if (autoCopy) {
    await expect(id("home-transfer-feedback-copy")).toBeHidden();
    await expect(id("history-card-copy-cta")).toBeHidden();
  } else {
    await expect(id("home-transfer-feedback-copy")).toBeVisible({ timeout: 10000 });
  }
  await app.screenshot("tx03-placeholder-completed");
}

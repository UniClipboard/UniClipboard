import { beginTransfer } from "./ios-transfer-set-prefs.mjs";

export const only = "ios";
export const title = "TX-03: Receiving large file shows bottom dock and transfer sheet without in-grid placeholder card";

export default async function run(ctx) {
  const autoCopy = JSON.parse(ctx.param("AUTO_COPY"));
  await beginTransfer(ctx, autoCopy, true);
  const { app, expect, id, literal } = ctx;
  const dock = id("home-transfer-dock");
  await expect(dock).toBeVisible({ timeout: 30000 });
  await expect(dock).toHaveAccessibleName(
    new RegExp("^(Receiving|正在接收) · .*" + literal("DEVICE_NAME")),
  );
  await expect(id("history-receiving-placeholder")).toBeHidden();
  await expect(id(/^history-card-sending-/)).toBeHidden();
  await app.screenshot("tx03-grid-dock-in-progress");
  await expect(dock).toBeHidden({ timeout: 90000 });
  // Grid cards render the file extension separately.
  const file = id(/^history-card-[a-f0-9]+$/i).filter({ hasText: new RegExp(literal("FILE_STEM")) });
  await expect(file).toBeVisible({ timeout: 15000 });
  if (autoCopy) {
    await expect(id("home-transfer-feedback-copy")).toBeHidden();
    await expect(id("history-card-copy-cta")).toBeHidden();
  } else {
    await expect(id("home-transfer-feedback-copy")).toBeVisible({ timeout: 10000 });
  }
  await app.screenshot("tx03-grid-completed");
}

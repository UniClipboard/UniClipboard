import { sendToDesktop } from "../../../../e2e/mobile-to-desktop/flows/m2d-send-android.mjs";
import { checkpoint, verifyHistory } from "./conflict-history.mjs";

export const title = "Keep the system share open through Relay delivery or explicit send";

async function verifySheet(ctx, screenshot) {
  const { app, expect, id, text, literal } = ctx;
  await expect(id("send-close")).toBeVisible({ timeout: 30000 });
  await expect(text(new RegExp(literal("SHARED_TEXT")))).toBeVisible();
  await expect(text(/Allow Paste|允许粘贴/)).toBeHidden();
  await app.screenshot(screenshot);
}

export default async function run(ctx) {
  const { app, expect, id, param, platform, settle, text } = ctx;
  const scenario = param("CONFLICT_CASE");
  if (!["E2E-01", "E2E-02"].includes(scenario)) throw new Error("Unexpected share scenario");

  // The controller launches the iOS fixture or dispatches Android ACTION_SEND
  // only once this test is running. Do not reopen the shell over the share.
  await checkpoint(ctx, "launch");
  if (platform === "ios") {
    await text(/^Share fixture text$/).tap();
    const unic = text(/^Unic$/);
    await expect(unic).toBeVisible({ timeout: 15000 });
    await settle(3000);
    await app.screenshot("conflict-ios-system-share");
    await unic.tap();
  }
  await verifySheet(ctx, "conflict-send-sheet");
  await checkpoint(ctx, "sheet");

  if (scenario === "E2E-02") {
    await sendToDesktop(ctx, "conflict-sent");
    return;
  }

  await checkpoint(ctx, "relay");
  await verifySheet(ctx, "conflict-after-relay-ack");
  await checkpoint(ctx, "after-relay");
  await id("send-close").tap();
  await expect(id("send-close")).toBeHidden();
  await verifyHistory(ctx, false);
}

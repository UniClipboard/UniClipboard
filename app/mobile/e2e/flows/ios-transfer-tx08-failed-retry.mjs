import { beginTransfer, checkpoint, signal } from "./ios-transfer-set-prefs.mjs";
import { startHistorySend } from "./ios-transfer-tx07-concurrent-cancel.mjs";

export const only = "ios";
export const title = "TX-08: Retry a failed iOS send after the paired peer reconnects";

export default async function run(ctx) {
  await beginTransfer(ctx, true, true);
  const { app, expect, id, literal } = ctx;
  const dock = await startHistorySend(ctx);
  await expect(dock).toHaveAccessibleName(/^(Send failed|发送失败) · /, { timeout: 75000 });
  await expect(id("transfer-retry")).toBeVisible();
  await expect(id(/^history-card-sending-/)).toBeHidden();
  await dock.tap();

  // The dock only opens the sheet. Only a failed send row resubmits the history item.
  const send = id(/^transfer-sheet-row-/)
    .filter({ hasText: new RegExp(literal("FILE_NAME")) })
    .filter({ hasText: /^(Sending to |发送到 )/ });
  const retry = send.getByTestId("transfer-retry");
  await expect(retry).toBeVisible();
  await app.screenshot("tx08-transfer-failed");
  await checkpoint(ctx, "failed", "connected", 75000);
  await retry.tap();
  signal(ctx, "retrying");
  await expect(retry).toBeHidden();
  // The sheet can close between dismissing the failure and publishing the new operation.
  await expect(send.getByText(/^\d+%$/).or(dock).first()).toBeVisible({ timeout: 15000 });
  await expect(id(/^history-card-sending-/)).toBeHidden();
  await app.screenshot("tx08-retry-in-progress");
  await expect(id("transfer-sheet")).toBeHidden({ timeout: 90000 });
  await expect(dock).toBeHidden({ timeout: 90000 });
  await expect(id("transfer-retry")).toBeHidden();
  await app.screenshot("tx08-transfer-recovered");
}

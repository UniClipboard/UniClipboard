import { beginTransfer, signal } from "./ios-transfer-set-prefs.mjs";

export const only = "ios";
export const title = "TX-07: Cancel the receive while the iOS send continues";

export async function sendFromHistory(ctx, viaRelay = false) {
  const { expect, id, literal } = ctx;
  // File cards show the extension in a separate chip. The sheet shows the full name.
  const cards = id(/^history-card-[a-f0-9]+$/i);
  const card = viaRelay ? cards : cards.filter({ hasText: new RegExp(literal("FILE_STEM")) });
  await expect(card).toBeVisible({ timeout: 75000 });
  await card.longPress();
  await id("history-action-sendTo").tap();

  const peer = id(/^send-device-tile-/);
  await expect(peer).toHaveCount(1);
  const ready = viaRelay ? /^Latency Receiver, (Ready via relay|可立即中转发送)$/ : /, (Connected|已连接)$/;
  await expect(peer).toHaveAccessibleName(ready, { timeout: 30000 });
  await ctx.settle(2000);
  await expect(id("send-close")).toBeVisible();
  await peer.tap();
  // Closing before the send session is active cancels the submission.
  await expect(peer).toHaveAccessibleName(
    /, (Sending|发送中|Waiting for confirmation|等待设备确认)/, { timeout: 15000 },
  );
  return peer;
}

export async function startHistorySend(ctx) {
  const { expect, id } = ctx;
  await sendFromHistory(ctx);
  await id("send-close").tap();
  await expect(id("send-close")).toBeHidden();
  await expect(id(/^history-card-sending-/)).toBeHidden();
  const dock = id("home-transfer-dock");
  await expect(dock).toBeVisible({ timeout: 15000 });
  await expect(dock).toHaveAccessibleName(/^(Sending to |发送到 )/);
  signal(ctx, "sending");
  return dock;
}

export default async function run(ctx) {
  await beginTransfer(ctx, true, true);
  const { app, expect, id, literal } = ctx;
  const dock = await startHistorySend(ctx);
  await expect(dock).toHaveAccessibleName(/2 (transfers in progress|项传输进行中)/, { timeout: 30000 });
  await expect(id("history-receiving-placeholder")).toBeHidden();
  await expect(id(/^history-card-sending-/)).toBeHidden();
  await app.screenshot("tx07-concurrent-home");
  await dock.tap();

  const rows = id(/^transfer-sheet-row-/);
  const receive = rows.filter({ hasText: /^(From |来自 )/ });
  const send = rows.filter({ hasText: new RegExp(literal("FILE_NAME")) });
  await expect(rows).toHaveCount(2);
  await expect(send.filter({ hasText: /^(Sending to |发送到 )/ })).toBeVisible();
  await expect(receive).toBeVisible();
  await expect(id("transfer-retry")).toBeHidden();
  await expect(id("transfer-tab-all")).toBeHidden();
  await app.screenshot("tx07-concurrent-sheet");
  await receive.getByTestId(/^transfer-sheet-cancel-/).tap();
  await expect(receive).toBeHidden();
  await expect(rows).toHaveCount(1);
  await expect(send.getByText(/^\d+%$/)).toBeVisible();
  await app.screenshot("tx07-after-cancel-one");
  await expect(id("transfer-sheet")).toBeHidden({ timeout: 90000 });
  await expect(dock).toBeHidden({ timeout: 90000 });
  await expect(id("transfer-retry")).toBeHidden();
  await app.screenshot("tx07-concurrent-completed");
}

import { beginTransfer, signal } from "./ios-transfer-set-prefs.mjs";

export const only = "ios";
export const title = "TX-07: Cancel the receive while the iOS send continues";

export async function startHistorySend(ctx) {
  const { expect, id, literal } = ctx;
  // File cards show the extension in a separate chip. The sheet shows the full name.
  const card = id(/^history-card-[a-f0-9]+$/i).filter({ hasText: new RegExp(literal("FILE_STEM")) });
  await expect(card).toBeVisible({ timeout: 75000 });
  await card.longPress();
  await id("history-action-sendTo").tap();

  const peer = id(/^send-device-tile-/);
  await expect(peer).toHaveCount(1);
  await expect(peer).toHaveAccessibleName(/, (Connected|已连接)$/, { timeout: 30000 });
  await peer.tap();
  // Closing before the send session is active cancels the submission.
  await expect(peer).toHaveAccessibleName(
    /, (Sending|发送中|Waiting for confirmation|等待设备确认)/, { timeout: 15000 },
  );
  await id("send-close").tap();
  await expect(id("send-close")).toBeHidden();
  // VoiceOver may merge the badge into the card's label.
  const sending = card.filter({ has: id(/^history-card-sending-/) })
    .or(card.filter({ hasText: /↑ (Sending|发送中) \d+%/ }));
  await expect(sending).toBeVisible();
  signal(ctx, "sending");
  return sending;
}

export default async function run(ctx) {
  await beginTransfer(ctx, true, true);
  const { app, expect, id, literal } = ctx;
  const sending = await startHistorySend(ctx);
  await expect(id("history-receiving-placeholder")).toBeVisible({ timeout: 30000 });
  await expect(sending).toBeVisible();
  const dock = id("home-transfer-dock");
  await expect(dock).toHaveAccessibleName(/2 (transfers in progress|项传输进行中)/);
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
  await expect(sending).toBeHidden();
  await expect(id("transfer-retry")).toBeHidden();
  await app.screenshot("tx07-concurrent-completed");
}

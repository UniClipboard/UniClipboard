import { beginTransfer, checkpoint } from "./ios-transfer-set-prefs.mjs";
import { sendFromHistory } from "./ios-transfer-tx07-concurrent-cancel.mjs";

export const only = "ios";
export const title = "TX-10: Keep the confirmed Send To result across background Engine release";

export default async function run(ctx) {
  const { app, device, bundleId, expect, id } = ctx;
  const viaRelay = ctx.param("TX_ROUTE") === "relay";
  await beginTransfer(ctx, !viaRelay, !viaRelay);
  const peer = await sendFromHistory(ctx, viaRelay);
  await checkpoint(ctx, "sending", "switch", 30000);
  await app.screenshot("tx10-sending");
  await device.home();
  await checkpoint(ctx, "background", "delivered", 45000);
  await device.openApp(bundleId);
  await expect(id("send-close")).toBeVisible({ timeout: 15000 });
  await app.screenshot("tx10-return");
  const confirmed = viaRelay ? /, (Stored on relay|已暂存中转)$/ : /, (Sent|已发送)$/;
  await expect(peer).toHaveAccessibleName(confirmed, { timeout: 10000 });
  await expect(id("transfer-retry")).toBeHidden();
  await app.screenshot("tx10-confirmed");
}

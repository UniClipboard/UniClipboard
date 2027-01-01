export const only = "ios";
export const title = "Send the seeded image to the paired iOS Simulator";

export default async function run(ctx) {
  const { device, expect, bundleId, id, text, settle } = ctx;
  await device.openApp(bundleId);
  if (await text(/^(Skip|跳过)$/).isVisible()) await text(/^(Skip|跳过)$/).tap();
  if (await id("onboarding-telemetry-decline").isVisible()) await id("onboarding-telemetry-decline").tap();
  await expect(id(/^history-card-[a-f0-9]+$/).first()).toBeVisible({ timeout: 30000 });
  await settle(3000);
  const fromClipboard = process.env.UNIC_IOS_LATENCY_CASE === "p2p_clipboard";
  if (fromClipboard) return sendFromClipboard(ctx);
  await id(/^history-card-[a-f0-9]+$/).first().longPress();
  await expect(id("history-action-sendTo")).toBeVisible({ timeout: 15000 });
  await id("history-action-sendTo").tap();
  const receiver = id(/^send-device-tile-/);
  await expect(receiver).toHaveAccessibleName(/Latency Receiver[\s\S]*(Connected|已连接)/, { timeout: 30000 });
  // The native sheet exposes its children while it is still sliding into place.
  await settle(3000);
  await receiver.tap();
  if (process.env.UNIC_IOS_LATENCY_CASE === "p2p_long") {
    // The paced source cannot finish in 60 seconds. Observe the tile after
    // that boundary and independently require the authenticated receipt.
    await new Promise(resolve => setTimeout(resolve, 61000));
    await expect(receiver).toHaveAccessibleName(/Latency Receiver[\s\S]*(Sending|发送中|Waiting for receipt|等待接收)/,
      { timeout: 2000 });
    await ctx.app.screenshot("still-sending");
  }
  await expect(receiver).toHaveAccessibleName(/Latency Receiver[\s\S]*(Delivered|已送达)/, { timeout: 75000 });
  await ctx.app.screenshot("sent");
}

// Exercise a real commit without opening Send To. The simulator clipboard
// contains only the generated PNG copied from this isolated history.
async function sendFromClipboard({ app, device, bundleId, expect, id, text, settle }) {
  await id(/^history-card-[a-f0-9]+$/).first().tap();
  await expect(id("detail-copy")).toBeVisible();
  await id("detail-copy").tap();
  // A previous synthetic run can leave an item from an older installation.
  // Use the one-time system prompt, without changing paste permissions.
  const allow = text(/^(Allow Paste|允许粘贴)$/);
  await expect(text(/^(Allow Paste|允许粘贴|Copied|已复制)$/)).toBeVisible({ timeout: 15000 });
  if (await allow.isVisible()) await allow.tap();
  await expect(id("detail-copy")).toHaveAccessibleName(/Copied|已复制/);
  await id("detail-back").tap();
  await expect(id("home-add-menu")).toBeVisible();
  await id("home-add-menu").tap();
  await settle(650);
  await id("home-add-action-clipboard").tap();
  const dock = id("transfer-dock");
  await expect(dock).toBeVisible({ timeout: 10000 });
  await app.screenshot("clipboard-dock");
  await device.home();
  await device.openApp(bundleId);
  await expect(dock).toBeVisible();
  await dock.tap();
  await expect(text(/Latency Receiver/)).toBeVisible();
  await expect(text(/Delivered|已送达/)).toBeHidden();
  await app.screenshot("transfer-after-resume");
  const delivered = text(/Delivered|已送达/);
  await expect(delivered).toBeVisible({ timeout: 40000 });
  // A disappearing dock used to tear down the sheet during its exit animation.
  await settle(1200);
  await app.screenshot("sent");
  await expect(delivered).toBeVisible({ timeout: 1500 });
  await expect(text(/Latency Receiver/)).toBeVisible();
}

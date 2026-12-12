export const only = "ios";
export const title = "Send the seeded image to the paired iOS Simulator";

export default async function run(ctx) {
  const { device, expect, bundleId, id, text, settle } = ctx;
  await device.openApp(bundleId);
  if (await text(/^(Skip|跳过)$/).isVisible()) await text(/^(Skip|跳过)$/).tap();
  if (await id("onboarding-telemetry-decline").isVisible()) await id("onboarding-telemetry-decline").tap();
  await expect(id(/^history-card-[a-f0-9]+$/).first()).toBeVisible({ timeout: 30000 });
  await settle(3000);
  await id(/^history-card-[a-f0-9]+$/).first().longPress();
  await expect(id("history-action-sendTo")).toBeVisible({ timeout: 15000 });
  await id("history-action-sendTo").tap();
  const receiver = id(/^send-device-tile-/);
  await expect(receiver).toHaveAccessibleName(/^Latency Receiver, (Connected|已连接)$/, { timeout: 30000 });
  // The native sheet exposes its children while it is still sliding into place.
  await settle(3000);
  await receiver.tap();
  await expect(receiver).toHaveAccessibleName(/^Latency Receiver, (Sent|已发送)$/, { timeout: 75000 });
  await ctx.app.screenshot("sent");
}

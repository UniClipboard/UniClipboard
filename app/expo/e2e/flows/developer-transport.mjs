import { deepStrictEqual } from "node:assert/strict";
import { readFileSync } from "node:fs";
import { openSettings, startDemo } from "./shell.mjs";

export const title = "Developer transport switches keep unrelated settings stable";
export const recordVideo = true;

export default async function run(ctx) {
  const { app, screen, expect, platform, id, text, tapSwitch } = ctx;
  await startDemo(ctx);
  await openSettings(ctx);
  // The last row can be partially visible behind the floating iOS tab bar.
  await screen.scrollTo("bottom");
  await expect(id("developer")).toBeVisible();
  await id("developer").tap();

  const enabled = id("developer-transport-enabled");
  const p2p = id("developer-transport-p2p");
  const cloud = id("developer-transport-cloud");
  const lan = id("developer-transport-lan");
  // SwiftUI forwards the read-only row ID to both labels. Track its unique demo value.
  const monitor = platform === "ios"
    ? text(/^120 Hz · 8\.33 ms$/)
    : id("developer-smoothness-refresh-rate");
  await expect(enabled).toBeVisible();
  await expect(enabled).not.toBeChecked();
  await ctx.settle(1500);
  const firstSwitch = await enabled.boundingBox();
  if (!firstSwitch) throw new Error("Missing policy switch bounds");
  await tapSwitch(enabled);
  await expect(enabled).toBeChecked();
  await expect(text(/\+\s*Cloud\s*\+\s*(LAN|局域网直连)/)).toBeVisible();
  deepStrictEqual(await enabled.boundingBox(), firstSwitch, "Full route summary moved the switches");
  await app.screenshot("developer-all-channels");
  await expect(p2p).toBeChecked();
  await tapSwitch(p2p);
  await expect(p2p).not.toBeChecked();
  await expect(cloud).toBeChecked();
  await expect(lan).toBeChecked();
  await expect(text(/^Cloud \+ (LAN|局域网直连)/)).toBeVisible();
  deepStrictEqual(await enabled.boundingBox(), firstSwitch, "Shorter route summary moved the switches");
  await screen.scrollUntilVisible(monitor, { direction: "down" });
  await expect(monitor).toBeVisible();
  await expect(lan).toBeVisible();
  const beforeImage = await monitor.screenshot("smoothness-before");
  const before = await monitor.boundingBox();
  if (!before) throw new Error("Missing smoothness row bounds");
  await app.screenshot("developer-cloud-and-lan");

  await tapSwitch(lan);
  // Do not poll past a transient, page-wide disabled state.
  if (!(await p2p.isEnabled())) throw new Error("An unrelated channel was disabled while saving");
  await app.screenshot("developer-lan-tapped");
  await expect(lan).not.toBeChecked();
  await expect(cloud).toBeChecked();
  await expect(p2p).toBeEnabled();
  await expect(p2p).not.toBeChecked();
  await expect(monitor).toBeVisible();
  deepStrictEqual(await monitor.boundingBox(), before, "Transport switch moved the smoothness row");
  const afterImage = await monitor.screenshot("smoothness-after");
  // Locator screenshots contain just the row, encoded from pixels without device metadata.
  if (!readFileSync(beforeImage).equals(readFileSync(afterImage))) {
    throw new Error("Transport switch changed the smoothness row pixels");
  }
  await screen.scrollUntilVisible(enabled, { direction: "up" });
  await expect(text(/^Cloud$/)).toBeVisible();
  await app.screenshot("developer-cloud-only");

  // Compose exposes the toggleable parent even when the switch is disabled.
  if (platform === "ios") await expect(cloud).toBeDisabled();
  else await tapSwitch(cloud);
  await expect(cloud).toBeChecked();
  await tapSwitch(lan);
  await expect(lan).toBeChecked();
  await expect(cloud).toBeEnabled();
  await id("developer-transport-reset").tap();
  await screen.scrollUntilVisible(enabled, { direction: "up" });
  await expect(enabled).not.toBeChecked();
  await expect(p2p).toBeChecked();
  await expect(cloud).toBeChecked();
  await expect(lan).toBeChecked();
  await app.screenshot("developer-restored");
}

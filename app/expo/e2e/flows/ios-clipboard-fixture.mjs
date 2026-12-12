import { execFileSync } from "node:child_process";
import { setTimeout as delay } from "node:timers/promises";
import { clipboard as clipboardBundleId, inspectDevice } from "../../../../e2e/mobile/device.mjs";

export const fixture = true;
export const only = "ios";
export const title = "ios-clipboard-fixture";

const samples = new Map([
  ["clipboard-fixture-clear", ""],
  ["clipboard-fixture-permission", "Unic Mobile Permission E2E"],
  ["clipboard-fixture-confirmed", "Unic Mobile Confirmed E2E"],
  ["clipboard-fixture-automatic", "Unic Mobile E2E"],
]);

export default async function clipboard(ctx, action = ctx.param("CLIPBOARD_FIXTURE_ACTION")) {
  const { deviceId } = ctx.device.unstable_raw;
  const sample = samples.get(action);
  if (sample === undefined) throw new Error("Unknown iOS clipboard fixture action");
  inspectDevice("ios", deviceId);
  const io = { encoding: "utf8", stdio: ["ignore", "pipe", "pipe"] };
  try {
    const args = sample ? ["-clipboardText", sample] : [];
    execFileSync("xcrun", [
      "simctl", "launch", "--terminate-running-process", deviceId, clipboardBundleId, ...args,
    ], { ...io, timeout: 20000 });
    const deadline = Date.now() + 15000;
    do {
      if (execFileSync("xcrun", ["simctl", "pbpaste", deviceId], { ...io, timeout: 3000 }) === sample) return;
      await delay(200);
    } while (Date.now() < deadline);
  } catch {
    throw new Error("Could not launch or read back the iOS clipboard fixture");
  }
  throw new Error("The iOS clipboard fixture did not publish the expected sample");
}

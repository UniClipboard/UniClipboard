import { execFileSync } from "node:child_process";
import { setTimeout as delay } from "node:timers/promises";
import { clipboard as clipboardBundleId, inspectDevice } from "../../../../e2e/mobile/device.mjs";

export const fixture = true;
export const only = "ios";
export const title = "ios-clipboard-fixture";

const fixtureFailures = new Set([
  "IOS_CLIPBOARD_FIXTURE_DEVICE_CHECK_FAILED", "IOS_CLIPBOARD_FIXTURE_LAUNCH_FAILED",
  "IOS_CLIPBOARD_FIXTURE_READ_FAILED", "IOS_CLIPBOARD_FIXTURE_SAMPLE_MISMATCH",
  "IOS_CLIPBOARD_FIXTURE_UNKNOWN_ACTION",
]);

export function clipboardFailureCode(error) {
  return fixtureFailures.has(error?.message) ? error.message : undefined;
}

const samples = new Map([
  ["clipboard-fixture-clear", ""],
  ["clipboard-fixture-permission", "Unic Mobile Permission E2E"],
  ["clipboard-fixture-confirmed", "Unic Mobile Confirmed E2E"],
  ["clipboard-fixture-automatic", "Unic Mobile E2E"],
]);

export default function clipboard(ctx, action = ctx.param("CLIPBOARD_FIXTURE_ACTION")) {
  return seedIOSClipboard(ctx.device.unstable_raw.deviceId, action);
}

export async function seedIOSClipboard(deviceId, action) {
  const sample = samples.get(action);
  if (sample === undefined) throw new Error("IOS_CLIPBOARD_FIXTURE_UNKNOWN_ACTION");
  try {
    inspectDevice("ios", deviceId);
  } catch {
    // A busy host can time out listing booted devices. Recheck the same
    // simulator once before launch. Never repeat a pasteboard write.
    try {
      inspectDevice("ios", deviceId);
    } catch {
      throw new Error("IOS_CLIPBOARD_FIXTURE_DEVICE_CHECK_FAILED");
    }
  }
  const io = { encoding: "utf8", stdio: ["ignore", "pipe", "pipe"] };
  try {
    const args = sample ? ["-clipboardText", sample] : [];
    execFileSync("xcrun", [
      "simctl", "launch", "--terminate-running-process", deviceId, clipboardBundleId, ...args,
    ], { ...io, timeout: 60000 });
  } catch {
    throw new Error("IOS_CLIPBOARD_FIXTURE_LAUNCH_FAILED");
  }
  const deadline = Date.now() + 30000;
  let readbackSucceeded = false;
  do {
    try {
      const observed = execFileSync("xcrun", ["simctl", "pbpaste", deviceId], { ...io, timeout: 10000 });
      if (observed === sample) return;
      readbackSucceeded = true;
    } catch {
      // A hosted simulator can be busy during app startup. Poll the readback
      // without relaunching the fixture or repeating the clipboard write.
    }
    await delay(250);
  } while (Date.now() < deadline);
  throw new Error(readbackSucceeded ? "IOS_CLIPBOARD_FIXTURE_SAMPLE_MISMATCH" : "IOS_CLIPBOARD_FIXTURE_READ_FAILED");
}

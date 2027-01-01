import { setTimeout as delay } from "node:timers/promises";
import { pathToFileURL } from "node:url";
import { test } from "@e2e-dev/mobile";
import { expect, secrets } from "e2e";
import { clipboard, shell } from "./device.mjs";

const flow = await import(pathToFileURL(process.env.UNIC_FLOW).href);
const bundleId = flow.fixture ? clipboard : shell[process.env.E2E_PLATFORM];

function param(name) {
  const value = process.env[name];
  if (!value) throw new Error("Missing flow variable " + name);
  return value;
}

async function tapSwitch(locator) {
  await expect(locator).toBeVisible();
  const box = await locator.boundingBox();
  if (!box) throw new Error("Switch has no bounds");
  // A SwiftUI switch exposes its full label row. On iPad a percentage
  // falls on whitespace to the left of the fixed-width control.
  const x = process.env.E2E_PLATFORM === "ios" ? box.width - Math.min(24, box.width / 2) : box.width * 0.91;
  await locator.tap({ position: { x: Math.floor(x), y: Math.floor(box.height / 2) } });
}

// Only for idempotent actions that re-read the current state before tapping.
async function retry(limit, fn) {
  for (let n = 0; ; n++) {
    try { return await fn(); }
    catch (error) {
      if (n >= limit) throw error;
      console.warn("Repeating a guarded UI action", n + 1);
    }
  }
}

test(flow.title, async ({ app, screen, device }) => {
  const { platform, deviceId } = device.unstable_raw;
  if (deviceId !== process.env.E2E_DEVICE || platform !== process.env.E2E_PLATFORM ||
      (flow.only && platform !== flow.only)) throw new Error("Incorrect flow target");

  await flow.default({
    app, screen, device, platform, bundleId, expect, secrets, param, retry, tapSwitch,
    id: value => screen.getByTestId(value),
    text: pattern => screen.getByText(pattern).first(),
    literal: name => param(name).replace(/[.*+?^${}()|[\]\\]/g, "\\$&"),
    async settle(timeout) {
      const end = Date.now() + timeout;
      let previous = await screen.tree();
      while (Date.now() < end) {
        await delay(180);
        const current = await screen.tree();
        if (previous === current) return;
        previous = current;
      }
    },
  });
});

import { captureIOSPixels } from "../../../../e2e/mobile/device.mjs";
import { join } from "node:path";
import { writeFileSync } from "node:fs";
import { setTimeout as delay } from "node:timers/promises";

export const only = "ios";
export const title = "iPhone floating tabs across directed transitions and reselection";

export default async function run({ device, expect, id, param, screen }) {
  const tabs = ["Clipboard", "Devices", "Preferences"].map(key => id("main-tab-" + key));
  const destinations = ["home-menu", "devices-join", "settings-auto-apply"];
  const viewport = await device.viewport();
  const frames = [];
  const folder = param("PIXEL_OUTPUT");
  const capture = name => captureIOSPixels(device.unstable_raw.deviceId, join(folder, name + ".png"));
  const toggle = id("settings-auto-apply");
  let toggleBox;
  await expect(tabs[0]).toBeVisible({ timeout: 30000 });
  await expect(id(/^main-tab-/)).toHaveCount(tabs.length);
  // Euler circuit over the six directed edges. Reselect each root once.
  for (const target of [0, 0, 1, 1, 2, 2, 0, 2, 1, 0]) {
    if (frames.length) await tabs[target].tap();
    await expect(id(destinations[target])).toBeVisible();
    // Sample after the native selection spring and the pressed state finish.
    await delay(2000);
    const boxes = [];
    for (const tab of tabs) boxes.push(await tab.boundingBox());
    capture("root-" + frames.length);
    const exerciseToggle = target === 2 && !toggleBox;
    if (exerciseToggle) toggleBox = await toggle.boundingBox();
    frames.push({ target, boxes });
    writeFileSync(join(folder, "bounds.json"), JSON.stringify({ viewport, frames, toggleBox }), { mode: 0o600 });
    if (exerciseToggle) {
      const original = await toggle.isChecked();
      for (const [name, checked] of [["changed", !original], ["restored", original]]) {
        const { x, y, width, height } = toggleBox;
        // Tap the exposed end of the track, clear of the draggable thumb.
        await screen.tapAt({ x: Math.round(x + width - (checked ? 12 : 50)), y: Math.round(y + height / 2) });
        if (checked) await expect(toggle).toBeChecked();
        else await expect(toggle).not.toBeChecked();
        await delay(2000);
        capture(name);
      }
    }
  }
}

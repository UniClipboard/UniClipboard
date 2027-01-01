import { withIOSKeyboardObservation } from "../../../../e2e/mobile/device.mjs";

export const only = "ios";
export const title = "Keyboard trial distinguishes recent observations from current permissions";
export const recordVideo = true;

// Run after setup on the fresh development simulator. All observations
// come from fixture files, never an asserted system permission.
export default async function run(ctx) {
  const { app, device, screen, id, expect, settle, bundleId } = ctx;
  const input = id("keyboard-try-input");
  const status = id("keyboard-observation");
  const waiting = /切换到 Unic 验证|Switch to Unic to check/;
  const recent = /近期检测到|detected recently/;
  const unknown = /无法确认完全访问|could not be verified/;
  const entry = screen.getByRole("button", { name: /^(键盘|Keyboard)$/ });
  await withIOSKeyboardObservation(device.unstable_raw.deviceId, async fixture => {
    await expect(id("main-tab-Preferences")).toBeVisible({ timeout: 20000 });
    await id("main-tab-Preferences").tap();
    // A partially visible row at the top can tap the system status bar.
    // Start from the bottom and bring the row clear of both floating bars.
    await expect(id("settings-auto-push")).toBeVisible();
    await screen.scrollTo("bottom");
    await settle(600);
    const { height } = await device.viewport();
    for (let step = 0; step < 5; step++) {
      const box = await entry.isVisible() ? await entry.boundingBox() : null;
      if (box && box.y >= 80 && box.y + box.height <= height - 100) break;
      if (step === 4) throw new Error("Keyboard entry is under a floating bar");
      await screen.swipe({ from: { x: "50%", y: "33%" }, to: { x: "50%", y: "55%" }, duration: 800 });
      await settle(500);
    }
    await app.screenshot("keyboard-entry");
    const open = async () => {
      await entry.tap();
      await expect(input).toBeVisible();
      await screen.swipe({ from: { x: "50%", y: "78%" }, to: { x: "50%", y: "32%" }, duration: 500 });
      await settle(500);
      await expect(status).toHaveText(waiting);
    };
    for (const [name, setup, expected] of [
      ["expired", () => fixture.record(-90000), waiting],
      ["future", () => fixture.record(600000), unknown],
      ["malformed", fixture.malformed, unknown],
      ["negative", () => fixture.record(0, false), unknown],
      ["locked", () => { fixture.record(0); fixture.lock(); }, unknown],
      ["fresh", () => fixture.record(0), recent],
    ]) {
      await open();
      setup();
      await input.tap();
      await settle(1500);
      await expect(status).toHaveText(expected);
      await app.screenshot("keyboard-" + name);
      fixture.unlock();
      if (name === "fresh") {
        fixture.malformed();
        await input.fill("Trial");
        await settle(1200);
        await expect(status).toHaveText(recent);
        fixture.record(0);
        await device.home();
        await device.openApp(bundleId);
        await expect(status).toHaveText(waiting);
        await app.screenshot("keyboard-after-return");
      }
      await id("BackButton").tap();
      await expect(entry).toBeVisible();
      await settle(400);
    }
  });
}

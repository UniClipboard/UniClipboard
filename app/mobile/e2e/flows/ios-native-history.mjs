import { execFileSync } from "node:child_process";
import { doubleTapIOS, observeIOSHistory, tapIOSEdge } from "../../../../e2e/mobile/device.mjs";
import clipboard from "./ios-clipboard-fixture.mjs";
import verifyWelcome from "../perf/flows/welcome-memory.mjs";
import allowPaste from "./live-paste-access.mjs";

export const only = "ios";
export const title = "iOS first run, floating controls and persistent history";
export const recordVideo = true;

// Same front-door actions on Expo and Swift. The isolated clipboard fixture
// must already be installed by the live suite on this simulator.
export default async function run(ctx) {
  const { app, expect, id, text, device, bundleId, settle } = ctx;
  const shot = async name => { await settle(650); await app.screenshot(name); };
  const tap = async key => {
    const button = id(key);
    await expect(button).toBeVisible({ timeout: 20000 });
    await button.tap();
  };
  await verifyWelcome(ctx);
  await shot("welcome");
  await tap("onboarding-next");
  await shot("sync");
  await tap("onboarding-next");
  await expect(id("onboarding-skip")).toBeVisible();
  await shot("system");
  await tap("onboarding-start-config");
  await expect(id("onboarding-pair-later")).toBeVisible({ timeout: 30000 });
  await shot("config");
  await tap("onboarding-pair-later");
  await shot("caps");
  await tap("onboarding-caps-done");
  await shot("ready");
  await tap("onboarding-finish");
  await shot("consent");
  await tap("onboarding-telemetry-decline");
  const card = id(/^history-card-/).first();
  await expect(id("home-add-menu")).toBeVisible({ timeout: 30000 });
  await expect(card).toBeHidden();
  await shot("home");
  await tap("home-add-menu");
  for (const action of ["sync", "camera", "image", "file", "clipboard"]) {
    await expect(id("home-add-action-" + action)).toBeVisible();
  }
  await shot("add");
  await tap("home-add-menu");
  await expect(id("home-add-action-clipboard")).toBeHidden();
  await text(/^(Devices|设备)$/).tap();
  await expect(id("devices-join")).toBeVisible();
  await shot("devices");
  await tap("devices-join");
  await expect(id("devices-other-enter")).toBeVisible();
  await shot("join");
  await tap("devices-other-enter");
  await expect(id("devices-join-input")).toBeVisible();
  await shot("enter");
  await tapIOSEdge(ctx, "devices-pairing-back");
  await expect(id("devices-join-input")).toBeHidden();
  await tap("devices-other-enter");
  await expect(id("devices-join-input")).toBeVisible();
  await tapIOSEdge(ctx, "devices-pairing-close", true);
  await expect(id("devices-other-enter")).toBeHidden();
  await expect(id("devices-join-input")).toBeHidden();
  await text(/^(Settings|设置)$/).tap();
  await expect(id("settings-auto-push")).toBeVisible();
  await shot("settings");
  await text(/^(Clipboard|剪贴板)$/).tap();
  await allowPaste(ctx);
  await text(/^(Settings|设置)$/).tap();
  await expect(id("settings-auto-push")).not.toBeChecked();
  await clipboard(ctx, "clipboard-fixture-automatic");
  await device.openApp(bundleId);
  await tap("home-add-menu");
  await settle(600);
  await tap("home-add-action-clipboard");
  await expect(text(/^(Allow Paste|允许粘贴)$|.*Unic Mobile E2E.*/)).toBeVisible({ timeout: 25000 });
  if (await text(/^(Allow Paste|允许粘贴)$/).isVisible()) await text(/^(Allow Paste|允许粘贴)$/).tap();
  await expect(card).toBeVisible({ timeout: 20000 });
  await shot("saved");
  await device.home();
  await device.openApp(bundleId);
  await expect(card).toBeVisible();
  await app.restart();
  await expect(card).toBeVisible({ timeout: 20000 });
  await expect(id("setup-start-clean")).toBeHidden();
  await tap("history-search-open");
  const input = id("history-search-input");
  await expect(input).toBeVisible();
  await shot("search");
  await input.fill("absent4518");
  await expect(id("history-search-result-count")).toHaveText(/^0\s/);
  await expect(card).toBeHidden();
  await input.fill("Unic Mobile");
  await expect(card).toBeVisible();
  await shot("filtered");
  const simulator = device.unstable_raw.deviceId;
  const single = await observeIOSHistory(simulator, () => card.tap());
  const release = single.find(step => step.event === "tap");
  const detail = single.find(step => step.event === "detail");
  if (!release || !detail || detail.ms - release.ms >= 340) throw new Error("Single tap delayed");
  await expect(text(/^Unic Mobile E2E$/)).toBeVisible();
  await shot("record");
  const star = id("detail-star");
  await expect(star).not.toBeSelected();
  await tapIOSEdge(ctx, "detail-star", true);
  await expect(star).toBeSelected();
  await shot("star-edge");
  await tapIOSEdge(ctx, "detail-star");
  await expect(star).not.toBeSelected();
  await tap("detail-quick-sendTo");
  await expect(text(/^(No devices yet|暂无设备)$/)).toBeVisible();
  await expect(id("send-resend-item")).toBeHidden();
  await shot("send");
  const refresh = await observeIOSHistory(simulator, () => tapIOSEdge(ctx, "send-refresh"));
  if (refresh.filter(step => step.event === "sendRefresh").length !== 1) throw new Error("Refresh edge missed");
  await expect(id("send-close")).toBeVisible();
  await tap("send-close");
  await tap("detail-back");
  await tap("history-search-close");
  await expect(input).toBeHidden();
  await clipboard(ctx, "clipboard-fixture-confirmed");
  await device.openApp(bundleId);
  await expect(card).toBeVisible();
  await settle(800);
  const events = await observeIOSHistory(simulator, () => doubleTapIOS(device, card));
  if (!events.some(step => step.event === "double") ||
      events.filter(step => step.event === "copy").length !== 1 ||
      events.some(step => ["open", "detail", "detailImage"].includes(step.event)) ||
      events.filter(step => step.event === "copied").length !== 1 ||
      execFileSync("xcrun", ["simctl", "pbpaste", simulator], { encoding: "utf8" }) !== "Unic Mobile E2E") {
    throw new Error("Double tap must copy once without entering detail");
  }
  await expect(id("detail-back")).toBeHidden();
  await app.screenshot("double-tap-copy");
  const held = await observeIOSHistory(simulator, () => card.longPress({ duration: 500 }));
  if (!held.some(step => step.event === "hold") || held.some(step => ["open", "copy"].includes(step.event))) {
    throw new Error("Hold must open only the menu");
  }
  await expect(id("history-action-select")).toBeVisible();
  await shot("context");
  await tapIOSEdge(ctx, "history-top-pin", true);
  await expect(id("history-context-close")).toBeHidden();
  await settle(650);
  await card.longPress({ duration: 500 });
  await expect(id("history-top-pin")).toHaveAccessibleName(/^(取消置顶|Unpin)$/);
  await shot("pin-edge");
  await tapIOSEdge(ctx, "history-top-pin");
  await expect(id("history-context-close")).toBeHidden();
  await settle(650);
  await card.longPress({ duration: 500 });
  await expect(id("history-top-pin")).toHaveAccessibleName(/^(置顶|Pin)$/);
  await tap("history-action-select");
  await expect(id("history-batch-delete")).toBeEnabled();
  await shot("selection");
  await tap("history-select-done");
  await expect(id("history-batch-delete")).toBeHidden();
  await expect(card).toBeVisible();
}

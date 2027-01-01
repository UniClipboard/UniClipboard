import { doubleTapIOS, observeIOSHistory } from "../../../../e2e/mobile/device.mjs";
import allowPaste from "./live-paste-access.mjs";
import clipboard from "./ios-clipboard-fixture.mjs";

export const only = "ios";
export const title = "iPad rail, persistent history, detail and search";
export const recordVideo = true;

export default async function run(ctx) {
  const { app, expect, id, text, device, bundleId, settle } = ctx;
  const tabs = ["Clipboard", "Devices", "Preferences"].map(key => id("main-tab-" + key));
  const title = id("tablet-section-title");
  const all = /^(全部记录|All items)$/;
  const checkTabs = async (viewport, heading) => {
    await expect(title).toHaveText(heading);
    const bounds = [];
    for (const tab of tabs) {
      await expect(tab).toBeVisible();
      const box = await tab.boundingBox();
      if (!box || box.height < 44 || box.width < 44 || box.y > 100) {
        throw new Error("An iPad tab is too small or outside the header");
      }
      bounds.push(box);
    }
    const [first, middle, last] = bounds;
    if (Math.abs(first.x + last.x + last.width - viewport.width) > 4 ||
        first.x + first.width > middle.x + 1 || middle.x + middle.width > last.x + 1) {
      throw new Error("The three iPad navigation buttons must form a centered group");
    }
    const add = await id("home-add-menu").boundingBox();
    if (!add || add.x > 50 || viewport.height - add.y > 120) throw new Error("Add moved away from the lower left");
  };
  const card = id(/^history-card-/).first();
  const preview = id("workspace-preview");
  const empty = id("workspace-placeholder");
  const shot = async name => { await settle(500); await app.screenshot(name); };
  await expect(id("rail-all")).toBeVisible({ timeout: 30000 });
  const portrait = await device.viewport();
  if (portrait.width >= portrait.height || portrait.width < 600) throw new Error("Start with a portrait iPad");
  const narrow = portrait.width < 784;
  if (narrow) await expect(empty).toBeHidden();
  else await expect(empty).toBeVisible();
  await expect(card).toBeHidden();
  await checkTabs(portrait, all);
  await shot("tablet-empty");
  await tabs[1].tap();
  await expect(id("devices-join")).toBeVisible();
  await checkTabs(portrait, /^(设备|Devices)$/);
  await shot("tablet-devices");
  await tabs[2].tap();
  await expect(id("settings-auto-push")).toBeVisible();
  await checkTabs(portrait, /^(设置|Settings)$/);
  await shot("tablet-settings");
  await tabs[0].tap();
  await checkTabs(portrait, all);
  const add = id("home-add-menu");
  const closed = await add.boundingBox();
  await add.tap();
  await expect(id("home-add-action-clipboard")).toBeVisible();
  await expect(tabs[0]).toBeHidden();
  await shot("tablet-add");
  const opened = await add.boundingBox();
  if (!closed || !opened || ["x", "y", "width", "height"].some(k => Math.abs(opened[k] - closed[k]) > 1)) {
    throw new Error("Opening the menu moved or enlarged the Add control");
  }
  await add.tap();
  await expect(id("home-add-action-clipboard")).toBeHidden();
  await allowPaste(ctx);
  await clipboard(ctx, "clipboard-fixture-automatic");
  await device.openApp(bundleId);
  await id("home-add-menu").tap();
  await settle(550);
  await id("home-add-action-clipboard").tap();
  await expect(text(/^(Allow Paste|允许粘贴)$|.*Unic Mobile E2E.*/)).toBeVisible({ timeout: 25000 });
  const allow = text(/^(Allow Paste|允许粘贴)$/);
  if (await allow.isVisible()) await allow.tap();
  await expect(card).toBeVisible({ timeout: 20000 });
  await shot("tablet-grid");
  const taps = await observeIOSHistory(device.unstable_raw.deviceId, () => doubleTapIOS(device, card));
  if (taps.some(step => ["open", "detail", "detailImage"].includes(step.event)) ||
      taps.filter(step => step.event === "copied").length !== 1) throw new Error("iPad double tap changed selection");
  await expect(preview).toBeHidden();
  await expect(id("detail-back")).toBeHidden();
  await card.tap();
  if (narrow) {
    await expect(id("detail-back")).toBeVisible();
    await expect(preview).toBeHidden();
    await shot("tablet-sheet");
  }
  await device.setOrientation("landscape-left");
  await settle(1000);
  const landscape = await device.viewport();
  if (landscape.width <= portrait.width) throw new Error("iPad did not rotate");
  await expect(preview).toHaveText("Unic Mobile E2E");
  await expect(empty).toBeHidden();
  await expect(card).toBeVisible();
  await expect(id("detail-back")).toBeHidden();
  await checkTabs(landscape, all);
  await shot("tablet-selected");
  await id("rail-image").tap();
  await expect(card).toBeHidden();
  await expect(preview).toBeHidden();
  await expect(empty).toBeVisible();
  await checkTabs(landscape, /^(图片|Images?)$/);
  await shot("tablet-no-images");
  await id("rail-text").tap();
  await expect(card).toBeVisible();
  await checkTabs(landscape, /^(文本|Text)$/);
  await id("history-search-open").tap();
  const input = id("history-search-input");
  await expect(input).toBeVisible();
  await expect(tabs[0]).toBeHidden();
  await expect(id("home-add-menu")).toBeHidden();
  await input.fill("absent4518");
  await expect(card).toBeHidden();
  await expect(preview).toBeHidden();
  await input.fill("Unic Mobile");
  await expect(card).toBeVisible();
  await card.tap();
  await expect(preview).toHaveText("Unic Mobile E2E");
  await shot("tablet-search");
  await id("history-search-close").tap();
  await expect(input).toBeHidden();
  await expect(id("workspace-copy")).toBeEnabled();
  await expect(id("home-add-menu")).toBeVisible();
  await device.setOrientation("portrait");
  await settle(1000);
  if (narrow) {
    await expect(id("detail-back")).toBeVisible();
    await expect(preview).toBeHidden();
    await id("detail-back").tap();
    await expect(card).toBeVisible();
  } else {
    await expect(preview).toHaveText("Unic Mobile E2E");
    await expect(id("detail-back")).toBeHidden();
  }
  await checkTabs(portrait, all);
  await shot("tablet-portrait-return");
  await app.restart();
  await expect(card).toBeVisible({ timeout: 20000 });
  if (narrow) await expect(empty).toBeHidden();
  else await expect(empty).toBeVisible();
  await expect(preview).toBeHidden();
}

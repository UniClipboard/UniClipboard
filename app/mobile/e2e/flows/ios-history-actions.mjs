import { execFileSync } from "node:child_process";
import { setTimeout as delay } from "node:timers/promises";
import { doubleTapIOS, observeIOSHistory, stageIOSShare } from "../../../../e2e/mobile/device.mjs";

export const only = "ios";
export const title = "History actions, complete links and image files";
export const recordVideo = true;

// ios-list leaves the disposable installation in list mode with no records.
export default async function run(ctx) {
  const { device, bundleId, app, expect, id, screen } = ctx;
  const simulator = device.unstable_raw.deviceId;
  const rows = id(/^history-row-/);
  const first = rows.first();
  const close = id("send-close");
  const back = id("detail-back");
  const count = id("history-search-result-count");
  const input = id("history-search-input");
  const board = () => execFileSync("xcrun", ["simctl", "pbpaste", simulator]);
  const receive = async (entry, payload) => {
    await device.home();
    stageIOSShare(simulator, entry, payload);
    await device.openApp(bundleId);
    await expect(close).toBeVisible({ timeout: 20000 });
    await delay(550);
    await close.tap();
    await expect(close).toBeHidden();
    await expect(first).toBeVisible();
    await delay(450);
  };
  await app.restart();
  await expect(id("home-add-menu")).toBeVisible({ timeout: 20000 });
  const address = "https://example.invalid/" + "x".repeat(820);
  for (const suffix of ["/complete", " other text"]) {
    await receive({ kind: "text", text: address + suffix });
    await first.tap();
    await expect(back).toBeVisible();
    const browser = id("detail-open-browser");
    if (suffix.startsWith("/")) {
      await expect(browser).toBeVisible();
    } else {
      await delay(500);
      await expect(browser).toBeHidden();
    }
    await back.tap();
  }
  const file = name => ({ kind: "file", name, mime: "application/octet-stream" });
  const png = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAABQAAAAUCAIAAAAC64paAAAAGklEQVR4nGMQ760lGzGMah7VPKp5VPPAagYAoYHDoE3sKiAAAAAASUVORK5CYII=", "base64");
  await receive(file("sample-picture.bin"), png);
  await expect(rows.filter({ hasText: /sample-picture/ })).toBeVisible();
  await first.tap();
  await expect(id("detail-image")).toBeVisible();
  await expect(id("detail-quick-saveFile")).toBeVisible();
  await expect(id("detail-copy")).toBeEnabled();
  await app.screenshot("file-image-detail");
  await id("detail-copy").tap();
  await expect(id("detail-copy")).toHaveText(/^(Copied|已复制)$/);
  await app.screenshot("file-image-copied");
  await back.tap();
  await receive(file("sample-broken.png"), png.subarray(0, 33));
  await receive(file("sample-archive.zip"), Buffer.from([80, 75, 5, 6, ...Array(18).fill(0)]));
  await expect(rows.filter({ hasText: /sample-archive/ })).toBeVisible();
  // pbpaste only returns text. Seed a nonempty value so an image-only write also fails.
  const original = Buffer.from("archive-gesture-sentinel");
  execFileSync("xcrun", ["simctl", "pbcopy", simulator], { input: original });
  if (!board().equals(original)) throw new Error("Clipboard sentinel unavailable");
  const events = await observeIOSHistory(simulator, () => doubleTapIOS(device, first));
  if (!events.some(step => step.event === "double") ||
      events.some(step => ["open", "detail", "copy"].includes(step.event))) throw new Error("File double tap");
  const box = await first.boundingBox();
  const y = Math.round(box.y + box.height / 2);
  await screen.swipe({ from: { x: 70, y }, to: { x: 250, y }, duration: 420 });
  await delay(700);
  if (!board().equals(original)) throw new Error("File changed the clipboard");
  await expect(id("history-swipe-copy")).toBeHidden();
  await first.tap();
  await expect(id("detail-file-card").first()).toBeVisible();
  await expect(id("detail-copy")).toBeHidden();
  await expect(id("detail-quick-share")).toBeVisible();
  await back.tap();
  // During dismissal the archive row can appear underneath the file detail.
  await expect(back).toBeHidden();
  await expect(id("detail-file-card").first()).toBeHidden();
  const archive = rows.filter({ hasText: /sample-archive/ });
  await expect(archive).toBeVisible();
  await ctx.settle(700);
  await archive.longPress();
  await expect(id("history-action-share")).toBeVisible();
  await expect(id("history-action-copy")).toBeHidden();
  await app.screenshot("file-menu");
  await id("history-action-select").tap();
  await expect(id("history-batch-copy")).not.toBeEnabled();
  await expect(id("history-batch-send")).toBeEnabled();
  await id("history-select-all").tap();
  await expect(id("history-single-only")).toBeVisible();
  for (const key of ["copy", "send"]) await expect(id("history-batch-" + key)).not.toBeEnabled();
  for (const key of ["share", "delete"]) await expect(id("history-batch-" + key)).toBeEnabled();
  await app.screenshot("batch-actions");
  await id("history-select-done").tap();
  for (const [kind, total] of [["file", /^3\s/], ["image", /^1\s/]]) {
    await id("history-search-open").tap();
    await id("history-shortcut-kind-" + kind).tap();
    await expect(count).toHaveText(total);
    await expect(rows.filter({ hasText: /sample-picture/ })).toBeVisible();
    await input.fill("sample");
    await expect(count).toHaveText(total);
    await app.screenshot("filter-" + kind);
    await input.fill("sample-archive");
    await expect(count).toHaveText(kind === "file" ? /^1\s/ : /^0\s/);
    await id("history-search-close").tap();
  }
  await receive({ kind: "representation", name: "representation.png", mime: "image/png" }, png);
  const copy = await observeIOSHistory(simulator, () => doubleTapIOS(device, first));
  if (!copy.some(step => step.event === "double") ||
      copy.filter(step => step.event === "copy").length !== 1 ||
      copy.some(step => ["open", "detail", "detailImage"].includes(step.event)) ||
      copy.filter(step => step.event === "copied").length !== 1) throw new Error("Image double tap");
  await expect(back).toBeHidden();
}

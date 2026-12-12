import { existsSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { setTimeout as delay } from "node:timers/promises";

export const title = "Verify local capture, Relay delivery and mobile history order";

// Only empty signals cross the process boundary. Each case has a private directory.
export async function checkpoint(ctx, stage) {
  const dir = ctx.param("CONFLICT_SIGNALS");
  writeFileSync(join(dir, stage), "", { flag: "wx", mode: 0o600 });
  const deadline = Date.now() + 110_000;
  while (!existsSync(join(dir, stage + "-done"))) {
    if (existsSync(join(dir, "stop")) || Date.now() >= deadline) {
      throw new Error("Conflict controller stopped at " + stage);
    }
    await delay(50);
  }
}

async function historyOrder(device, local, remote) {
  // Bind the two matched items to the same native snapshot, excluding banners
  // and child labels that can repeat either marker at a different position.
  const localId = await local.getAttribute("resource-id");
  const remoteId = await remote.getAttribute("resource-id");
  if (!localId || !remoteId || localId === remoteId) throw new Error("Missing distinct history IDs");
  const { nodes } = await device.unstable_raw.client.capture.snapshot({ interactiveOnly: false });
  function position(identifier) {
    const matches = nodes.filter(node => node.identifier === identifier && node.visibleToUser !== false);
    const rect = matches[0]?.rect;
    if (matches.length !== 1 || !Number.isFinite(rect?.x) || !Number.isFinite(rect?.y)) {
      throw new Error("Expected one visible history item with native bounds");
    }
    return rect;
  }
  const older = position(localId);
  const newer = position(remoteId);
  return newer.y < older.y || (newer.y === older.y && newer.x < older.x);
}

export async function verifyHistory(ctx, checkOrder) {
  const { app, device, expect, id, literal, param, platform, text } = ctx;
  const allow = text(/^(Allow Paste|允许粘贴)$/);
  const tab = platform === "ios" ? text(/^(Clipboard|剪贴板|History|历史)$/) : id("main-tab-Clipboard");
  const items = id(/^(?:.+:id\/)?history-(card|row)-[a-f0-9]{32}$/i);
  const local = items.filter({ hasText: param("LOCAL_TEXT") });
  const remote = items.filter({ hasText: param("REMOTE_LABEL") });
  const first = checkOrder ? local : remote;
  await expect(allow.or(first).or(tab).first()).toBeVisible({ timeout: 30000 });
  if (await allow.isVisible()) await allow.tap();
  if (!(await first.isVisible()) && await tab.isVisible()) await tab.tap();
  await expect(allow.or(first).first()).toBeVisible({ timeout: 30000 });
  if (await allow.isVisible()) await allow.tap();
  if (checkOrder) {
    await expect(local).toBeVisible({ timeout: 30000 });
    await checkpoint(ctx, "relay");
  }
  await expect(remote).toBeVisible({ timeout: 30000 });
  await app.screenshot("conflict-history");
  const ordered = !checkOrder || (await historyOrder(device, local, remote));

  // Completed transfers leave the iOS transfer sheet. Inspect the persisted
  // record itself, including the full body beyond any truncated card preview.
  await remote.tap();
  await expect(id("detail-back")).toBeVisible();
  await expect(text(new RegExp("^(From|来自) " + literal("DEVICE_NAME") + "$"))).toBeVisible();
  await expect(text(new RegExp("^" + literal("REMOTE_TEXT") + "$"))).toBeVisible();
  await app.screenshot("conflict-received");
  await id("detail-back").tap();
  await expect(remote).toBeVisible();
  if (!ordered) throw new Error("The Relay item must precede the earlier local copy in history");
}

export default async function run(ctx) {
  await checkpoint(ctx, "launch");
  await verifyHistory(ctx, true);
}

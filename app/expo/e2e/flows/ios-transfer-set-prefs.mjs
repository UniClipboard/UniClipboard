import { existsSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { setTimeout as delay } from "node:timers/promises";

export const only = "ios";
export const title = "Configure iOS auto-copy and auto-send toggles";

export default async function preferences(ctx, copy, send) {
  const { expect, id, text, param, tapSwitch, retry } = ctx;
  await text(/^(Settings|设置)$/).tap();
  for (const [key, value] of [
    ["settings-auto-apply", copy ?? JSON.parse(param("AUTO_COPY"))],
    ["settings-auto-push", send ?? JSON.parse(param("AUTO_SEND"))],
  ]) {
    if (typeof value !== "boolean") throw new Error("Invalid transfer preference");
    const toggle = id(key);
    await expect(toggle).toBeVisible({ timeout: 20000 });
    await retry(1, async () => {
      if (await toggle.isChecked() !== value) await tapSwitch(toggle);
      if (value) await expect(toggle).toBeChecked();
      else await expect(toggle).not.toBeChecked();
    });
  }
  await text(/^(Clipboard|剪贴板)$/).tap();
}

export function signal(ctx, stage) {
  writeFileSync(join(ctx.param("TX_SIGNALS"), stage), "", { flag: "wx", mode: 0o600 });
}

export async function checkpoint(ctx, stage, release, timeout = 15000) {
  const dir = ctx.param("TX_SIGNALS");
  signal(ctx, stage);
  const deadline = Date.now() + timeout;
  while (!existsSync(join(dir, release))) {
    if (existsSync(join(dir, "stop")) || Date.now() >= deadline) {
      throw new Error("Controller did not authorize " + release);
    }
    await delay(50);
  }
}

export async function beginTransfer(ctx, copy, send, prepareLayout) {
  const { expect, id } = ctx;
  await expect(id("home-add-menu")).toBeVisible({ timeout: 45000 });
  await preferences(ctx, copy, send);
  await expect(id("home-add-menu")).toBeVisible();
  // A cold start can surface the previous case's clipboard hint.
  const dismiss = id("home-dismiss-detected-clipboard");
  if (await dismiss.isVisible()) await dismiss.tap();
  await expect(id("home-read-detected-clipboard")).toBeHidden();
  if (prepareLayout) await prepareLayout();
  // The shared runner's readiness check precedes the flow and its preference changes.
  await checkpoint(ctx, "ready", "start", 60000);
}

import { existsSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import retryImport from "./migration-partial-repair.mjs";

export const title = "Verify partial import, repair missing attachment and retry";

export default async function run(ctx) {
  const { expect, id } = ctx;
  await expect(id("setup-start-migration")).toBeVisible({ timeout: 45000 });
  await id("setup-start-migration").tap();
  await expect(id("setup-retry-partial")).toBeVisible({ timeout: 60000 });
  await ctx.app.screenshot("migration-partial");
  const dir = ctx.param("UNIC_REPAIR_DIR");
  writeFileSync(join(dir, "partial"), "ready", { flag: "wx" });
  const done = join(dir, "repaired");
  const deadline = Date.now() + 60000;
  while (!existsSync(done) && Date.now() < deadline) await delay(200);
  if (!existsSync(done) || readFileSync(done, "utf8") !== "ready") throw new Error("Fixture repair failed");
  await retryImport(ctx);
  await ctx.app.screenshot("migration-repaired");
}

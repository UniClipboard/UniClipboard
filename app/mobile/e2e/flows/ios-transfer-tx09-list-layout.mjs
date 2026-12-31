import { beginTransfer } from "./ios-transfer-set-prefs.mjs";

export const only = "ios";
export const title = "TX-09: List layout uses bottom floating dock (zero list height jump) with completion parity";

export default async function run(ctx) {
  const { app, expect, id, text, literal } = ctx;
  const menu = id("home-menu");
  const list = text(/^(List|列表)$/);
  const grid = text(/^(Grid|网格)$/);
  const cards = id(/^history-card-[a-f0-9]+$/i);
  const rows = id(/^history-row-[a-f0-9]+$/i);
  const dock = id("home-transfer-dock");
  await beginTransfer(ctx, false, true, async () => {
    const populated = await cards.first().isVisible();
    await menu.tap();
    await list.tap();
    await expect(list).toBeHidden();
    if (populated) {
      await expect(rows.first()).toBeVisible();
    } else {
      // Standalone TX-09 has no history row to prove the layout switch.
      await menu.tap();
      await expect(list).toBeSelected();
      await list.tap();
      await expect(list).toBeHidden();
    }
    await expect(id("home-add-menu")).toBeVisible();
    await expect(dock).toBeHidden();
    await app.screenshot("tx09-list-layout-ready");
  });
  await expect(dock).toBeVisible({ timeout: 30000 });
  await expect(dock).toHaveAccessibleName(/^(Receiving|正在接收) · /);
  await expect(id("history-receiving-placeholder")).toBeHidden();
  await app.screenshot("tx09-list-dock-in-progress");
  await expect(dock).toBeHidden({ timeout: 90000 });
  const file = new RegExp(literal("FILE_STEM"));
  await expect(rows.filter({ hasText: file })).toBeVisible({ timeout: 15000 });
  await expect(id("home-transfer-feedback-copy")).toBeVisible({ timeout: 10000 });
  await app.screenshot("tx09-list-completed-copy-cta");
  await id("home-transfer-feedback-copy").tap();
  await expect(id("home-transfer-feedback-copy")).toBeHidden();
  await menu.tap();
  await grid.tap();
  await expect(cards.filter({ hasText: file })).toBeVisible();
}

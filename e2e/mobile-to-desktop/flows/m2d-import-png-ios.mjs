export const only = "ios";
export const title = "iOS import PNG from Photos into local history";

export default async function run(ctx) {
  const { device, screen, expect, bundleId, id, text } = ctx;
  await device.openApp(bundleId);
  await id("home-add-menu").tap();
  await text(/Photo library|Pick image|Choose photo|相册|选择图片/).tap();
  await expect(text(/Photos|照片|Recents|最近项目|Cancel|取消/)).toBeVisible({ timeout: 20000 });
  await screen.tapAt({ x: "16%", y: "26%" });
  if (await text(/Add|Done|添加|完成/).isVisible()) await text(/Add|Done|添加|完成/).tap();
  await expect(id(/history-card-.*/).first()).toBeVisible({ timeout: 25000 });
}

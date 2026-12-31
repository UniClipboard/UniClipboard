export const title = "Smoothness benchmark - Tab and detail transitions";

export default async function run(ctx) {
  const { expect, platform, id, text, settle } = ctx;
  await expect(id(/history-card-.*/).first()).toBeVisible({ timeout: 15000 });
  for (let i = 0; i < 3; i++) {
    await id(/history-card-.*/).nth(0).tap();
    await expect(id("detail-back")).toBeVisible({ timeout: 10000 });
    await settle(1500);
    await id("detail-back").tap();
    await settle(1500);
    if (platform === "ios") {
      await text(/设备|Devices|Устройства|Dispositivos/).tap();
    }
    if (platform === "android") {
      await id("main-tab-Devices").tap();
    }
    await settle(1500);
    if (platform === "ios") {
      await text(/设置|Settings|Настройки|Configurações/).tap();
    }
    if (platform === "android") {
      await id("main-tab-Preferences").tap();
    }
    await settle(1500);
    if (platform === "ios") {
      await text(/剪贴板|Clipboard|Буфер обмена|Área de transferência/).tap();
    }
    if (platform === "android") {
      await id("main-tab-Clipboard").tap();
    }
    await settle(1500);
  }
}

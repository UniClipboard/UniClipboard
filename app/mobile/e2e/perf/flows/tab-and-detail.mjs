export const title = "Smoothness benchmark - Tab and detail transitions";

export default async function run(ctx) {
  const { expect, platform, id, text, settle } = ctx;
  if (!ctx.benchmark) await expect(id(/history-card-.*/).first()).toBeVisible({ timeout: 15000 });
  for (let i = 0; i < 3; i++) {
    if (ctx.benchmark) {
      await ctx.home("D2");
      await ctx.tap(ctx.ios ? "history-card-bench-499" : "Synthetic bench-499");
      await ctx.detail();
      await ctx.tap(ctx.ios ? "detail-back" : "Back");
      await ctx.home("D2");
      await ctx.tap(ctx.ios ? "main-tab-Devices" : "Devices");
      await ctx.devices();
      await ctx.settings();
      await ctx.clipboard();
      continue;
    }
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

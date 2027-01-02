export const title = "Smoothness benchmark - Settings subpages push/pop navigation";

export default async function run(ctx) {
  if (ctx.benchmark) {
    await ctx.settings();
    for (const page of ["sync", "history", "storage", "network"]) await ctx.subpage(page);
    await ctx.clipboard();
    return;
  }
  const { device, screen, platform, id, text, settle } = ctx;
  if (platform === "ios") {
    await text(/设置|Settings|Настройки|Configurações/).tap();
  }
  if (platform === "android") {
    await id("main-tab-Preferences").tap();
  }
  await settle(1500);
  await screen.scrollUntilVisible(id("sync"), { direction: "down" });
  await id("sync").tap();
  await settle(1500);
  if (platform === "android") {
    await id("settings-back").tap();
  }
  if (platform === "ios") {
    if (await id("settings-back").isVisible()) await id("settings-back").tap();
    await device.back();
  }
  await settle(1500);
  await screen.scrollUntilVisible(id("history"), { direction: "down" });
  await id("history").tap();
  await settle(1500);
  if (platform === "android") {
    await id("settings-back").tap();
  }
  if (platform === "ios") {
    if (await id("settings-back").isVisible()) await id("settings-back").tap();
    await device.back();
  }
  await settle(1500);
  await screen.scrollUntilVisible(id("storage"), { direction: "down" });
  await id("storage").tap();
  await settle(1500);
  if (platform === "android") {
    await id("settings-back").tap();
  }
  if (platform === "ios") {
    if (await id("settings-back").isVisible()) await id("settings-back").tap();
    await device.back();
  }
  await settle(1500);
  await screen.scrollUntilVisible(id("network"), { direction: "down" });
  await id("network").tap();
  await settle(1500);
  if (platform === "android") {
    await id("settings-back").tap();
  }
  if (platform === "ios") {
    if (await id("settings-back").isVisible()) await id("settings-back").tap();
    await device.back();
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

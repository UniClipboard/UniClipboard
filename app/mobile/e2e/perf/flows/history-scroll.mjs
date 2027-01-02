export const title = "Smoothness benchmark - History list fast scroll";

export default async function run(ctx) {
  if (ctx.benchmark) await ctx.home("D2");
  else await ctx.expect(ctx.id(/history-card-.*/).first()).toBeVisible({ timeout: 15000 });
  const { screen, settle } = ctx;
  for (let i = 0; i < 6; i++) {
    if (ctx.benchmark) ctx.swipe(true);
    else await screen.swipe({ from: { x: "50%", y: "80%" }, to: { x: "50%", y: "20%" }, duration: 180 });
    await settle(1500);
  }
  if (ctx.benchmark) await ctx.scrolled();
  for (let i = 0; i < 6; i++) {
    if (ctx.benchmark) ctx.swipe(false);
    else await screen.swipe({ from: { x: "50%", y: "25%" }, to: { x: "50%", y: "82%" }, duration: 180 });
    await settle(1500);
  }
  if (ctx.benchmark) await ctx.home("D2");
}

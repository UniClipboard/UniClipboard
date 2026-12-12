export const title = "Smoothness benchmark - History list fast scroll";

export default async function run(ctx) {
  const { screen, expect, id, settle } = ctx;
  await expect(id(/history-card-.*/).first()).toBeVisible({ timeout: 15000 });
  for (let i = 0; i < 6; i++) {
    await screen.swipe({ from: { x: "50%", y: "80%" }, to: { x: "50%", y: "20%" }, duration: 180 });
    await settle(1500);
  }
  for (let i = 0; i < 6; i++) {
    await screen.swipe({ from: { x: "50%", y: "25%" }, to: { x: "50%", y: "82%" }, duration: 180 });
    await settle(1500);
  }
}

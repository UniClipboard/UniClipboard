export const fixture = true;
export const only = "ios";
export const title = "ios-clipboard-fixture";

export default async function clipboard(ctx, action = ctx.param("CLIPBOARD_FIXTURE_ACTION")) {
  const { device, expect, id, text } = ctx;
  // Reuse the running fixture instead of asking XCTest to terminate it.
  await device.openApp("app.uniclipboard.e2e.clipboard", { launchArguments: { clipboardControls: "YES" } });
  // XCTest exposes the UIButton title as a child covering the button.
  const button = id(action);
  await expect(button).toBeVisible();
  const { width, height } = await button.boundingBox();
  await button.tap({ position: { x: Math.floor(width / 2), y: Math.floor(height / 2) } });
  await expect(text(/Clipboard fixture updated/)).toBeVisible();
}

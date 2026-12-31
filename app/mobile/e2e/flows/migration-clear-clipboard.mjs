import clipboard from "./ios-clipboard-fixture.mjs";
export const fixture = true;
export const only = "ios";
export const title = "Clear the iOS clipboard before migration";

export default async function run(ctx) {
  await clipboard(ctx, "clipboard-fixture-clear");
}

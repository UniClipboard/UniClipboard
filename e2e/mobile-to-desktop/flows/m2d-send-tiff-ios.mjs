import { sendClipboard } from "./m2d-send-text-ios.mjs";

export const only = "ios";
export const title = "Upload the iOS clipboard image and send it to Desktop";

export default async function run(ctx) {
  // The dedicated Paint case starts with an empty history.
  const card = ctx.id(/^history-card-[a-f0-9]+$/i).first();
  await sendClipboard(ctx, card, "ios-send-tiff");
}

import { createHash } from "node:crypto";
import { once } from "node:events";
import { createConnection } from "node:net";
import { createInterface } from "node:readline";

export const title = "Mobile-to-Desktop join, verify full fingerprint and approve";

const fullFingerprint = /^(?:[0-9a-f]{4}\s+){7}[0-9a-f]{4}$/i;
const fingerprintId = /^(?:.+:id\/)?devices-approve-fingerprint$/;

async function fingerprintDigest(device) {
  // Keep the native snapshot in this session and out of the test report.
  const { nodes } = await device.unstable_raw.client.capture.snapshot({ interactiveOnly: false });
  if (device.unstable_raw.platform === "ios") {
    const labels = nodes.filter(node => node.visibleToUser !== false)
      .map(node => (node.label || node.text || node.value || "").trim())
      .filter(label => fullFingerprint.test(label));
    if (labels.length !== 1) throw new Error("Expected one complete iOS fingerprint");
    return createHash("sha256").update(labels[0].replace(/\s/g, "").toUpperCase()).digest("hex");
  }
  const roots = nodes.filter(node => fingerprintId.test(node.identifier));
  if (roots.length !== 1) throw new Error("Expected one expanded fingerprint");
  const [root] = roots;

  // Android has eight ordered cells, possibly
  // repeating the same group. Prefer child text over its parent's merged label.
  const subtree = new Map([[root.index, root]]);
  const parents = new Set();
  const stack = [root];
  for (const node of nodes.slice(nodes.indexOf(root) + 1)) {
    while (stack.length && stack.at(-1).depth >= node.depth) stack.pop();
    let parent = node.parentIndex;
    if (!(parent >= 0) && node.depth === stack.at(-1)?.depth + 1) parent = stack.at(-1).index;
    if (!subtree.has(parent)) break;
    parents.add(parent);
    subtree.set(node.index, node);
    stack.push(node);
  }
  const groups = [...subtree.values()]
    .filter(node => !parents.has(node.index) && node.visibleToUser !== false)
    .map(node => node.text || node.label || node.value || node.contentDescription || "")
    .join(" ").trim().split(/\s+/);
  if (groups.length !== 8 || !groups.every(group => /^[0-9a-f]{4}$/i.test(group))) {
    throw new Error("Expected all eight fingerprint groups");
  }
  return createHash("sha256").update(groups.join("").toUpperCase()).digest("hex");
}

async function approve(ctx, path) {
  const { device, expect, id } = ctx;
  const digest = await fingerprintDigest(device);
  const socket = createConnection({ path });
  socket.setTimeout(150_000, () => socket.destroy(new Error("Pairing controller timed out")));
  try {
    await once(socket, "connect");
    const lines = createInterface({ input: socket })[Symbol.asyncIterator]();
    socket.write(digest + "\n");
    const desktop = await lines.next();
    if (desktop.value !== digest || (await fingerprintDigest(device)) !== digest || socket.destroyed) {
      throw new Error("Unverified or changed pairing fingerprint");
    }

    await id("devices-approve-confirm").tap();
    const done = id("devices-approve-done");
    await expect(done).toBeVisible({ timeout: 45000 });
    // Both the waiting and connected sheets expose this button.
    socket.write("confirmed\n");
    if ((await lines.next()).value !== "connected") throw new Error("Missing desktop connection");
    await done.tap();
  } finally {
    socket.destroy();
  }
}

export default async function run(ctx) {
  const { device, expect, secrets, platform, bundleId, id, text, param } = ctx;
  const path = param("PAIR_SOCKET");
  if (platform === "ios") await device.openApp(bundleId);
  const join = id("devices-join");
  if (!(await join.isVisible())) {
    const tab = platform === "ios" ? text(/^(Devices|设备)$/) : id("main-tab-Devices");
    await expect(tab).toBeVisible({ timeout: 60000 });
    await tab.tap();
  }
  await expect(join).toBeVisible({ timeout: 20000 });
  await join.tap();
  await expect(id("devices-other-enter")).toBeVisible({ timeout: 15000 });
  await id("devices-other-enter").tap();
  if (platform === "android") await id("devices-join-ticket-mode").tap();

  try {
    const input = id("devices-join-input");
    await input.tap();
    if (platform === "ios") {
      // The SwiftUI field starts empty. Append to the focused field without
      // asking XCTest to clear and replace a long ticket in one operation.
      const ticket = param("TICKET");
      const client = device.unstable_raw.client;
      for (let offset = 0; offset < ticket.length; offset += 64) {
        await client.interactions.type({ text: ticket.slice(offset, offset + 64) });
      }
      const { nodes } = await client.capture.snapshot({ interactiveOnly: false });
      const fields = nodes.filter(node => node.identifier === "devices-join-input");
      if (fields.length !== 1 || fields[0].value !== ticket) throw new Error("Incomplete pairing input");
    } else {
      await input.fill(secrets.get("TICKET"));
      await device.dismissKeyboard();
    }
    await id("devices-join-submit").tap();
    const confirm = id("devices-approve-confirm");
    if (platform === "ios") {
      // The Devices page can show the pending request while the inline
      // join flow still owns the approval sheet. Only use the persisted
      // request after reopening Unic. Never resubmit the ticket.
      const review = id("devices-review-now");
      await expect(confirm.or(review).first()).toBeVisible({ timeout: 45000 });
      if (!(await confirm.isVisible())) {
        await ctx.settle(4000);
        if (!(await confirm.isVisible()) && await review.isVisible()) {
          await device.closeApp();
          await device.openApp(bundleId);
          const devices = text(/^(Devices|设备)$/);
          await expect(confirm.or(devices).first()).toBeVisible({ timeout: 30000 });
          if (!(await confirm.isVisible())) {
            await devices.tap();
            await expect(confirm.or(review).first()).toBeVisible({ timeout: 20000 });
            if (!(await confirm.isVisible())) await review.tap();
          }
        }
      }
    }
    await expect(confirm).toBeVisible({ timeout: 45000 });
    if (platform === "ios") {
      // The fixed approval bar can cover the bottom row of the SwiftUI form.
      await ctx.screen.swipe({ from: { x: "50%", y: "67%" }, to: { x: "50%", y: "36%" }, duration: 350 });
      await text(/^(完整指纹|Full fingerprint)$/i).tap();
      await expect(text(fullFingerprint)).toBeVisible({ timeout: 10000 });
    } else {
      await id("fingerprint-toggle-hex").tap();
      await expect(id(fingerprintId)).toBeVisible({ timeout: 10000 });
    }
    await approve(ctx, path);
  } catch {
    // Hide the ticket and pairing UI before the runner captures failure diagnostics.
    await device.closeApp().catch(() => {});
    throw new Error("Mobile pairing failed before mutual approval and connection");
  }

  if (platform === "ios") await text(/Clipboard|剪贴板|History|历史/).tap();
  else await id(/main-tab-(History|Home|Clipboard)/).first().tap();
}

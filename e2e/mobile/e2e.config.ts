import { readFileSync } from "node:fs";
import { createHash } from "node:crypto";
import { dirname, resolve } from "node:path";
import { mobile } from "@e2e-dev/mobile";
import type { E2EConfig } from "e2e";
import { shell, clipboard, checkDevice } from "./device.mjs";

const { E2E_PLATFORM: platform, E2E_DEVICE: device, UNIC_FLOW, UNIC_OUTPUT } = process.env;
if (!device || (platform !== "ios" && platform !== "android")) {
  throw new Error("Set E2E_PLATFORM and E2E_DEVICE to an isolated device");
}
const liveIOS = platform === "ios" && UNIC_FLOW?.startsWith(resolve(import.meta.dirname, "../../app/expo/e2e/flows/live-"));
const perf = !!UNIC_FLOW && dirname(UNIC_FLOW) === resolve(import.meta.dirname, "../../app/expo/e2e/perf/flows");
// The list command only collects test declarations. A run or MCP session must bind a live device.
const selected = process.argv[2] === "list" ? device : checkDevice(platform, device, perf);

export default {
  projectId: "uniclipboard-mobile-e2e",
  tests: [UNIC_FLOW ? "./flow.e2e.mjs" : "./v1-migration.e2e.mjs"],
  targets: [{
    name: platform,
    engine: mobile({
      platform, device: selected, videoTouches: false,
      session: "unic-" + createHash("sha256").update(device).digest("hex").slice(0, 16),
    }),
    app: { bundleId: process.env.UNIC_FIXTURE === "1" ? clipboard : shell },
  }],
  secrets: UNIC_FLOW ? {
    ...(process.env.TICKET ? { TICKET: process.env.TICKET } : {}),
    ...(process.env.RELAY_URL ? { RELAY_URL: process.env.RELAY_URL } : {}),
  } : {
    V1_PASSPHRASE: () => JSON.parse(readFileSync(
      resolve(import.meta.dirname, "../../internal/v1migration/testdata/v3.json"), "utf8",
    )).passphrase,
    WRONG_PASSPHRASE: "wrong-passphrase",
  },
  workers: 1,
  retries: 0,
  timeout: 300_000,
  launchTimeout: 120_000,
  // Foregrounding the iOS shell on a cold simulator can exceed 20 seconds.
  actionTimeout: liveIOS ? 60_000 : 20_000,
  assertionTimeout: 10_000,
  // run-flow.mjs selects recording modes after checking the flow and its secrets.
  trace: "off",
  video: "off",
  reporters: ["list", "junit", "markdown"],
  output: UNIC_OUTPUT || "results",
} satisfies E2EConfig;

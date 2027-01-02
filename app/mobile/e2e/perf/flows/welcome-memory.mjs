import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import { basename, dirname, join } from "node:path";
import { pathToFileURL } from "node:url";
import { checkDevice, driverSession, shell } from "../../../../../e2e/mobile/device.mjs";
import { readBuildSource } from "../../../../../e2e/mobile/source.mjs";

export const title = "iOS welcome memory checkpoint";
export const only = "ios";

export default async function verifyWelcome({ expect, id }) {
  await expect(id("setup-start-clean")).toBeVisible({ timeout: 60000 });
  await expect(id("onboarding-next")).toBeVisible();
}

export function foreground(data) {
  const observed = data.observation;
  return data.appBundleId === shell.ios && observed?.mode === "observe-only" &&
    observed.activationPerformed === false && observed.appState === "runningForeground" &&
    !data.truncated && !data.nodes.some(node => node.type === "Alert");
}

export function welcome(data) {
  return foreground(data) &&
    data.nodes.some(node => node.label === "欢迎使用 Unic") &&
    ["setup-start-clean", "onboarding-next"].every(id =>
      data.nodes.some(node => node.identifier === id && node.hittable === true && node.enabled === true));
}

function run(command, ...args) {
  return execFileSync(command, args, { encoding: "utf8", timeout: 120000, stdio: ["ignore", "pipe", "pipe"] }).trim();
}

function inspect(app) {
  const source = readBuildSource(app + ".json");
  const receipt = JSON.parse(readFileSync(app + ".json"));
  const info = JSON.parse(run("plutil", "-convert", "json", "-o", "-", join(app, "Info.plist")));
  const name = info.CFBundleExecutable;
  if (basename(dirname(app)) !== "Release-iphonesimulator" || receipt.configuration !== "Release" ||
      source.worktreeSha256 !== null || info.DTPlatformName !== "iphonesimulator" ||
      info.CFBundleIdentifier !== shell.ios || !["Unic", "UniClipboardUIShell"].includes(name) ||
      basename(app) !== name + ".app") throw new Error();
  run("codesign", "--verify", app);
  const file = join(app, name);
  const sha256 = createHash("sha256").update(readFileSync(file)).digest("hex");
  if (receipt.sha256 !== sha256 || run("xcrun", "lipo", "-archs", file) !== "arm64") throw new Error();
  return { commit: source.commit, sha256, name, bundle: shell.ios, configuration: "Release",
    version: info.CFBundleShortVersionString, build: info.CFBundleVersion, arch: "arm64" };
}

export function observer(target) {
  checkDevice("ios", target);
  const args = ["--platform", "ios", "--udid", target, "--session", driverSession(target), "--json"];
  return (...command) => {
    try {
      const result = JSON.parse(run("e2e/mobile/node_modules/.bin/agent-device", ...command, ...args));
      if (result.success) return result.data;
    } catch (error) {
      if (command[0] === "snapshot" && error.stdout &&
          JSON.parse(error.stdout).error?.code === "OBSERVATION_UNAVAILABLE") return null;
    }
    throw new Error("iOS driver failed");
  };
}

function execute(action, target) {
  if (action === "inspect") return inspect(target);
  const command = {
    prepare: ["open", shell.ios],
    check: ["snapshot", "--observe-only"],
    close: ["close"],
  }[action];
  const data = observer(target)(...command);
  if (!data || (action === "prepare" && (data.device_udid !== target || data.appBundleId !== shell.ios)) ||
      (action === "check" && !welcome(data))) throw new Error();
  return { action, verified: true };
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  try {
    console.log(JSON.stringify(execute(...process.argv.slice(2))));
  } catch {
    process.exitCode = 1;
  }
}

import { once } from "node:events";
import { execFileSync, spawn } from "node:child_process";
import { createHash, randomUUID } from "node:crypto";
import { setTimeout as delay } from "node:timers/promises";
import { cpSync, chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, statSync, truncateSync, writeFileSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";

export const shell = { ios: "app.uniclipboard.UniClipboard.dev", android: "app.uniclipboard.android.dev" };
export const clipboard = "app.uniclipboard.e2e.clipboard";

export function driverSession(device) {
  return "unic-" + createHash("sha256").update(device).digest("hex").slice(0, 16);
}

function read(bin, ...args) {
  try {
    return execFileSync(bin, args, {
      encoding: "utf8", timeout: 20000, stdio: ["ignore", "pipe", "pipe"],
    }).trim();
  } catch {
    // Command errors include device IDs and potentially the full inventory.
    throw new Error(`${bin} failed while checking the requested device`);
  }
}

// Use a single native input for short-lived controls. The locator must
// already have resolved a visible target in the bound emulator session.
export function tapAndroidBounds(device, box, deadline) {
  if (!/^emulator-\d+$/.test(device) || !box || box.width <= 0 || box.height <= 0 ||
      ![box.x, box.y, box.width, box.height].every(Number.isFinite)) {
    throw new Error("Invalid Android tap target");
  }
  const x = Math.floor(box.x + box.width / 2);
  const y = Math.floor(box.y + box.height / 2);
  if (x < 0 || y < 0 || performance.now() >= deadline) throw new Error("Stale Android tap target");
  read("adb", "-s", device, "shell", "input", "tap", String(x), String(y));
}

// The mobile driver's screenshots are in points. Keep the simulator's native PNG.
export function captureIOSPixels(device, destination) {
  const dir = mkdtempSync("/private/tmp/unic-frame-");
  try {
    const file = join(dir, "frame.png");
    read("xcrun", "simctl", "io", device, "screenshot", file);
    writeFileSync(destination, readFileSync(file), { flag: "wx", mode: 0o600 });
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

// The gate build runs only the named scenes, using the same isolated profile
// as the external driver. A stale or incomplete receipt must never pass.
export async function runIOSPixelScenes(device, output, seed = false) {
  checkDevice("ios", device);
  const data = read("xcrun", "simctl", "get_app_container", device, shell.ios, "data");
  const folder = join(data, "tmp", "pixel-scenes");
  if (existsSync(folder)) throw new Error("Stale iOS pixel observations");
  read("xcrun", "simctl", "launch", "--terminate-running-process", device, shell.ios, "-unic-pixel-scenes", ...(seed ? ["-unic-pixel-seed"] : []));
  try {
    const deadline = performance.now() + 360000;
    while (!existsSync(join(folder, "observations.json"))) {
      if (performance.now() >= deadline) throw new Error("Missing iOS gate observations");
      await delay(250);
    }
  } finally {
    if (existsSync(folder)) {
      cpSync(folder, output, { recursive: true, force: false, errorOnExist: true });
      rmSync(folder, { recursive: true });
    }
    read("xcrun", "simctl", "terminate", device, shell.ios);
  }
}

export function iosTestContainer(device) {
  checkDevice("ios", device);
  const groups = read("xcrun", "simctl", "get_app_container", device, shell.ios, "groups");
  const container = groups.split("\n").find(line => line.startsWith(`group.${shell.ios}\t`))?.split("\t")[1];
  if (!container?.startsWith("/")) throw new Error("Missing iOS test App Group");
  return container;
}

// A disposable, token-free reauth profile exercises the same cross-process
// lock as a slow refresh. Never replace a session provided by the caller.
export async function withIOSCloudLock(device, prepare, exercise) {
  const profile = join(iosTestContainer(device), "Library/Application Support/unic-v2");
  const session = join(profile, "cloud-session.json");
  writeFileSync(session, JSON.stringify({
    cloud_url: "http://localhost", state: "reauth_required", signed_in_at_ms: 1,
    user: { email: "fixture@example.invalid" },
  }), { flag: "wx", mode: 0o600 });
  try {
    await prepare();
    const lock = spawn("python3", ["-c", `
import fcntl, signal, sys
signal.alarm(30)
with open(sys.argv[1], "r+") as file:
    fcntl.flock(file, fcntl.LOCK_EX)
    print("locked", flush=True)
    sys.stdin.read()
`, join(profile, "cloud-session.lock")], { stdio: ["pipe", "pipe", "ignore"] });
    const done = once(lock, "close");
    let exitCode;
    try {
      if (!await Promise.race([once(lock.stdout, "data"), done.then(() => false)])) {
        throw new Error("Cloud lock unavailable");
      }
      await exercise();
    } finally {
      lock.stdin.end();
      [exitCode] = await done;
    }
    if (exitCode !== 0) throw new Error("Cloud lock released unexpectedly");
  } finally {
    rmSync(session, { force: true });
  }
}

// Fail import for the oldest entry and removal for the next saved item.
export async function withIOSInboxFault(device, exercise) {
  const root = join(iosTestContainer(device), "incoming-share");
  mkdirSync(root, { recursive: true });
  const mode = statSync(root).mode & 0o777;
  const dirs = [randomUUID(), randomUUID()].sort().map(id => join(root, id));
  const write = (dir, text) => writeFileSync(join(dir, "entry.json"), JSON.stringify({ kind: "text", text }));
  try {
    for (const dir of dirs) mkdirSync(dir);
    write(dirs[1], "Recovery first");
    chmodSync(root, 0o555);
    await exercise({
      repair() {
        if (!dirs.every(dir => existsSync(dir))) throw new Error("Inbox entry lost before recovery");
        chmodSync(root, mode);
        write(dirs[0], "Recovery repaired");
      },
      pending: () => dirs.some(dir => existsSync(dir)),
    });
  } finally {
    chmodSync(root, mode);
    for (const dir of dirs) rmSync(dir, { recursive: true, force: true });
  }
}

// The gestures suite starts with a fresh installation and no saved target.
export async function withIOSShortcutTargetFault(device, exercise) {
  const dir = join(iosTestContainer(device), "Library/Application Support/unic-v2/shortcuts");
  mkdirSync(dir, { recursive: true });
  const file = join(dir, "preferences.json");
  const mode = statSync(dir).mode & 0o777;
  const saved = JSON.stringify({ default_target_device_id: "missing-fixture", updated_at_ms: 1 });
  writeFileSync(file, saved, { flag: "wx" });
  try {
    chmodSync(dir, 0o555);
    await exercise({
      unchanged: () => readFileSync(file, "utf8") === saved,
      unlock: () => chmodSync(dir, mode),
      savedAll: () => JSON.parse(readFileSync(file, "utf8")).default_target_device_id == null,
    });
  } finally {
    chmodSync(dir, mode);
    rmSync(file, { force: true });
  }
}

// Only the disposable development simulator may supply this fixture. Leave
// both files readable so the real storage scan still counts the locked child.
export async function withIOSPreviewCleanupFault(device, exercise) {
  const container = iosTestContainer(device);
  const previews = join(container, "Library/Caches/unic-cache/previews");
  mkdirSync(previews, { recursive: true });
  const root = mkdtempSync(join(previews, "cleanup-"));
  const locked = join(root, "locked");
  const removable = join(root, "preview.png");
  const retained = join(locked, "preview.png");
  try {
    mkdirSync(locked);
    // Sparse files exercise the reported logical size without allocating the payload.
    for (const [file, size] of [[removable, 32_000_000], [retained, 16_000_000]]) {
      writeFileSync(file, "");
      truncateSync(file, size);
    }
    chmodSync(locked, 0o555);
    await exercise({
      removed: () => !existsSync(removable),
      retained: () => existsSync(retained),
      unlock: () => chmodSync(locked, 0o755),
    });
  } finally {
    if (existsSync(locked)) chmodSync(locked, 0o755);
    rmSync(root, { recursive: true, force: true });
  }
}

function inventory(tool, ...args) {
  const raw = read("xcrun", tool, ...args);
  try {
    return JSON.parse(raw);
  } catch {
    throw new Error(`Invalid ${tool} device inventory`);
  }
}

// Never infer a physical device from a missing simulator or a failed probe.
export function inspectDevice(platform, device, physicalPerf = false) {
  if (typeof device !== "string" || !device || /\s/.test(device)) {
    throw new Error("An explicit device ID is required");
  }
  if (platform === "ios") {
    if (/^[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}$/i.test(device)) {
      const { devices } = inventory("simctl", "list", "devices", "booted", "--json");
      const runtime = Object.keys(devices).find(key =>
        key.includes(".iOS-") && devices[key].some(d => d.udid === device && d.state === "Booted"));
      if (runtime) return { type: "simulator", runtime };
    } else if (physicalPerf === true && /^(?:[a-f0-9]{8}-[a-f0-9]{16}|[a-f0-9]{40})$/i.test(device)) {
      const matches = inventory("xcdevice", "list").filter(d => d.identifier === device);
      const [phone] = matches;
      if (matches.length === 1 && phone.platform === "com.apple.platform.iphoneos" &&
          phone.simulator === false && phone.available === true) return { type: "physical" };
    }
  }
  if (platform === "android") {
    const emulator = /^emulator-\d+$/.test(device);
    if (emulator || (physicalPerf === true && /^[\w][\w.:-]*$/.test(device))) {
      const adb = (...args) => read("adb", "-s", device, ...args);
      // ADB accepts some aliases. Require the serial it reports to match exactly.
      if (!emulator && adb("get-serialno") !== device) throw new Error("ADB serial mismatch");
      const qemu = adb("shell", "getprop", "ro.kernel.qemu");
      if ((emulator ? qemu === "1" : qemu === "" || qemu === "0") &&
          adb("shell", "getprop", "sys.boot_completed") === "1") {
        return { type: emulator ? "emulator" : "physical" };
      }
    }
  }
  throw new Error(physicalPerf === true
    ? "Select an available performance device by exact UDID or ADB serial"
    : "Select an already booted disposable simulator or emulator with E2E_PLATFORM and E2E_DEVICE");
}

// @e2e-dev/mobile interprets a phone ID passed as a string as a display name.
// A local DeviceProvider binds the exact UDID/serial, even when names collide.
export function checkDevice(platform, device, physicalPerf = false) {
  if (inspectDevice(platform, device, physicalPerf).type !== "physical") return device;
  return {
    name: "local-perf",
    async acquire({ slots }) {
      if (slots !== 1) throw new Error("A physical performance device requires one worker");
      return {
        id: "physical-perf",
        deviceId: device,
        client: { stateDir: process.env.AGENT_DEVICE_STATE_DIR || join(homedir(), ".agent-device") },
      };
    },
    async release() {}, // The device belongs to the operator.
  };
}

function adbProbe(args) {
  try {
    return execFileSync("adb", args, {
      encoding: "utf8", timeout: 5000, stdio: ["ignore", "pipe", "pipe"],
    }).trim();
  } catch {
    return null;
  }
}

export function androidEngineRuntime(device) {
  const service = shell.android + "/app.uniclipboard.engine.EngineBridgeService";
  const dump = adbProbe(["-s", device, "shell", "dumpsys", "activity", "service", service]);
  const state = dump?.match(/^\s*unic\.runtime=(active|suspended)\s*$/m)?.[1];
  if (!state) throw new Error("Android Engine runtime unavailable");
  return state;
}

// Probe the selected emulator only. Keep window titles and package output private.
function emulatorHealth(device) {
  const probe = (...args) => adbProbe(["-s", device, "shell", ...args]);
  if (!probe("cmd", "package", "path", "android")?.startsWith("package:")) return "package-manager-unavailable";
  const display = probe("dumpsys", "window", "displays");
  if (!display) return "window-manager-unavailable";
  const focus = display.match(/mCurrentFocus=([^\n]+)/)?.[1];
  if (!focus?.startsWith("Window{") || focus.includes("FallbackHome")) return "no-focus";
  if (/Application Not Responding|Application Error|AppErrorDialog|AppNotRespondingDialog/i.test(focus)) return "blocked-by-error";
  if (/isKeyguardShowing=true/.test(display)) return "locked";
  return "ready";
}

// Allow transient launcher handoff. Never dismiss a dialog or retry a failed Flow.
export async function waitForEmulator(device) {
  if (!/^emulator-\d+$/.test(device)) throw new Error("An explicit emulator serial is required");
  const started = performance.now();
  let attempts = 0;
  let state;
  do {
    attempts++;
    state = emulatorHealth(device);
    if (state !== "no-focus") break;
    await delay(500);
  } while (performance.now() - started < 15_000);
  return { state, attempts, durationMs: Math.round(performance.now() - started) };
}

// Use the exit record only to distinguish a new crash or ANR from an older one.
// Keep the raw dump and its timestamp entirely in memory.
export function androidExitRecord(device) {
  if (!/^emulator-\d+$/.test(device)) return undefined;
  const output = adbProbe(["-s", device, "shell", "dumpsys", "activity", "exit-info", shell.android]);
  if (output === null) return undefined;
  const entry = output.split(/ApplicationExitInfo #\d+:/)[1];
  if (!entry) return null;
  const stamp = entry.match(/\btimestamp=([^\n]+?)\s+pid=(\d+)/);
  const reason = entry.match(/\breason=(\d+)/);
  if (!stamp || !reason) return undefined;
  return { identity: stamp[0], reason: Number(reason[1]) };
}

export function failureDeviceStatus(platform, device, previousExit) {
  if (platform === "android" && /^emulator-\d+$/.test(device)) {
    const row = adbProbe(["devices"])?.split("\n").find(line => line.startsWith(device + "\t"));
    const state = row?.split(/\s+/)[1];
    if (state !== "device") return { connection: state === "offline" ? "offline" : "unavailable" };
    const exit = androidExitRecord(device);
    const reasons = { 4: "crash", 5: "native-crash", 6: "anr" };
    const appExit = previousExit !== undefined && exit && exit.identity !== previousExit?.identity
      ? reasons[exit.reason] : undefined;
    return { connection: "connected", appExit, emulator: emulatorHealth(device) };
  }
  if (platform === "ios") {
    try {
      inspectDevice(platform, device, true);
      return { connection: "connected" };
    } catch {
      return { connection: "unavailable" };
    }
  }
  return { connection: "unchecked" };
}

// Only run fixture operations as the installed shell's UID on a disposable
// Google APIs emulator. Keep adbd unprivileged, including for Release builds.
export function androidFixtureAccess(device) {
  inspectDevice("android", device);
  const adb = (...args) => read("adb", "-s", device, "shell", ...args);
  if (adb("getprop", "ro.debuggable") !== "1") throw new Error("Use a disposable Google APIs emulator");
  const packages = adb("cmd", "package", "list", "packages", "--user", "0", "-U", shell.android);
  const entry = packages.split("\n").find(line => line.startsWith(`package:${shell.android} uid:`));
  const uid = entry?.match(/ uid:(1\d{4})$/)?.[1];
  if (!uid || adb("su", uid, "id", "-u") !== uid) throw new Error("Shell UID verification failed");
  return (args, options = {}) => {
    try {
      return execFileSync("adb", ["-s", device, "shell", "-T", "su", uid, ...args], {
        encoding: "utf8", timeout: 30000, stdio: "pipe", ...options,
      });
    } catch {
      throw new Error("Android fixture operation failed: " + args[0]);
    }
  };
}

// The simulator writes monotonic timestamps and event names only. A snapshot
// of the final view cannot distinguish a transient detail from no detail.
export async function observeIOSHistory(device, exercise) {
  checkDevice("ios", device);
  const root = read("xcrun", "simctl", "get_app_container", device, shell.ios, "data");
  const path = join(root, "tmp/history-events");
  writeFileSync(path, "", { flag: "wx", mode: 0o600 });
  try {
    await exercise();
    await delay(600);
    return readFileSync(path, "utf8").trim().split("\n").map(line => {
      const [time, event] = line.split(" ");
      return { ms: Number(time) / 1e6, event };
    });
  } finally {
    rmSync(path, { force: true });
  }
}

// The high-level locator sends two separate commands for React Native.
// SwiftUI needs XCTest's single, native double-tap gesture.
export async function doubleTapIOS(device, locator) {
  const box = await locator.boundingBox();
  if (!box || box.width <= 0 || box.height <= 0) throw new Error("Missing double tap target");
  await device.unstable_raw.client.interactions.press({
    x: Math.round(box.x + box.width / 2), y: Math.round(box.y + box.height / 2), doubleTap: true,
  });
}

// Install one synthetic Share Extension handoff in the disposable App Group.
export function stageIOSShare(device, entry, payload) {
  const root = join(iosTestContainer(device), "incoming-share");
  const dir = join(root, randomUUID());
  mkdirSync(dir, { recursive: true });
  if (payload) writeFileSync(join(dir, "payload"), payload, { flag: "wx" });
  writeFileSync(join(dir, "entry.json"), JSON.stringify(entry), { flag: "wx" });
}

// Only the app's launch arguments simulate an installation hint. This
// fixture never adds a system keyboard or grants Full Access.
export async function withIOSKeyboardObservation(device, exercise) {
  const root = join(iosTestContainer(device), "keyboard-bridge");
  const file = join(root, "heartbeat.json");
  mkdirSync(root, { recursive: true });
  const mode = statSync(root).mode & 0o777;
  writeFileSync(file, "{}", { flag: "wx", mode: 0o600 });
  try {
    read("xcrun", "simctl", "launch", "--terminate-running-process", device, shell.ios,
      "-AppleKeyboards", '("' + shell.ios + '.Keyboard")');
    await exercise({
      record: (offset, access = true) => writeFileSync(file, JSON.stringify({
        has_full_access: access, last_seen_at_ms: Date.now() + offset,
      })),
      malformed: () => writeFileSync(file, "{"),
      lock: () => chmodSync(root, 0o555),
      unlock: () => chmodSync(root, mode),
    });
  } finally {
    chmodSync(root, mode);
    rmSync(file, { force: true });
    read("xcrun", "simctl", "launch", "--terminate-running-process", device, shell.ios);
  }
}

// Use a point inside the label, outside the original icon. The scenario
// checks the resulting action instead of treating geometry as a tap.
export async function tapIOSEdge({ screen, id, expect, settle }, key, right = false) {
  const target = id(key);
  await expect(target).toBeVisible();
  await settle(450);
  const box = await target.boundingBox();
  if (!box || box.width < 44 || box.height < 44) throw new Error("Small iOS control: " + key);
  await screen.tapAt({ x: box.x + (right ? box.width - 1 : 1), y: box.y + box.height / 2 });
}

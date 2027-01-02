import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { pathToFileURL } from "node:url";
import { androidFixtureAccess, checkDevice, shell } from "../../../../e2e/mobile/device.mjs";
import { parseAndroidGfxInfo, parseGfxProfileData } from "./parsers.mjs";

const pkg = shell.android;
const activity = `${pkg}/app.uniclipboard.engine.HomeActivity`;
const digest = bytes => createHash("sha256").update(bytes).digest("hex");
const execute = (tool, ...args) => execFileSync(tool, args, {
  timeout: 30000, encoding: "utf8", stdio: "pipe", maxBuffer: 16 << 20,
}).trim();

export function inspect(path) {
  const receipt = JSON.parse(readFileSync(path + ".json"));
  const sha256 = digest(readFileSync(path));
  const info = execute("aapt", "dump", "badging", path);
  execute("apksigner", "verify", path);
  if (!/^[a-f0-9]{40}$/.test(receipt.commit) || receipt.configuration !== "Release" ||
      receipt.sha256 !== sha256 || receipt.worktreeSha256 !== null ||
      !info.startsWith(`package: name='${pkg}'`) || info.includes("application-debuggable") ||
      !info.includes("native-code: 'arm64-v8a'") || !info.includes("app.uniclipboard.engine.HomeActivity")) {
    throw new Error("invalid APK");
  }
  return { commit: receipt.commit, sha256, probe: receipt.probe, bundle: pkg, name: "HomeActivity", arch: "arm64",
    configuration: "Release", version: info.match(/versionName='([^']+)'/)[1], build: info.match(/versionCode='(\d+)'/)[1] };
}

async function fixture(device, dataset, seed) {
  const { historyDatabase } = await import("../fixtures/perf/history.mjs");
  const access = androidFixtureAccess(device);
  const root = `/data/user/0/${pkg}`;
  const db = `${root}/files/unic-v2/unic.db`;
  const temp = mkdtempSync(join(tmpdir(), "unic-history-"));
  const path = join(temp, "unic.db");
  try {
    if (seed && access(["find", `${root}/cache`, "-path", "'*/unic-cache/previews/*'"]).trim()) {
      throw new Error("warm previews");
    }
    for (const suffix of ["", "-wal"]) {
      if (suffix && !access(["find", `${root}/files/unic-v2`, "-name", "unic.db-wal"]).trim()) continue;
      writeFileSync(path + suffix, access(["cat", db + suffix], { encoding: null, maxBuffer: 64 << 20 }));
    }
    const result = historyDatabase(path, temp + "/previews", dataset, seed);
    if (seed) {
      access(["rm", "-f", db+"-wal", db+"-shm"]);
      access(["dd", `of=${db}`], { input: readFileSync(path) });
    }
    return result;
  } finally {
    rmSync(temp, { recursive: true, force: true });
  }
}

export function processList(raw) {
  const rows = raw.split(/\r?\n/).map(line => line.trim().split(/\s+/))
    .filter(([, name]) => name === pkg || name?.startsWith(pkg + ":"))
    .map(([pid, name]) => ({ pid: Number(pid), name })).sort((left, right) => left.pid - right.pid);
  if (![pkg, pkg + ":sync"].every(name => rows.some(row => row.name === name)) ||
      rows.some(row => !Number.isSafeInteger(row.pid) || row.pid <= 0) ||
      new Set(rows.map(row => row.pid)).size !== rows.length ||
      new Set(rows.map(row => row.name)).size !== rows.length) throw new Error("incomplete process list");
  return rows;
}

export function totalPSS(raw, process) {
  const header = raw.match(/MEMINFO in pid (\d+) \[([^\]]+)\]/);
  const value = Number(raw.match(/\bTOTAL PSS:\s*(\d+)\s+TOTAL RSS:/)?.[1]);
  if (Number(header?.[1]) !== process.pid || header[2] !== process.name ||
      !Number.isSafeInteger(value) || value <= 0) throw new Error("invalid PSS");
  return value;
}

export function frames(raw, pid, hz) {
  const section = raw.split(/(?=\*\* Graphics info for pid )/).find(part =>
    part.startsWith(`** Graphics info for pid ${pid} [${pkg}] **`));
  if (!section) throw new Error("missing UI frames");
  const data = parseAndroidGfxInfo(section, hz);
  if (!(data.totalFrames > 0 && data.profileDataSamples > 0 && data.p50Ms > 0) ||
      !Number.isInteger(data.jankyFrames) || data.jankyFrames > data.totalFrames ||
      !Number.isFinite(data.jankyPct) || Math.abs(data.jankyPct - 100*data.jankyFrames/data.totalFrames) > 0.011) {
    throw new Error("invalid frame data");
  }
  return { ...data, durationsMs: parseGfxProfileData(section) };
}

export function frameEpoch(raw, pid) {
  const stamp = Number(raw.match(/Stats since:\s*(\d+)ns/)?.[1]);
  if (!raw.includes(`** Graphics info for pid ${pid} [${pkg}] **`) || !Number.isSafeInteger(stamp) || stamp <= 0) {
    throw new Error("unknown frame window");
  }
  return stamp;
}

export function declineReady(nodes) {
  const label = nodes.find(node => node.label === "Not now");
  return label && nodes.some(node => node.clickable && node.left <= label.x && label.x < node.right &&
    node.top <= label.y && label.y < node.bottom) ? label : undefined;
}

export function androidDriver(device, name) {
  checkDevice("android", device);
  if (!/^emulator-\d+$/.test(device)) throw new Error("AVD required");
  const adb = (...args) => execute("adb", "-s", device, ...args);
  if (!/^unic-bench-\d+$/.test(name) || adb("emu", "avd", "name").split(/\r?\n/)[0] !== name) {
    throw new Error("private AVD required");
  }
  const run = (...args) => adb("shell", ...args);
  let previousDecline;
  const snapshot = stage => {
    const xml = adb("exec-out", "uiautomator", "dump", "/dev/tty");
    if (!xml.includes("</hierarchy>")) return [];
    const nodes = [...xml.matchAll(/<node\b([^>]+)>/g)].flatMap(([, fields]) => {
      const node = Object.fromEntries([...fields.matchAll(/([\w-]+)="([^"]*)"/g)].map(([, key, value]) => [key, value]));
      if (node.package !== pkg || node.enabled !== "true") return [];
      const [left, top, right, bottom] = node.bounds.match(/\d+/g).map(Number);
      if (right <= left || bottom <= top) return [];
      return [{ label: node.text || node["content-desc"], identifier: node["resource-id"],
        input: node.class === "android.widget.EditText" ? node.text : undefined,
        clickable: node.clickable === "true", left, right, top, bottom,
        x: Math.floor((left+right)/2), y: Math.floor((top+bottom)/2) }];
    });
    if (stage === "tap-Not now") {
      const decline = declineReady(nodes);
      const stable = decline && previousDecline?.x === decline.x && previousDecline.y === decline.y;
      previousDecline = decline;
      if (!stable) return [];
    }
    return nodes;
  };
  const press = node => run("input", "tap", String(node.x), String(node.y));
  const swipe = (up, short) => short ? run("input", "swipe", "540", "1550", "540", "930", "650") :
    run("input", "swipe", "540", up ? "1800" : "390", "540", up ? "500" : "2000", "180");
  return { adb, run, snapshot, press, swipe, back: () => run("input", "keyevent", "BACK"),
    type: value => run("input", "text", value) };
}

export async function androidRound(device, apk, sha, dataset, proof, ui, interact, save) {
  const { adb, run } = ui;
  if (inspect(apk).sha256 !== sha) throw new Error("wrong build");
  if (run("pm", "list", "packages", pkg)) throw new Error("existing app");
  const start = () => {
    if (!run("am", "start", "-W", "-n", activity).includes("Status: ok")) throw new Error("launch failed");
  };
  const stop = () => run("am", "force-stop", pkg);
  const identity = ["dumpsys window displays | grep mCurrentFocus=", "ps -A -o PID,NAME"];
  const statCommand = rows => "su 0 cat " + rows.map(item => `/proc/${item.pid}/stat`).join(" ");
  const batch = commands => run(commands.join(" && echo UNIC_NEXT && ")).split(/\r?\nUNIC_NEXT\r?\n/);
  const identify = ([focus, list, details] = batch(identity)) => {
    if (!focus.split("\n").some(line =>
      line.includes("mCurrentFocus=") && line.includes(activity))) throw new Error("wrong foreground");
    const rows = processList(list);
    const stats = (details ?? run(statCommand(rows))).split(/\r?\n/);
    return rows.map((item, index) => {
      const stat = stats[index];
      if (!stat?.startsWith(`${item.pid} (`)) throw new Error("missing process stat");
      const start = Number(stat.slice(stat.lastIndexOf(")") + 2).split(" ")[19]);
      if (!Number.isSafeInteger(start) || start <= 0) throw new Error("invalid start tick");
      return { ...item, start };
    });
  };
  const same = snapshot => {
    if (JSON.stringify(identify(snapshot)) !== JSON.stringify(proof.initial)) throw new Error("process replaced");
  };
  const display = () => {
    const raw = run("dumpsys", "display");
    const hz = Number(raw.match(/(?:renderFrameRate[= ]+|mRefreshRate=)([\d.]+)/)?.[1]);
    if (!(hz >= 30 && hz <= 240)) throw new Error("unknown refresh rate");
    const locale = run("getprop", "persist.sys.locale") || run("getprop", "ro.product.locale");
    if (locale !== "en-US" || run("wm", "size") !== "Physical size: 1080x2400" ||
        run("wm", "density") !== "Physical density: 420") throw new Error("unexpected AVD configuration");
    for (const scale of ["animator_duration_scale", "window_animation_scale", "transition_animation_scale"]) {
      const setting = run("settings", "get", "global", scale);
      if (setting !== "null" && Number(setting) !== 1) throw new Error("unexpected animation scale");
    }
    return hz;
  };
  proof.stage = "install";
  if (!adb("install", apk).includes("Success")) throw new Error("install failed");
  try {
    const path = run("pm", "path", pkg).replace(/^package:/, "");
    if (!/^\/data\/app\/[~\w=./+-]+\/base.apk$/.test(path) || run("sha256sum", path).split(" ")[0] !== sha) {
      throw new Error("installed APK mismatch");
    }
    proof.stage = "setup";
    start();
    for (const label of ["Skip", "Not now", "Pair later", "Done", "Start using Unic"]) await ui.tap(label);
    await ui.home("D1");
    stop();
    proof.stage = "fixture";
    proof.manifest = await fixture(device, dataset, true);
    const verify = async () => {
      if (JSON.stringify(await fixture(device, dataset, false)) !== JSON.stringify(proof.manifest)) throw new Error("changed history");
    };
    await verify();
    proof.stage = "restart";
    start();
    const origin = performance.now();
    await ui.home(dataset);
    proof.initial = identify();
    const hz = display();
    proof.environment = `en-US/1080x2400/420dpi/1x/${hz}Hz`;
    if (proof.action) {
      const pid = proof.initial.find(item => item.name === pkg).pid;
      proof.stage = "reset";
      const before = frameEpoch(run("dumpsys", "gfxinfo", String(pid)), pid);
      run("dumpsys", "gfxinfo", String(pid), "reset");
      const reset = frameEpoch(run("dumpsys", "gfxinfo", String(pid)), pid);
      proof.epoch = { before, reset };
      if (reset <= before) throw new Error("frame stats not reset");
      await interact();
      proof.stage = "frames";
      const raw = run("dumpsys", "gfxinfo", String(pid), "framestats");
      if (frameEpoch(raw, pid) !== reset) throw new Error("frame window changed");
      proof.frames = frames(raw, pid, hz);
      proof.values = [proof.frames.totalFrames, proof.frames.jankyPct, proof.frames.p50Ms];
    } else {
      proof.stage = "memory";
      proof.points = [];
      const check = [...identity, statCommand(proof.initial)];
      const readings = proof.initial.map(item => `dumpsys meminfo -s ${item.pid}`);
      for (let second = 30; second <= 35; second++) {
        const target = origin + second*1000;
        while (performance.now() < target) await delay(Math.ceil(target - performance.now()));
        const begin = performance.now() - origin;
        const parts = batch([...check, ...readings, ...check]);
        if (parts.length !== check.length*2 + readings.length) throw new Error("incomplete sample");
        same(parts.slice(0, check.length));
        const processes = proof.initial.map((item, index) => ({ ...item, pss: totalPSS(parts[check.length+index], item) }));
        same(parts.slice(-check.length));
        const end = performance.now() - origin;
        proof.points.push({ begin, end, processes });
        save();
        if (end > (second+1)*1000) throw new Error("late PSS");
      }
    }
    proof.stage = "restore";
    await ui.home(dataset);
    same();
    if (display() !== hz) throw new Error("refresh changed");
    stop();
    await verify();
  } finally {
    if (!adb("uninstall", pkg).includes("Success")) throw new Error("cleanup failed");
    proof.stopped = true;
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href && process.argv[2] === "inspect") {
  console.log(JSON.stringify(inspect(process.argv[3])));
}

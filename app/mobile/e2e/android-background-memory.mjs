import { execFileSync } from "node:child_process";
import { mkdirSync, writeFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { parseArgs } from "node:util";

const SAMPLE_COUNT = 5;
const SAMPLE_INTERVAL_MS = 7_000;
const UI_VISIBLE_MS = 10_000;
const HOME_SETTLE_MS = 60_000;
const TARGET_KIB = 69 * 1024;
const USAGE = "node e2e/android-background-memory.mjs --device SERIAL --app-id PACKAGE --out NEW_DIRECTORY [--phase both|boot|home]";

const { values } = parseArgs({
  options: {
    device: { type: "string" },
    "app-id": { type: "string" },
    out: { type: "string" },
    phase: { type: "string", default: "both" },
    help: { type: "boolean" },
  },
});
if (values.help) {
  console.log(USAGE);
  process.exit(0);
}
const { device, "app-id": appID, out, phase } = values;
if (!device || !out || !/^[a-zA-Z_][\w]*(\.[a-zA-Z_][\w]*)+$/.test(appID ?? "")
    || !["both", "boot", "home"].includes(phase)) {
  console.error(USAGE);
  process.exit(2);
}

const output = resolve(out);
mkdirSync(output);
const receipt = {
  package: appID,
  device,
  phase,
  status: "FAIL",
  sampleCount: SAMPLE_COUNT,
  sampleIntervalMs: SAMPLE_INTERVAL_MS,
  homeSettleMs: HOME_SETTLE_MS,
  targetResidentPssKiB: TARGET_KIB,
  phases: {},
};

function adb(...args) {
  try {
    return execFileSync(process.env.ADB_BIN || "adb", ["-s", device, ...args], {
      encoding: "utf8",
      timeout: 30_000,
      maxBuffer: 16 * 1024 * 1024,
      stdio: ["ignore", "pipe", "pipe"],
    });
  } catch {
    throw new Error(`ADB command failed (${args.join(" ")})`);
  }
}

function shell(...args) {
  return adb("shell", ...args);
}

function resolveActivity(user, category, packageName) {
  const args = [
    "cmd", "package", "resolve-activity", "--brief", "--user", user,
    "-a", "android.intent.action.MAIN", "-c", `android.intent.category.${category}`,
  ];
  if (packageName) args.push("-p", packageName);
  const resolved = shell(...args).trim().split(/\r?\n/).at(-1);
  if (!/^[\w.]+\/[\w.]+$/.test(resolved ?? "")
      || (packageName && !resolved.startsWith(`${packageName}/`))) {
    throw new Error(`Unable to resolve ${category} activity`);
  }
  return normalizeActivity(resolved);
}

function normalizeActivity(component) {
  if (!component) return null;
  const [packageName, className] = component.split("/");
  return `${packageName}/${className.startsWith(".") ? packageName + className : className}`;
}

function readActivities(user) {
  const records = shell("dumpsys", "activity", "activities");
  const foreground = [];
  const packageActivities = new Set();
  for (const line of records.split(/\r?\n/)) {
    const record = line.match(/ActivityRecord\{\S+ u(\d+) ([^\s}]+\/[^\s}]+)/);
    if (record?.[1] !== user) continue;
    const component = normalizeActivity(record[2]);
    if (/^\s*(?:mResumedActivity|topResumedActivity)\s*[:=]/.test(line)) foreground.push(component);
    if (component.startsWith(`${appID}/`)) packageActivities.add(component);
  }
  return { foreground, packageActivities: [...packageActivities] };
}

function readService(user) {
  const serviceName = "BackgroundSyncService";
  const records = shell("dumpsys", "activity", "services", appID)
    .split(/(?=^\s*\* ServiceRecord\{)/m);
  const details = records.find((item) => {
    const header = item.match(/^\s*\* ServiceRecord\{\S+ u(\d+) ([^\s}]+)/);
    return header?.[1] === user && header[2].startsWith(`${appID}/`) && header[2].endsWith(serviceName);
  });
  const record = details?.match(/ServiceRecord\{(\w+)/)?.[1];
  const process = details?.match(/\bapp=ProcessRecord\{\S+ (\d+):([^/\s]+)\//);
  const foreground = details?.match(/\bisForeground=true(?:\s+foregroundId=(\d+)\s+types=(\S+))?/);
  if (!record || !process || !foreground) throw new Error("BackgroundSyncService is not a running foreground service");
  return {
    record,
    pid: Number(process[1]),
    process: process[2],
    id: foreground[1] ?? null,
    type: foreground[2] ?? null,
    headlessRecovery: /^\s*intent=\{[^\n]*act=app\.uniclipboard\.engine\.action\.HEADLESS_RECOVERY\b/m.test(details),
    createdFromForeground: details.match(/\bcreatedFromFg=(true|false)\b/)?.[1] ?? null,
  };
}

function readConditions() {
  const wakefulness = shell("dumpsys", "power").match(/\bmWakefulness=(\w+)/)?.[1];
  const battery = shell("dumpsys", "battery");
  const powered = Object.fromEntries(
    [...battery.matchAll(/^\s*(AC|USB|Wireless|Dock) powered:\s*(true|false)\s*$/gm)]
      .map(([, source, enabled]) => [source, enabled === "true"]),
  );
  const defaultNetwork = shell("dumpsys", "connectivity")
    .match(/^\s*(?:Active|Current) default network:\s*(\d+)\s*$/m)?.[1];
  if (wakefulness !== "Awake" || !["AC", "USB", "Wireless"].every((source) => source in powered) || !defaultNetwork) {
    throw new Error("The screen must stay awake with readable power sources and an active default network");
  }
  return { wakefulness, powered, defaultNetwork };
}

function processesForPackage() {
  return shell("ps", "-A", "-o", "PID,NAME").split(/\r?\n/)
    .map((line) => line.trim().match(/^(\d+)\s+(\S+)$/))
    .filter((row) => row && (row[2] === appID || row[2].startsWith(`${appID}:`)))
    .map((row) => ({ pid: Number(row[1]), process: row[2] }))
    .sort((left, right) => left.pid - right.pid);
}

function readProcessMemory(process, tag) {
  const raw = shell("dumpsys", "meminfo", "-s", String(process.pid));
  const header = raw.match(/MEMINFO in pid (\d+) \[([^\]]+)\]/);
  const pss = raw.match(/\bTOTAL PSS:\s*(\d+)\s+TOTAL RSS:\s*(\d+)\s+TOTAL SWAP PSS:\s*(\d+)/);
  if (!header || Number(header[1]) !== process.pid || header[2] !== process.process || !pss) {
    throw new Error(`Unable to read proportional memory for ${process.process} (${process.pid})`);
  }
  const totalPssKiB = Number(pss[1]);
  const rssKiB = Number(pss[2]);
  const swapPssKiB = Number(pss[3]);
  if (totalPssKiB < swapPssKiB) throw new Error(`Inconsistent PSS for PID ${process.pid}`);
  // Keep adb's unmodified PSS summary, omitting object and database details.
  writeFileSync(join(output, `${tag}-${process.pid}.meminfo.txt`), raw.slice(0, pss.index + pss[0].length) + "\n");
  return { ...process, totalPssKiB, swapPssKiB, residentPssKiB: totalPssKiB - swapPssKiB, rssKiB };
}

function serviceKey(service) {
  return JSON.stringify([service.record, service.pid, service.process, service.id, service.type]);
}

function verifyStable(reference, user) {
  const service = readService(user);
  const conditions = readConditions();
  if (serviceKey(service) !== serviceKey(reference.service)) {
    throw new Error("Foreground service or its process changed during measurement");
  }
  if (JSON.stringify(conditions) !== JSON.stringify(reference.conditions)) {
    throw new Error("Screen, power source, or default network changed during measurement");
  }
  return { service, conditions };
}

async function waitForActivity(user, component) {
  for (let attempt = 0; attempt < 10; attempt++) {
    if (readActivities(user).foreground.includes(component)) return;
    await delay(500);
  }
  throw new Error(`Expected ${component} to be foreground`);
}

function verifyUnopenedSinceBoot() {
  const uptime = Number(shell("cat", "/proc/uptime").trim().split(/\s+/)[0]);
  const epoch = Number(shell("date", "+%s").trim());
  const offset = shell("date", "+%z").trim();
  if (!Number.isFinite(uptime) || !Number.isFinite(epoch) || !/^[+-]\d{4}$/.test(offset)) {
    throw new Error("Unable to identify the boot time for the unopened-app check");
  }
  const records = shell(`dumpsys usagestats | grep -F ' package=${appID} ' | grep -E 'type=(ACTIVITY_RESUMED|MOVE_TO_FOREGROUND)' || true`);
  for (const [, time] of records.matchAll(/time="(\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2})"/g)) {
    const zonedTime = `${time.replace(" ", "T")}${offset.slice(0, 3)}:${offset.slice(3)}`;
    if (Date.parse(zonedTime) / 1000 >= epoch - uptime - 2) {
      throw new Error("Android recorded an app Activity in the foreground since boot");
    }
  }
}

async function verifyHeadlessEngine(pid) {
  for (let attempt = 0; attempt < 20; attempt++) {
    const log = shell("logcat", "-d", "--pid", String(pid), "-s", "UnicEngineHost:I");
    if (/\bHeadless Go Engine started successfully\b/.test(log)) return;
    await delay(500);
  }
  throw new Error("The foreground service did not confirm native Engine startup");
}

async function capture(phaseName, user, launcher, reference) {
  const result = { samples: [] };
  receipt.phases[phaseName] = result;
  for (let index = 1; index <= SAMPLE_COUNT; index++) {
    const tag = `${phaseName}-${index}`;
    const snapshot = verifyStable(reference, user);
    const activities = readActivities(user);
    if (!activities.foreground.includes(launcher) || activities.foreground.some((app) => app.startsWith(`${appID}/`))) {
      throw new Error("The device must remain on its launcher during sampling");
    }
    if (phaseName === "boot" && activities.packageActivities.length !== 0) {
      throw new Error("The boot phase requires that the app has no Activity");
    }
    const before = processesForPackage();
    if (!before.some(({ pid }) => pid === snapshot.service.pid)) {
      throw new Error("Foreground service process is absent from the package process list");
    }
    const processes = before.map((process) => readProcessMemory(process, tag));
    if (JSON.stringify(before) !== JSON.stringify(processesForPackage())) {
      throw new Error("The package process list changed while a sample was being read");
    }
    verifyStable(reference, user);
    const residentPssKiB = processes.reduce((sum, process) => sum + process.residentPssKiB, 0);
    result.samples.push({
      index,
      at: new Date().toISOString(),
      ...snapshot,
      activities: activities.packageActivities,
      processes,
      residentPssKiB,
    });
    console.log(`${tag} resident PSS ${(residentPssKiB / 1024).toFixed(2)} MiB`);
    if (index < SAMPLE_COUNT) await delay(SAMPLE_INTERVAL_MS);
  }
  const totals = result.samples.map((sample) => sample.residentPssKiB).sort((left, right) => left - right);
  result.medianResidentPssKiB = totals[Math.floor(totals.length / 2)];
  result.status = result.medianResidentPssKiB <= TARGET_KIB ? "PASS" : "FAIL";
  console.log(`${phaseName} median ${(result.medianResidentPssKiB / 1024).toFixed(2)} MiB ${result.status}`);
}

function writeReceipt() {
  const rows = [
    "phase,sample,pid,process,total_pss_kib,swap_pss_kib,resident_pss_kib,rss_kib,package_resident_pss_kib",
  ];
  for (const [name, result] of Object.entries(receipt.phases)) {
    for (const sample of result.samples) {
      for (const process of sample.processes) {
        rows.push([
          name, sample.index, process.pid, process.process, process.totalPssKiB, process.swapPssKiB,
          process.residentPssKiB, process.rssKiB, sample.residentPssKiB,
        ].join(","));
      }
    }
  }
  writeFileSync(join(output, "samples.csv"), rows.join("\n") + "\n");
  writeFileSync(join(output, "receipt.json"), JSON.stringify(receipt, null, 2) + "\n");
}

try {
  const user = shell("am", "get-current-user").trim();
  if (!/^\d+$/.test(user)) throw new Error("Unable to identify the active Android user");
  const packageInfo = shell("dumpsys", "package", appID);
  const versionCode = packageInfo.match(/\bversionCode=(\d+)/)?.[1];
  const versionName = packageInfo.match(/^\s*versionName=([^\r\n]+)/m)?.[1];
  if (!versionCode || !versionName) throw new Error("The configured release package is not installed");
  receipt.android = {
    user,
    versionCode,
    versionName,
    model: shell("getprop", "ro.product.model").trim(),
    sdk: shell("getprop", "ro.build.version.sdk").trim(),
    boot: shell("cat", "/proc/sys/kernel/random/boot_id").trim(),
    debuggable: /^\s*pkgFlags=\[[^\]]*\bDEBUGGABLE\b/m.test(packageInfo),
  };
  const launcher = resolveActivity(user, "HOME");
  const reference = { service: readService(user), conditions: readConditions() };
  if (phase !== "home") {
    if (!reference.service.headlessRecovery || reference.service.createdFromForeground === "true") {
      throw new Error("The boot phase requires a HEADLESS_RECOVERY foreground service");
    }
    verifyUnopenedSinceBoot();
    await verifyHeadlessEngine(reference.service.pid);
    receipt.headlessEngineReady = true;
    await capture("boot", user, launcher, reference);
  }
  if (phase !== "boot") {
    const activity = resolveActivity(user, "LAUNCHER", appID);
    shell("am", "start", "-W", "--user", user, "-n", activity);
    await waitForActivity(user, activity);
    await delay(UI_VISIBLE_MS);
    await waitForActivity(user, activity);
    shell("input", "keyevent", "KEYCODE_HOME");
    await waitForActivity(user, launcher);
    console.log("Waiting 60 seconds on the system launcher");
    await delay(HOME_SETTLE_MS);
    await capture("home", user, launcher, reference);
  }
  if (Object.values(receipt.phases).some((result) => result.status !== "PASS")) {
    throw new Error("The 69 MiB resident PSS target was exceeded");
  }
  receipt.status = "PASS";
} catch (error) {
  receipt.error = error.message;
  console.error(error.message);
  process.exitCode = 1;
} finally {
  writeReceipt();
}

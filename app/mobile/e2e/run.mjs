import { androidExitRecord, androidFixtureAccess, driverSession, failureDeviceStatus, runIOSPixelScenes, shell, waitForEmulator } from "../../../e2e/mobile/device.mjs";
import { readBuildSource, sourceIdentity } from "../../../e2e/mobile/source.mjs";
import { execFile, execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import {
  copyFileSync,
  cpSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  readdirSync,
  realpathSync,
  rmSync,
  statSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, relative, resolve } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { fileURLToPath } from "node:url";
import { parseArgs } from "node:util";
import { clipboardFailureCode, seedIOSClipboard } from "./flows/ios-clipboard-fixture.mjs";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const flowRunner = resolve(root, "../../e2e/mobile/run-flow.mjs");
const args = process.argv.slice(2);
const shellFlows = ["shell", "search", "selection", "developer-transport"];
const nativeSuites = ["live", "v1", "migration"];
const suiteNames = ["pixels", "gestures", "tablet", "external", "shell", "account", "transfer-demo", ...nativeSuites, "native"];
if (args.length === 1 && args[0] === "--list") {
  console.log(JSON.stringify({ suites: suiteNames, shellFlows, nativeSuites }));
  process.exit(0);
}
if (args.includes("--help")) {
  console.log(
    `node e2e/run.mjs --platform ios|android --device SIMULATOR_ID --app /absolute/path/to/App.app|app.apk [--suite ${suiteNames.join("|")}] [--flow ${shellFlows.join("|")}] [--record-video] [--build-source FILE] [--output NEW_DIR]`,
  );
  process.exit(0);
}
const { values: options } = parseArgs({ args, options: {
  platform: { type: "string" }, device: { type: "string" }, app: { type: "string" },
  suite: { type: "string" }, flow: { type: "string" }, "build-source": { type: "string" },
  "record-video": { type: "boolean" }, output: { type: "string" },
}});
if (
  !["ios", "android"].includes(options.platform) ||
  !options.device ||
  !options.app
)
  throw new Error(
    "Explicit platform, simulator/emulator ID and app artifact are required",
  );
// The mobile engine appends the worker slot to the configured session name.
const driver = join(dirname(flowRunner), "node_modules/.bin/agent-device");
const appId = shell[options.platform];
const suite = options.suite ?? (options.platform === "ios" ? "native" : "shell");
const isolatedIOS = suite === "tablet" || suite === "gestures" || suite === "pixels";
if (isolatedIOS && options.platform !== "ios") throw new Error("This suite requires an iOS simulator");
if (!suiteNames.includes(suite)) throw new Error("Unknown E2E suite");
if (suite === "transfer-demo" && options.platform !== "ios") throw new Error("Transfer demo requires iOS");
if (options.flow !== undefined && (suite !== "shell" || !shellFlows.includes(options.flow))) {
  throw new Error(`Select one of ${shellFlows.join(", ")} with --suite shell`);
}
if (options["record-video"] && !["shell", "account", "transfer-demo"].includes(suite)) {
  throw new Error("Select the shell, account or transfer-demo suite for continuous recording");
}
const suites = suite === "native" ? nativeSuites : [suite];
const output = options.output ? resolve(options.output) : join(
  root,
  "e2e/results",
  `${new Date().toISOString().replaceAll(/[:.]/g, "-")}-${options.platform}-${process.pid}`,
);
mkdirSync(output, { recursive: !options.output, mode: 0o700 });
const scratch = realpathSync(mkdtempSync(join(tmpdir(), "unic-mobile-")));
const receipt = {
  kind: "native-ui-e2e",
  platform: options.platform,
  appId,
  suite,
  selected: options.flow ? [options.flow] : suites,
  completed: [],
  startedAt: new Date().toISOString(),
  status: "failed",
  stages: [],
};
let previousExit;
// Only publish messages constructed here. Host errors may contain paths or raw device output.
class SuiteError extends Error {}

function command(program, argv, stage, extraEnv = {}) {
  const started = performance.now();
  return new Promise((resolveCommand, rejectCommand) => {
    const child = execFile(program, argv, {
      cwd: root,
      encoding: "utf8",
      maxBuffer: 20 * 1024 * 1024,
      timeout: 15 * 60 * 1000,
      env: { ...process.env, ...extraEnv },
    }, (error, stdout) => {
      // Host tools may echo profile paths, launch arguments or clipboard data.
      receipt.stages.push({
        name: stage,
        durationMs: Math.round(performance.now() - started),
        exitCode: error ? (typeof error.code === "number" ? error.code : null) : 0,
        error: error?.signal ?? error?.code,
      });
      if (error) rejectCommand(new SuiteError(`${stage} failed`));
      else resolveCommand(stdout.trim());
    });
    child.stdin.on("error", () => {});
    child.stdin.end();
  });
}
async function installIOSClipboardFixture() {
  const source = join(root, "e2e/fixtures/ios-clipboard");
  const bundle = join(scratch, "ClipboardFixture.app");
  mkdirSync(bundle);
  copyFileSync(join(source, "Info.plist"), join(bundle, "Info.plist"));
  const sdk = await command(
    "xcrun", ["--sdk", "iphonesimulator", "--show-sdk-path"], "fixture-sdk",
  );
  const arch = process.arch === "x64" ? "x86_64" : process.arch;
  await command("xcrun", [
    "--sdk", "iphonesimulator", "swiftc", "-parse-as-library",
    "-target", `${arch}-apple-ios17.0-simulator`, "-sdk", sdk,
    join(source, "ClipboardFixture.swift"), "-o", join(bundle, "ClipboardFixture"),
  ], "build-clipboard-fixture");
  await command("codesign", ["--force", "--sign", "-", bundle], "sign-clipboard-fixture");
  receipt.clipboardFixtureSha256 = treeHash(bundle);
  await command("xcrun", ["simctl", "install", options.device, bundle], "install-clipboard-fixture");
}
const hash = (data) => createHash("sha256").update(data).digest("hex");
function treeHash(path) {
  if (!statSync(path).isDirectory()) return hash(readFileSync(path));
  function entries(dir) {
    return readdirSync(dir, { withFileTypes: true })
      .sort((a, b) => a.name.localeCompare(b.name))
      .flatMap((entry) =>
        entry.isDirectory()
          ? entries(join(dir, entry.name))
          : [join(dir, entry.name)],
      );
  }
  return hash(
    entries(path)
      .map((file) => `${relative(path, file)}:${hash(readFileSync(file))}`)
      .join("\n"),
  );
}
try {
  receipt.testSource = sourceIdentity();
  receipt.buildSource = options["build-source"] ? readBuildSource(options["build-source"]) : null;
  const artifact = realpathSync(options.app);
  receipt.artifact = {
    fileName: artifact.split("/").at(-1),
    sha256: treeHash(artifact),
  };
  if (options.platform === "android") {
    receipt.packageLockSha256 = hash(readFileSync(resolve(root, "../expo/package-lock.json")));
  } else {
    receipt.xcodeProjectSha256 = hash(readFileSync(resolve(root, "../ios/Unic.xcodeproj/project.pbxproj")));
  }
  receipt.e2eLockSha256 = hash(readFileSync(join(dirname(flowRunner), "bun.lock")));
  receipt.e2e = await command(process.execPath, [flowRunner, "--version"], "e2e-version");
  if (options.platform === "ios") {
    if (!artifact.endsWith(".app"))
      throw new SuiteError("Expected a Simulator .app");
    const devices = JSON.parse(
      await command("xcrun", ["simctl", "list", "devices", "--json"], "device-list"),
    );
    const runtime = Object.keys(devices.devices).find((key) =>
      key.includes(".iOS-") && devices.devices[key].some((item) => item.udid === options.device && item.state === "Booted"),
    );
    if (!runtime)
      throw new SuiteError("Select an already booted iOS Simulator");
    receipt.deviceSha256 = hash(options.device);
    const actual = await command(
      "/usr/libexec/PlistBuddy",
      ["-c", "Print :CFBundleIdentifier", join(artifact, "Info.plist")],
      "artifact-id",
    );
    if (actual !== appId)
      throw new SuiteError("Artifact is not the isolated UI shell");
    // Seeded demo cases belong to the archived comparison build. Never
    // reset a profile or run live acceptance against the wrong product.
    const comparison = ["shell", "account", "transfer-demo"].includes(suite);
    const legacy = readdirSync(artifact).includes("main.jsbundle");
    if (legacy !== comparison)
      throw new SuiteError(comparison ? "This comparison needs an archived demo app" : "Expected the native Swift app");
    if (suites.includes("live") || suite === "external" || isolatedIOS) {
      const installed = await command(
        "xcrun", ["simctl", "listapps", options.device], "ios-list-apps",
      );
      if (installed.includes(`"${appId}"`)) {
        await command("xcrun", ["simctl", "uninstall", options.device, appId], "ios-live-uninstall");
      }
    }
    await command(
      "xcrun",
      ["simctl", "install", options.device, artifact],
      "install",
    );
    if (suite === "pixels") {
      await command("python3", ["-B", join(dirname(flowRunner), "ios_gate/coverage.py"),
        join(output, "interactions.json")], "ios-interaction-scope");
    }
    if (isolatedIOS || suite === "external" || suites.some(name => nativeSuites.includes(name))) await installIOSClipboardFixture();
  } else {
    if (!artifact.endsWith(".apk") || !/^emulator-\d+$/.test(options.device))
      throw new SuiteError(
        "Expected an APK and an explicit Android emulator serial",
      );
    const actual = await command(
      process.env.APKANALYZER_BIN ?? "apkanalyzer",
      ["manifest", "application-id", artifact],
      "artifact-id",
    );
    if (actual !== appId)
      throw new SuiteError("Artifact is not the isolated UI shell");
    if (
      await command(
        "adb",
        ["-s", options.device, "shell", "getprop", "ro.kernel.qemu"],
        "emulator-check",
      ) !== "1"
    )
      throw new SuiteError("Physical devices are excluded");
    if (await command(
      "adb", ["-s", options.device, "shell", "getprop", "sys.boot_completed"], "boot-check",
    ) !== "1") throw new SuiteError("Select an already booted Android emulator");
    receipt.deviceSha256 = hash(options.device);
    receipt.emulatorHealth = await waitForEmulator(options.device);
    if (receipt.emulatorHealth.state !== "ready") throw new SuiteError("Android emulator health check failed");
    previousExit = androidExitRecord(options.device);
    // Suites share the same Release APK. Reuse only a byte-identical, single APK.
    const adb = ["-s", options.device];
    async function installedHash(stage) {
      const apk = await command("adb", [...adb, "shell", "pm", "path", appId], stage + "-path");
      if (!/^package:\/data\/app\/[^\s]+\/base\.apk$/.test(apk)) return null;
      const digest = await command("adb", [
        ...adb, "shell", "sha256sum", apk.slice("package:".length),
      ], stage + "-digest");
      return digest.split(/\s/)[0];
    }
    let installed = await installedHash("installed").catch(() => null);
    if (installed !== receipt.artifact.sha256) {
      await command("adb", [...adb, "install", "-r", "--no-streaming", artifact], "install");
      installed = await installedHash("verify-install");
    }
    if (installed !== receipt.artifact.sha256) throw new SuiteError("Installed APK checksum mismatch");
    receipt.installedSha256 = installed;
  }
  async function runFlow(name, stageName = name, env = {}) {
    const flow = name === "v1-migration" ? join(dirname(flowRunner), "v1-migration.e2e.mjs") : join(root, "e2e/flows", `${name}.mjs`);
    const flowOutput = join(output, stageName);
    const flowSha256 = hash(readFileSync(flow));
    receipt.stages.push({
      name: `${stageName}-flow`,
      sha256: flowSha256,
      output: relative(output, flowOutput),
    });
    await command(
      process.execPath,
      [
        flowRunner,
        "--platform", options.platform,
        "--device", options.device,
        "--flow", flow,
        "--output", flowOutput,
        ...(options["record-video"] || (isolatedIOS && suite !== "pixels") ? ["--record-video"] : []),
      ],
      stageName,
      { APP_ID: appId, ...env },
    );
    for (const file of ["receipt.json", "junit.xml"]) {
      const evidence = statSync(join(flowOutput, file), { throwIfNoEntry: false });
      if (!evidence?.isFile() || !evidence.size) throw new SuiteError(`${stageName}: missing or empty ${file}`);
    }
    const flowReceipt = JSON.parse(readFileSync(join(flowOutput, "receipt.json"), "utf8"));
    if (flowReceipt.status !== "PASS" || flowReceipt.sha256 !== flowSha256 ||
        flowReceipt.source !== receipt.testSource.commit ||
        flowReceipt.worktreeSha256 !== receipt.testSource.worktreeSha256) {
      throw new SuiteError(`${stageName}: flow evidence does not match the suite inputs`);
    }
  }

  // Closing a driver session can terminate the shell. Repair the source while
  // the same test is paused on the partial result, before it taps Retry.
  async function repairPartial(stage, repair) {
    const ready = join(scratch, "partial");
    const done = join(scratch, "repaired");
    const running = runFlow("migration-wait-partial", stage, { UNIC_REPAIR_DIR: scratch });
    try {
      while (!statSync(ready, { throwIfNoEntry: false })) {
        if (await Promise.race([running.then(() => true), delay(200, false)]))
          throw new SuiteError("Migration ended before the repair checkpoint");
      }
      await repair();
      writeFileSync(done, "ready");
    } catch (error) {
      writeFileSync(done, "failed");
      await running.catch(() => {});
      throw error;
    }
    await running;
  }

  async function iosGroupContainer(stage) {
    // On Xcode 27 a direct lookup by group ID can return usage (117)
    // even though the same application lists the group and its path.
    const groups = await command(
      "xcrun", ["simctl", "get_app_container", options.device, appId, "groups"], stage,
    );
    const matches = groups.split("\n").map(row => row.split("\t"))
      .filter(([id]) => id === `group.${appId}`);
    if (matches.length !== 1 || matches[0].length !== 2 || !matches[0][1].startsWith("/")) {
      throw new SuiteError("Expected the isolated iOS application's App Group container");
    }
    return matches[0][1];
  }

  async function querySQLiteCount(dbPath, sql, stageName) {
    const out = await command("sqlite3", ["-readonly", dbPath, sql], stageName);
    return Number.parseInt(out.trim(), 10);
  }

  async function clearAndroidProfile(stage) {
    const cleared = await command("adb", ["-s", options.device, "shell", "pm", "clear", appId], stage);
    if (cleared !== "Success") throw new SuiteError("Android Emulator could not clear the test profile");
  }

  for (const suite of suites) {
    if (suite === "v1") {
      // A previous migration suite can leave an Expo database that takes
      // precedence over the isolated v1 vault, even with launch overrides.
      if (options.platform === "android") await clearAndroidProfile("android-v1-clear");
      await runFlow("v1-migration");
    } else if (suite === "migration") {
      const generator = join(root, "e2e/fixtures/legacy-mobile/generate.py");
      receipt.fixtureGeneratorSha256 = hash(readFileSync(generator));
      const fixtureDir = join(scratch, "legacy-fixtures");
      const manifest = JSON.parse(
        await command("python3", [generator, "--out", fixtureDir], "generate-legacy-fixtures"),
      );
      receipt.legacyFixtureManifest = {};
      for (const key of ["ios_app_group", "ios_sandbox", "android"]) {
        const { db_sha256, active_rows, initial_recoverable } = manifest[key];
        receipt.legacyFixtureManifest[key] = { db_sha256, active_rows, initial_recoverable };
      }

      if (options.platform === "ios") {
        // Scenario A: iOS App Group layout (Databases/uniclipboard.db + extensionless payloads/).
        const agTarget = join(scratch, "ios-app-group-target");
        mkdirSync(agTarget, { recursive: true });
        await command("xcrun", ["simctl", "terminate", options.device, appId], "ios-ag-terminate").catch(() => {});
        await runFlow("migration-clear-clipboard");
        await command("xcrun", ["simctl", "launch", options.device, appId], "ios-ag-launch", {
          SIMCTL_CHILD_UNIC_MOBILE_DATA_DIR: agTarget,
          SIMCTL_CHILD_UNIC_MOBILE_LEGACY_DB: manifest.ios_app_group.db_path,
          SIMCTL_CHILD_UNIC_MOBILE_LEGACY_ATTACHMENTS: manifest.ios_app_group.payloads_dir,
        });
        await runFlow("migration-done-enter", "ios-app-group-done-enter");
        const agCount = await querySQLiteCount(
          join(agTarget, "unic.db"),
          "SELECT count(*) FROM clip_items;",
          "ios-ag-verify-count",
        );
        if (agCount !== manifest.ios_app_group.active_rows) {
          throw new SuiteError(`iOS App Group migrated count=${agCount}, expected ${manifest.ios_app_group.active_rows}`);
        }
        const agSourceHash = hash(readFileSync(manifest.ios_app_group.db_path));
        if (agSourceHash !== manifest.ios_app_group.db_sha256) {
          throw new SuiteError("iOS App Group source uniclipboard.db was modified");
        }
        const agMarker = JSON.parse(readFileSync(join(agTarget, "mobile-setup.json"), "utf8"));
        if (!agMarker.complete || agMarker.source_kind !== "mobile_sqlite") {
          throw new SuiteError("Unexpected iOS App Group setup marker");
        }

        // Scenario B: Zero-override iOS Sandbox default path (Documents/SQLite + Documents/clipboards + Library/Caches/temp_files).
        await command("xcrun", ["simctl", "terminate", options.device, appId], "ios-sb-terminate").catch(() => {});
        await command("xcrun", ["simctl", "uninstall", options.device, appId], "ios-sb-uninstall").catch(() => {});
        await command("xcrun", ["simctl", "install", options.device, artifact], "ios-sb-reinstall");
        const container = await command("xcrun", ["simctl", "get_app_container", options.device, appId, "data"], "ios-sb-container");
        const groupContainer = await iosGroupContainer("ios-sb-group-container");
        const sbTarget = join(groupContainer, "Library/Application Support/unic-v2");
        rmSync(sbTarget, { recursive: true, force: true });
        cpSync(join(fixtureDir, "ios-sandbox/Documents/SQLite"), join(container, "Documents/SQLite"), { recursive: true });
        cpSync(join(fixtureDir, "ios-sandbox/Documents/clipboards"), join(container, "Documents/clipboards"), { recursive: true });
        mkdirSync(join(container, "Library/Caches"), { recursive: true });
        cpSync(join(fixtureDir, "ios-sandbox/Library/Caches/temp_files"), join(container, "Library/Caches/temp_files"), { recursive: true });

        await command("xcrun", ["simctl", "launch", options.device, appId], "ios-sb-launch");
        await repairPartial("ios-sb-partial-repair", async () => {
          const sbPartialCount = await querySQLiteCount(
            join(sbTarget, "unic.db"),
            "SELECT count(*) FROM clip_items;",
            "ios-sb-verify-partial-count",
          );
          if (sbPartialCount !== manifest.ios_sandbox.initial_recoverable) {
            throw new SuiteError(`iOS sandbox partial count=${sbPartialCount}, expected ${manifest.ios_sandbox.initial_recoverable}`);
          }
          const sbSourceHash = hash(readFileSync(join(container, "Documents/SQLite/uniclipboard.db")));
          if (sbSourceHash !== manifest.ios_sandbox.db_sha256) {
            throw new SuiteError("iOS sandbox source uniclipboard.db was modified");
          }

          // Restore missing attachment and verify retry -> complete -> enter history.
          const repairDir = join(container, "Documents/clipboards/history/File-sb-missing-3");
          mkdirSync(repairDir, { recursive: true });
          copyFileSync(join(fixtureDir, "ios-sandbox/repair/missing.txt"), join(repairDir, "missing.txt"));
        });

        const sbFinalCount = await querySQLiteCount(
          join(sbTarget, "unic.db"),
          "SELECT count(*) FROM clip_items;",
          "ios-sb-verify-final-count",
        );
        if (sbFinalCount !== manifest.ios_sandbox.active_rows) {
          throw new SuiteError(`iOS sandbox final count=${sbFinalCount}, expected ${manifest.ios_sandbox.active_rows}`);
        }
        const sbMarker = JSON.parse(readFileSync(join(sbTarget, "mobile-setup.json"), "utf8"));
        if (!sbMarker.complete || sbMarker.source_kind !== "mobile_sqlite") {
          throw new SuiteError("Unexpected iOS sandbox setup marker");
        }

        // Cold restart must bypass Setup and preserve migrated history.
        await command("xcrun", ["simctl", "terminate", options.device, appId], "ios-sb-stop-for-restart").catch(() => {});
        await command("xcrun", ["simctl", "launch", options.device, appId], "ios-sb-relaunch");
        await runFlow("migration-restart-bypass", "ios-sb-restart-bypass");
      } else {
        const shell = ["-s", options.device, "shell"];
        await clearAndroidProfile("android-mig-clear");

        const asApp = androidFixtureAccess(options.device);
        receipt.androidStagingMode = "private-sandbox";
        const base = `/data/data/${appId}`;
        const files = `${base}/files`;
        const target = `${files}/unic-v2`;
        const source = `${files}/SQLite/uniclipboard.db`;
        const androidFixtureDir = join(fixtureDir, "android");
        const input = execFileSync("tar", ["-C", androidFixtureDir, "-cf", "-", "SQLite", "clipboards", "temp_files"], {
          env: { ...process.env, COPYFILE_DISABLE: "1" },
        });
        asApp(["mkdir", "-p", files, `${base}/cache`]);
        asApp(["tar", "--no-same-owner", "-xf", "-", "-C", files], { input });
        asApp(["mv", `${files}/temp_files`, `${base}/cache/temp_files`]);
        const launchArgs = [...shell, "am", "start", "-W", "-n", `${appId}/app.uniclipboard.engine.HomeActivity`];

        async function verifyImport(stage, expected) {
          if (asApp(["sha256sum", source]).split(/\s+/)[0] !== manifest.android.db_sha256)
            throw new SuiteError("Android legacy source changed");
          // Include the WAL for an import that has not been checkpointed yet.
          const dir = join(scratch, stage);
          mkdirSync(dir);
          const input = asApp(["tar", "-cf", "-", "-C", target,
            "unic.db", ...asApp(["ls", target]).split(/\s+/).filter(file => file === "unic.db-wal"),
          ], { encoding: "buffer", maxBuffer: 64 * 1024 * 1024 });
          execFileSync("tar", ["-xf", "-", "-C", dir], { input });
          const count = await querySQLiteCount(join(dir, "unic.db"), "SELECT count(*) FROM clip_items;", stage);
          if (count !== expected) throw new SuiteError(`Android ${stage} count=${count}, expected ${expected}`);
        }

        const launch = await command("adb", launchArgs, "android-mig-launch");
        if (!/^Status: ok$/m.test(launch)) throw new SuiteError("Android Emulator could not launch migration test");
        await repairPartial("android-partial-repair", async () => {
          await verifyImport("android-partial-count", manifest.android.initial_recoverable);
          const repair = `${files}/clipboards/history/File-android-missing-7`;
          asApp(["mkdir", "-p", repair]);
          asApp(["tee", `${repair}/deferred.txt`], { input: readFileSync(join(androidFixtureDir, "repair/deferred.txt")) });
        });
        await verifyImport("android-final-count", manifest.android.active_rows);
        const marker = JSON.parse(asApp(["cat", `${target}/mobile-setup.json`]));
        if (!marker.complete || marker.source_kind !== "mobile_sqlite") throw new SuiteError("Unexpected Android setup marker");
        await command("adb", [...shell, "am", "force-stop", appId], "android-mig-stop");
        const relaunch = await command("adb", launchArgs, "android-mig-relaunch");
        if (!/^Status: ok$/m.test(relaunch)) throw new SuiteError("Android Emulator could not relaunch after migration");
        await runFlow("migration-restart-bypass", "android-restart-bypass");
      }
    } else if (suite === "account") {
      await runFlow("account-deletion-disclosure");
      if (options.platform === "ios") await runFlow("ios-cloud-reauth");
    } else if (suite === "transfer-demo") {
      await runFlow("ios-transfer-demo-e2e");
    } else {
      const flows = suite === "gestures" ? ["ios-native-history", "ios-list", "ios-history-actions", "ios-settings", "ios-keyboard", "ios-inbox-recovery", "ios-history-scroll"]
        : suite === "pixels" ? ["live-setup", "ios-pixels"]
        : suite === "tablet" ? ["live-setup", "ios-tablet"]
        : suite === "external" ? ["live-setup", "external-access"]
        : suite === "live" ? ["live-setup", "live-history", "live-devices-settings"]
        : options.flow ? [options.flow] : shellFlows;
      if (suite === "live" && options.platform === "android") {
        flows.splice(2, 0, "live-history-delete", "live-history-batch-delete", "android-pair-scan");
      }
      if (suite === "live" && options.platform === "ios") {
        flows.splice(2, 0, "ios-pair-scan");
      }
      for (const name of flows) {
        if (name === "ios-pair-scan") {
          await command("xcrun", ["simctl", "launch", "--terminate-running-process", options.device, appId],
            "ios-pair-scan-launch", { SIMCTL_CHILD_UNIC_E2E_EMPTY_SCANNER: "1" });
        }
        if (options.platform === "ios" && (name === "live-setup" || name === "ios-native-history")) {
          const groupContainer = await iosGroupContainer("ios-live-group-container");
          rmSync(join(groupContainer, "Library/Application Support/unic-v2"), { recursive: true, force: true });
          rmSync(join(groupContainer, "keyboard-bridge"), { recursive: true, force: true });
          try {
            await seedIOSClipboard(options.device, "clipboard-fixture-clear");
          } catch (error) {
            throw new SuiteError(clipboardFailureCode(error) ?? "iOS live clipboard fixture clear failed");
          }
          // Hosted cold starts can spend more than the default four minutes
          // building, connecting to, and health-checking the XCTest runner.
          await command(process.execPath, [
            driver, "prepare", "ios-runner", "--platform", "ios", "--udid", options.device,
            "--session", driverSession(options.device) + "-0", "--timeout", "420000",
          ], "ios-live-prepare-runner");
        }
        if (options.platform === "android" && ["live-setup", "live-devices-settings", "android-pair-scan"].includes(name)) {
          const shell = ["-s", options.device, "shell"];
          if (name === "live-setup") {
            await clearAndroidProfile("clear-profile");
            // Start the snapshot helper before recording. Never persist the returned tree.
            const opened = JSON.parse(await command(process.execPath, [
              driver, "open", appId, "--foreground", "--platform", "android", "--serial", options.device,
              "--timeout", "85000",
              "--session", driverSession(options.device) + "-0", "--json",
            ], "android-live-open"));
            if (!opened.data?.snapshot || opened.data.initialSnapshotError) {
              const code = opened.data?.initialSnapshotError?.code;
              receipt.initialSnapshotFailure = ["TIMEOUT", "COMMAND_FAILED", "DEVICE_NOT_FOUND", "APP_NOT_RUNNING"].includes(code)
                ? code : "SNAPSHOT_UNAVAILABLE";
              throw new SuiteError("Android initial snapshot failed");
            }
            // The first snapshot may still be the splash screen. Read only,
            // in the recording session, before starting the business flow.
            try {
              await command(process.execPath, [
                driver, "wait", "text", "setup-start-clean", "85000",
                "--platform", "android", "--serial", options.device,
                "--session", driverSession(options.device) + "-0", "--json",
              ], "android-live-setup-ready");
            } catch (error) {
              // The flow recorder has not started yet. Keep the original failure
              // even when the emulator stops responding during capture.
              try {
                const png = execFileSync("adb", ["-s", options.device, "exec-out", "screencap", "-p"], {
                  timeout: 5000, maxBuffer: 20 * 1024 * 1024, stdio: ["ignore", "pipe", "pipe"],
                });
                const dir = join(output, name, "results", "case-1");
                mkdirSync(dir, { recursive: true, mode: 0o700 });
                writeFileSync(join(dir, "setup-not-ready.png"), png, { mode: 0o600 });
                receipt.setupFailureScreenshot = true;
              } catch {
                receipt.setupFailureScreenshot = false;
              }
              throw error;
            }
          } else {
            await command("adb", [...shell, "am", "force-stop", appId], "stop-app");
            const args = [...shell, "am", "start", "-W", "-n", appId + "/app.uniclipboard.engine.HomeActivity"];
            if (name === "android-pair-scan") args.push("--es", "UNIC_E2E_EMPTY_SCANNER", "1");
            const launch = await command("adb", args, name + "-launch");
            if (!/^Status: ok$/m.test(launch)) throw new SuiteError("Android Emulator could not start the test app");
          }
        }
        if (options.platform === "android" && (name === "live-history" || name === "live-history-batch-delete")) {
          const text = name === "live-history" ? "Unic Mobile E2E" : "Unic Mobile Delete E2E";
          await command("adb", ["-s", options.device, "shell", `am start -W -a android.intent.action.SEND -t text/plain --es android.intent.extra.TEXT '${text}' -n ${appId}/app.uniclipboard.engine.HomeActivity`], `${name}-seed-share-intent`);
        }
        if (name === "live-history-delete") {
          const adb = ["-s", options.device];
          const media = "content://media/external/images/media";
          const fixture = join(root, "e2e/fixtures/history-delete.png");
          const fileName = `unic-history-delete-${process.pid}.png`;
          const remote = `/sdcard/Download/${fileName}`;
          receipt.historyImageFixtureSha256 = treeHash(fixture);
          try {
            await command("adb", [...adb, "push", fixture, remote], "push-history-image");
            await command("adb", [
              ...adb, "shell", "am", "broadcast", "-a",
              "android.intent.action.MEDIA_SCANNER_SCAN_FILE", "-d", `file://${remote}`,
            ], "scan-history-image");
            let imageId;
            for (let attempt = 1; attempt <= 5 && !imageId; attempt++) {
              const rows = await command("adb", [
                ...adb, "shell", "content", "query", "--uri", media, "--projection", "_id:_display_name",
              ], `lookup-history-image-${attempt}`);
              imageId = rows.split("\n")
                .find((row) => row.endsWith(`_display_name=${fileName}`))
                ?.match(/_id=(\d+),/)?.[1];
              if (!imageId) await delay(500);
            }
            if (!imageId) throw new SuiteError("Android Emulator could not index the history image fixture");
            const uri = `${media}/${imageId}`;
            const launch = await command("adb", [
              ...adb, "shell", "am", "start", "-W", "-a", "android.intent.action.SEND", "-t", "image/png",
              "--grant-read-uri-permission", "-d", uri, "--eu", "android.intent.extra.STREAM", uri,
              "-n", `${appId}/app.uniclipboard.engine.HomeActivity`,
            ], "seed-image-share-intent");
            receipt.imageShareStatus = launch.match(/^Status: (ok|timeout|error)$/m)?.[1] ?? "unknown";
            if (receipt.imageShareStatus !== "ok") throw new SuiteError("Android Emulator could not share the history image fixture");
            await runFlow(name);
          } finally {
            // Preserve the original Flow failure if cleanup fails too.
            receipt.historyImageRemoved = await command(
              "adb", [...adb, "shell", "rm", "-f", remote], "remove-history-image",
            ).then(() => true, () => false);
          }
          if (!receipt.historyImageRemoved) throw new SuiteError("Android history image cleanup failed");
        } else if (name === "ios-pixels") {
          const appearance = (...args) => command("xcrun",
            ["simctl", "ui", options.device, "appearance", ...args], "ios-appearance");
          const original = await appearance();
          if (!["light", "dark"].includes(original)) throw new SuiteError("Unknown iOS appearance");
          try {
            for (const theme of ["light", "dark"]) {
              await appearance(theme);
              const stage = name + "-" + theme;
              await runFlow(name, stage, { PIXEL_OUTPUT: join(output, stage) });
            }
            await runIOSPixelScenes(options.device, join(output, "scenes-seed"), true);
            for (const theme of ["light", "dark"]) {
              await appearance(theme);
              await runFlow("ios-detail-return", "ios-detail-return-" + theme);
              await runIOSPixelScenes(options.device, join(output, "scenes-" + theme));
            }
          } finally {
            await appearance(original);
          }
          await command("python3", [join(dirname(flowRunner), "ios_pixels.py"), output], "ios-pixel-laws");
          receipt.pixels = JSON.parse(readFileSync(join(output, "pixels.json"), "utf8"));
        } else {
          await runFlow(name);
        }
      }
    }
    receipt.completed.push(options.flow ?? suite);
  }
  receipt.status = "passed";
} catch (error) {
  receipt.error = error instanceof SuiteError ? error.message : "Host or fixture operation failed";
  if (receipt.deviceSha256) receipt.deviceStatus = failureDeviceStatus(options.platform, options.device, previousExit);
  process.exitCode = 1;
} finally {
  try {
    rmSync(scratch, { recursive: true, force: true });
    receipt.scratchRemoved = true;
  } catch {
    receipt.scratchRemoved = false;
    receipt.status = "failed";
    receipt.error ??= "Mobile scratch cleanup failed";
    process.exitCode = 1;
  }
  receipt.finishedAt = new Date().toISOString();
  writeFileSync(
    join(output, "receipt.json"),
    JSON.stringify(receipt, null, 2) + "\n",
  );
  console.log(`${receipt.status}: ${relative(root, output)}/receipt.json`);
}

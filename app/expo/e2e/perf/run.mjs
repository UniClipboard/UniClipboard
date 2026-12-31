import { execFile, spawn } from "node:child_process";
import { createHash, randomUUID } from "node:crypto";
import {
  existsSync,
  mkdirSync,
  readFileSync,
  readdirSync,
  realpathSync,
  statSync,
  writeFileSync,
} from "node:fs";
import { dirname, join, relative, resolve } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { fileURLToPath, pathToFileURL } from "node:url";
import { inspectDevice, shell } from "../../../../e2e/mobile/device.mjs";
import {
  DEFAULT_BUDGETS,
  aggregateScenarioIterations,
  evaluateScenario,
  findXctraceHitchSchema,
  parseAndroidGfxInfo,
  parseAndroidRefreshRate,
  parseFlashlightReport,
  parseIOSXctraceHitches,
  renderSummaryMarkdown,
} from "./parsers.mjs";

const perfDir = dirname(fileURLToPath(import.meta.url));
const root = resolve(perfDir, "../..");
const flowRunner = resolve(root, "../../e2e/mobile/run-flow.mjs");
const scenarioPath = (name) => join(perfDir, "flows", `${name}.mjs`);
const defaultScenarios = ["history-scroll", "tab-and-detail", "settings-subpages", "search-typing"];

function usage() {
  console.log(`Usage:
  node e2e/perf/run.mjs --platform android|ios --device DEVICE_ID [options]

Options:
  --platform android|ios      Target mobile platform (required)
  --device DEVICE_ID          Exact Android ADB serial or iOS UDID (required, no names)
  --app PATH                  Optional .apk or .app to install before benchmarking
  --app-id ID                 Defaults to the isolated app ID for the selected platform
  --scenarios LIST            Comma-separated flow names (default: ${defaultScenarios.join(",")})
  --iterations N              Measured iterations per scenario after 1 warmup (default: 3)
  --collector MODE            auto|gfxinfo|flashlight|both|xctrace (default: auto)
  --baseline PATH             Optional previous receipt.json for regression deltas
  --output DIR                Output directory (default: e2e/results/perf-<ts>-<platform>-<pid>)
  --strict                    Exit with code 1 when any scenario exceeds smoothness budget
  --dry-run                   Validate arguments and flows without running device commands
  --help                      Show this help
`);
}

function parseArgs(argv) {
  const opts = {
    scenarios: defaultScenarios,
    iterations: 3,
    collector: "auto",
    strict: false,
    dryRun: false,
  };
  for (let i = 0; i < argv.length; i++) {
    const flag = argv[i];
    if (flag === "--help") {
      usage();
      process.exit(0);
    }
    if (flag === "--strict") {
      opts.strict = true;
      continue;
    }
    if (flag === "--dry-run") {
      opts.dryRun = true;
      continue;
    }
    const next = argv[i + 1];
    if (!next || next.startsWith("--")) {
      throw new Error(`Missing value for ${flag}. Use --help for usage.`);
    }
    i++;
    switch (flag) {
      case "--platform":
        opts.platform = next;
        break;
      case "--device":
        if (opts.device !== undefined) throw new Error("Specify exactly one --device");
        opts.device = next;
        break;
      case "--app":
        opts.app = next;
        break;
      case "--app-id":
        opts.appId = next;
        break;
      case "--scenarios":
        opts.scenarios = next.split(",").map((s) => s.trim()).filter(Boolean);
        break;
      case "--iterations": {
        const n = Number.parseInt(next, 10);
        if (!Number.isFinite(n) || n < 1 || n > 20) {
          throw new Error("--iterations must be an integer between 1 and 20");
        }
        opts.iterations = n;
        break;
      }
      case "--collector":
        opts.collector = next;
        break;
      case "--baseline":
        opts.baseline = next;
        break;
      case "--output":
        opts.output = next;
        break;
      default:
        throw new Error(`Unknown option: ${flag}. Use --help for usage.`);
    }
  }

  if (!["android", "ios"].includes(opts.platform) || !opts.device) {
    throw new Error("--platform (android|ios) and --device are required. Use --help for usage.");
  }

  if (/\s/.test(opts.device)) throw new Error("Use an exact device ID, not a display name");
  opts.appId ??= shell[opts.platform];
  if (opts.appId !== shell[opts.platform]) {
    throw new Error("Only the isolated UI shell is supported");
  }

  if (opts.collector === "auto") {
    opts.collector = opts.platform === "android" ? "gfxinfo" : "xctrace";
  }

  const validCollectors =
    opts.platform === "android" ? ["gfxinfo", "flashlight", "both"] : ["xctrace"];
  if (!validCollectors.includes(opts.collector)) {
    throw new Error(
      `Collector "${opts.collector}" is not valid for ${opts.platform} (allowed: ${validCollectors.join(", ")})`,
    );
  }

  if (opts.scenarios.length === 0) {
    throw new Error("At least one scenario is required");
  }

  for (const name of opts.scenarios) {
    if (!/^[a-z0-9-]+$/.test(name) || !existsSync(scenarioPath(name)) ||
        realpathSync(scenarioPath(name)) !== scenarioPath(name)) {
      throw new Error("Unknown scenario. Select a flow from e2e/perf/flows.");
    }
  }

  return opts;
}

const hash = (data) => createHash("sha256").update(data).digest("hex");

function treeHash(targetPath) {
  if (!statSync(targetPath).isDirectory()) return hash(readFileSync(targetPath));
  const walk = (dir) =>
    readdirSync(dir, { withFileTypes: true })
      .sort((a, b) => a.name.localeCompare(b.name))
      .flatMap((entry) =>
        entry.isDirectory() ? walk(join(dir, entry.name)) : [join(dir, entry.name)],
      );
  return hash(
    walk(targetPath)
      .map((file) => `${relative(targetPath, file)}:${hash(readFileSync(file))}`)
      .join("\n"),
  );
}

const opts = parseArgs(process.argv.slice(2));
// Resolve all workloads before installing or launching anything on the target.
for (const name of opts.scenarios) {
  const flow = await import(pathToFileURL(scenarioPath(name)).href);
  if (!flow.title || typeof flow.default !== "function" || flow.fixture ||
      (flow.only && flow.only !== opts.platform)) throw new Error(`Invalid performance flow: ${name}`);
}
const outputDir = opts.output
  ? resolve(opts.output)
  : join(
      root,
      "e2e/results",
      `perf-${new Date().toISOString().replaceAll(/[:.]/g, "-")}-${opts.platform}-${process.pid}`,
    );

if (opts.dryRun) {
  const plan = {
    mode: "dry-run",
    platform: opts.platform,
    device: `sha256:${hash(opts.device)}`,
    appId: opts.appId,
    collector: opts.collector,
    iterations: opts.iterations,
    scenarios: opts.scenarios.map((s) => relative(root, scenarioPath(s))),
    budgets: DEFAULT_BUDGETS[opts.platform],
  };
  console.log(JSON.stringify(plan, null, 2));
  process.exit(0);
}

mkdirSync(outputDir, { recursive: true });

const receipt = {
  kind: "mobile-smoothness-benchmark",
  startedAt: new Date().toISOString(),
  platform: opts.platform,
  device: `sha256:${hash(opts.device)}`,
  deviceType: "unknown",
  deviceInfo: {},
  appId: opts.appId,
  collector: opts.collector,
  iterations: opts.iterations,
  budgets: DEFAULT_BUDGETS[opts.platform],
  warnings: [],
  stages: [],
  scenarios: {},
  status: "failed",
};

const baselineReceipt = opts.baseline
  ? JSON.parse(readFileSync(resolve(opts.baseline), "utf8"))
  : null;

function command(program, argv, stage, extraEnv = {}) {
  return new Promise((resolveCmd, rejectCmd) => {
    const child = execFile(
      program,
      argv,
      {
        cwd: root,
        encoding: "utf8",
        maxBuffer: 30 * 1024 * 1024,
        timeout: 15 * 60 * 1000,
        env: { ...process.env, ...extraEnv },
      },
      (error, stdout, stderr) => {
        try {
          // Both the driver and Flashlight can echo screen content on failure.
          if (program !== process.execPath && !extraEnv.ANDROID_SERIAL &&
              stage !== "android-display-info") {
            writeFileSync(join(outputDir, `${stage}.log`), (stdout + stderr).replaceAll(opts.device, "[device]"));
          }
          receipt.stages.push({
            name: stage,
            exitCode: error ? (typeof error.code === "number" ? error.code : null) : 0,
            error: error?.signal ?? error?.code,
          });
          if (error) rejectCmd(new Error(`${stage} failed`));
          else resolveCmd(stdout.trim());
        } catch (logErr) {
          rejectCmd(logErr);
        }
      },
    );
    child.stdin?.on("error", () => {});
    child.stdin?.end();
  });
}

// Flashlight accepts a single shell command, including on paths with spaces.
function shellQuote(value) {
  return "'" + value.replaceAll("'", "'\\''") + "'";
}

async function runFlow(scenarioName, stageName, flashlightReport) {
  const flowOutput = join(outputDir, `${stageName}-${randomUUID()}`);
  const args = [
    flowRunner,
    "--platform", opts.platform,
    "--device", opts.device,
    "--flow", scenarioPath(scenarioName),
    "--output", flowOutput,
  ];
  receipt.stages.push({ name: `${stageName}-flow`, output: relative(outputDir, flowOutput) });
  const env = { APP_ID: opts.appId };
  if (opts.platform === "android") env.ANDROID_SERIAL = opts.device;
  const startedMs = Date.now();
  if (flashlightReport) {
    await command(
      process.env.FLASHLIGHT_BIN ?? "flashlight",
      [
        "test",
        "--bundleId", opts.appId,
        "--testCommand", [process.execPath, ...args].map(shellQuote).join(" "),
        "--resultsFilePath", flashlightReport,
        "--iterationCount", "1",
      ],
      stageName,
      env,
    );
  } else {
    await command(process.execPath, args, stageName, env);
  }
  const elapsedSeconds = (Date.now() - startedMs) / 1000;
  for (const file of ["receipt.json", "junit.xml"]) {
    const artifact = statSync(join(flowOutput, file), { throwIfNoEntry: false });
    if (!artifact?.isFile() || !artifact.size) throw new Error(`${stageName}: missing or empty ${file}`);
  }
  // Flashlight may return a report even when its test command failed.
  if (JSON.parse(readFileSync(join(flowOutput, "receipt.json"), "utf8")).status !== "PASS") {
    throw new Error(`${stageName}: flow did not pass`);
  }
  return elapsedSeconds;
}

async function detectAndroidDevice() {
  const adb = (subArgs, stage) => command("adb", ["-s", opts.device, ...subArgs], stage);
  if (receipt.deviceType === "emulator") {
    receipt.warnings.push("Emulator frame timing is virtualized. Use it only for emulator comparisons.");
  }
  const [model, sdk, release, displayDump] = await Promise.all([
    adb(["shell", "getprop", "ro.product.model"], "android-model").catch(() => "unknown"),
    adb(["shell", "getprop", "ro.build.version.sdk"], "android-sdk").catch(() => "unknown"),
    adb(["shell", "getprop", "ro.build.version.release"], "android-release").catch(() => "unknown"),
    adb(["shell", "dumpsys", "display"], "android-display-info").catch(() => ""),
  ]);
  const refreshRateHz = parseAndroidRefreshRate(displayDump);
  receipt.deviceInfo = { model, sdk, release, refreshRateHz };

  if (opts.app) {
    const artifact = realpathSync(opts.app);
    receipt.artifact = { fileName: artifact.split("/").at(-1), sha256: treeHash(artifact) };
    const actual = await command(
      process.env.APKANALYZER_BIN ?? "apkanalyzer",
      ["manifest", "application-id", artifact],
      "artifact-id",
    );
    if (actual !== opts.appId) throw new Error("Expected an isolated UI shell APK");
    await adb(["install", "-r", "--no-streaming", artifact], "android-install");
  }

  // Launch app so it is warm and foregrounded before scenarios begin.
  await adb(["shell", "am", "start", "-W", "-n", `${opts.appId}/app.uniclipboard.engine.HomeActivity`], "android-launch");
  await delay(1500);
  return refreshRateHz;
}

async function detectIOSDevice() {
  const simulator = receipt.deviceType === "simulator";
  if (simulator) {
    receipt.warnings.push("Simulator frame timing is virtualized. Use a physical iPhone for release baselines.");
  }
  // xctrace --attach takes an executable name or PID, not a bundle ID.
  let executable = "UniClipboardUIShell";
  if (opts.app) {
    const artifact = realpathSync(opts.app);
    receipt.artifact = { fileName: artifact.split("/").at(-1), sha256: treeHash(artifact) };
    const actual = await command(
      "/usr/libexec/PlistBuddy",
      ["-c", "Print :CFBundleIdentifier", join(artifact, "Info.plist")],
      "artifact-id",
    );
    if (actual !== opts.appId) throw new Error("Expected an isolated UI shell app");
    executable = await command(
      "/usr/libexec/PlistBuddy",
      ["-c", "Print :CFBundleExecutable", join(artifact, "Info.plist")],
      "artifact-executable",
    );
    const install = simulator
      ? ["simctl", "install", opts.device, artifact]
      : ["devicectl", "device", "install", "app", "--device", opts.device, artifact];
    await command("xcrun", install, "ios-install");
  }
  receipt.deviceInfo.executable = executable;
  const launch = simulator
    ? ["simctl", "launch", opts.device, opts.appId]
    : ["devicectl", "device", "process", "launch", "--device", opts.device, opts.appId];
  await command("xcrun", launch, "ios-launch");
  await delay(1500);
}

async function runAndroidIteration(scenarioName, iterIndex, refreshRateHz) {
  const result = { iteration: iterIndex };
  const tag = `${scenarioName}-iter${iterIndex}`;

  if (opts.collector === "gfxinfo" || opts.collector === "both") {
    await command(
      "adb",
      ["-s", opts.device, "shell", "dumpsys", "gfxinfo", opts.appId, "reset"],
      `${tag}-gfx-reset`,
    );
    result.elapsedSeconds = await runFlow(scenarioName, `${tag}-e2e`);
    const rawGfx = await command(
      "adb",
      ["-s", opts.device, "shell", "dumpsys", "gfxinfo", opts.appId, "framestats"],
      `${tag}-gfx-dump`,
    );
    writeFileSync(join(outputDir, `${tag}-gfxinfo.txt`), rawGfx);
    result.gfxinfo = parseAndroidGfxInfo(rawGfx, refreshRateHz);
    if (!(result.gfxinfo.totalFrames > 0) || result.gfxinfo.jankyPct === null) {
      throw new Error(`${tag}: gfxinfo returned no usable frame statistics`);
    }
  }

  if (opts.collector === "flashlight" || opts.collector === "both") {
    const flOutPath = join(outputDir, `${tag}-flashlight.json`);
    await runFlow(scenarioName, `${tag}-flashlight`, flOutPath);
    result.flashlight = parseFlashlightReport(readFileSync(flOutPath, "utf8"));
    if (result.flashlight.averageFps === null) {
      throw new Error(`${tag}: Flashlight returned no frame rate`);
    }
  }

  return result;
}

/**
 * Starts `xcrun xctrace record --template "Animation Hitches"` in the background,
 * runs the E2E scenario, cleanly interrupts xctrace with SIGINT so it flushes
 * the .trace bundle, and exports the hitches table XML.
 */
async function runIOSIteration(scenarioName, iterIndex) {
  const tag = `${scenarioName}-iter${iterIndex}`;
  const tracePath = join(outputDir, `${tag}.trace`);
  const xctraceLogPath = join(outputDir, `${tag}-xctrace.log`);

  const xctraceArgs = [
    "xctrace",
    "record",
    "--template",
    "Animation Hitches",
    "--device",
    opts.device,
    "--attach",
    receipt.deviceInfo.executable,
    "--output",
    tracePath,
    "--no-prompt",
  ];

  const xctraceProc = spawn("xcrun", xctraceArgs, {
    cwd: root,
    stdio: ["ignore", "pipe", "pipe"],
  });

  let xctraceLogs = "";
  xctraceProc.stdout.on("data", (chunk) => {
    xctraceLogs += chunk.toString();
  });
  xctraceProc.stderr.on("data", (chunk) => {
    xctraceLogs += chunk.toString();
  });

  const xctraceExit = new Promise((resolveExit) => {
    xctraceProc.on("error", () => resolveExit({ failed: true }));
    xctraceProc.on("close", (code, signal) => resolveExit({ code, signal }));
  });

  // Allow xctrace time to attach before driving UI interactions.
  if (await Promise.race([xctraceExit, delay(2500)])) {
    writeFileSync(xctraceLogPath, xctraceLogs.replaceAll(opts.device, "[device]"));
    throw new Error(`xctrace exited early. See ${tag}-xctrace.log`);
  }

  let elapsedSeconds = 0;
  let finished;
  try {
    elapsedSeconds = await runFlow(scenarioName, `${tag}-e2e`);
    if (xctraceProc.exitCode !== null || xctraceProc.signalCode) {
      throw new Error(`xctrace stopped during ${tag}`);
    }
  } finally {
    // SIGINT tells xctrace to stop recording and write the trace cleanly.
    if (xctraceProc.exitCode === null) {
      xctraceProc.kill("SIGINT");
    }
    finished = await Promise.race([
      xctraceExit,
      delay(30_000, { timeout: true }, { ref: false }),
    ]);
    if (finished.timeout && xctraceProc.exitCode === null) {
      xctraceProc.kill("SIGKILL");
    }
    writeFileSync(xctraceLogPath, xctraceLogs.replaceAll(opts.device, "[device]"));
  }
  if (finished.timeout || finished.failed) throw new Error(`Could not finish ${tag}.trace`);

  const tocXml = await command(
    "xcrun",
    ["xctrace", "export", "--input", tracePath, "--toc"],
    `${tag}-xctrace-toc`,
  );
  const schema = findXctraceHitchSchema(tocXml);
  if (!schema) {
    throw new Error(`No hitch table schema found in ${tag}.trace TOC`);
  }

  const hitchesXml = await command(
    "xcrun",
    ["xctrace", "export", "--input", tracePath, "--xpath", `//table[@schema="${schema}"]`],
    `${tag}-xctrace-export`,
  );
  writeFileSync(join(outputDir, `${tag}-hitches.xml`), hitchesXml);

  return {
    iteration: iterIndex,
    elapsedSeconds,
    xctraceSchema: schema,
    xctrace: parseIOSXctraceHitches(hitchesXml, elapsedSeconds),
  };
}

try {
  receipt.e2eLockSha256 = hash(readFileSync(join(dirname(flowRunner), "bun.lock")));
  receipt.e2e = await command(process.execPath, [flowRunner, "--version"], "e2e-version");

  const target = inspectDevice(opts.platform, opts.device, true);
  receipt.deviceType = target.type;
  if (target.runtime) receipt.deviceInfo.runtime = target.runtime;
  let androidRefreshRateHz = 60;
  if (opts.platform === "android") {
    androidRefreshRateHz = await detectAndroidDevice();
  } else {
    await detectIOSDevice();
  }

  let allBudgetsPassed = true;

  for (const scenarioName of opts.scenarios) {
    const flowPath = scenarioPath(scenarioName);
    const flowSha256 = hash(readFileSync(flowPath));

    // Warmup iteration (excluded from measurements).
    await runFlow(scenarioName, `${scenarioName}-warmup`);
    await delay(1000);

    const iterations = [];
    for (let i = 1; i <= opts.iterations; i++) {
      const iterResult =
        opts.platform === "android"
          ? await runAndroidIteration(scenarioName, i, androidRefreshRateHz)
          : await runIOSIteration(scenarioName, i);
      iterations.push(iterResult);
      await delay(1000);
    }

    const aggregated = aggregateScenarioIterations(opts.platform, iterations);
    const baselineAgg = baselineReceipt?.scenarios?.[scenarioName]?.aggregated ?? null;
    const evaluation = evaluateScenario(opts.platform, aggregated, baselineAgg);
    if (!evaluation.passed) allBudgetsPassed = false;

    receipt.scenarios[scenarioName] = {
      flowSha256,
      iterations,
      aggregated,
      evaluation,
    };
  }

  receipt.status = allBudgetsPassed ? "passed" : "budget_exceeded";
  if (opts.strict && !allBudgetsPassed) {
    process.exitCode = 1;
  }
} catch (error) {
  receipt.error = error.message;
  receipt.status = "failed";
  process.exitCode = 1;
} finally {
  receipt.finishedAt = new Date().toISOString();
  writeFileSync(join(outputDir, "receipt.json"), JSON.stringify(receipt, null, 2) + "\n");
  writeFileSync(join(outputDir, "summary.md"), renderSummaryMarkdown(receipt));
  console.log(`${receipt.status}: ${relative(root, outputDir)}/receipt.json`);
  console.log(`summary: ${relative(root, outputDir)}/summary.md`);
}

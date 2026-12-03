import { execFile, spawn } from "node:child_process";
import { createHash } from "node:crypto";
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
import { fileURLToPath } from "node:url";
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
const defaultScenarios = ["history-scroll", "tab-and-detail", "settings-subpages", "search-typing"];

function usage() {
  console.log(`Usage:
  node e2e/perf/run.mjs --platform android|ios --device DEVICE_ID [options]

Options:
  --platform android|ios      Target mobile platform (required)
  --device DEVICE_ID          Android adb serial or iOS UDID/name (required; physical devices recommended)
  --app PATH                  Optional .apk or .app to install before benchmarking
  --app-id ID                 Application / bundle ID (default: app.uniclipboard.shell)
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
    appId: "app.uniclipboard.shell",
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
    const flowPath = join(perfDir, "flows", `${name}.yaml`);
    if (!existsSync(flowPath)) {
      throw new Error(`Unknown scenario "${name}" (missing ${relative(root, flowPath)})`);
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
    device: opts.device,
    appId: opts.appId,
    collector: opts.collector,
    iterations: opts.iterations,
    scenarios: opts.scenarios.map((s) => relative(root, join(perfDir, "flows", `${s}.yaml`))),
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
  device: opts.device,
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
        env: {
          ...process.env,
          MAESTRO_CLI_NO_ANALYTICS: "1",
          MAESTRO_CLI_DISABLE_UPDATE_CHECK: "1",
          ...extraEnv,
        },
      },
      (error, stdout, stderr) => {
        try {
          writeFileSync(join(outputDir, `${stage}.log`), stdout + stderr);
          receipt.stages.push({
            name: stage,
            exitCode: error ? (typeof error.code === "number" ? error.code : null) : 0,
            error: error?.message,
          });
          if (error) rejectCmd(new Error(`${stage} failed: ${error.message}`));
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

async function runMaestro(scenarioName, stageName) {
  const maestro = process.env.MAESTRO_BIN ?? "maestro";
  const flowPath = join(perfDir, "flows", `${scenarioName}.yaml`);
  const extraEnv =
    opts.platform === "ios"
      ? {
          MAESTRO_DRIVER_STARTUP_TIMEOUT:
            process.env.MAESTRO_DRIVER_STARTUP_TIMEOUT ?? "240000",
        }
      : {};
  const startedMs = Date.now();
  await command(
    maestro,
    [
      "--device",
      opts.device,
      "test",
      "-e",
      `APP_ID=${opts.appId}`,
      flowPath,
      "--test-output-dir",
      join(outputDir, stageName),
    ],
    stageName,
    extraEnv,
  );
  return (Date.now() - startedMs) / 1000;
}

async function detectAndroidDevice() {
  const adb = (subArgs, stage) => command("adb", ["-s", opts.device, ...subArgs], stage);
  const qemu = await adb(["shell", "getprop", "ro.kernel.qemu"], "android-qemu-check").catch(() => "0");
  receipt.deviceType = qemu === "1" ? "emulator" : "physical";
  if (receipt.deviceType === "emulator") {
    receipt.warnings.push(
      "Running on an Android Emulator: GPU/frame timing is virtualized and does not represent physical device smoothness.",
    );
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
    await adb(["install", "-r", "--no-streaming", artifact], "android-install");
  }

  // Launch app so it is warm and foregrounded before scenarios begin.
  await adb(["shell", "am", "start", "-W", "-n", `${opts.appId}/.MainActivity`], "android-launch");
  await delay(1500);
  return refreshRateHz;
}

async function detectIOSDevice() {
  const simListRaw = await command("xcrun", ["simctl", "list", "devices", "--json"], "ios-sim-list").catch(
    () => "{}",
  );
  let isSimulator = false;
  try {
    const parsed = JSON.parse(simListRaw);
    for (const runtime of Object.keys(parsed.devices ?? {})) {
      const found = parsed.devices[runtime].find(
        (d) => d.udid === opts.device && d.state === "Booted",
      );
      if (found) {
        isSimulator = true;
        receipt.deviceInfo = { name: found.name, runtime, udid: found.udid };
        break;
      }
    }
  } catch {
    // ignore JSON parse issues
  }

  receipt.deviceType = isSimulator ? "simulator" : "physical";
  if (isSimulator) {
    receipt.warnings.push(
      "Running on an iOS Simulator: Metal/ProMotion GPU timing is virtualized; use a physical iPhone for release smoothness baselines.",
    );
  }

  if (opts.app) {
    const artifact = realpathSync(opts.app);
    receipt.artifact = { fileName: artifact.split("/").at(-1), sha256: treeHash(artifact) };
    if (isSimulator) {
      await command("xcrun", ["simctl", "install", opts.device, artifact], "ios-install");
    } else {
      await command(
        "xcrun",
        ["devicectl", "device", "install", "app", "--device", opts.device, artifact],
        "ios-install",
      );
    }
  }

  if (isSimulator) {
    await command("xcrun", ["simctl", "launch", opts.device, opts.appId], "ios-launch");
  } else {
    await command(
      "xcrun",
      ["devicectl", "device", "process", "launch", "--device", opts.device, opts.appId],
      "ios-launch",
    ).catch(() => {});
  }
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
    result.elapsedSeconds = await runMaestro(scenarioName, `${tag}-maestro`);
    const rawGfx = await command(
      "adb",
      ["-s", opts.device, "shell", "dumpsys", "gfxinfo", opts.appId, "framestats"],
      `${tag}-gfx-dump`,
    );
    writeFileSync(join(outputDir, `${tag}-gfxinfo.txt`), rawGfx);
    result.gfxinfo = parseAndroidGfxInfo(rawGfx, refreshRateHz);
  }

  if (opts.collector === "flashlight" || opts.collector === "both") {
    const flashlightBin = process.env.FLASHLIGHT_BIN ?? "flashlight";
    const maestroBin = process.env.MAESTRO_BIN ?? "maestro";
    const flowPath = join(perfDir, "flows", `${scenarioName}.yaml`);
    const flOutPath = join(outputDir, `${tag}-flashlight.json`);
    const testCommand = `${maestroBin} --device ${opts.device} test -e APP_ID=${opts.appId} ${flowPath}`;
    await command(
      flashlightBin,
      [
        "test",
        "--bundleId",
        opts.appId,
        "--testCommand",
        testCommand,
        "--resultsFilePath",
        flOutPath,
        "--iterationCount",
        "1",
      ],
      `${tag}-flashlight`,
      { ANDROID_SERIAL: opts.device },
    );
    result.flashlight = parseFlashlightReport(readFileSync(flOutPath, "utf8"));
  }

  return result;
}

/**
 * Starts `xcrun xctrace record --template "Animation Hitches"` in the background,
 * runs the Maestro scenario, cleanly interrupts xctrace with SIGINT so it flushes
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
    opts.appId,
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
    xctraceProc.on("close", (code, signal) => resolveExit({ code, signal }));
  });

  // Allow xctrace time to attach before driving UI interactions.
  await delay(2500);
  if (xctraceProc.exitCode !== null) {
    writeFileSync(xctraceLogPath, xctraceLogs);
    throw new Error(`xctrace exited early (code=${xctraceProc.exitCode}). See ${tag}-xctrace.log`);
  }

  let elapsedSeconds = 0;
  try {
    elapsedSeconds = await runMaestro(scenarioName, `${tag}-maestro`);
  } finally {
    // SIGINT tells xctrace to stop recording and write the trace cleanly.
    if (xctraceProc.exitCode === null) {
      xctraceProc.kill("SIGINT");
    }
    const finished = await Promise.race([
      xctraceExit,
      delay(30_000).then(() => ({ timeout: true })),
    ]);
    if (finished.timeout && xctraceProc.exitCode === null) {
      xctraceProc.kill("SIGKILL");
    }
    writeFileSync(xctraceLogPath, xctraceLogs);
  }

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
  const maestro = process.env.MAESTRO_BIN ?? "maestro";
  receipt.maestro = await command(maestro, ["--version"], "maestro-version");

  let androidRefreshRateHz = 60;
  if (opts.platform === "android") {
    androidRefreshRateHz = await detectAndroidDevice();
  } else {
    await detectIOSDevice();
  }

  let allBudgetsPassed = true;

  for (const scenarioName of opts.scenarios) {
    const flowPath = join(perfDir, "flows", `${scenarioName}.yaml`);
    const flowSha256 = hash(readFileSync(flowPath));

    // Warmup iteration (excluded from measurements).
    await runMaestro(scenarioName, `${scenarioName}-warmup`);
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

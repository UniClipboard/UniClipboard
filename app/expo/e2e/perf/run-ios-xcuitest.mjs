import { execFile } from "node:child_process";
import { mkdirSync, writeFileSync } from "node:fs";
import { dirname, join, relative, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const perfDir = dirname(fileURLToPath(import.meta.url));
const root = resolve(perfDir, "../..");
const projectPath = join(perfDir, "ios-xcuitest/SmoothnessBench.xcodeproj");

function usage() {
  console.log(`Usage:
  node e2e/perf/run-ios-xcuitest.mjs --device <ios-udid> [options]

Options:
  --device UDID          Target physical iPhone or iOS Simulator UDID (required)
  --team TEAM_ID         Apple Development Team ID (required for physical devices)
  --app-id BUNDLE_ID     Target app bundle ID (default: app.uniclipboard.UniClipboard.dev)
  --iterations N         Measured iterations per test (default: 3)
  --output DIR           Output directory (default: e2e/results/perf-ios-xcuitest-<ts>-<pid>)
  --help                 Show this help
`);
}

function parseArgs(argv) {
  const opts = {
    appId: "app.uniclipboard.UniClipboard.dev",
    iterations: 3,
  };
  for (let i = 0; i < argv.length; i++) {
    const flag = argv[i];
    if (flag === "--help") {
      usage();
      process.exit(0);
    }
    const next = argv[i + 1];
    if (!next || next.startsWith("--")) {
      throw new Error(`Missing value for ${flag}. Use --help for usage.`);
    }
    i++;
    switch (flag) {
      case "--device":
        opts.device = next;
        break;
      case "--team":
        opts.team = next;
        break;
      case "--app-id":
        opts.appId = next;
        break;
      case "--iterations":
        opts.iterations = Number.parseInt(next, 10);
        break;
      case "--output":
        opts.output = next;
        break;
      default:
        throw new Error(`Unknown option: ${flag}`);
    }
  }
  if (!opts.device) throw new Error("--device is required. Use --help for usage.");
  return opts;
}

function runCmd(program, argv, logPath, extraEnv = {}) {
  return new Promise((resolveCmd, rejectCmd) => {
    const child = execFile(
      program,
      argv,
      {
        cwd: root,
        encoding: "utf8",
        maxBuffer: 40 * 1024 * 1024,
        timeout: 15 * 60 * 1000,
        env: { ...process.env, ...extraEnv },
      },
      (err, stdout, stderr) => {
        if (logPath) writeFileSync(logPath, stdout + stderr);
        if (err) rejectCmd(new Error(`${program} failed: ${err.message}`));
        else resolveCmd(stdout);
      },
    );
    child.stdin?.end();
  });
}

function median(values) {
  const nums = values.filter((v) => typeof v === "number" && Number.isFinite(v)).sort((a, b) => a - b);
  if (nums.length === 0) return null;
  const mid = Math.floor(nums.length / 2);
  const val = nums.length % 2 === 1 ? nums[mid] : (nums[mid - 1] + nums[mid]) / 2;
  return Math.round(val * 1000) / 1000;
}

const opts = parseArgs(process.argv.slice(2));
const outputDir = opts.output
  ? resolve(opts.output)
  : join(root, "e2e/results", `perf-ios-xcuitest-${new Date().toISOString().replaceAll(/[:.]/g, "-")}-${process.pid}`);
mkdirSync(outputDir, { recursive: true });

const derivedDataPath = join(outputDir, "DerivedData");
const resultBundlePath = join(outputDir, "SmoothnessBench.xcresult");

const xcodeArgs = [
  "test",
  "-project",
  projectPath,
  "-scheme",
  "SmoothnessBench",
  "-configuration",
  "Release",
  "-destination",
  `id=${opts.device}`,
  "-derivedDataPath",
  derivedDataPath,
  "-resultBundlePath",
  resultBundlePath,
  "-allowProvisioningUpdates",
];
if (opts.team) {
  xcodeArgs.push(`DEVELOPMENT_TEAM=${opts.team}`);
}

const runnerEnv = {
  TEST_RUNNER_UNIC_PERF_APP_ID: opts.appId,
  TEST_RUNNER_UNIC_PERF_ITERATIONS: String(opts.iterations),
};

const receipt = {
  kind: "ios-xcuitest-smoothness-benchmark",
  startedAt: new Date().toISOString(),
  device: opts.device,
  appId: opts.appId,
  iterations: opts.iterations,
  status: "failed",
  tests: [],
};

try {
  await runCmd("xcodebuild", xcodeArgs, join(outputDir, "xcodebuild.log"), runnerEnv);
  const metricsJson = await runCmd(
    "xcrun",
    ["xcresulttool", "get", "test-results", "metrics", "--path", resultBundlePath],
    join(outputDir, "xcresulttool.log"),
  );
  const rawMetrics = JSON.parse(metricsJson);

  for (const entry of rawMetrics) {
    const run = entry.testRuns?.[0];
    const parsedMetrics = (run?.metrics ?? []).map((m) => ({
      identifier: m.identifier,
      displayName: m.displayName,
      unit: m.unitOfMeasurement,
      median: median(m.measurements ?? []),
      measurements: m.measurements ?? [],
    }));
    receipt.tests.push({
      testIdentifier: entry.testIdentifier,
      device: run?.device ?? null,
      metrics: parsedMetrics,
    });
  }
  receipt.status = "passed";
} catch (err) {
  receipt.error = err.message;
  process.exitCode = 1;
} finally {
  receipt.finishedAt = new Date().toISOString();
  writeFileSync(join(outputDir, "receipt.json"), JSON.stringify(receipt, null, 2) + "\n");

  const lines = [
    "# iOS XCUITest Smoothness Benchmark",
    "",
    `- **Status**: \`${receipt.status}\``,
    `- **Device**: \`${receipt.device}\``,
    `- **App ID**: \`${receipt.appId}\``,
    `- **Iterations**: ${receipt.iterations}`,
    "",
    "| Test | Metric | Median | Unit |",
    "|---|---|---:|---|",
  ];
  for (const t of receipt.tests) {
    for (const m of t.metrics) {
      lines.push(`| \`${t.testIdentifier}\` | ${m.displayName} | ${m.median ?? "—"} | ${m.unit} |`);
    }
  }
  lines.push("");
  writeFileSync(join(outputDir, "summary.md"), lines.join("\n"));

  console.log(`${receipt.status}: ${relative(root, outputDir)}/receipt.json`);
  console.log(`summary: ${relative(root, outputDir)}/summary.md`);
}

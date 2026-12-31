import { execFileSync, spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import {
  chmodSync, constants, copyFileSync, existsSync, mkdirSync, mkdtempSync, openAsBlob,
  readFileSync, readdirSync, realpathSync, rmSync, writeFileSync,
} from "node:fs";
import { basename, join, relative, resolve } from "node:path";
import { parseArgs } from "node:util";
import { pathToFileURL } from "node:url";
import { userFrame } from "@e2e-dev/core/lib/internal/source";
import { androidExitRecord, checkDevice, failureDeviceStatus, shell, waitForEmulator } from "./device.mjs";
import { clipboardFailureCode } from "../../app/mobile/e2e/flows/ios-clipboard-fixture.mjs";
import { repo, sourceIdentity } from "./source.mjs";

const root = import.meta.dirname;
const cli = join(root, "node_modules/.bin/e2e");
const sensitive = Boolean(process.env.TICKET || process.env.RELAY_URL);
// Also withhold failure captures when a required secret was missing at startup.
const privateFlows = new Set(["m2d-pair-join.mjs", "conflict-setup.mjs"]);
const flowPath = /^(?:(?:app\/mobile\/e2e\/(?:perf\/)?|e2e\/mobile-to-desktop\/)flows\/[\w-]+|e2e\/ios-sync-latency\/send)\.mjs$/;
const v1Path = "e2e/mobile/v1-migration.e2e.mjs";

const codes = new Set([
  "ACTION_FAILED", "APP_ALREADY_RUNNING", "APP_NOT_OPEN", "APP_UNREACHABLE",
  "ASSERTION_FAILED", "CANCELLED", "COLLECTION_ERROR", "ENGINE_FAILURE", "ERROR",
  "HOOK_FAILED", "LOCATOR_AMBIGUOUS", "LOCATOR_NOT_FOUND", "TEST_TIMEOUT",
  "UNSUPPORTED_CAPABILITY", "WORKER_CRASH", "WORKER_EXIT", "WORKER_INIT_FAILED", "WORKER_PROTOCOL",
]);
const phases = new Set(["collection", "launch", "beforeAll", "beforeEach", "body", "afterEach", "afterAll", "cleanup"]);
const reportedActions = new Set([
  "device.openApp", "device.closeApp", "screen.tree", "locator.tap", "locator.fill", "screen.scrollUntilVisible", "screen.scrollTo",
  "app.restart", "app.clearState", "app.screenshot", "expect.toBeHidden", "expect.toBeVisible", "expect.toBeChecked",
]);
function safeSource(error, fallback) {
  const frame = userFrame(error?.stack, repo);
  for (const source of [frame, error?.source, fallback]) {
    if (typeof source?.file !== "string" || !Number.isSafeInteger(source.line) || source.line < 1) continue;
    const path = resolve(root, source.file);
    const file = relative(repo, path);
    if (file === v1Path || flowPath.test(file) || /^e2e\/mobile\/(?:device|flow\.e2e)\.mjs$/.test(file)) {
      // Output only checkout files from the E2E source directories.
      if (existsSync(path) && realpathSync(path) === path) return { file, line: source.line };
    }
  }
}

function safeError(error, fallback) {
  const fixtureCode = clipboardFailureCode(error);
  return {
    code: fixtureCode ?? (codes.has(error?.code) ? error.code : "UNCLASSIFIED"),
    phase: phases.has(error?.phase) ? error.phase : undefined,
    source: safeSource(error, fallback),
  };
}

// Never forward prepare logs. The pinned mobile engine includes device names
// and IDs on the same line as its phase timings.
function prepareTimings(output) {
  const match = /: boot (\d+\.\d+)s(?:, iOS runner (\d+\.\d+)s)?(?:, open [^,\r\n]+ (\d+\.\d+)s)?/.exec(output);
  if (!match) return;
  const ms = value => value === undefined ? undefined : Math.round(Number(value) * 1000);
  return {
    bootMs: ms(match[1]), runnerMs: ms(match[2]), openMs: ms(match[3]),
    runnerDeferred: output.includes("automation runner not prepared"),
    openDeferred: output.includes("the first attempt opens it"),
  };
}

function safeStep(step) {
  const poll = step.events?.find(event => event.kind === "poll");
  return {
    action: reportedActions.has(step.api) ? step.api : "other",
    status: ["passed", "failed", "cancelled"].includes(step.status) ? step.status : "unknown",
    durationMs: Number.isFinite(step.durationMs) ? step.durationMs : undefined,
    nodes: Number.isSafeInteger(step.screen?.nodes) ? step.screen.nodes : undefined,
    reads: Number.isSafeInteger(poll?.count) ? poll.count : undefined,
    pollMs: Number.isFinite(poll?.durationMs) ? poll.durationMs : undefined,
  };
}

// A reporter can repeat screen text, identifiers and secrets in arbitrary fields.
// Generate all public formats from the same small set of typed values.
function summarize(run) {
  if (!Array.isArray(run.errors) || !Number.isInteger(run.exitCode)) throw new Error("Invalid run");
  const results = run.results.map(({ status, attempts }) => {
    if (!["passed", "failed", "timed-out", "interrupted", "skipped", "flaky"].includes(status))
      throw new Error("Invalid case status");
    const attempt = attempts?.at(-1);
    const failed = attempt?.steps?.find(step => step.status === "failed");
    const error = failed?.error ?? attempt?.error;
    const failure = failed || error ? safeError(error, failed?.source) : undefined;
    return {
      status,
      durationMs: Number.isFinite(attempt?.durationMs) ? attempt.durationMs : undefined,
      steps: attempt?.steps?.map(safeStep),
      failedStep: Number.isSafeInteger(failed?.index) ? failed.index : undefined,
      failedStepDurationMs: Number.isFinite(failed?.durationMs) ? failed.durationMs : undefined,
      failedAction: reportedActions.has(failed?.api) ? failed.api : undefined,
      failedLine: failure?.source?.line,
      failure,
    };
  });
  return { exitCode: run.exitCode, errors: run.errors.map(row => safeError(row.error ?? row)), results };
}

function publishReports(output, receipt, run) {
  const suite = basename(receipt.flow, ".mjs") + "-" + receipt.platform;
  const cases = run.results.map(({ status, failure }, i) => ({ name: "case-" + (i + 1), status, code: failure?.code }));
  for (const [index, error] of run.errors.entries()) {
    cases.push({ name: "run-" + (index + 1), status: "failed", code: error.code });
  }
  if (receipt.status !== "PASS" && cases.every(c => c.status === "passed"))
    cases.push({ name: "runner", status: "failed", code: receipt.failure });
  const failures = cases.filter(c => c.status !== "passed").length;
  const xml = cases.map(({ name, status, code }) => {
    const failure = status === "passed" ? "" : `<failure message="${code ?? status}"/>`;
    return `  <testcase classname="${suite}" name="${name}">${failure}</testcase>`;
  });
  const { failure, deviceStatus, video, prepare } = receipt;
  if (receipt.status === "FAIL") {
    // A native trace includes raw screen text. Export only the typed projection.
    const lines = ["# Mobile failure trace", "", failure, "",
      ...run.errors.map(error => `- ${error.phase ?? "run"}: ${error.code}`),
      "", "Step | Action | Status | ms | Reads | Poll ms | Nodes",
      "--- | --- | --- | --- | --- | --- | ---"];
    for (const [i, result] of run.results.entries()) {
      for (const [j, step] of (result.steps ?? []).entries()) {
        lines.push([i + 1 + "." + j, step.action, step.status, step.durationMs, step.reads, step.pollMs, step.nodes].join(" | "));
      }
    }
    writeFileSync(join(output, "trace.md"), lines.join("\n") + "\n");
  }
  writeFileSync(join(output, "report.json"), JSON.stringify({ failure, deviceStatus, video, prepare, run }, null, 2) + "\n");
  writeFileSync(join(output, "junit.xml"),
    `<testsuite name="${suite}" tests="${cases.length}" failures="${failures}">\n${xml.join("\n")}\n</testsuite>\n`);
  writeFileSync(join(output, "report.md"),
    [`# ${suite} — ${receipt.status}`, "", ...cases.map(c => `- ${c.name} — ${c.status}${c.code ? ` (${c.code})` : ""}`)].join("\n") + "\n");
}

function publishScreenshots(work, output, results, v1) {
  for (const [i, result] of results.entries()) {
    for (const attempt of result.attempts ?? []) {
      for (const artifact of attempt.artifacts ?? []) {
        if (artifact.kind !== "screenshot" || artifact.mediaType !== "image/png") continue;
        // A v1 failure can leave the passphrase input on screen.
        if (v1 && artifact.producer?.kind !== "step") continue;
        if (!/^[\w-]+\/attempt-\d+\/screenshots\/\d+-[\w-]+\.png$/.test(artifact.path)) continue;
        const file = join(work, "results", artifact.path);
        if (realpathSync(file) !== file) throw new Error("Unexpected screenshot link");
        const png = readFileSync(file);
        if (png.subarray(0, 8).toString("hex") !== "89504e470d0a1a0a") throw new Error("Invalid screenshot");
        const dir = join(output, "results", "case-" + (i + 1));
        mkdirSync(dir, { recursive: true, mode: 0o700 });
        writeFileSync(join(dir, basename(file)), png, { flag: "wx", mode: 0o600 });
      }
    }
  }
}

async function publishVideo(work, output, results) {
  const artifact = results[0]?.attempts?.at(-1)?.artifacts?.find(item => item.kind === "video");
  if (!artifact?.path) return;
  if (artifact.mediaType !== "video/mp4" ||
      !/^[\w-]+\/attempt-\d+\/video\/video\.mp4$/.test(artifact.path)) throw new Error("Unexpected video artifact");
  const file = join(work, "results", artifact.path);
  if (realpathSync(file) !== file) throw new Error("Unexpected video link");
  const media = await openAsBlob(file);
  const header = Buffer.from(await media.slice(4, 8).arrayBuffer());
  if (header.toString("ascii") !== "ftyp" || media.size !== artifact.size) throw new Error("Invalid video file");
  const hash = createHash("sha256");
  for await (const chunk of media.stream()) hash.update(chunk);
  const sha256 = hash.digest("hex");
  if (artifact.sha256 !== sha256) throw new Error("Video checksum mismatch");
  const path = "video.mp4";
  copyFileSync(file, join(output, path), constants.COPYFILE_EXCL);
  chmodSync(join(output, path), 0o600);
  return { status: "recorded", path, bytes: media.size, sha256 };
}

process.env.E2E_TELEMETRY_DISABLED = "1";
const { values: options } = parseArgs({ options: {
  version: { type: "boolean" },
  "record-video": { type: "boolean" },
  platform: { type: "string" }, device: { type: "string" },
  flow: { type: "string" }, output: { type: "string" },
}});
if (options.version) {
  process.stdout.write(execFileSync(process.execPath, [cli, "--version"]));
  process.exit(0);
}
const { device, platform } = options;
async function runFlow() {
  const file = realpathSync(options.flow);
  const output = resolve(options.output);
  const name = relative(repo, file);
  const v1 = name === v1Path;
  const privateCapture = sensitive || privateFlows.has(basename(file));
  if (!v1 && !flowPath.test(name)) throw new Error("Unknown mobile flow");
  if (!["ios", "android"].includes(platform)) throw new Error("Invalid mobile platform");
  mkdirSync(output, { recursive: true, mode: 0o700 });
  if (readdirSync(output).length)
    throw new Error("Use a fresh evidence directory");
  const hash = path => createHash("sha256").update(readFileSync(path)).digest("hex");
  const receipt = {
    flow: name, platform, startedAt: new Date().toISOString(), status: "RUNNING",
  };
  if (options["record-video"]) receipt.video = { status: "missing" };
  const save = () => writeFileSync(join(output, "receipt.json"), JSON.stringify(receipt, null, 2) + "\n");
  save();
  let work;
  let previousExit;
  let run = { exitCode: null, errors: [], results: [] };
  let failure = "SOURCE_CHECK_FAILED";
  receipt.status = "FAIL";
  try {
    const frozenHead = process.env.UNIC_E2E_SOURCE_HEAD;
    if (name === "e2e/ios-sync-latency/send.mjs" && frozenHead !== undefined && !existsSync(join(repo, ".git"))) {
      // The real controller hashes and rechecks the snapshot. Never probe a parent checkout.
      if (!/^(?:[a-f0-9]{40}|[a-f0-9]{64})$/.test(frozenHead)) throw new Error("Invalid frozen revision");
      receipt.source = frozenHead;
    } else {
      const { commit, worktreeSha256 } = sourceIdentity();
      receipt.source = commit;
      receipt.worktreeSha256 = worktreeSha256;
    }
    receipt.sha256 = hash(file);
    receipt.lockSha256 = hash(join(root, "bun.lock"));

    failure = "FLOW_CONFIG_FAILED";
    // The iOS vault suite clears the pasteboard before opening the shell.
    const flow = v1 ? { fixture: platform === "ios" } : await import(pathToFileURL(file).href);
    if (flow.only && platform !== flow.only) throw new Error("Wrong platform");
    if (process.env.APP_ID && process.env.APP_ID !== shell[platform]) throw new Error("Unexpected app ID");
    const canRecord = !privateCapture && !v1 && flow.recordVideo === true &&
      name.startsWith("app/mobile/e2e/flows/");
    if (options["record-video"] && !canRecord) {
      failure = "VIDEO_NOT_ALLOWED";
      receipt.video.status = "blocked";
      throw new Error("This flow does not allow continuous recording");
    }

    failure = "DEVICE_CHECK_FAILED";
    if (device) receipt.deviceSha256 = createHash("sha256").update(device).digest("hex");
    checkDevice(platform, device, name.startsWith("app/mobile/e2e/perf/flows/"));
    if (platform === "android" && /^emulator-\d+$/.test(device)) {
      receipt.emulatorHealth = await waitForEmulator(device);
      if (receipt.emulatorHealth.state !== "ready") throw new Error("Android emulator health check failed");
      previousExit = androidExitRecord(device);
    }

    // The CLI only accepts output paths inside the project.
    failure = "OUTPUT_SETUP_FAILED";
    const scratch = join(root, "results");
    mkdirSync(scratch, { recursive: true, mode: 0o700 });
    work = mkdtempSync(join(scratch, "run-"));
    const capture = ["--trace", privateCapture || v1 ? "off" : "retain-on-failure"];
    if (canRecord) capture.push("--video", options["record-video"] ? "on" : "retain-on-failure");
    const result = spawnSync(process.execPath, [cli, "run", "--strict-cache", ...capture], {
      cwd: root, stdio: ["ignore", "pipe", "pipe"], encoding: "utf8", maxBuffer: 16 * 1024 * 1024,
      env: { ...process.env, E2E_PLATFORM: platform, E2E_DEVICE: device,
        UNIC_OUTPUT: work, UNIC_FLOW: v1 ? "" : file, UNIC_FIXTURE: flow.fixture ? "1" : "0" },
    });
    receipt.prepare = prepareTimings(result.stderr + "\n" + result.stdout);
    receipt.cliExitCode = result.status;
    failure = "CLI_SPAWN_FAILED";
    if (result.error) throw result.error;
    failure = "CLI_TERMINATED";
    if (result.signal) throw new Error("Runner terminated");
    failure = "REPORT_MISSING";
    const report = readFileSync(join(work, "report.json"), "utf8");
    failure = "REPORT_INVALID";
    const raw = JSON.parse(report).run;
    run = summarize(raw);
    receipt.cases = run.results.map(({ status }) => status);
    failure = "SCREENSHOT_INVALID";
    if (!privateCapture) publishScreenshots(work, output, raw.results, v1);
    if (canRecord) {
      try {
        const video = await publishVideo(work, output, raw.results);
        if (video) receipt.video = video;
        else if (result.status !== 0) receipt.video = { status: "missing" };
      } catch {
        receipt.video = { status: "invalid" };
      }
    }
    // Each run-level error gets its own testcase, including cleanup errors.
    // Validate after collecting evidence so malformed XML cannot hide a failure.
    failure = "JUNIT_INVALID";
    const junit = readFileSync(join(work, "junit.xml"), "utf8");
    const listed = raw.results.filter(row => row.selected !== false || row.skip?.filter !== undefined);
    if ((junit.match(/<testcase\b/g) ?? []).length !== listed.length + raw.errors.length)
      throw new Error("Unexpected JUnit case count");
    failure = "CASE_FAILED";
    if (result.status === 0 && run.exitCode === 0 && !run.errors.length &&
        receipt.cases.length === (v1 ? 3 : 1) && receipt.cases.every(s => s === "passed")) {
      failure = receipt.video?.status === "invalid" ? "VIDEO_INVALID" : "VIDEO_MISSING";
      if (!options["record-video"] || receipt.video.status === "recorded") receipt.status = "PASS";
    }
  } catch {
    receipt.status = "FAIL";
  } finally {
    if (receipt.status === "FAIL") {
      receipt.failure = failure;
      receipt.deviceStatus = failureDeviceStatus(platform, device, previousExit);
    }
    receipt.finishedAt = new Date().toISOString();
    try {
      save();
      publishReports(output, receipt, run);
    } finally {
      if (work) rmSync(work, { recursive: true, force: true });
    }
  }
  if (receipt.status !== "PASS") process.exitCode = 1;
}

await runFlow();

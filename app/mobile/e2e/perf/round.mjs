import { execFileSync, spawn } from "node:child_process";
import { once } from "node:events";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { androidDriver, androidRound } from "./android.mjs";
import { interactions, iosDriver, verifySteps } from "./interaction.mjs";
import { animationFrames, completeTraceWindow, traceLimitSeconds } from "./parsers.mjs";

const [id, device, raw, target, name, sha] = process.argv.slice(2);
const [, platform, scenario] = id.split(".");
const action = scenario.startsWith("home-") ? "" : scenario;
const proof = { action, sha256: sha, verified: false, steps: [], stage: "driver" };
const save = () => writeFileSync(join(raw, "round.json"), JSON.stringify(proof), { mode: 0o600 });

async function trace(interact) {
  const dir = mkdtempSync(join(tmpdir(), "unic-hitches-"));
  const path = join(dir, "interaction.trace");
  const issued = performance.now();
  const child = spawn("xcrun", ["xctrace", "record", "--template", "Animation Hitches", "--device",
    device, "--attach", name, "--output", path, "--no-prompt", "--time-limit", `${traceLimitSeconds}s`]);
  let log = "";
  for (const stream of [child.stdout, child.stderr]) stream.on("data", data => { log += data; });
  const exit = once(child, "close");
  proof.trace = { pid: Number(target), phase: "attach" };
  try {
    const deadline = performance.now() + 20000;
    while (child.exitCode === null && !log.includes("Ctrl-C to stop") && performance.now() < deadline) await delay(100);
    const attached = log.includes(`Attaching to: ${name} (${target})`) && log.includes("Ctrl-C to stop");
    proof.trace.attached = attached;
    proof.trace.phase = "interaction";
    const start = performance.now();
    await interact();
    const elapsed = (performance.now() - start) / 1000;
    proof.trace.elapsed = elapsed;
    proof.recordingSeconds = (performance.now() - issued) / 1000;
    const running = child.exitCode === null && child.kill("SIGINT");
    const [code] = await exit;
    proof.stage = "animation-hitches";
    proof.trace.phase = "record";
    proof.trace.running = running;
    if (!attached || !running || code !== 0 || log.includes("[Error]") ||
        !completeTraceWindow(proof.recordingSeconds)) throw new Error("trace unavailable");
    const read = (...args) => execFileSync("xcrun", ["xctrace", "export", "--input", path, ...args],
      { encoding: "utf8", timeout: 20000, maxBuffer: 32 << 20, stdio: "pipe" });
    proof.trace.phase = "export-toc";
    const toc = read("--toc");
    proof.trace.phase = "select-tables";
    const table = schema => {
      proof.trace.phase = "export-" + schema;
      const xml = read("--xpath", `//table[@schema="${schema}"]`);
      proof.trace.phase = "parse-" + schema;
      return xml;
    };
    proof.frames = animationFrames(toc, table, elapsed, Number(target), raw);
    proof.trace.phase = "complete";
    proof.values = [proof.frames.rendered, proof.frames.hitchTimeRatioMsPerSec];
  } finally {
    if (child.exitCode === null && !child.signalCode) child.kill("SIGINT");
    try {
      await exit;
    } finally {
      proof.unsupported = log.includes("Hitches is not supported");
      proof.trace.exitCode = child.exitCode;
      proof.trace.reportedError = log.includes("[Error]");
      proof.trace.started = log.includes("Ctrl-C to stop");
      save();
      rmSync(dir, { recursive: true, force: true });
    }
  }
}

try {
  const driver = platform === "android" ? androidDriver(device, name) : iosDriver(device);
  const ui = interactions(driver, proof, save);
  const interact = async () => {
    const flow = await import(`./flows/${action}.mjs`);
    const start = proof.steps.length;
    await flow.default(ui);
    verifySteps(action, proof.steps.slice(start));
    proof.completed = true;
    save();
  };
  if (platform === "android") {
    await androidRound(device, target, sha, scenario === "home-empty" ? "D1" : "D2", proof, ui, interact, save);
  } else {
    await trace(interact);
  }
  proof.verified = true;
  proof.stage = "complete";
  console.log("verified");
} catch {
  process.exitCode = 1;
} finally {
  save();
}

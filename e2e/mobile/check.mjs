import { execFileSync, spawn } from "node:child_process";
import { once } from "node:events";
import { readdirSync } from "node:fs";
import { join, resolve } from "node:path";
import { createInterface } from "node:readline";
import { pathToFileURL } from "node:url";
import { isDeepStrictEqual } from "node:util";

const platforms = JSON.parse(process.env.MOBILE_PLATFORMS || '["ios","android"]');
if (!Array.isArray(platforms) || !platforms.length || platforms.some(p => !["ios", "android"].includes(p))) {
  throw new Error("Invalid mobile acceptance platforms");
}
const root = resolve(import.meta.dirname, "../..");
execFileSync(process.execPath, ["--test", "app/mobile/e2e/fixtures/perf/history.test.mjs"], { cwd: root, stdio: "inherit" });
if (platforms.includes("ios")) execFileSync("python3", ["-B", "e2e/mobile/ios_gate/coverage.py"], { cwd: root, stdio: "inherit" });
const paths = platforms.includes("ios") ? ["e2e/ios-sync-latency/send.mjs"] : [];
for (const dir of ["app/mobile/e2e/flows", "app/mobile/e2e/perf/flows", "e2e/mobile-to-desktop/flows"]) {
  for (const file of readdirSync(join(root, dir))) {
    if (/\.ya?ml$/.test(file)) throw new Error("Unmigrated flow in " + dir);
    if (file.endsWith(".mjs")) paths.push(join(dir, file));
  }
}
const titles = new Set();
for (const file of paths) {
  const flow = await import(pathToFileURL(join(root, file)).href);
  if (!flow.title || titles.has(flow.title) || typeof flow.default !== "function" ||
      ![undefined, true].includes(flow.recordVideo) ||
      ![undefined, "android", "ios"].includes(flow.only)) throw new Error("Invalid flow " + file);
  titles.add(flow.title);
}
for (const file of ["device.mjs", "run-flow.mjs", "source.mjs", "flow.e2e.mjs", "v1-migration.e2e.mjs",
  "../../app/mobile/e2e/run.mjs"]) {
  execFileSync(process.execPath, ["--check", join(import.meta.dirname, file)]);
}
console.log("Loaded", titles.size, "mobile flows");

// Neither discovery nor MCP should inherit flow secrets or runner overrides.
const hostEnv = Object.fromEntries(["PATH", "HOME", "TMPDIR", "LANG", "LC_ALL"]
  .filter(key => process.env[key] !== undefined).map(key => [key, process.env[key]]));

// Ask the installed runner to collect the actual test modules on a host without simulators.
for (const platform of platforms) {
  for (const file of ["", "app/mobile/e2e/flows/live-setup.mjs"]) {
    const output = execFileSync(process.execPath, ["node_modules/.bin/e2e", "list"], {
      cwd: import.meta.dirname, encoding: "utf8",
      env: { ...hostEnv, E2E_TELEMETRY_DISABLED: "1", E2E_PLATFORM: platform,
        E2E_DEVICE: "collection-only", UNIC_FLOW: file && join(root, file) },
    });
    const tests = output.split("\n").filter(line => line.endsWith(`[${platform}]`));
    if (tests.length !== (file ? 1 : 3)) throw new Error("Unexpected test count for " + platform);
  }
  console.log("Collected three v1 tests and live setup on", platform);
}

// Exercise the project registration without opening an app or starting a device.
const config = JSON.parse(execFileSync("python3", ["-B", "-c",
  "import tomllib,json; print(json.dumps(tomllib.load(open('.codex/config.toml','rb'))['mcp_servers']['unic_mobile_e2e']))",
], { cwd: root, env: hostEnv }));
// tools/list is static. Check the registration even when CI cannot open a session.
const args = ["e2e/mobile/node_modules/.bin/e2e", "mcp", "--config", "e2e/mobile/e2e.config.ts", "--max-sessions", "1"];
const forwarded = ["E2E_PLATFORM", "E2E_DEVICE", "ANDROID_HOME", "ANDROID_SDK_ROOT", "JAVA_HOME", "DEVELOPER_DIR", "AGENT_DEVICE_STATE_DIR"];
if (config.command !== "node" || !isDeepStrictEqual(config.args, args) ||
    !isDeepStrictEqual(config.env, { E2E_TELEMETRY_DISABLED: "1" }) ||
    !Array.isArray(config.env_vars) || !isDeepStrictEqual(config.env_vars.toSorted(), forwarded.toSorted())) {
  throw new Error("Invalid mobile MCP command, config path, session limit or environment");
}
const env = { ...hostEnv, ...config.env };
for (const key of config.env_vars) {
  if (process.env[key] !== undefined) env[key] = process.env[key];
}
const probe = process.argv.includes("--session");
if (probe && (!["ios", "android"].includes(env.E2E_PLATFORM) || !env.E2E_DEVICE?.trim())) {
  throw new Error("Set E2E_PLATFORM and E2E_DEVICE for the MCP session");
}
const child = spawn(config.command, config.args, {
  cwd: root, env, stdio: ["pipe", "pipe", "ignore"],
});
const exited = once(child, "exit");
const timer = setTimeout(() => child.kill(), probe ? 240000 : 30000);
const lines = createInterface({ input: child.stdout })[Symbol.asyncIterator]();
function send(method, params, id) {
  child.stdin.write(JSON.stringify({ jsonrpc: "2.0", id, method, params }) + "\n");
}
async function reply(id) {
  while (true) {
    const { value, done } = await lines.next();
    if (done) break;
    let msg;
    try { msg = JSON.parse(value); }
    catch { throw new Error("Invalid MCP response"); }
    if (msg.id !== id) continue;
    if (msg.error) throw new Error("MCP request failed at step " + id);
    return msg.result;
  }
  throw new Error("MCP did not reply");
}
let exitCode;
try {
  send("initialize", { protocolVersion: "2025-06-18", capabilities: {},
    clientInfo: { name: "unic-mobile-check", version: "1" } }, 1);
  await reply(1);
  send("notifications/initialized", {});
  send("tools/list", {}, 2);
  const names = (await reply(2)).tools.map(tool => tool.name);
  for (const name of ["open_session", "call", "tools", "close_session"]) {
    if (!names.includes(name)) throw new Error("Missing MCP tool " + name);
  }
  console.log("MCP registration, handshake and tools/list passed");
  if (probe) {
    // The project caps MCP at one session. Never print the returned screen.
    async function call(id, name, args = {}) {
      send("tools/call", { name, arguments: args }, id);
      const result = await reply(id);
      if (result.isError || !result.content?.length) throw new Error("MCP failed at " + name);
      return result.content;
    }
    await call(3, "open_session", { target: env.E2E_PLATFORM });
    try {
      const content = await call(4, "call", { tool: "observe", args: {} });
      if (!content.some(item => item.type === "text" && item.text.trim())) throw new Error("Empty observation");
    } finally {
      await call(5, "close_session");
    }
    console.log("MCP open_session, observe and close_session passed");
  }
} finally {
  child.stdin.end();
  [exitCode] = await exited;
  clearTimeout(timer);
}
if (exitCode !== 0) throw new Error("MCP exited abnormally");

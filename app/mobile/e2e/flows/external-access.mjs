import { request } from "node:http";
import { execFileSync } from "node:child_process";
import { randomBytes } from "node:crypto";
import { existsSync, readdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { androidFixtureAccess } from "../../../../e2e/mobile/device.mjs";

export const title = "Foreground external clipboard access";

function endpoint(platform, device, bundle) {
  const adb = (...args) => execFileSync("adb", ["-s", device, ...args], { encoding: "utf8" }).trim();
  const android = platform === "android";
  const fixture = android ? androidFixtureAccess(device) : null;
  let profile;
  const port = android ? Number(adb("forward", "tcp:0", "tcp:17420")) : 17420;
  return {
    close() { if (android) adb("forward", "--remove", "tcp:" + port); },
    // Install a test-only profile credential without displaying it to the UI driver.
    provision(token) {
      if (android) {
        profile = "/data/data/" + bundle + "/files/unic-v2";
        fixture(["sh", "-c", `'cd /data/data/${bundle}/files/unic-v2 && umask 077 && set -C && cat > external-api.token'`], { input: token });
      } else {
        const groups = execFileSync("xcrun", ["simctl", "get_app_container", device, bundle, "groups"], { encoding: "utf8" });
        const group = groups.split("\n").find(line => line.startsWith("group." + bundle + "\t"))?.split("\t")[1];
        if (!group) throw new Error("Missing test group");
        profile = join(group, "Library/Application Support/unic-v2");
        writeFileSync(join(profile, "external-api.token"), token, { flag: "wx", mode: 0o600 });
      }
    },
    staging() {
      const path = join(profile, "external-api-staging");
      if (android) return fixture(["sh", "-c", `'if [ ! -d ${path} ]; then echo absent; elif [ -n "$(ls -A ${path})" ]; then echo busy; else echo empty; fi'`]).trim();
      return !existsSync(path) ? "absent" : readdirSync(path).length ? "busy" : "empty";
    },
    upload(token) {
      const req = request({ host: "127.0.0.1", port, path: "/ext/v1/clipboard", agent: false,
        method: "PUT", headers: { Host: "127.0.0.1:17420", Authorization: "Bearer " + token,
          "Content-Type": "multipart/form-data; boundary=sample", "Content-Length": 65536 },
      });
      req.on("error", () => {});
      const closed = new Promise(done => req.on("close", done));
      req.write('--sample\r\nContent-Disposition: form-data; name="file"; filename="sample"\r\n\r\nx');
      return { closed, close: () => req.destroy() };
    },
    async subscribe(token) {
      return new Promise((resolve, reject) => {
        const req = request({ host: "127.0.0.1", port, path: "/ext/v1/events", agent: false,
          headers: { Host: "127.0.0.1:17420", Authorization: "Bearer " + token },
        }, res => {
          if (res.statusCode !== 200) {
            res.destroy();
            reject(new Error("Event subscription denied"));
            return;
          }
          const closed = new Promise(done => res.on("close", done));
          let buffer = "";
          let changes = 0;
          let change;
          const changed = new Promise(done => { change = done; });
          res.on("data", data => {
            buffer += data;
            if (buffer.includes("event: ready")) resolve({ closed, changed, count: () => changes, close: () => res.destroy() });
            changes = buffer.split("event: clipboard.changed").length - 1;
            if (changes) change(!buffer.includes(token) && !buffer.includes("mobile-fixture"));
          });
          res.on("error", () => reject(new Error("Stream interrupted")));
        });
        req.setTimeout(12000, () => req.destroy(new Error("No event frame")));
        req.on("error", () => reject(new Error("Subscription failed")));
        req.end();
      });
    },
    async status(path, token, body, expected, mime = "text/plain") {
      return new Promise(resolve => {
        const req = request({ host: "127.0.0.1", port, path: "/ext/v1/" + path, agent: false,
          method: body ? "PUT" : "GET", headers: {
            Host: "127.0.0.1:17420", "Content-Type": mime,
            ...(token ? { Authorization: "Bearer " + token } : {}),
          } }, res => {
          let offset = 0;
          let matches = true;
          res.on("data", chunk => {
            if (!expected) return;
            if (!expected.subarray(offset, offset + chunk.length).equals(chunk)) matches = false;
            offset += chunk.length;
          });
          res.on("error", () => resolve(-1));
          res.on("end", () => resolve(!expected || (matches && offset === expected.length) ? res.statusCode : -1));
        });
        req.on("error", err => resolve(["ECONNRESET", "ECONNREFUSED"].includes(err.code) ? 0 : -1));
        req.setTimeout(2000, () => req.destroy(new Error("timeout")));
        req.end(body);
      });
    },
  };
}

export default async function run(ctx) {
  const { app, id, expect, text, screen, tapSwitch, device, bundleId, platform } = ctx;
  const api = endpoint(platform, ctx.param("E2E_DEVICE"), bundleId);
  async function health(expected, token) {
    const end = Date.now() + 12000;
    do {
      if (await api.status("health", token) === expected) return;
      await delay(200);
    } while (Date.now() < end);
    throw new Error("Expected health status " + expected);
  }
  let stream;
  let upload;
  const toggle = id("external-enabled");
  try {
    await health(0);
    await (platform === "ios" ? text(/^(Settings|设置|Einstellungen|Настройки|Configurações)$/) : id("main-tab-Preferences")).tap();
    await screen.scrollUntilVisible(id("externalAccess"), { direction: "down" });
    await id("externalAccess").tap();
    await expect(toggle).toBeVisible();
    await expect(id("external-allow_read")).toBeChecked();
    await ctx.settle(3000);
    await expect(toggle).not.toBeChecked();
    await app.screenshot("external-off");
    await tapSwitch(toggle);
    await expect(toggle).toBeChecked();
    await health(401);
    await app.screenshot("external-listening");
    const token = "unic_ext_" + randomBytes(32).toString("base64url");
    api.provision(token);
    await health(200, token);
    stream = await api.subscribe(token);
    if (await api.status("clipboard?mode=system&sync=false", token, "mobile-fixture") !== 200 ||
        await api.status("clipboard/parts/0", token, undefined, Buffer.from("mobile-fixture")) !== 200) throw new Error("Native clipboard round trip failed");
    if (!await Promise.race([stream.changed, delay(4000, false)])) throw new Error("Missing or unsafe change frame");
    // Never acknowledge a partial system write or advertise discarded formats.
    const mixed = JSON.stringify({ text: "alternative", html: "<b>alternative</b>" });
    const file = '--sample\r\nContent-Disposition: form-data; name="file"; filename="sample"\r\n\r\nx\r\n--sample--\r\n';
    for (const mode of ["system", "auto"]) {
      const path = "clipboard?mode=" + mode + "&sync=false";
      if (await api.status(path, token, mixed, undefined, "application/json") !== 415 ||
          await api.status(path, token, file, undefined, "multipart/form-data; boundary=sample") !== 415) {
        throw new Error("Partial system write accepted");
      }
    }
    if (await api.status("clipboard?mode=sync&sync=false", token, mixed, undefined, "application/json") !== 200 ||
        await api.status("clipboard/parts/0", token, undefined, Buffer.from("mobile-fixture")) !== 200) {
      throw new Error("Unexpected system clipboard mutation");
    }
    await delay(400);
    if (stream.count() !== 1) throw new Error("Unexpected system event");
    await device.home();
    await health(0);
    if (!await Promise.race([stream.closed.then(() => true), delay(3000, false)])) throw new Error("Stream survived sleep");
    await device.openApp(bundleId);
    await health(200, token);
    await expect(toggle).toBeVisible();
    await ctx.settle(3000);
    const read = id("external-allow_read");
    await tapSwitch(read);
    await expect(read).not.toBeChecked();
    if (await api.status("clipboard", token) !== 403) throw new Error("Read permission not enforced");
    await tapSwitch(read);
    await expect(read).toBeChecked();
    stream = await api.subscribe(token);
    upload = api.upload(token);
    const deadline = Date.now() + 3000;
    while (api.staging() !== "busy") {
      if (Date.now() > deadline) throw new Error("Upload not staged");
      await delay(100);
    }
    await tapSwitch(toggle);
    await health(0);
    const closed = Promise.all([stream.closed, upload.closed]).then(() => true);
    if (!await Promise.race([closed, delay(3000, false)]) || api.staging() !== "absent") {
      throw new Error("Incomplete shutdown");
    }
    await expect(toggle).not.toBeChecked();
    await app.restart();
    await expect(platform === "ios" ? id("home-add-menu") : id("main-tab-Preferences")).toBeVisible({ timeout: 30000 });
    await health(0);
  } finally {
    upload?.close();
    stream?.close();
    api.close();
  }
}

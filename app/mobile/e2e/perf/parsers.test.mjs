import assert from "node:assert/strict";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { describe, it } from "node:test";
import { declineReady, frameEpoch, frames, processList, totalPSS } from "./android.mjs";
import { androidHome, detailModal, interactions, result, scrolled, settingsRow, verifySteps } from "./interaction.mjs";
import {
  animationFrames,
  aggregateScenarioIterations,
  evaluateScenario,
  findXctraceHitchSchema,
  parseAndroidGfxInfo,
  parseAndroidRefreshRate,
  parseFlashlightReport,
  parseIOSXctraceHitches,
  renderSummaryMarkdown,
} from "./parsers.mjs";

const SAMPLE_GFXINFO = `
Applications Graphics Acceleration Info:
Uptime: 12345678 Realtime: 12345678

** Graphics info for pid 12345 [app.uniclipboard.android.dev] **

Stats since: 1000000000ns
Total frames rendered: 240
Janky frames: 8 (3.33%)
50th percentile: 6ms
90th percentile: 11ms
95th percentile: 14ms
99th percentile: 22ms
Number Missed Vsync: 2
Number High input latency: 1
Number Slow UI thread: 5
Number Slow bitmap uploads: 0
Number Slow issue draw commands: 1
Number Frame deadline missed: 3

---PROFILEDATA---
Flags,IntendedVsync,Vsync,OldestInputEvent,NewestInputEvent,HandleInputStart,AnimationStart,PerformTraversalsStart,DrawStart,SyncQueued,SyncStart,IssueDrawCommandsStart,SwapBuffers,FrameCompleted
1,1000000000,1000000000,0,0,0,0,0,0,0,0,0,0,1900000000
0,2000000000,2000000000,0,0,0,0,0,0,0,0,0,0,2008500000
0,3000000000,3000000000,0,0,0,0,0,0,0,0,0,0,3019200000
0,4000000000,4000000000,0,0,0,0,0,0,0,0,0,0,4750000000
---PROFILEDATA---
`;

describe("single-round evidence", () => {
  it("requires an enabled click target around the privacy choice", () => {
    const label = { label: "Not now", x: 303, y: 2221 };
    const button = { left: 60, right: 510, top: 2150, bottom: 2290, clickable: true };
    assert.equal(declineReady([label]), undefined);
    assert.equal(declineReady([label, { ...button, left: 540 }]), undefined);
    assert.equal(declineReady([label, button]), label);
  });

  it("waits through an unavailable iOS subpage observation", async () => {
    const receipt = { steps: [] };
    let observations = 0;
    const driver = interactions({
      ios: true,
      snapshot(stage) {
        if (stage === "open-sync") {
          if (++observations === 1) return [];
          return Object.assign([], { visibleText: [{ identifier: "device-name" }] });
        }
        return [{ label: "设置" }, { identifier: "main-tab-Devices", rect: { y: 795 } },
          { identifier: "sync", type: "Button", rect: { y: 300, height: 50 } }];
      },
      press() {},
      back() {},
    }, receipt, () => {});
    await driver.subpage("sync");
    assert.equal(observations, 2);
    assert.deepEqual(receipt.steps, ["tap-sync", "open-sync", "return-sync"]);
  });

  it("limits the modal exception to the expected foreground detail", () => {
    const data = {
      appBundleId: "app.uniclipboard.UniClipboard.dev",
      observation: { mode: "observe-only", activationPerformed: false, appState: "runningForeground" },
      nodes: [{ type: "Alert" }, { identifier: "detail-back" }, { identifier: "detail-copy" },
        { label: "Synthetic bench-499" }].map(node => ({ ...node, enabled: true, hittable: true })),
    };
    assert.ok(detailModal(data));
    assert.ok(!detailModal({ ...data, truncated: true }));
    assert.ok(!detailModal({ ...data, nodes: data.nodes.slice(0, -1) }));
    assert.ok(!detailModal({ ...data, nodes: [...data.nodes, { type: "Alert" }] }));
  });
  it("requires the exact UI process, valid frames and a consistent count", () => {
    assert.equal(frames(SAMPLE_GFXINFO, 12345, 60).p50Ms, 6);
    assert.equal(frameEpoch(SAMPLE_GFXINFO, 12345), 1000000000);
    assert.throws(() => frameEpoch(SAMPLE_GFXINFO.replace("Stats since", "Missing"), 12345));
    assert.throws(() => frameEpoch(SAMPLE_GFXINFO, 42));
    assert.throws(() => frames(SAMPLE_GFXINFO, 42, 60));
    for (const bad of ["", SAMPLE_GFXINFO.split("---PROFILEDATA---")[0],
      SAMPLE_GFXINFO.replace("240", "0"), SAMPLE_GFXINFO.replace("3.33%", "0.00%")]) {
      assert.throws(() => frames(bad, 12345, 60));
    }
  });

  it("uses package total PSS including swap and rejects missing or duplicate processes", () => {
    const name = "app.uniclipboard.android.dev";
    const raw = `1 ${name}\n2 ${name}:sync\n3 ${name}:other\n4 ${name}other`;
    const rows = processList(raw);
    assert.equal(rows.length, 3);
    for (const bad of [raw.split("\n")[0], raw.replace(":sync", ":other"), raw.replace("2 ", "1 ")]) {
      assert.throws(() => processList(bad));
    }
    const text = `MEMINFO in pid 1 [${name}]\nTOTAL PSS: 123 TOTAL RSS: 400 TOTAL SWAP PSS: 23`;
    assert.equal(totalPSS(text, rows[0]), 123);
    assert.throws(() => totalPSS(text, rows[1]));
    assert.throws(() => totalPSS("", rows[0]));
  });

  it("requires empty history without a first-run overlay before Android sync", () => {
    const empty = ["Search", "Settings", "No items"].map(label => ({ label }));
    const welcome = ["Skip", "Next"].map(label => ({ label }));
    assert.ok(androidHome(empty, "D1"));
    assert.ok(!androidHome(welcome, "D1"));
    assert.ok(!androidHome([...empty, ...welcome], "D1"));
    assert.ok(!androidHome(empty.slice(0, 2), "D1"));
  });

  it("rejects unchanged scroll, stale results and a covered home", () => {
    const nodes = (...labels) => labels.map(label => ({ label }));
    const home = nodes("Search", "Settings", "Synthetic bench-499", "Synthetic bench-498");
    assert.ok(androidHome(home, "D2"));
    assert.ok(!androidHome(home.concat(nodes("Back")), "D2"));
    assert.ok(!androidHome(home, "D1"));
    assert.ok(!scrolled(home) && !scrolled([]));
    assert.ok(scrolled(nodes("Synthetic bench-310")));
    assert.ok(result([{ input: "123" }, ...nodes("Results: 1", "Synthetic bench-123")], "123", false));
    assert.ok(!result([{ input: "123" }, ...nodes("Results: 1", "Synthetic bench-499")], "123", false));
    assert.ok(!result([{ input: "998" }, ...nodes("Results: 0", "No items", "Synthetic bench-123")], "998", false));
    assert.ok(!result([{ input: "998" }, ...nodes("Results: 0")], "998", false));
    assert.ok(!result([{ input: "123998" }, ...nodes("Results: 0", "No items")], "998", false));
    assert.ok(result([{ input: "998" }, ...nodes("Results: 0", "No items")], "998", false));
    const count = { identifier: "history-search-result-count", label: "0 项结果" };
    const input = { identifier: "history-search-input", value: "998" };
    const positive = [{ ...input, value: "123" }, { identifier: count.identifier, label: "1 项结果" },
      { identifier: "history-card-bench-123" }, ...nodes("Synthetic bench-123")];
    assert.ok(result(positive, "123", true));
    assert.ok(!result([...positive, positive[2]], "123", true));
    assert.ok(result([input, count, ...nodes("没有“998”的结果")], "998", true));
    assert.ok(!result([input, count, ...nodes("空空如也")], "998", true));
    const tab = { identifier: "main-tab-Devices", rect: { y: 795 } };
    const storage = { identifier: "storage", type: "Button", rect: { y: 775, height: 50 } };
    assert.ok(!settingsRow([tab, storage], "storage"));
    storage.rect.y = 300;
    assert.equal(settingsRow([tab, storage], "storage"), storage);
    const minimized = { identifier: "main-tab-expand", rect: { y: 798 } };
    assert.equal(settingsRow([minimized, storage], "storage"), storage);
    assert.ok(!settingsRow([minimized, { ...storage, type: "Image" }], "storage"));
    const devices = { label: "Devices", top: 2148 };
    const network = { label: "Advanced network", bottom: 2320 };
    assert.ok(!settingsRow([devices, network], network.label));
    network.bottom = 1800;
    assert.equal(settingsRow([devices, network], network.label), network);
    verifySteps("history-scroll", ["D2", "scroll-away", "D2"]);
    assert.throws(() => verifySteps("history-scroll", ["D2", "D2"]));
    assert.throws(() => verifySteps("search-typing", ["query-123", "query-998", "D2"]));
    assert.throws(() => verifySteps("settings-subpages", ["settings", "D2"]));
    assert.throws(() => verifySteps("tab-and-detail", ["D2", "detail-499", "D2"]));
  });

  it("requires real animation frames even with zero hitches", () => {
    const toc = '<table schema="frames"/><table schema="hitches"/>';
    const row = "<row><pid>7</pid><duration>2000000</duration></row>";
    const tables = (frames, hitches) => schema =>
      `<node schema="${schema}">${schema === "frames" ? frames : hitches}</node>`;
    assert.equal(animationFrames(toc, tables(row, ""), 1, 7).hitchTimeRatioMsPerSec, 0);
    assert.equal(animationFrames(toc, tables(row, row), 2, 7).hitchTimeRatioMsPerSec, 1);
    const referenced = schema => `<trace-query-result><node><schema name="${schema}"/>
      <row><duration id="1">2000000</duration><process id="4"><pid id="5" fmt="7">7</pid></process></row>
      <row><duration ref="1"/><process ref="4"/></row></node></trace-query-result>`;
    assert.equal(animationFrames(toc, referenced, 2, 7).hitchTimeRatioMsPerSec, 2);
    for (const ref of ["9", "4", "5"]) {
      assert.throws(() => animationFrames(toc, schema => referenced(schema).replace('ref="1"', `ref="${ref}"`), 2, 7));
    }
    for (const elapsed of [0, 110, 111, NaN]) {
      assert.throws(() => animationFrames(toc, tables(row, row), elapsed, 7));
    }
    assert.throws(() => animationFrames(toc, tables("", row), 1, 7));
    assert.throws(() => animationFrames(toc, tables(row, row), 1, 8));
    assert.throws(() => animationFrames(toc.replace("hitches", "hangs"), tables(row, row), 1, 7));
    assert.throws(() => animationFrames(toc, tables(row, "<row></row>"), 1, 7));
    for (const malformed of ["<row/>", "<row>", "<unknown />", row + "<row>"]) {
      assert.throws(() => animationFrames(toc, tables(row, malformed), 1, 7));
    }
  });

  it("retains only replayable numeric cells on a rejected trace", () => {
    const raw = mkdtempSync(join(tmpdir(), "unic-xml-"));
    try {
      const toc = '<table schema="frames"/><table schema="hitches"/>';
      const table = schema => `<node schema="${schema}"><row><process fmt="private">
        <pid id="1">7</pid><name>private</name></process><duration>2500000</duration></row></node>`;
      assert.throws(() => animationFrames(toc, table, 1, 8, raw));
      const xml = readFileSync(join(raw, "frames.xml"), "utf8");
      assert.ok(!xml.includes("private"));
      assert.equal(animationFrames(toc, schema => schema === "frames" ? xml : table(schema), 1, 7).rendered, 1);
    } finally {
      rmSync(raw, { recursive: true, force: true });
    }
  });
});

const SAMPLE_XCTRACE_TOC = `<?xml version="1.0"?>
<trace-toc>
  <run number="1">
    <data>
      <table schema="time-profile"/>
      <table schema="hitches"/>
      <table schema="os-signpost"/>
    </data>
  </run>
</trace-toc>`;

const SAMPLE_XCTRACE_HITCHES = `<?xml version="1.0"?>
<trace-query-result>
  <node xpath='//table[@schema="hitches"]'>
    <row>
      <start-time fmt="00:01.200">1200000000</start-time>
      <hitch-duration fmt="16.67 ms">16670000</hitch-duration>
    </row>
    <row>
      <start-time fmt="00:04.500">4500000000</start-time>
      <hitch-duration fmt="33.33 ms">33330000</hitch-duration>
    </row>
  </node>
</trace-query-result>`;

describe("Android smoothness parsers", () => {
  it("parses active refresh rate from dumpsys display", () => {
    assert.equal(parseAndroidRefreshRate("DisplayDeviceInfo{mRefreshRate=120.0}"), 120);
    assert.equal(parseAndroidRefreshRate("refresh-rate: 90.00 fps"), 90);
    assert.equal(parseAndroidRefreshRate("no refresh rate here"), 60);
  });

  it("parses dumpsys gfxinfo summary and PROFILEDATA frozen frames", () => {
    const parsed = parseAndroidGfxInfo(SAMPLE_GFXINFO, 60);
    assert.equal(parsed.totalFrames, 240);
    assert.equal(parsed.jankyFrames, 8);
    assert.equal(parsed.jankyPct, 3.33);
    assert.equal(parsed.p50Ms, 6);
    assert.equal(parsed.p90Ms, 11);
    assert.equal(parsed.p95Ms, 14);
    assert.equal(parsed.p99Ms, 22);
    assert.equal(parsed.breakdown.slowUiThread, 5);
    // Row 1 skipped (Flags=1); Row 2 = 8.5ms; Row 3 = 19.2ms (slow); Row 4 = 750ms (frozen + slow)
    assert.equal(parsed.profileDataSamples, 3);
    assert.equal(parsed.slowFramesFromProfile, 2);
    assert.equal(parsed.frozenFrames, 1);
  });

  it("parses Flashlight JSON report", () => {
    const parsed = parseFlashlightReport({
      score: 92,
      iterations: [
        {
          averageFPS: 58.4,
          averageCPUUsage: 34.2,
          averageRAMUsage: 210.5,
          measures: [{ cpu: { perName: { mqt_js: 18.5 } } }],
        },
      ],
    });
    assert.equal(parsed.score, 92);
    assert.equal(parsed.averageFps, 58.4);
    assert.equal(parsed.averageCpuPct, 34.2);
    assert.equal(parsed.averageJsThreadCpuPct, 18.5);
    assert.equal(parsed.averageRamMb, 210.5);
  });
});

describe("iOS xctrace parsers", () => {
  it("discovers hitch schema from TOC XML", () => {
    assert.equal(findXctraceHitchSchema(SAMPLE_XCTRACE_TOC), "hitches");
    assert.equal(findXctraceHitchSchema('<table schema="animation-hitches"/>'), "animation-hitches");
  });

  it("computes hitch count, total/max ms, and hitch time ratio", () => {
    const parsed = parseIOSXctraceHitches(SAMPLE_XCTRACE_HITCHES, 12.5);
    assert.equal(parsed.hitchCount, 2);
    assert.equal(parsed.totalHitchMs, 50);
    assert.equal(parsed.maxHitchMs, 33.33);
    assert.equal(parsed.hitchTimeRatioMsPerSec, 4);
  });
});

describe("Aggregation, evaluation, and reporting", () => {
  it("aggregates iterations, evaluates budgets, and computes baseline deltas", () => {
    const agg = aggregateScenarioIterations("ios", [
      { xctrace: { hitchCount: 1, totalHitchMs: 16, maxHitchMs: 16, hitchTimeRatioMsPerSec: 1.6, elapsedSeconds: 10 } },
      { xctrace: { hitchCount: 2, totalHitchMs: 32, maxHitchMs: 20, hitchTimeRatioMsPerSec: 3.2, elapsedSeconds: 10 } },
      { xctrace: { hitchCount: 3, totalHitchMs: 48, maxHitchMs: 24, hitchTimeRatioMsPerSec: 4.8, elapsedSeconds: 10 } },
    ]);
    assert.equal(agg.hitchTimeRatioMsPerSec.median, 3.2);
    assert.equal(agg.maxHitchMs.median, 20);

    const baseline = {
      hitchTimeRatioMsPerSec: { median: 2.0 },
      maxHitchMs: { median: 16.0 },
      hitchCount: { median: 1 },
    };
    const evalRes = evaluateScenario("ios", agg, baseline);
    assert.equal(evalRes.passed, true);
    assert.equal(evalRes.deltas.hitchTimeRatioMsPerSec, 1.2);

    const md = renderSummaryMarkdown({
      platform: "ios",
      device: "00008140-TEST",
      deviceType: "physical",
      appId: "app.uniclipboard.UniClipboard.dev",
      collector: "xctrace",
      iterations: 3,
      status: "passed",
      scenarios: { "history-scroll": { aggregated: agg, evaluation: evalRes } },
    });
    assert.match(md, /history-scroll/);
    assert.match(md, /PASS/);
  });
});

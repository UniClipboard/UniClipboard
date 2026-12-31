import assert from "node:assert/strict";
import { describe, it } from "node:test";
import {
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

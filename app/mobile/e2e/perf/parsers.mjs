/**
 * Pure parsers, aggregators, and budget evaluators for mobile smoothness benchmarks:
 *   - Android `adb shell dumpsys gfxinfo <pkg> framestats`
 *   - Android Flashlight (`@perf-profiler/profiler`) JSON output
 *   - iOS `xcrun xctrace` ("Animation Hitches" template) exported XML
 */

export const DEFAULT_BUDGETS = {
  android: {
    maxJankyPct: 5.0,
    maxFrozenFrames: 0,
    /** Multiplier over ideal frame budget (1000 / refreshRateHz) for P95. */
    maxP95BudgetRatio: 1.0,
    maxP99BudgetRatio: 2.0,
    /** Minimum average FPS when Flashlight is used (fraction of refresh rate, capped at 60). */
    minFlashlightFps: 55.0,
  },
  ios: {
    /** Apple Animation Hitches guideline: < 5 ms/s is good, > 10 ms/s is noticeable. */
    maxHitchTimeRatioMsPerSec: 5.0,
    maxSingleHitchMs: 100.0,
  },
};

const FROZEN_FRAME_MS = 700.0;

export const traceLimitSeconds = 110;

export function completeTraceWindow(seconds) {
  return Number.isFinite(seconds) && seconds > 0 && seconds < traceLimitSeconds;
}

export function animationFrames(toc, read, elapsed, pid) {
  const hitch = findXctraceHitchSchema(toc);
  const frame = ["animation-frames", "frames"].find(name => toc.includes(`schema="${name}"`));
  if (!frame || !["hitches", "animation-hitches", "hitch-events"].includes(hitch) ||
      !completeTraceWindow(elapsed)) throw new Error("missing animation tables or incomplete window");
  const rows = schema => {
    const xml = read(schema);
    if (!xml.includes(`schema="${schema}"`) || !xml.includes("</node>")) throw new Error("invalid table");
    const matches = [...xml.matchAll(/<row\b[^>]*>([\s\S]*?)<\/row>/g)];
    if (matches.length !== (xml.match(/<row\b/g) ?? []).length ||
        matches.length !== (xml.match(/<\/row>/g) ?? []).length ||
        (!matches.length && !/<node\b[^>]*>\s*(?:<schema\b[^>]*>[\s\S]*?<\/schema>\s*)?<\/node>/.test(xml))) {
      throw new Error("unrecognized animation data");
    }
    return matches.map(([, content]) => {
      const duration = parseXctraceDurationMs(content);
      if (!content.includes(`<pid>${pid}</pid>`) || !(duration > 0) || !Number.isFinite(duration)) {
        throw new Error("invalid animation row");
      }
      return duration;
    });
  };
  const rendered = rows(frame).length;
  if (!rendered) throw new Error("no animation frames");
  const durations = rows(hitch);
  const total = durations.reduce((sum, value) => sum + value, 0);
  return { rendered, elapsed, durations, hitchTimeRatioMsPerSec: total / elapsed };
}

/**
 * Extracts active display refresh rate (Hz) from `dumpsys display` or `dumpsys SurfaceFlinger`.
 * Falls back to 60 Hz when not detectable.
 */
export function parseAndroidRefreshRate(rawText) {
  if (!rawText) return 60;
  const patterns = [
    /mRefreshRate=([0-9]+(?:\.[0-9]+)?)/,
    /refreshRate=([0-9]+(?:\.[0-9]+)?)/,
    /refresh-rate\s*:\s*([0-9]+(?:\.[0-9]+)?)\s*fps/i,
    /([0-9]+(?:\.[0-9]+)?)\s*fps/i,
  ];
  for (const re of patterns) {
    const match = rawText.match(re);
    if (match) {
      const hz = Number.parseFloat(match[1]);
      if (Number.isFinite(hz) && hz >= 30 && hz <= 240) {
        return Math.round(hz * 100) / 100;
      }
    }
  }
  return 60;
}

/**
 * Parses `adb shell dumpsys gfxinfo <pkg> framestats` output.
 */
export function parseAndroidGfxInfo(rawText, refreshRateHz = 60) {
  const frameBudgetMs = Math.round((1000 / refreshRateHz) * 100) / 100;

  const matchInt = (re) => {
    const m = rawText.match(re);
    return m ? Number.parseInt(m[1], 10) : null;
  };
  const matchFloat = (re) => {
    const m = rawText.match(re);
    return m ? Number.parseFloat(m[1]) : null;
  };

  const totalFrames = matchInt(/Total frames rendered:\s*(\d+)/);
  const jankyMatch = rawText.match(/Janky frames:\s*(\d+)\s*\(([0-9.]+)%\)/);
  const jankyFrames = jankyMatch ? Number.parseInt(jankyMatch[1], 10) : null;
  const jankyPct = jankyMatch ? Number.parseFloat(jankyMatch[2]) : null;

  const p50Ms = matchFloat(/50th percentile:\s*([0-9.]+)ms/);
  const p90Ms = matchFloat(/90th percentile:\s*([0-9.]+)ms/);
  const p95Ms = matchFloat(/95th percentile:\s*([0-9.]+)ms/);
  const p99Ms = matchFloat(/99th percentile:\s*([0-9.]+)ms/);

  const missedVsync = matchInt(/Number Missed Vsync:\s*(\d+)/);
  const highInputLatency = matchInt(/Number High input latency:\s*(\d+)/);
  const slowUiThread = matchInt(/Number Slow UI thread:\s*(\d+)/);
  const slowBitmapUploads = matchInt(/Number Slow bitmap uploads:\s*(\d+)/);
  const slowDrawCommands = matchInt(/Number Slow issue draw commands:\s*(\d+)/);
  const deadlineMissed = matchInt(/Number Frame deadline missed:\s*(\d+)/);

  // Parse raw PROFILEDATA CSV if `framestats` was included.
  const frameDurationsMs = parseGfxProfileData(rawText);
  let frozenFrames = null;
  let slowFramesFromProfile = null;
  if (frameDurationsMs.length > 0) {
    frozenFrames = frameDurationsMs.filter((d) => d > FROZEN_FRAME_MS).length;
    slowFramesFromProfile = frameDurationsMs.filter((d) => d > frameBudgetMs).length;
  }

  return {
    collector: "gfxinfo",
    refreshRateHz,
    frameBudgetMs,
    totalFrames,
    jankyFrames,
    jankyPct,
    p50Ms,
    p90Ms,
    p95Ms,
    p99Ms,
    frozenFrames,
    profileDataSamples: frameDurationsMs.length,
    slowFramesFromProfile,
    breakdown: {
      missedVsync,
      highInputLatency,
      slowUiThread,
      slowBitmapUploads,
      slowDrawCommands,
      deadlineMissed,
    },
  };
}

/**
 * Extracts per-frame total durations (ms) from the `---PROFILEDATA---` section of
 * `dumpsys gfxinfo <pkg> framestats`.
 *
 * Frame duration = (FrameCompleted - IntendedVsync) / 1e6, skipping rows with Flags != 0
 * or invalid timestamps.
 */
export function parseGfxProfileData(rawText) {
  const startMarker = "---PROFILEDATA---";
  const startIdx = rawText.indexOf(startMarker);
  if (startIdx === -1) return [];
  const afterStart = rawText.slice(startIdx + startMarker.length);
  const endIdx = afterStart.indexOf(startMarker);
  const block = endIdx === -1 ? afterStart : afterStart.slice(0, endIdx);

  const lines = block
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean);
  if (lines.length < 2) return [];

  const header = lines[0].split(",").map((col) => col.trim());
  const flagsIdx = header.indexOf("Flags");
  const intendedVsyncIdx = header.indexOf("IntendedVsync");
  const frameCompletedIdx = header.indexOf("FrameCompleted");
  if (intendedVsyncIdx === -1 || frameCompletedIdx === -1) return [];

  const durations = [];
  for (let i = 1; i < lines.length; i++) {
    const cols = lines[i].split(",");
    if (cols.length <= Math.max(flagsIdx, intendedVsyncIdx, frameCompletedIdx)) continue;
    const flags = flagsIdx >= 0 ? Number.parseInt(cols[flagsIdx], 10) : 0;
    // Flags bit 0 indicates an outlier/first-frame that Android itself excludes from stats.
    if (!Number.isFinite(flags) || (flags & 1) !== 0) continue;

    const startNs = Number(cols[intendedVsyncIdx]);
    const endNs = Number(cols[frameCompletedIdx]);
    if (!Number.isFinite(startNs) || !Number.isFinite(endNs) || endNs <= startNs) continue;
    const ms = (endNs - startNs) / 1e6;
    if (ms > 0 && ms < 60_000) {
      durations.push(Math.round(ms * 100) / 100);
    }
  }
  return durations;
}

/**
 * Parses Flashlight (`@perf-profiler/profiler`) JSON result output.
 * Supports both single-iteration and multi-iteration Flashlight result structures.
 */
export function parseFlashlightReport(jsonOrText) {
  const data = typeof jsonOrText === "string" ? JSON.parse(jsonOrText) : jsonOrText;
  const iterations = Array.isArray(data?.iterations)
    ? data.iterations
    : Array.isArray(data)
      ? data
      : [data];

  const avgOf = (values) => {
    const valid = values.filter((v) => typeof v === "number" && Number.isFinite(v));
    if (valid.length === 0) return null;
    return Math.round((valid.reduce((a, b) => a + b, 0) / valid.length) * 100) / 100;
  };

  const fpsValues = [];
  const cpuValues = [];
  const jsCpuValues = [];
  const ramValues = [];
  const scoreValues = [];

  for (const item of iterations) {
    if (!item || typeof item !== "object") continue;
    if (typeof item.averageFPS === "number") fpsValues.push(item.averageFPS);
    else if (typeof item.fps === "number") fpsValues.push(item.fps);

    if (typeof item.averageCPUUsage === "number") cpuValues.push(item.averageCPUUsage);
    else if (typeof item.cpu === "number") cpuValues.push(item.cpu);

    if (typeof item.averageRAMUsage === "number") ramValues.push(item.averageRAMUsage);
    else if (typeof item.ram === "number") ramValues.push(item.ram);

    if (typeof item.score === "number") scoreValues.push(item.score);

    // Optional per-thread breakdown from Flashlight measures
    if (Array.isArray(item.measures)) {
      const mFps = avgOf(item.measures.map((m) => m?.fps));
      if (mFps !== null && fpsValues.length === 0) fpsValues.push(mFps);
      const mJsCpu = avgOf(
        item.measures.map((m) => m?.cpu?.perName?.mqt_js ?? m?.cpu?.perName?.["mqt_js_modules"]),
      );
      if (mJsCpu !== null) jsCpuValues.push(mJsCpu);
    }
  }

  return {
    collector: "flashlight",
    iterations: iterations.length,
    score: avgOf(scoreValues) ?? (typeof data?.score === "number" ? data.score : null),
    averageFps: avgOf(fpsValues),
    averageCpuPct: avgOf(cpuValues),
    averageJsThreadCpuPct: avgOf(jsCpuValues),
    averageRamMb: avgOf(ramValues),
  };
}

/**
 * Discovers the best hitch table schema name from `xcrun xctrace export --toc` XML.
 */
export function findXctraceHitchSchema(tocXml) {
  if (!tocXml) return null;
  const preferred = ["hitches", "animation-hitches", "hitch-events", "potential-hangs", "hangs"];
  const schemas = [...tocXml.matchAll(/schema="([^"]+)"/g)].map((m) => m[1]);
  for (const candidate of preferred) {
    if (schemas.includes(candidate)) return candidate;
  }
  return schemas.find((s) => /hitch/i.test(s)) ?? null;
}

/**
 * Parses duration text or nanoseconds from xctrace XML elements.
 * Supports `<duration ...>16667000</duration>` (nanoseconds) or `fmt="16.67 ms"`.
 */
function parseXctraceDurationMs(xmlFragment) {
  // Prefer raw integer nanoseconds inside `<duration ...>12345678</duration>` or `<hitch-duration ...>`
  const tagRe =
    /<(?:hitch-duration|duration|frame-duration)\b([^>]*)>([^<]*)<\/(?:hitch-duration|duration|frame-duration)>/i;
  const match = xmlFragment.match(tagRe);
  if (!match) return null;
  const attrs = match[1] ?? "";
  const body = (match[2] ?? "").trim();

  if (/^\d+$/.test(body)) {
    return Number(body) / 1e6;
  }
  const fmtMatch = attrs.match(/fmt="([^"]+)"/);
  const text = fmtMatch ? fmtMatch[1] : body;
  const valMatch = text.match(/([0-9]+(?:\.[0-9]+)?)\s*(ns|µs|us|ms|s)\b/i);
  if (!valMatch) return null;
  const value = Number.parseFloat(valMatch[1]);
  const unit = valMatch[2].toLowerCase();
  if (unit === "ns") return value / 1e6;
  if (unit === "µs" || unit === "us") return value / 1e3;
  if (unit === "ms") return value;
  if (unit === "s") return value * 1000;
  return null;
}

/**
 * Parses XML output from `xcrun xctrace export --input <trace> --xpath '//table[@schema="..."]'`.
 *
 * @param {string} xmlText
 * @param {number} elapsedSeconds - wall duration of the measured workload
 */
export function parseIOSXctraceHitches(xmlText, elapsedSeconds) {
  const rows = [...xmlText.matchAll(/<row\b[^>]*>([\s\S]*?)<\/row>/g)];
  const hitchDurationsMs = [];

  for (const row of rows) {
    const content = row[1];
    const ms = parseXctraceDurationMs(content);
    if (ms !== null && Number.isFinite(ms) && ms > 0) {
      hitchDurationsMs.push(Math.round(ms * 100) / 100);
    }
  }

  const totalHitchMs =
    Math.round(hitchDurationsMs.reduce((sum, v) => sum + v, 0) * 100) / 100;
  const maxHitchMs =
    hitchDurationsMs.length > 0 ? Math.max(...hitchDurationsMs) : 0;
  const hitchTimeRatioMsPerSec =
    elapsedSeconds > 0
      ? Math.round((totalHitchMs / elapsedSeconds) * 100) / 100
      : null;

  return {
    collector: "xctrace",
    elapsedSeconds: Math.round(elapsedSeconds * 100) / 100,
    hitchCount: hitchDurationsMs.length,
    totalHitchMs,
    maxHitchMs,
    hitchTimeRatioMsPerSec,
  };
}

/**
 * Computes median, min, max for an array of numbers.
 */
export function summarizeNumbers(values) {
  const nums = values
    .filter((v) => typeof v === "number" && Number.isFinite(v))
    .sort((a, b) => a - b);
  if (nums.length === 0) return null;
  const mid = Math.floor(nums.length / 2);
  const median =
    nums.length % 2 === 1 ? nums[mid] : (nums[mid - 1] + nums[mid]) / 2;
  return {
    median: Math.round(median * 100) / 100,
    min: nums[0],
    max: nums[nums.length - 1],
    samples: nums.length,
  };
}

/**
 * Aggregates per-iteration metrics for a single scenario.
 */
export function aggregateScenarioIterations(platform, iterations) {
  if (platform === "android") {
    const gfx = iterations.map((it) => it.gfxinfo).filter(Boolean);
    const fl = iterations.map((it) => it.flashlight).filter(Boolean);
    const refreshRateHz = gfx[0]?.refreshRateHz ?? 60;
    const frameBudgetMs = gfx[0]?.frameBudgetMs ?? Math.round((1000 / refreshRateHz) * 100) / 100;

    return {
      refreshRateHz,
      frameBudgetMs,
      totalFrames: summarizeNumbers(gfx.map((g) => g.totalFrames)),
      jankyPct: summarizeNumbers(gfx.map((g) => g.jankyPct)),
      p50Ms: summarizeNumbers(gfx.map((g) => g.p50Ms)),
      p90Ms: summarizeNumbers(gfx.map((g) => g.p90Ms)),
      p95Ms: summarizeNumbers(gfx.map((g) => g.p95Ms)),
      p99Ms: summarizeNumbers(gfx.map((g) => g.p99Ms)),
      frozenFrames: summarizeNumbers(gfx.map((g) => g.frozenFrames)),
      flashlight:
        fl.length > 0
          ? {
              averageFps: summarizeNumbers(fl.map((f) => f.averageFps)),
              averageCpuPct: summarizeNumbers(fl.map((f) => f.averageCpuPct)),
              averageJsThreadCpuPct: summarizeNumbers(fl.map((f) => f.averageJsThreadCpuPct)),
              averageRamMb: summarizeNumbers(fl.map((f) => f.averageRamMb)),
              score: summarizeNumbers(fl.map((f) => f.score)),
            }
          : null,
    };
  }

  const xc = iterations.map((it) => it.xctrace).filter(Boolean);
  return {
    hitchCount: summarizeNumbers(xc.map((x) => x.hitchCount)),
    totalHitchMs: summarizeNumbers(xc.map((x) => x.totalHitchMs)),
    maxHitchMs: summarizeNumbers(xc.map((x) => x.maxHitchMs)),
    hitchTimeRatioMsPerSec: summarizeNumbers(xc.map((x) => x.hitchTimeRatioMsPerSec)),
    elapsedSeconds: summarizeNumbers(xc.map((x) => x.elapsedSeconds)),
  };
}

/**
 * Evaluates aggregated scenario metrics against smoothness budgets and an optional baseline.
 */
export function evaluateScenario(platform, aggregated, baselineAggregated = null, budgets = DEFAULT_BUDGETS) {
  const checks = [];
  const deltas = {};

  const recordCheck = (metric, actual, limit, comparator, unit) => {
    if (actual === null || actual === undefined) return;
    const passed = comparator === "<=" ? actual <= limit : actual >= limit;
    checks.push({ metric, actual, limit, comparator, unit, passed });
  };

  if (platform === "android") {
    const b = budgets.android;
    const budgetMs = aggregated.frameBudgetMs ?? 16.67;
    recordCheck("jankyPct", aggregated.jankyPct?.median, b.maxJankyPct, "<=", "%");
    recordCheck("frozenFrames", aggregated.frozenFrames?.median, b.maxFrozenFrames, "<=", "frames");
    recordCheck(
      "p95Ms",
      aggregated.p95Ms?.median,
      Math.round(budgetMs * b.maxP95BudgetRatio * 100) / 100,
      "<=",
      "ms",
    );
    recordCheck(
      "p99Ms",
      aggregated.p99Ms?.median,
      Math.round(budgetMs * b.maxP99BudgetRatio * 100) / 100,
      "<=",
      "ms",
    );
    if (aggregated.flashlight?.averageFps) {
      recordCheck("flashlight.averageFps", aggregated.flashlight.averageFps.median, b.minFlashlightFps, ">=", "fps");
    }

    if (baselineAggregated) {
      for (const key of ["jankyPct", "p95Ms", "p99Ms", "frozenFrames"]) {
        const cur = aggregated[key]?.median;
        const prev = baselineAggregated[key]?.median;
        if (typeof cur === "number" && typeof prev === "number") {
          deltas[key] = Math.round((cur - prev) * 100) / 100;
        }
      }
    }
  } else {
    const b = budgets.ios;
    recordCheck(
      "hitchTimeRatioMsPerSec",
      aggregated.hitchTimeRatioMsPerSec?.median,
      b.maxHitchTimeRatioMsPerSec,
      "<=",
      "ms/s",
    );
    recordCheck("maxHitchMs", aggregated.maxHitchMs?.median, b.maxSingleHitchMs, "<=", "ms");

    if (baselineAggregated) {
      for (const key of ["hitchTimeRatioMsPerSec", "maxHitchMs", "hitchCount"]) {
        const cur = aggregated[key]?.median;
        const prev = baselineAggregated[key]?.median;
        if (typeof cur === "number" && typeof prev === "number") {
          deltas[key] = Math.round((cur - prev) * 100) / 100;
        }
      }
    }
  }

  const passed = checks.length > 0 && checks.every((c) => c.passed);
  return { passed, checks, deltas };
}

/**
 * Renders a concise GitHub-flavored Markdown summary for PR receipts.
 */
export function renderSummaryMarkdown(receipt) {
  const lines = [
    `# Mobile Smoothness Benchmark (${receipt.platform})`,
    "",
    `- **Status**: \`${receipt.status}\``,
    `- **Device**: \`${receipt.device}\` (${receipt.deviceType ?? "unknown"})`,
    `- **App ID**: \`${receipt.appId}\``,
    `- **Collector**: \`${receipt.collector}\``,
    `- **Iterations**: ${receipt.iterations} (+ 1 warmup)`,
  ];

  if (receipt.warnings?.length) {
    lines.push("", "> **Warnings**");
    for (const w of receipt.warnings) lines.push(`> - ${w}`);
  }

  lines.push("");

  if (receipt.platform === "android") {
    lines.push(
      "| Scenario | Refresh | Janky % (med) | P95 ms (med) | P99 ms (med) | Frozen | Budget |",
      "|---|---:|---:|---:|---:|---:|---|",
    );
    for (const [name, sc] of Object.entries(receipt.scenarios ?? {})) {
      const a = sc.aggregated ?? {};
      const fmt = (stat, suffix = "") => (stat ? `${stat.median}${suffix}` : "—");
      const verdict = sc.evaluation?.passed ? "PASS" : "FAIL";
      lines.push(
        `| \`${name}\` | ${a.refreshRateHz ?? "—"} Hz | ${fmt(a.jankyPct, "%")} | ${fmt(a.p95Ms)} | ${fmt(a.p99Ms)} | ${fmt(a.frozenFrames)} | ${verdict} |`,
      );
    }
  } else {
    lines.push(
      "| Scenario | Hitch Ratio (ms/s, med) | Total Hitch ms | Max Hitch ms | Hitch Count | Budget |",
      "|---|---:|---:|---:|---:|---|",
    );
    for (const [name, sc] of Object.entries(receipt.scenarios ?? {})) {
      const a = sc.aggregated ?? {};
      const fmt = (stat) => (stat ? `${stat.median}` : "—");
      const verdict = sc.evaluation?.passed ? "PASS" : "FAIL";
      lines.push(
        `| \`${name}\` | ${fmt(a.hitchTimeRatioMsPerSec)} | ${fmt(a.totalHitchMs)} | ${fmt(a.maxHitchMs)} | ${fmt(a.hitchCount)} | ${verdict} |`,
      );
    }
  }

  lines.push("");
  return lines.join("\n");
}

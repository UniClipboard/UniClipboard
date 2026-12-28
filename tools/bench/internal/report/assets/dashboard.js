(function () {
  "use strict";

  var SVG_NS = "http://www.w3.org/2000/svg";
  var COLORS = ["#2563eb", "#0d9488", "#d97706", "#7c3aed", "#db2777", "#4f46e5"];

  var I18N = {
    en: {
      langBtn: "中文",
      themeDark: "Dark",
      themeLight: "Light",
      views: "Views",
      platforms: "Platforms",
      track: "Track",
      dataset: "Dataset",
      allTracks: "All Tracks",
      trackA: "Track A · Production",
      trackB: "Track B · Interactive",
      allDatasets: "All Datasets",
      basisTitle: "Measurement Basis",
      targetsSuffix: " target(s)",
      navOverview: "Overview & Alerts",
      navMemory: "Memory Lifecycle",
      navQp: "Quick Panel & Latency",
      navCompare: "Compare & Budget",
      navAttr: "OS Attribution & Scope",
      alertsActive: " Leak Alerts Active",
      allPassing: "All Leak Checks Passing",
      kpiTargets: "Selected Targets",
      kpiCrossOs: "Cross-platform matrix",
      kpiSingleOs: "Single-OS run",
      kpiAlerts: "Leak Check Alerts",
      kpiTrackFilter: "Track filter: ",
      kpiMeanReclaim: "Mean Close Reclaim",
      kpiReclaimSub: "fg-close-reclaim ratio",
      kpiNotRun: "NOT_RUN Boundaries",
      kpiNotRunSub: "Explicit coverage exclusions",
      startupTitle: "Desktop cold start with 10,000 history entries",
      startupSub: "Time from launcher start to the first stored history row in the visible main window",
      colStartupRounds: "Samples",
      colStartupStatus: "Status",
      startupStagesTitle: "Desktop startup stages (service and window times can overlap)",
      colStartupStage: "Stage",
      startupStageLabels: [
        "Launcher to tray role entry",
        "Tray native runtime initialization",
        "Tray readiness to service startup",
        "Service startup and readiness",
        "Tray entry to main window request",
        "Main window initialization",
        "Initial status and history revision reads",
        "First history page query",
        "Row projection and auxiliary metadata reads",
        "Main thread applies the history page",
        "History row becomes observable"
      ],
      footprintTitle: "Cross-Platform Lifecycle Footprint (MiB)",
      footprintSub: "Hover bars for exact primary OS metric values",
      alertsTitle: "Active Leak & Regression Alerts",
      alertsSub: "Click Inspect to jump directly to the slope chart",
      noAlerts: "No alerts for current filter.",
      inspect: "Inspect →",
      colPlatform: "Platform",
      colScenario: "Scenario",
      colTrack: "Track",
      colDetail: "Detail",
      colAction: "Action",
      reclaimTitle: "Close Reclaim Efficiency",
      reclaimSub: "Reclaimed % vs Residual above BG",
      reclaimedLeg: "Reclaimed on close",
      residualLeg: "Residual above baseline",
      closeSlopeTitle: "Close-Reclaim Multi-Round Slope",
      probeTitle: "Go Runtime & UI Cache Probe — ",
      probeSub: "Internal memory & cache bounds by process role",
      noProbe: "No probe_by_role data for ",
      colRole: "Role",
      colHeapAlloc: "Heap Alloc Max",
      colHeapInuse: "Heap Inuse",
      colHeapSys: "Heap Sys",
      colGoroutines: "Goroutines Max",
      colEntries: "Entries / ImgOwners",
      latTitle: "Cold vs Warm IPC-to-Visible Latency",
      latSub: "P50 → P95 range & Max tail",
      latLeg: "Thick bar = P50→P95 · Thin tail = Max · Top = Cold, Bottom = Warm",
      noLat: "No latency samples.",
      qpSlopeTitle: "QP Warm Post-Close Leak Slope",
      qpSlopeSub: "Dashed line indicates threshold breach",
      qpSumTitle: "Quick Panel Lifecycle Summary",
      qpSumSub: "Memory, latency & resource handle drift",
      colColdOpen: "Cold Open",
      colWarmOpen: "Warm Open",
      colColdP95: "Cold P95",
      colWarmP95: "Warm P95",
      colDrift: "FD / Handle Δ",
      colLeakCheck: "Leak Check",
      attrTitle: "OS Memory Attribution (fg-interactive)",
      attrRolePrefix: "Process role: ",
      noAttr: "No category-level attribution snapshot recorded for ",
      notRunTitle: "Measurement Boundaries (NOT_RUN)",
      noSlope: "No multi-round leak series available.",
      cmpWarn: "Cross-Platform / Cross-Track Comparison Warning",
      cmpOk: "OK — No regressions or budget violations detected",
      cmpAlert: "REGRESSION / BUDGET ALERT",
      cmpPhaseTitle: "Phase Memory & CPU Comparison",
      phBgLite: "BG Lite",
      phBgLiteDesc: "unicd only",
      phBgNorm: "BG Normal",
      phBgNormDesc: "unicd + tray + qp",
      phFgVis: "FG Visible",
      phFgVisDesc: "GUI idle",
      phFgInt: "FG Interact",
      phFgIntDesc: "Scroll/search/2K",
      phPostClose: "Post-Close",
      phPostCloseDesc: "After GUI close"
    },
    zh: {
      langBtn: "EN",
      themeDark: "暗色",
      themeLight: "亮色",
      views: "视图导航",
      platforms: "测试平台",
      track: "构建轨道",
      dataset: "数据集",
      allTracks: "全部轨道",
      trackA: "Track A · 生产版",
      trackB: "Track B · 交互探针版",
      allDatasets: "全部数据集",
      basisTitle: "跨平台口径说明",
      targetsSuffix: " 个平台",
      navOverview: "总览与告警",
      navMemory: "内存生命周期",
      navQp: "Quick Panel 与延迟",
      navCompare: "回归对比与预算",
      navAttr: "OS 归因与测试边界",
      alertsActive: " 项泄漏告警",
      allPassing: "全部泄漏检查通过",
      kpiTargets: "已选平台",
      kpiCrossOs: "跨平台对比矩阵",
      kpiSingleOs: "单平台运行",
      kpiAlerts: "泄漏检查告警",
      kpiTrackFilter: "轨道筛选：",
      kpiMeanReclaim: "平均关闭回收率",
      kpiReclaimSub: "fg-close-reclaim 回收比例",
      kpiNotRun: "NOT_RUN 边界",
      kpiNotRunSub: "明确未覆盖的测试项",
      startupTitle: "1 万条历史记录下的桌面冷启动",
      startupSub: "从启动程序开始到主窗口显示首条已存储历史记录",
      colStartupRounds: "样本数",
      colStartupStatus: "状态",
      startupStagesTitle: "桌面启动各阶段（服务和窗口耗时可能重叠）",
      colStartupStage: "阶段",
      startupStageLabels: [
        "启动器到进入托盘角色",
        "托盘原生运行时初始化",
        "托盘就绪到开始启动服务",
        "本机服务启动与就绪确认",
        "进入托盘角色到请求主窗口",
        "主窗口初始化",
        "读取服务状态与历史修订",
        "查询首批历史",
        "整理历史条目与读取辅助信息",
        "主线程应用历史结果",
        "确认历史条目可见"
      ],
      footprintTitle: "跨平台各阶段内存占用 (MiB)",
      footprintSub: "悬停柱状图查看对应 OS 主指标精确数值",
      alertsTitle: "泄漏与回归告警",
      alertsSub: "点击「查看」可直接跳转至对应多轮斜率曲线",
      noAlerts: "当前筛选条件下无告警。",
      inspect: "查看 →",
      colPlatform: "平台",
      colScenario: "场景",
      colTrack: "轨道",
      colDetail: "详情",
      colAction: "操作",
      reclaimTitle: "关闭窗口内存回收效率",
      reclaimSub: "已回收比例 vs 相对基线残余增量",
      reclaimedLeg: "关闭后已回收",
      residualLeg: "相对基线残余",
      closeSlopeTitle: "关闭后多轮泄漏斜率",
      probeTitle: "Go 运行时与 UI 缓存探针 — ",
      probeSub: "按进程角色统计的内部堆内存与缓存上限",
      noProbe: "暂无 probe_by_role 探针数据：",
      colRole: "进程角色",
      colHeapAlloc: "Heap 分配峰值",
      colHeapInuse: "Heap 在用",
      colHeapSys: "Heap 系统申请",
      colGoroutines: "协程峰值",
      colEntries: "条目 / 图片缓存",
      latTitle: "冷启动 vs 热复用 IPC→可见延迟",
      latSub: "粗条 = P50→P95 区间 · 细尾 = Max 长尾",
      latLeg: "粗条 = P50→P95 · 细尾 = Max · 上条冷启动，下条热复用",
      noLat: "暂无延迟采样数据。",
      qpSlopeTitle: "Quick Panel 热关闭多轮泄漏斜率",
      qpSlopeSub: "虚线表示超出泄漏阈值",
      qpSumTitle: "Quick Panel 生命周期汇总",
      qpSumSub: "冷/热内存、延迟与 FD/句柄漂移",
      colColdOpen: "冷启动内存",
      colWarmOpen: "热复用内存",
      colColdP95: "冷启动 P95",
      colWarmP95: "热复用 P95",
      colDrift: "FD / 句柄增量",
      colLeakCheck: "泄漏检查",
      attrTitle: "OS 原生内存分类归因 (fg-interactive)",
      attrRolePrefix: "进程角色：",
      noAttr: "暂无分类级内存归因快照：",
      notRunTitle: "测量边界 (NOT_RUN)",
      noSlope: "暂无多轮泄漏序列数据。",
      cmpWarn: "跨平台 / 跨轨道对比提示",
      cmpOk: "正常 — 未检测到性能回归或预算超标",
      cmpAlert: "回归 / 预算告警",
      cmpPhaseTitle: "阶段内存与 CPU 对比",
      phBgLite: "轻量后台",
      phBgLiteDesc: "仅 unicd",
      phBgNorm: "常规后台",
      phBgNormDesc: "unicd + tray + qp",
      phFgVis: "前台静置",
      phFgVisDesc: "GUI 空闲",
      phFgInt: "前台交互",
      phFgIntDesc: "滚动/搜索/2K图",
      phPostClose: "关闭回落",
      phPostCloseDesc: "关闭窗口后后台"
    }
  };

  var rawEl = document.getElementById("unic-bench-data");
  if (!rawEl) {
    return;
  }
  var payload;
  try {
    payload = JSON.parse(rawEl.textContent || "{}");
  } catch (err) {
    return;
  }

  var reports = Array.isArray(payload.reports) ? payload.reports : [];
  var state = {
    lang: "en",
    view: "overview",
    selected: new Set(reports.map(function (r) { return r.index; })),
    track: "all",
    dataset: "all",
    attrReportIdx: reports.length > 0 ? reports[0].index : 0
  };

  var tooltipEl = document.getElementById("bench-tooltip");

  function t(key) {
    return (I18N[state.lang] && I18N[state.lang][key]) || I18N.en[key] || key;
  }

  function el(tag, className, text) {
    var node = document.createElement(tag);
    if (className) {
      node.className = className;
    }
    if (text !== undefined && text !== null) {
      node.textContent = String(text);
    }
    return node;
  }

  function svgEl(tag, attrs, text) {
    var node = document.createElementNS(SVG_NS, tag);
    if (attrs) {
      Object.keys(attrs).forEach(function (k) {
        if (attrs[k] !== undefined && attrs[k] !== null) {
          node.setAttribute(k, String(attrs[k]));
        }
      });
    }
    if (text !== undefined && text !== null) {
      node.textContent = String(text);
    }
    return node;
  }

  function isFiniteNum(v) {
    return typeof v === "number" && Number.isFinite(v);
  }

  function formatBytes(v) {
    if (!isFiniteNum(v)) {
      return "—";
    }
    var abs = Math.abs(v);
    var sign = v < 0 ? "-" : "";
    if (abs >= 1073741824) {
      return sign + (abs / 1073741824).toFixed(2) + " GiB";
    }
    if (abs >= 1048576) {
      return sign + (abs / 1048576).toFixed(1) + " MiB";
    }
    if (abs >= 1024) {
      return sign + (abs / 1024).toFixed(1) + " KiB";
    }
    return sign + Math.round(abs) + " B";
  }

  function mibNum(v) {
    return isFiniteNum(v) ? v / 1048576 : 0;
  }

  function formatMs(v) {
    return isFiniteNum(v) ? v.toFixed(1) + " ms" : "—";
  }

  function formatPct(v) {
    return isFiniteNum(v) ? v.toFixed(2) + "%" : "—";
  }

  function reportColor(idx) {
    return COLORS[idx % COLORS.length];
  }

  function findScenario(entry, id, dataset, track) {
    var scens = (entry && entry.report && Array.isArray(entry.report.scenarios)) ? entry.report.scenarios : [];
    for (var i = 0; i < scens.length; i++) {
      var s = scens[i];
      if (s.id !== id) {
        continue;
      }
      if (dataset && dataset !== "all" && s.dataset && s.dataset !== dataset) {
        continue;
      }
      if (track && track !== "all" && s.track && s.track !== track) {
        continue;
      }
      return s;
    }
    return null;
  }

  function phaseMedian(scen, phaseName) {
    if (!scen || !Array.isArray(scen.phases)) {
      return null;
    }
    for (var i = 0; i < scen.phases.length; i++) {
      var p = scen.phases[i];
      if (p.phase === phaseName) {
        if (p.primary_memory_bytes && isFiniteNum(p.primary_memory_bytes.median)) {
          return p.primary_memory_bytes.median;
        }
        if (isFiniteNum(p.steady_median_bytes)) {
          return p.steady_median_bytes;
        }
      }
    }
    return null;
  }

  function attachTip(node, head, val, sub) {
    node.style.cursor = "pointer";
    node.addEventListener("mouseenter", function (e) {
      if (!tooltipEl) {
        return;
      }
      tooltipEl.replaceChildren();
      tooltipEl.appendChild(el("div", "t-head", head));
      if (val) {
        tooltipEl.appendChild(el("div", "t-val", val));
      }
      if (sub) {
        tooltipEl.appendChild(el("div", "", sub));
      }
      tooltipEl.hidden = false;
      moveTip(e);
    });
    node.addEventListener("mousemove", moveTip);
    node.addEventListener("mouseleave", function () {
      if (tooltipEl) {
        tooltipEl.hidden = true;
      }
    });
  }

  function moveTip(e) {
    if (!tooltipEl) {
      return;
    }
    var x = Math.min(window.innerWidth - 290, e.clientX + 12);
    var y = Math.min(window.innerHeight - 90, e.clientY + 12);
    tooltipEl.style.left = x + "px";
    tooltipEl.style.top = y + "px";
  }

  function buildTable(headers, rows) {
    var wrap = el("div", "table-wrap");
    var tbl = el("table");
    var thead = el("thead");
    var htr = el("tr");
    headers.forEach(function (h) {
      htr.appendChild(el("th", h.num ? "num" : "", h.label));
    });
    thead.appendChild(htr);
    tbl.appendChild(thead);

    var tbody = el("tbody");
    rows.forEach(function (r) {
      var tr = el("tr");
      r.forEach(function (cell, idx) {
        var td = el("td", headers[idx] && headers[idx].num ? "num" : "");
        if (cell instanceof Node) {
          td.appendChild(cell);
        } else {
          td.textContent = cell === undefined || cell === null ? "—" : String(cell);
        }
        tr.appendChild(td);
      });
      tbody.appendChild(tr);
    });
    tbl.appendChild(tbody);
    wrap.appendChild(tbl);
    return wrap;
  }

  function applyStaticLabels() {
    document.documentElement.lang = state.lang === "zh" ? "zh-CN" : "en";
    var langBtn = document.getElementById("lang-toggle");
    if (langBtn) {
      langBtn.textContent = t("langBtn");
    }
    var themeBtn = document.getElementById("theme-toggle");
    if (themeBtn) {
      themeBtn.textContent = document.documentElement.dataset.theme === "dark" ? t("themeLight") : t("themeDark");
    }
    var metaBadge = document.getElementById("report-meta-badge");
    if (metaBadge) {
      metaBadge.textContent = reports.length + t("targetsSuffix");
    }
    var mapText = {
      "lbl-views": "views",
      "lbl-platforms": "platforms",
      "lbl-track": "track",
      "lbl-dataset": "dataset"
    };
    Object.keys(mapText).forEach(function (id) {
      var node = document.getElementById(id);
      if (node) {
        node.textContent = t(mapText[id]);
      }
    });
    var navMap = {
      overview: "navOverview",
      memory: "navMemory",
      qp: "navQp",
      compare: "navCompare",
      attr: "navAttr"
    };
    document.querySelectorAll("#view-nav .nav-btn").forEach(function (b) {
      var lbl = b.querySelector(".nav-label");
      if (lbl && navMap[b.dataset.view]) {
        lbl.textContent = t(navMap[b.dataset.view]);
      }
      if (b.dataset.view === state.view) {
        document.getElementById("view-title").textContent = t(navMap[state.view]);
      }
    });
    var trackMap = { all: "allTracks", production: "trackA", interactive: "trackB" };
    document.querySelectorAll("#track-col .seg-btn").forEach(function (b) {
      if (trackMap[b.dataset.track]) {
        b.textContent = t(trackMap[b.dataset.track]);
      }
    });
    var dsFirst = document.querySelector("#dataset-col .seg-btn[data-ds='all']");
    if (dsFirst) {
      dsFirst.textContent = t("allDatasets");
    }
    var basis = document.getElementById("basis-notice-container");
    if (basis) {
      var strong = el("strong", "", t("basisTitle"));
      strong.style.display = "block";
      strong.style.color = "var(--text)";
      strong.style.marginBottom = "3px";
      basis.replaceChildren(strong, document.createTextNode(payload.basis_notice || ""));
    }
  }

  function switchView(view) {
    state.view = view;
    document.querySelectorAll("#view-nav .nav-btn").forEach(function (b) {
      b.classList.toggle("active", b.dataset.view === view);
    });
    ["overview", "memory", "qp", "compare", "attr"].forEach(function (v) {
      var pane = document.getElementById("view-" + v);
      if (pane) {
        pane.hidden = v !== view;
      }
    });
    applyStaticLabels();
    render();
  }

  function initHeaderAndSidebar() {
    var sub = document.getElementById("ws-sub");
    if (sub) {
      var commit = (reports[0] && reports[0].report && reports[0].report.environment && reports[0].report.environment.git_commit) || "";
      var ts = payload.generated_at_utc ? payload.generated_at_utc.slice(0, 16).replace("T", " ") + " UTC" : "Offline";
      sub.textContent = ts + (commit ? " · Commit " + commit : "");
    }

    var langBtn = document.getElementById("lang-toggle");
    if (langBtn) {
      langBtn.addEventListener("click", function () {
        state.lang = state.lang === "en" ? "zh" : "en";
        applyStaticLabels();
        render();
      });
    }

    var themeBtn = document.getElementById("theme-toggle");
    if (themeBtn) {
      themeBtn.addEventListener("click", function () {
        var next = document.documentElement.dataset.theme === "dark" ? "light" : "dark";
        document.documentElement.dataset.theme = next;
        applyStaticLabels();
      });
    }

    document.querySelectorAll("#view-nav .nav-btn").forEach(function (btn) {
      btn.addEventListener("click", function () {
        switchView(btn.dataset.view);
      });
    });

    document.querySelectorAll("#track-col .seg-btn").forEach(function (btn) {
      btn.addEventListener("click", function () {
        document.querySelectorAll("#track-col .seg-btn").forEach(function (b) {
          b.classList.remove("active");
        });
        btn.classList.add("active");
        state.track = btn.dataset.track;
        render();
      });
    });

    var dsSet = new Set(["all"]);
    reports.forEach(function (r) {
      (r.report.scenarios || []).forEach(function (s) {
        if (s.dataset) {
          dsSet.add(s.dataset);
        }
      });
    });
    var dsCol = document.getElementById("dataset-col");
    if (dsCol) {
      dsCol.replaceChildren();
      Array.from(dsSet).forEach(function (ds) {
        var b = el("button", "seg-btn" + (state.dataset === ds ? " active" : ""), ds === "all" ? t("allDatasets") : ds);
        b.type = "button";
        b.dataset.ds = ds;
        b.addEventListener("click", function () {
          state.dataset = ds;
          dsCol.querySelectorAll(".seg-btn").forEach(function (x) {
            x.classList.remove("active");
          });
          b.classList.add("active");
          render();
        });
        dsCol.appendChild(b);
      });
    }

    var cmpLink = document.getElementById("nav-compare-link");
    if (cmpLink) {
      cmpLink.hidden = !(payload.comparison && payload.comparison.result);
    }

    renderPlatformChecks();
    applyStaticLabels();
  }

  function renderPlatformChecks() {
    var host = document.getElementById("platform-checks");
    if (!host) {
      return;
    }
    host.replaceChildren();
    reports.forEach(function (r) {
      var lbl = el("label", "check-row");
      var left = el("span", "check-left");
      var cb = document.createElement("input");
      cb.type = "checkbox";
      cb.checked = state.selected.has(r.index);
      cb.addEventListener("change", function () {
        if (state.selected.has(r.index) && state.selected.size > 1) {
          state.selected.delete(r.index);
        } else {
          state.selected.add(r.index);
        }
        renderPlatformChecks();
        render();
      });
      var dot = el("span", "dot");
      dot.style.background = reportColor(r.index);
      left.appendChild(cb);
      left.appendChild(dot);
      left.appendChild(document.createTextNode(r.label));
      lbl.appendChild(left);
      var osTag = el("span", "mono", r.platform === "darwin" ? "mac" : r.platform === "windows" ? "win" : r.platform);
      osTag.style.fontSize = "11px";
      osTag.style.color = "var(--text-3)";
      lbl.appendChild(osTag);
      host.appendChild(lbl);
    });
  }

  function buildGroupedChart(reps, ds) {
    var phases = [
      { name: t("phBgLite"), desc: t("phBgLiteDesc"), get: function (r) { return mibNum(phaseMedian(findScenario(r, "bg-idle-lightweight", ds, "all"), "steady")); } },
      { name: t("phBgNorm"), desc: t("phBgNormDesc"), get: function (r) { return mibNum(phaseMedian(findScenario(r, "bg-idle-normal", ds, "all"), "steady")); } },
      { name: t("phFgVis"), desc: t("phFgVisDesc"), get: function (r) { return mibNum(phaseMedian(findScenario(r, "fg-visible-idle", ds, "all"), "fg-visible-idle")); } },
      { name: t("phFgInt"), desc: t("phFgIntDesc"), get: function (r) { return mibNum(phaseMedian(findScenario(r, "fg-interactive", ds, "all"), "fg-interactive-active")); } },
      { name: t("phPostClose"), desc: t("phPostCloseDesc"), get: function (r) { return mibNum(phaseMedian(findScenario(r, "fg-close-reclaim", ds, "all"), "post-close-bg")); } }
    ];

    var allVals = [];
    phases.forEach(function (ph) {
      reps.forEach(function (r) {
        allVals.push(ph.get(r));
      });
    });
    var maxV = Math.max.apply(null, allVals.concat([20])) * 1.12;
    var w = 680, h = 230, padL = 46, padB = 34, padT = 14, padR = 14;
    var groupW = (w - padL - padR) / phases.length;
    var barW = Math.min(24, Math.max(8, (groupW - 18) / Math.max(reps.length, 1)));

    var svg = svgEl("svg", { viewBox: "0 0 " + w + " " + h });
    svg.style.width = "100%";
    svg.style.height = "230px";
    svg.style.display = "block";

    [0, 0.25, 0.5, 0.75, 1].forEach(function (f) {
      var y = padT + (1 - f) * (h - padT - padB);
      svg.appendChild(svgEl("line", { x1: padL, y1: y, x2: w - padR, y2: y, stroke: "var(--border)", "stroke-dasharray": "3 3" }));
      svg.appendChild(svgEl("text", { x: padL - 8, y: y + 4, "text-anchor": "end", fill: "var(--text-3)", "font-size": "10.5", "font-family": "var(--mono)" }, String(Math.round(maxV * f))));
    });

    phases.forEach(function (ph, gi) {
      var gx = padL + gi * groupW + (groupW - reps.length * (barW + 3)) / 2;
      svg.appendChild(svgEl("text", { x: padL + gi * groupW + groupW / 2, y: h - 10, "text-anchor": "middle", fill: "var(--text-2)", "font-size": "11.5", "font-weight": "500" }, ph.name));
      reps.forEach(function (r, ri) {
        var v = ph.get(r);
        var bh = (v / maxV) * (h - padT - padB);
        var bx = gx + ri * (barW + 3);
        var by = h - padB - bh;
        var rect = svgEl("rect", { x: bx, y: by, width: barW, height: bh, rx: 4, fill: reportColor(r.index) });
        attachTip(rect, r.label + " · " + ph.name, v.toFixed(1) + " MiB (" + r.primary_metric_name + ")", ph.desc);
        svg.appendChild(rect);
      });
    });

    var wrap = el("div");
    wrap.appendChild(svg);
    var leg = el("div", "legend");
    reps.forEach(function (r) {
      var item = el("span", "legend-item");
      var sw = el("span", "legend-swatch");
      sw.style.background = reportColor(r.index);
      item.appendChild(sw);
      item.appendChild(document.createTextNode(r.label));
      leg.appendChild(item);
    });
    wrap.appendChild(leg);
    return wrap;
  }

  function buildSlopeChart(reps, scenarioId, trName, titlePrefix, ds) {
    var series = reps.map(function (r) {
      var s = findScenario(r, scenarioId, ds, trName);
      var vals = (s && s.leak_check && Array.isArray(s.leak_check.values_bytes)) ? s.leak_check.values_bytes.map(mibNum) : [];
      return { r: r, vals: vals, slope: s && s.leak_check ? s.leak_check.slope_bytes_per_round : null, passed: s && s.leak_check ? s.leak_check.passed : null };
    }).filter(function (x) { return x.vals.length > 1; });

    if (series.length === 0) {
      return el("div", "card-sub", t("noSlope"));
    }

    var flat = [];
    series.forEach(function (s) { flat = flat.concat(s.vals); });
    var minV = Math.min.apply(null, flat) * 0.94;
    var maxV = Math.max.apply(null, flat) * 1.04;
    var w = 520, h = 210, padL = 46, padB = 30, padT = 16, padR = 16;

    var svg = svgEl("svg", { viewBox: "0 0 " + w + " " + h });
    svg.style.width = "100%";
    svg.style.height = "210px";
    svg.style.display = "block";

    [0, 0.5, 1].forEach(function (f) {
      var y = padT + (1 - f) * (h - padT - padB);
      var val = minV + f * (maxV - minV);
      svg.appendChild(svgEl("line", { x1: padL, y1: y, x2: w - padR, y2: y, stroke: "var(--border)", "stroke-dasharray": "3 3" }));
      svg.appendChild(svgEl("text", { x: padL - 8, y: y + 4, "text-anchor": "end", fill: "var(--text-3)", "font-size": "10.5", "font-family": "var(--mono)" }, val.toFixed(0)));
    });

    var maxRounds = Math.max.apply(null, series.map(function (s) { return s.vals.length; }));
    for (var i = 0; i < maxRounds; i++) {
      var rx = padL + (i / Math.max(maxRounds - 1, 1)) * (w - padL - padR);
      svg.appendChild(svgEl("text", { x: rx, y: h - 8, "text-anchor": "middle", fill: "var(--text-3)", "font-size": "10.5", "font-family": "var(--mono)" }, "R" + (i + 1)));
    }

    series.forEach(function (s) {
      var col = reportColor(s.r.index);
      var pts = s.vals.map(function (v, idx) {
        var x = padL + (idx / (s.vals.length - 1)) * (w - padL - padR);
        var y = h - padB - ((v - minV) / Math.max(maxV - minV, 0.5)) * (h - padT - padB);
        return x.toFixed(1) + "," + y.toFixed(1);
      }).join(" ");
      var plAttrs = { fill: "none", stroke: col, "stroke-width": "2.4", points: pts };
      if (s.passed === false) {
        plAttrs["stroke-dasharray"] = "5 3";
      }
      svg.appendChild(svgEl("polyline", plAttrs));
      s.vals.forEach(function (v, idx) {
        var x = padL + (idx / (s.vals.length - 1)) * (w - padL - padR);
        var y = h - padB - ((v - minV) / Math.max(maxV - minV, 0.5)) * (h - padT - padB);
        var c = svgEl("circle", { cx: x.toFixed(1), cy: y.toFixed(1), r: "4.2", fill: col, stroke: "var(--surface)", "stroke-width": "1.5" });
        var sl = isFiniteNum(s.slope) ? (s.slope / 1048576).toFixed(2) + " MiB/rd" : "—";
        attachTip(c, s.r.label + " · " + titlePrefix + " R" + (idx + 1), v.toFixed(2) + " MiB", sl + " (" + (s.passed ? "PASS" : "LEAK") + ")");
        svg.appendChild(c);
      });
    });

    var wrap = el("div");
    wrap.appendChild(svg);
    var leg = el("div", "legend");
    series.forEach(function (s) {
      var item = el("span", "legend-item");
      var sw = el("span", "legend-swatch");
      sw.style.background = reportColor(s.r.index);
      item.appendChild(sw);
      item.appendChild(document.createTextNode(s.r.label + " "));
      var sl = isFiniteNum(s.slope) ? (s.slope / 1048576).toFixed(2) + " MiB/rd" : "";
      item.appendChild(el("span", "pill " + (s.passed ? "pill-ok" : "pill-danger"), (s.passed ? "PASS " : "LEAK ") + sl));
      leg.appendChild(item);
    });
    wrap.appendChild(leg);
    return wrap;
  }

  function buildLatencyRangeChart(reps, trName, ds) {
    var items = reps.map(function (r) {
      var qp = findScenario(r, "qp-lifecycle", ds, trName);
      var lats = (qp && qp.latencies) || {};
      return { r: r, cold: lats.cold_ipc_to_visible_ms || lats.ipc_to_ready_cold_ms, warm: lats.ipc_to_visible_ms || lats.ipc_to_ready_warm_ms };
    }).filter(function (x) { return x.cold || x.warm; });

    if (items.length === 0) {
      return el("div", "card-sub", t("noLat"));
    }

    var maxMs = Math.max.apply(null, items.map(function (x) {
      return Math.max(x.cold ? x.cold.max_ms : 0, x.warm ? x.warm.max_ms : 0);
    }).concat([50])) * 1.1;

    var w = 520, rowH = 54, padL = 115, padR = 24, padT = 14, padB = 26;
    var h = padT + items.length * rowH + padB;
    var svg = svgEl("svg", { viewBox: "0 0 " + w + " " + h });
    svg.style.width = "100%";
    svg.style.height = h + "px";
    svg.style.display = "block";

    [0, 0.25, 0.5, 0.75, 1].forEach(function (f) {
      var x = padL + f * (w - padL - padR);
      svg.appendChild(svgEl("line", { x1: x, y1: padT, x2: x, y2: h - padB, stroke: "var(--border)", "stroke-dasharray": "3 3" }));
      svg.appendChild(svgEl("text", { x: x, y: h - 8, "text-anchor": "middle", fill: "var(--text-3)", "font-size": "10.5", "font-family": "var(--mono)" }, Math.round(maxMs * f) + " ms"));
    });

    items.forEach(function (it, idx) {
      var y0 = padT + idx * rowH + 14;
      var col = reportColor(it.r.index);
      svg.appendChild(svgEl("text", { x: padL - 10, y: y0 + 12, "text-anchor": "end", fill: "var(--text)", "font-size": "12", "font-weight": "600" }, it.r.label));
      [["Cold", it.cold, y0, 0.45], ["Warm", it.warm, y0 + 18, 1]].forEach(function (pair) {
        var lbl = pair[0], m = pair[1], y = pair[2], op = pair[3];
        if (!m) {
          return;
        }
        var x50 = padL + (m.p50_ms / maxMs) * (w - padL - padR);
        var x95 = padL + (m.p95_ms / maxMs) * (w - padL - padR);
        var xMax = padL + (m.max_ms / maxMs) * (w - padL - padR);
        svg.appendChild(svgEl("line", { x1: padL, y1: y, x2: xMax, y2: y, stroke: col, "stroke-opacity": op * 0.35, "stroke-width": "4", "stroke-linecap": "round" }));
        var bar = svgEl("line", { x1: x50, y1: y, x2: x95, y2: y, stroke: col, "stroke-opacity": op, "stroke-width": "6", "stroke-linecap": "round" });
        attachTip(bar, it.r.label + " · " + lbl + " IPC→Visible", "P50: " + formatMs(m.p50_ms) + " · P95: " + formatMs(m.p95_ms), "Max: " + formatMs(m.max_ms) + " (n=" + m.count + ")");
        svg.appendChild(bar);
        var dot = svgEl("circle", { cx: x95, cy: y, r: "4", fill: col, "fill-opacity": op });
        attachTip(dot, it.r.label + " · " + lbl + " P95", formatMs(m.p95_ms), "P50 " + formatMs(m.p50_ms) + " · Max " + formatMs(m.max_ms));
        svg.appendChild(dot);
      });
    });

    var wrap = el("div");
    wrap.appendChild(svg);
    var leg = el("div", "legend");
    leg.appendChild(el("span", "legend-item", t("latLeg")));
    wrap.appendChild(leg);
    return wrap;
  }

  function renderOverview(reps, alerts, ds) {
    var root = document.getElementById("view-overview");
    root.replaceChildren();

    var reclaims = reps.map(function (r) {
      var s = findScenario(r, "fg-close-reclaim", ds, "all");
      return s && s.derived_metrics ? s.derived_metrics.reclaim_ratio_pct : null;
    }).filter(isFiniteNum);
    var meanReclaim = reclaims.length ? (reclaims.reduce(function (a, b) { return a + b; }, 0) / reclaims.length).toFixed(1) + "%" : "—";

    var kpis = el("div", "kpi-row");
    [
      { k: t("kpiTargets"), v: reps.length + " / " + reports.length, s: payload.cross_platform ? t("kpiCrossOs") : t("kpiSingleOs") },
      { k: t("kpiAlerts"), v: String(alerts.length), s: t("kpiTrackFilter") + state.track, color: alerts.length ? "var(--danger)" : "var(--ok)" },
      { k: t("kpiMeanReclaim"), v: meanReclaim, s: t("kpiReclaimSub") },
      { k: t("kpiNotRun"), v: String((payload.not_run_boundaries || []).length), s: t("kpiNotRunSub") }
    ].forEach(function (item) {
      var card = el("div", "kpi");
      card.appendChild(el("div", "k", item.k));
      var v = el("div", "v", item.v);
      if (item.color) {
        v.style.color = item.color;
      }
      card.appendChild(v);
      card.appendChild(el("div", "s", item.s));
      kpis.appendChild(card);
    });
    root.appendChild(kpis);

    var startups = reps.map(function (r) {
      var s = findScenario(r, "fg-startup", ds, state.track);
      return s ? { report: r, scenario: s } : null;
    }).filter(Boolean);
    if (startups.length > 0) {
      var startupCard = el("div", "card");
      var startupHead = el("div", "card-head");
      startupHead.appendChild(el("h2", "card-title", t("startupTitle")));
      startupHead.appendChild(el("span", "card-sub", t("startupSub")));
      startupCard.appendChild(startupHead);
      startupCard.appendChild(buildTable(
        [{ label: t("colPlatform") }, { label: t("colStartupStatus") }, { label: t("colStartupRounds"), num: true }, { label: "P50", num: true }, { label: "P95", num: true }, { label: "Max", num: true }],
        startups.map(function (entry) {
          var scenario = entry.scenario;
          var latency = (scenario.latencies || {}).launch_to_home_ready_ms;
          return [
            el("strong", "", entry.report.label),
            scenario.error ? scenario.status + " · " + scenario.error : scenario.status,
            latency ? String(latency.count) : "0",
            formatMs(latency ? latency.p50_ms : null),
            formatMs(latency ? latency.p95_ms : null),
            formatMs(latency ? latency.max_ms : null)
          ];
        })
      ));
      root.appendChild(startupCard);

      var stageKeys = [
        "launch_to_tray_entry_ms", "tray_entry_to_native_ready_ms", "tray_ready_to_service_start_ms",
        "service_start_to_ready_ms", "tray_entry_to_gui_request_ms",
        "gui_request_to_history_start_ms", "history_start_to_query_ms", "history_query_ms",
        "history_query_to_metadata_ready_ms", "metadata_ready_to_history_applied_ms", "history_applied_to_visible_ms"
      ];
      var rows = [];
      startups.forEach(function (entry) {
        stageKeys.forEach(function (key, index) {
          var latency = (entry.scenario.latencies || {})[key];
          if (latency) {
            rows.push([
              entry.report.label, t("startupStageLabels")[index], String(latency.count),
              formatMs(latency.p50_ms), formatMs(latency.p95_ms), formatMs(latency.max_ms)
            ]);
          }
        });
      });
      if (rows.length > 0) {
        var stagesCard = el("div", "card");
        var stagesHead = el("div", "card-head");
        stagesHead.appendChild(el("h2", "card-title", t("startupStagesTitle")));
        stagesCard.appendChild(stagesHead);
        stagesCard.appendChild(buildTable(
          [{ label: t("colPlatform") }, { label: t("colStartupStage") }, { label: t("colStartupRounds"), num: true }, { label: "P50", num: true }, { label: "P95", num: true }, { label: "Max", num: true }],
          rows
        ));
        root.appendChild(stagesCard);
      }
    }

    var chartCard = el("div", "card");
    var head = el("div", "card-head");
    head.appendChild(el("h2", "card-title", t("footprintTitle")));
    head.appendChild(el("span", "card-sub", t("footprintSub")));
    chartCard.appendChild(head);
    chartCard.appendChild(buildGroupedChart(reps, ds));
    root.appendChild(chartCard);

    var alertCard = el("div", "card");
    var aHead = el("div", "card-head");
    aHead.appendChild(el("h2", "card-title", t("alertsTitle")));
    aHead.appendChild(el("span", "card-sub", t("alertsSub")));
    alertCard.appendChild(aHead);
    if (alerts.length > 0) {
      alertCard.appendChild(buildTable(
        [{ label: t("colPlatform") }, { label: t("colScenario") }, { label: t("colTrack") }, { label: t("colDetail") }, { label: t("colAction"), num: true }],
        alerts.map(function (a) {
          var btn = el("button", "btn-link", t("inspect"));
          btn.type = "button";
          btn.addEventListener("click", function () {
            switchView(a.scenario === "qp-lifecycle" ? "qp" : "memory");
          });
          return [
            el("strong", "", a.report_label),
            el("span", "mono", a.scenario),
            el("span", "pill pill-neutral", a.track || "production"),
            a.detail,
            btn
          ];
        })
      ));
    } else {
      alertCard.appendChild(el("div", "card-sub", t("noAlerts")));
    }
    root.appendChild(alertCard);
  }

  function renderMemory(reps, ds) {
    var root = document.getElementById("view-memory");
    root.replaceChildren();

    var grid = el("div", "grid-2");

    var recCard = el("div", "card");
    var rHead = el("div", "card-head");
    rHead.appendChild(el("h2", "card-title", t("reclaimTitle")));
    rHead.appendChild(el("span", "card-sub", t("reclaimSub")));
    recCard.appendChild(rHead);

    reps.forEach(function (r) {
      var dm = (findScenario(r, "fg-close-reclaim", ds, "all") || {}).derived_metrics || {};
      var pct = isFiniteNum(dm.reclaim_ratio_pct) ? Math.max(0, Math.min(100, dm.reclaim_ratio_pct)) : 0;
      var row = el("div", "reclaim-row");
      row.appendChild(el("strong", "", r.label));
      var track = el("div", "reclaim-track");
      var fill = el("div", "reclaim-fill");
      fill.style.width = pct.toFixed(1) + "%";
      var res = el("div", "reclaim-res");
      res.style.width = (100 - pct).toFixed(1) + "%";
      track.appendChild(fill);
      track.appendChild(res);
      attachTip(track, r.label + " Close Reclaim", pct.toFixed(1) + "%", formatBytes(dm.reclaimed_bytes) + " · +" + formatBytes(dm.residual_above_baseline_bytes));
      row.appendChild(track);
      row.appendChild(el("span", "num", pct.toFixed(1) + "% (+" + formatBytes(dm.residual_above_baseline_bytes) + ")"));
      recCard.appendChild(row);
    });
    var leg = el("div", "legend");
    var l1 = el("span", "legend-item");
    var s1 = el("span", "legend-swatch"); s1.style.background = "var(--ok)";
    l1.appendChild(s1); l1.appendChild(document.createTextNode(t("reclaimedLeg")));
    var l2 = el("span", "legend-item");
    var s2 = el("span", "legend-swatch"); s2.style.background = "var(--warn)";
    l2.appendChild(s2); l2.appendChild(document.createTextNode(t("residualLeg")));
    leg.appendChild(l1); leg.appendChild(l2);
    recCard.appendChild(leg);
    grid.appendChild(recCard);

    var slopeCard = el("div", "card");
    var sHead = el("div", "card-head");
    sHead.appendChild(el("h2", "card-title", t("closeSlopeTitle")));
    sHead.appendChild(el("span", "card-sub", "post_close_bg_primary_memory"));
    slopeCard.appendChild(sHead);
    slopeCard.appendChild(buildSlopeChart(reps, "fg-close-reclaim", "production", "Post-Close BG", ds));
    grid.appendChild(slopeCard);
    root.appendChild(grid);

    var focus = reps[0];
    var probeCard = el("div", "card");
    var pHead = el("div", "card-head");
    pHead.appendChild(el("h2", "card-title", t("probeTitle") + focus.label + " (fg-interactive)"));
    pHead.appendChild(el("span", "card-sub", t("probeSub")));
    probeCard.appendChild(pHead);
    var fgScen = findScenario(focus, "fg-interactive", ds, "all");
    var probes = fgScen && fgScen.probe_by_role ? Object.values(fgScen.probe_by_role) : [];
    if (probes.length > 0) {
      probeCard.appendChild(buildTable(
        [{ label: t("colRole") }, { label: t("colHeapAlloc"), num: true }, { label: t("colHeapInuse"), num: true }, { label: t("colHeapSys"), num: true }, { label: t("colGoroutines"), num: true }, { label: t("colEntries"), num: true }],
        probes.map(function (p) {
          return [
            el("strong", "mono", p.role),
            formatBytes(p.heap_alloc_max_bytes),
            formatBytes(p.heap_inuse_last_bytes),
            formatBytes(p.heap_sys_last_bytes),
            String(p.goroutines_max || 0),
            (p.entries_max || 0) + " / " + (p.image_owners_max || 0)
          ];
        })
      ));
    } else {
      probeCard.appendChild(el("div", "card-sub", t("noProbe") + focus.label + "."));
    }
    root.appendChild(probeCard);
  }

  function renderQP(reps, ds) {
    var root = document.getElementById("view-qp");
    root.replaceChildren();
    var trName = state.track === "interactive" ? "interactive" : "production";

    var grid = el("div", "grid-2");
    var latCard = el("div", "card");
    var lHead = el("div", "card-head");
    lHead.appendChild(el("h2", "card-title", t("latTitle") + " (" + trName + ")"));
    lHead.appendChild(el("span", "card-sub", t("latSub")));
    latCard.appendChild(lHead);
    latCard.appendChild(buildLatencyRangeChart(reps, trName, ds));
    grid.appendChild(latCard);

    var slopeCard = el("div", "card");
    var sHead = el("div", "card-head");
    sHead.appendChild(el("h2", "card-title", t("qpSlopeTitle") + " (" + trName + ")"));
    sHead.appendChild(el("span", "card-sub", t("qpSlopeSub")));
    slopeCard.appendChild(sHead);
    slopeCard.appendChild(buildSlopeChart(reps, "qp-lifecycle", trName, "QP Warm", ds));
    grid.appendChild(slopeCard);
    root.appendChild(grid);

    var sumCard = el("div", "card");
    var sumHead = el("div", "card-head");
    sumHead.appendChild(el("h2", "card-title", t("qpSumTitle") + " (" + trName + ")"));
    sumHead.appendChild(el("span", "card-sub", t("qpSumSub")));
    sumCard.appendChild(sumHead);
    sumCard.appendChild(buildTable(
      [{ label: t("colPlatform") }, { label: t("colColdOpen"), num: true }, { label: t("colWarmOpen"), num: true }, { label: t("colColdP95"), num: true }, { label: t("colWarmP95"), num: true }, { label: t("colDrift"), num: true }, { label: t("colLeakCheck"), num: true }],
      reps.map(function (r) {
        var qp = findScenario(r, "qp-lifecycle", ds, trName);
        var dm = (qp && qp.derived_metrics) || {};
        var lats = (qp && qp.latencies) || {};
        var coldLat = lats.cold_ipc_to_visible_ms || lats.ipc_to_ready_cold_ms;
        var warmLat = lats.ipc_to_visible_ms || lats.ipc_to_ready_warm_ms;
        var passed = qp && qp.leak_check ? qp.leak_check.passed : true;
        var drift = r.platform === "darwin" ? (dm.warm_post_close_fds_delta || 0) + " FDs" : (dm.warm_post_close_handles_delta || 0) + " Hnd";
        return [
          el("strong", "", r.label),
          formatBytes(phaseMedian(qp, "qp-cold-open")),
          formatBytes(phaseMedian(qp, "qp-warm-open")),
          formatMs(coldLat ? coldLat.p95_ms : null),
          formatMs(warmLat ? warmLat.p95_ms : null),
          drift,
          el("span", "pill " + (passed ? "pill-ok" : "pill-danger"), passed ? "PASS" : "LEAK")
        ];
      })
    ));
    root.appendChild(sumCard);
  }

  function renderCompare() {
    var root = document.getElementById("view-compare");
    root.replaceChildren();
    var cmpWrap = payload.comparison;
    if (!cmpWrap || !cmpWrap.result) {
      return;
    }
    var res = cmpWrap.result;
    if (cmpWrap.cross_platform_warning) {
      var wb = el("div", "banner banner-warn");
      wb.appendChild(el("div", "banner-title", t("cmpWarn")));
      wb.appendChild(el("div", "", cmpWrap.cross_platform_warning));
      root.appendChild(wb);
    }

    var findings = Array.isArray(res.findings) ? res.findings : [];
    var sb = el("div", findings.length > 0 ? "banner banner-danger" : "banner banner-info");
    sb.appendChild(el("div", "banner-title", (findings.length > 0 ? t("cmpAlert") + " (" + findings.length + ")" : t("cmpOk")) + " · " + res.baseline_run_id + " -> " + res.candidate_run_id));
    root.appendChild(sb);

    var phaseDiffs = Array.isArray(res.phase_diffs) ? res.phase_diffs : [];
    var isIncompatible = Boolean(res.incompatible || cmpWrap.cross_platform_warning);
    if (phaseDiffs.length > 0) {
      var pCard = el("div", "card");
      pCard.appendChild(el("div", "card-head", "")).appendChild(el("h2", "card-title", t("cmpPhaseTitle")));
      pCard.appendChild(buildTable(
        [{ label: t("colScenario") }, { label: t("colTrack") }, { label: "Phase" }, { label: "Base Mem", num: true }, { label: "Cand Mem", num: true }, { label: "Mem Δ %", num: true }, { label: "Base CPU", num: true }, { label: "Cand CPU", num: true }],
        phaseDiffs.map(function (pd) {
          var hideBase = Boolean(pd.base_missing);
          var hideCand = Boolean(pd.cand_missing);
          var hideDelta = hideBase || hideCand || Boolean(pd.incompatible) || isIncompatible;
          return [
            pd.scenario,
            pd.track || "—",
            pd.phase,
            hideBase ? "—" : formatBytes(pd.base_mem_median),
            hideCand ? "—" : formatBytes(pd.cand_mem_median),
            hideDelta ? "—" : ((pd.mem_delta_pct >= 0 ? "+" : "") + (pd.mem_delta_pct || 0).toFixed(1) + "%"),
            hideBase ? "—" : formatPct(pd.base_cpu_percent),
            hideCand ? "—" : formatPct(pd.cand_cpu_percent)
          ];
        })
      ));
      root.appendChild(pCard);
    }
  }

  function renderAttr(reps, ds) {
    var root = document.getElementById("view-attr");
    root.replaceChildren();

    var targetRep = reps.find(function (r) { return r.index === state.attrReportIdx; }) || reps[0];
    var attrCard = el("div", "card");
    var head = el("div", "card-head");
    head.appendChild(el("h2", "card-title", t("attrTitle")));
    var sel = el("select", "select-sm");
    reps.forEach(function (r) {
      var opt = el("option", "", r.label + " (" + r.primary_metric_name + ")");
      opt.value = String(r.index);
      if (r.index === targetRep.index) {
        opt.selected = true;
      }
      sel.appendChild(opt);
    });
    sel.addEventListener("change", function (e) {
      state.attrReportIdx = Number(e.target.value);
      render();
    });
    head.appendChild(sel);
    attrCard.appendChild(head);

    var fgScen = findScenario(targetRep, "fg-interactive", ds, "all") || findScenario(targetRep, "bg-idle-normal", ds, "all");
    var snap = fgScen && Array.isArray(fgScen.attribution) && fgScen.attribution[0];
    var procs = snap && snap.processes ? Object.values(snap.processes) : [];
    var procWithCats = procs.find(function (p) { return p.categories && Object.keys(p.categories).length > 0; }) || procs[0];
    var cats = procWithCats && procWithCats.categories ? Object.entries(procWithCats.categories) : [];
    cats.sort(function (a, b) {
      var va = (a[1].dirty_bytes || 0) + (a[1].swapped_bytes || 0) + (a[1].committed_bytes || 0);
      var vb = (b[1].dirty_bytes || 0) + (b[1].swapped_bytes || 0) + (b[1].committed_bytes || 0);
      return vb - va;
    });
    cats = cats.slice(0, 8);

    if (cats.length > 0) {
      var maxCat = Math.max.apply(null, cats.map(function (kv) {
        return (kv[1].dirty_bytes || 0) + (kv[1].swapped_bytes || 0) + (kv[1].committed_bytes || 0);
      }).concat([1]));
      attrCard.appendChild(el("div", "card-sub", t("attrRolePrefix") + (procWithCats.role || "process") + " (PID " + procWithCats.pid + ")"));
      cats.forEach(function (kv) {
        var name = kv[0], c = kv[1];
        var dirty = c.dirty_bytes || 0, swapped = c.swapped_bytes || 0, committed = c.committed_bytes || 0;
        var total = dirty + swapped + committed;
        var row = el("div", "reclaim-row");
        row.style.gridTemplateColumns = "180px 1fr 90px";
        row.style.marginTop = "8px";
        var nameEl = el("span", "mono", name);
        nameEl.style.overflow = "hidden";
        nameEl.style.textOverflow = "ellipsis";
        nameEl.style.whiteSpace = "nowrap";
        nameEl.title = name;
        row.appendChild(nameEl);

        var bar = el("div", "reclaim-track");
        [["var(--primary)", dirty], ["var(--warn)", swapped], ["#0d9488", committed]].forEach(function (seg) {
          if (seg[1] > 0) {
            var d = el("div");
            d.style.width = ((seg[1] / maxCat) * 100).toFixed(1) + "%";
            d.style.background = seg[0];
            bar.appendChild(d);
          }
        });
        attachTip(bar, name, formatBytes(total), "Dirty: " + formatBytes(dirty) + " · Swapped: " + formatBytes(swapped));
        row.appendChild(bar);
        row.appendChild(el("span", "num", formatBytes(total)));
        attrCard.appendChild(row);
      });
    } else {
      attrCard.appendChild(el("div", "card-sub", t("noAttr") + targetRep.label + "."));
    }
    root.appendChild(attrCard);

    var bCard = el("div", "card");
    bCard.appendChild(el("div", "card-head", "")).appendChild(el("h2", "card-title", t("notRunTitle")));
    var ul = el("ul");
    ul.style.margin = "0";
    ul.style.paddingLeft = "18px";
    ul.style.color = "var(--text-2)";
    (payload.not_run_boundaries || []).forEach(function (b) {
      var li = el("li", "", b);
      li.style.marginBottom = "6px";
      ul.appendChild(li);
    });
    bCard.appendChild(ul);
    root.appendChild(bCard);
  }

  function render() {
    var reps = reports.filter(function (r) { return state.selected.has(r.index); });
    if (reps.length === 0) {
      return;
    }
    var ds = state.dataset === "all" ? "standard" : state.dataset;
    var alerts = (payload.anomalies || []).filter(function (a) {
      return state.selected.has(a.report_index) && (state.track === "all" || a.track === state.track);
    });

    var cntEl = document.getElementById("nav-alert-cnt");
    if (cntEl) {
      cntEl.textContent = String(alerts.length);
    }
    var hBadge = document.getElementById("header-badge");
    if (hBadge) {
      hBadge.replaceChildren(el("span", "pill " + (alerts.length ? "pill-danger" : "pill-ok"), alerts.length ? alerts.length + t("alertsActive") : t("allPassing")));
    }

    if (state.view === "overview") {
      renderOverview(reps, alerts, ds);
    } else if (state.view === "memory") {
      renderMemory(reps, ds);
    } else if (state.view === "qp") {
      renderQP(reps, ds);
    } else if (state.view === "compare") {
      renderCompare();
    } else if (state.view === "attr") {
      renderAttr(reps, ds);
    }
  }

  initHeaderAndSidebar();
  render();
})();

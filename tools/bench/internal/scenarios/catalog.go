package scenarios

import (
	"runtime"
	"strings"

	"github.com/uniclipboard/unic/tools/bench/internal/mobilebench"
	"github.com/uniclipboard/unic/tools/bench/internal/report"
)

// Workload describes a selectable scenario and its effective plan.
type Workload struct {
	MedianLimits map[string]float64 `json:"median_limits_ms,omitempty"`

	Limit       uint64   `json:"limit_bytes,omitempty"`
	Arch        string   `json:"arch,omitempty"`
	Warmups     int      `json:"warmup_rounds"`
	Window      string   `json:"window"`
	Tags        []string `json:"build_tags,omitempty"`
	ID          string   `json:"id"`
	Purpose     string   `json:"purpose"`
	Legacy      string   `json:"suite,omitempty"`
	Track       string   `json:"track"`
	Dataset     string   `json:"dataset"`
	Metrics     string   `json:"metrics"`
	Default     bool     `json:"default"`
	Platforms   []string `json:"platforms"`
	Requires    []string `json:"requires"`
	Missing     []string `json:"missing"`
	Effects     []string `json:"side_effects"`
	Comparisons []string `json:"comparisons"`
	Estimate    *int     `json:"estimated_seconds"`
	Repetitions int      `json:"repetitions"`
}

func (w Workload) Fixed() bool {
	return w.Limit != 0 || len(w.MedianLimits) != 0
}

func Catalog() []Workload {
	var all []Workload
	add := func(id, purpose, legacy, track, data, metrics string, standard bool) {
		w := Workload{
			ID: id, Purpose: purpose, Legacy: legacy, Track: track, Dataset: data, Metrics: metrics, Default: standard,
			Platforms: []string{"darwin", "linux", "windows"}, Requires: []string{"go", "git"},
			Effects: []string{"private profiles", "local artifacts"}, Comparisons: []string{"reports", "revisions"}, Missing: []string{},
		}
		switch {
		case mobilebench.Android(id):
			w.Platforms = []string{"darwin"}
			w.Arch = "arm64"
			w.Requires = append(w.Requires, "node", "adb", "aapt", "apksigner", "emulator", "avdmanager", "pmset", "osascript", "sw_vers")
			w.Effects = append(w.Effects, "create and delete a private Android 15 AVD", "install Release development APKs")
		case mobilebench.IsMobile(id):
			w.Platforms = []string{"darwin"}
			w.Arch = "arm64"
			w.Requires = append(w.Requires, "xcrun", "node", "plutil", "codesign", "osascript", "pmset", "sw_vers", "ps", "defaults")
			if mobilebench.Action(id) != "" {
				w.Requires = append(w.Requires, "python3")
			}
			w.Effects = append(w.Effects, "create and delete a private iPhone 16 Pro simulator", "install Release development apps")
		case strings.HasPrefix(id, "engine."):
			w.Platforms = []string{"darwin", "linux"}
			if id == "engine.commit" {
				w.Requires = append(w.Requires, "ps", "/usr/bin/time")
			}
		case strings.HasPrefix(id, "desktop."):
			w.Platforms = []string{"darwin", "windows"}
			w.Effects = append(w.Effects, "desktop session", "clipboard integrity check")
			if id == "desktop.helper-memory" {
				w.Requires = append(w.Requires, "codesign", "python3")
				w.Effects = append(w.Effects, "temporary global shortcut", "named pasteboard")
				w.Tags = []string{"unic_split", "unic_client", "unic_e2e"}
			} else if runtime.GOOS == "darwin" {
				w.Requires = append(w.Requires, "top", "footprint")
			}
		case id == "sync.devices":
			w.Effects = append(w.Effects, "remote devices", "network")
		default:
			w.Effects = append(w.Effects, "local sockets")
		}
		switch id {
		case report.ClipboardLatency:
			w.Platforms = []string{"darwin"}
			w.Tags = []string{"unic_e2e"}
			w.Effects = append(w.Effects, "two private named pasteboards", "local HTTP Relay")
			w.MedianLimits = report.ClipboardMedianLimits()
		case "service.idle", "service.image", "service.image-paired":
			w.Platforms = []string{"darwin", "windows"}
		case "service.audit":
			w.Platforms = []string{"darwin"}
		case "service.lifecycle":
			w.Platforms = []string{"darwin", "linux"}
			w.Requires = append(w.Requires, "pgrep")
		}
		w.Limit = report.MemoryLimit(id)
		switch {
		case id == report.QuickPanelMemory:
			w.Arch = "amd64"
			w.Platforms = []string{"windows"}
			w.Effects = append(w.Effects, "temporary global shortcut", "synthetic keyboard input", "screen pixel sampling")
		case id == "service.capture-memory":
			w.Tags = []string{"unic_e2e"}
			w.Effects = []string{"private native clipboard", "local artifacts"}
		case id == "service.alloc-memory":
			w.Effects = []string{"local artifacts"}
		case id == "service.auto-memory" || id == "service.auto-soak":
			w.Tags = []string{"unic_e2e"}
			w.Effects = append(w.Effects, "private native clipboards", "local peers")
		case id == "service.text-memory" || id == "service.search-memory":
			// Isolated local daemon on all desktop platforms.
		case report.SyncCycles(id) > 0:
			w.Effects = append(w.Effects, "local peers")
		case w.Limit != 0:
			w.Arch = "arm64"
			w.Platforms = []string{"darwin"}
			if id == "service.memory-gate" || id == "service.reconnect" {
				w.Effects = append(w.Effects, "local peers", "clipboard integrity check")
			}
		}
		all = append(all, w)
	}
	add(report.WelcomeMemory, "Restart on the iOS welcome page", "", "simulator-host", "D0", "phys_footprint and RSS (MiB)", false)
	for _, id := range []string{mobilebench.IOSSync, mobilebench.AndroidSync} {
		add(id, "Nine remote PNG receipts from an isolated sender", "", mobilebench.Track(id), "D5", "delivery ms, receiver CPU %, baseline, observed peak, recovery and growth MiB", false)
	}
	for _, id := range []string{mobilebench.AndroidEmpty, mobilebench.AndroidHistory} {
		add(id, "Android foreground home "+mobilebench.Dataset(id), "", mobilebench.Track(id), mobilebench.Dataset(id), "package, UI and sync process total PSS (MiB)", false)
	}
	for _, action := range mobilebench.Actions {
		for _, platform := range []string{"ios", "android"} {
			id := "mobile." + platform + "." + action
			metrics := "rendered frames and hitch time ratio (ms/s)"
			if mobilebench.Android(id) {
				metrics = "rendered frames, janky frames (%) and median frame time (ms)"
			}
			add(id, platform+" "+action+" on synthetic history", "", mobilebench.Track(id), "D2", metrics, false)
		}
	}
	for _, id := range []string{mobilebench.Empty, mobilebench.History} {
		purpose := "Restart and resume empty iOS history"
		if id == mobilebench.History {
			purpose = "Restart and resume iOS history with 400 texts and 100 images"
		}
		add(id, purpose, "", "simulator-host", mobilebench.Dataset(id), "visible and interactive (ms), phys_footprint and RSS (MiB)", false)
	}
	add("engine.commit", "Commit unique text and verify persistence", "", "test", "100 unique text commits without sync targets", "CommitContent latency, idle heap, goroutines, idle and peak RSS", true)
	add("engine.retention", "Plan SQLite eviction under byte pressure", "", "store counters", "1, 256 or 513 eligible rows, 0/1/2 byte shortfall", "eviction planning time, allocated bytes, Store query calls", true)
	add("engine.selection", "Select formats for bindings", "", "test", "text, HTML, PNG", "allocations", true)
	add("engine.subscription", "Subscribe with multiple devices", "", "test", "device counts", "allocations", true)
	add("engine.contention", "Profile concurrent commits", "", "pprof", "3 batches of 20", "cumulative mutex delay", true)
	add("engine.lifecycle", "Reopen after failed starts", "", "test", "6 failures", "heap, goroutines", true)
	add("service.capture-memory", "Read a private native clipboard image", "", "native", "5K CF_DIB on Windows, 4K PNG on macOS and X11", "peak <192 MiB and allocated <96 MiB", false)
	add("service.text-memory", "Check settled daemon memory after CLI writes", "", "production", "60 distinct 16 KiB text submissions with sync off", "settled <24 MB, write and verification time", false)
	add("service.search-memory", "Check settled daemon memory after reopening history search", "", "production", "10000 rows, 36 queries before and after 13s idle", "settled <24 MB, first and reopened search time", false)
	add("service.alloc-memory", "Bound Go allocations per operation", "", "test", "7 MiB receive and JSON, 1536px QR, 2 MiB index, PNG reads and three relay sizes", "allocated bytes and objects per operation", false)
	add("service.auto-memory", "Check native clipboard to clipboard automatic sync", "", "unic_e2e", "3 batches of six 1536px PNGs", "per daemon: active <80 MB, settled <24 MB, growth <8 MB", false)
	add("service.auto-soak", "Check sustained automatic clipboard sync", "", "unic_e2e", "52 batches of six 1536px PNGs", "per daemon: active <80 MB, settled <24 MB, growth <8 MB", false)
	add("service.sync-memory", "Check repeated sync peaks and settled growth", "", "production", "3 bursts of six unique 1536px PNGs on one pair", "per daemon: active <80 MB, settled <24 MB, growth <8 MB", false)
	add("service.sync-soak", "Check sustained sync on one daemon pair", "", "production", "52 bursts of six unique 1536px PNGs, at least 30 minutes", "per daemon: active <80 MB, settled <24 MB, growth <8 MB", false)
	add("service.memory-gate", "Check thirteen daemon footprint windows", "", "production+probe", "audit, production paired images, search and eight peers", "13 peak footprints, search P95 and recovery time", false)
	add(report.ClipboardLatency, "Check clipboard processing on both sides of a local Relay", "", "test", "10 copies each of 128-byte text, 1 MiB PNG and 5 MiB file", "median ms from copy to first Relay request and receive commit to clipboard write, including first writes to 5 fresh pasteboards, plus transfer and copy to readback observations", false)
	add("service.audit-memory", "Check startup and settled audit footprint", "", "production", "12 segments, 60000 samples, 3 queries", "2 peak footprints", false)
	add("service.reconnect", "Check offline, search and reconnect footprint", "", "production+probe", "4396 records, 3 Lua plugins, 8 peers", "3 peak footprints, search P95 and recovery time", false)
	add("desktop.helper-memory", "Check the resident Helper with no windows", "", "production", "empty", "Helper idle peak physical footprint", false)
	add("desktop.idle-memory", "Check visible History GUI footprint", "", "interactive", "standard", "idle peak footprint", false)
	add("service.idle", "Observe idle daemon", "", "production", "empty", "idle memory and CPU", true)
	add("service.image", "Import images", ScenarioUnicdImage, "both", "six-1536px-png", "submit and read latency, phase memory and CPU time", true)
	add("service.image-paired", "Transfer images between paired profiles", ScenarioUnicdImagePaired, "both", "six-1536px-png", "paired transfer latency, phase memory and CPU time", false)
	add("service.lifecycle", "Check daemon resource budgets", "", "production", "warm, cold and 16 concurrent status calls", "warm and cold median latency, concurrent wall time", true)
	add("service.audit", "Exercise audit history", "", "production", "audit submissions and queries", "submission, list and detail latency", false)
	add("desktop.startup", "Open populated history", ScenarioFgStartup, "interactive", "startup-10k", "startup latency", false)
	add("desktop.idle", "Measure background residency", ScenarioBgIdleNormal, "production", "empty,standard", "memory, CPU", true)
	add("desktop.lightweight", "Measure lightweight daemon", ScenarioBgIdleLightweight, "production", "standard", "memory, CPU", true)
	add("desktop.foreground", "Keep history visible", ScenarioFgVisibleIdle, "production", "empty,standard", "memory, CPU", true)
	add("desktop.interaction", "Exercise history", ScenarioFgInteractive, "interactive", "standard", "latency, memory", true)
	add("desktop.audit", "Open audit workspace", ScenarioFgAuditInteractive, "interactive", "standard", "latency, memory", false)
	add("desktop.settings", "Open settings workspace", ScenarioFgSettingsInteractive, "interactive", "standard", "latency, memory", false)
	add("desktop.reclaim", "Measure memory after close", ScenarioFgCloseReclaim, "production", "standard", "memory, slope", true)
	add(report.QuickPanelMemory, "Gate Quick Panel standby and warm reopen", "", "both", "standard", "private working set, growth, live bitmaps, hotkey to visible P95", false)
	add("desktop.drop", "Open and dismiss the Drop radar", ScenarioDrop, "interactive", "empty", "cold and warm first frame, visible CPU and memory deltas, retained memory", false)
	add("desktop.quick-panel", "Open cold and warm panels", ScenarioQpLifecycle, "both", "standard", "latency, memory", true)
	add("sync.local", "Verify shared-host transfers", "", "production", "two local nodes, 1 KiB", "submission, receive estimate, uncertainty and verification time", true)
	add("sync.devices", "Verify distinct machines", "", "production", "device inventory", "submission, receive estimate, uncertainty and verification time", false)
	return all
}

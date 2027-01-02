package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os/exec"
	"slices"
	"strings"

	"github.com/uniclipboard/unic/tools/bench/internal/mobilebench"
)

type recommendation struct {
	ID      string   `json:"id"`
	Purpose string   `json:"purpose"`
	Track   string   `json:"track"`
	Dataset string   `json:"dataset"`
	Metrics string   `json:"metrics"`
	Reasons []string `json:"reasons"`
}

type impact struct {
	Base      string           `json:"base"`
	Scenarios []recommendation `json:"scenarios"`
	Unmatched []string         `json:"unmatched"`
}

func recommend(path string) string {
	if strings.HasPrefix(path, "e2e/ios-sync-latency/lab/") || strings.HasPrefix(path, "e2e/mobile-to-desktop/derp/") || strings.HasPrefix(path, "e2e/mobile/d5/") {
		return mobilebench.IOSSync + "," + mobilebench.AndroidSync
	}
	iosIDs := []string{mobilebench.ID, mobilebench.Empty, mobilebench.History, mobilebench.IOSSync}
	androidIDs := []string{mobilebench.AndroidEmpty, mobilebench.AndroidHistory, mobilebench.AndroidSync}
	for _, action := range mobilebench.Actions {
		iosIDs = append(iosIDs, "mobile.ios."+action)
		androidIDs = append(androidIDs, "mobile.android."+action)
	}
	ios, android := strings.Join(iosIDs, ","), strings.Join(androidIDs, ",")
	mobile := ios + "," + android
	if strings.HasPrefix(path, "app/android/") || path == "tools/bench/build-android-home.sh" {
		return android
	}
	if path == "app/mobile/e2e/flows/ios-native-history.mjs" || path == "tools/bench/build-ios-welcome.sh" {
		return ios
	}
	if strings.HasPrefix(path, "bindings/mobile/") {
		return "service.memory-gate," + mobile
	}
	if strings.HasPrefix(path, "app/ios/") || strings.HasPrefix(path, "app/expo/") {
		return ios
	}
	if strings.HasPrefix(path, "app/mobile/e2e/perf/") || strings.HasPrefix(path, "e2e/mobile/") || strings.HasPrefix(path, "tools/bench/internal/mobilebench/") {
		return mobile
	}
	if strings.HasPrefix(path, "app/mobile/e2e/fixtures/perf/") {
		return strings.TrimPrefix(mobile, "mobile.ios.welcome-memory,")
	}
	if file, ok := strings.CutPrefix(path, "app/desktop/internal/desktopui/"); ok {
		switch {
		case strings.HasPrefix(file, "internal/browse/"), strings.HasPrefix(file, "internal/wake/"), strings.HasPrefix(file, "internal/opening/"):
			return "desktop.interaction,desktop.quick-panel"
		case strings.HasPrefix(file, "audit"), strings.HasPrefix(file, "internal/audit/"):
			return "desktop.audit"
		case strings.HasPrefix(file, "panel/"):
			return "desktop.quick-panel"
		case strings.Contains(file, "settings"):
			return "desktop.settings"
		case strings.HasPrefix(file, "quick_panel"), strings.HasPrefix(file, "live_quick"):
			return "desktop.quick-panel"
		}
	}
	switch {
	case strings.HasPrefix(path, "internal/sizedread/"), strings.HasPrefix(path, "internal/idleheap/"):
		return "service.memory-gate"
	case strings.HasPrefix(path, "internal/nativeboard/"), strings.HasPrefix(path, "internal/clip"), strings.HasPrefix(path, "internal/relay"), strings.HasPrefix(path, "internal/syncdiag/"):
		return "service.clipboard-latency,service.memory-gate"
	case strings.HasPrefix(path, "engine/internal/history/"), strings.HasPrefix(path, "engine/history"), strings.HasPrefix(path, "internal/store/"), strings.HasPrefix(path, "internal/sqldb/"):
		return "engine.retention,engine.commit,service.memory-gate,service.clipboard-latency"
	case strings.HasPrefix(path, "engine/internal/delivery/"), strings.HasPrefix(path, "engine/internal/receive/"), strings.HasPrefix(path, "engine/internal/transport/"), strings.HasPrefix(path, "internal/peerbackend/"), strings.HasPrefix(path, "internal/wire/"):
		return "engine.selection,sync.local,service.memory-gate,service.clipboard-latency"
	case strings.HasPrefix(path, "engine/internal/runtime/"), strings.HasPrefix(path, "engine/runtime"):
		return "engine.contention,engine.lifecycle,service.memory-gate,service.clipboard-latency"
	case strings.HasPrefix(path, "engine/internal/submission/"):
		return "engine.commit,engine.contention,service.memory-gate,service.clipboard-latency"
	case strings.HasPrefix(path, "engine/internal/events/"), strings.HasPrefix(path, "engine/internal/devices/"):
		return "engine.subscription,service.memory-gate,service.clipboard-latency"
	case strings.HasPrefix(path, "engine/"):
		return "engine,service.memory-gate,service.clipboard-latency"
	case strings.HasPrefix(path, "app/desktop/internal/drophost/"), strings.HasPrefix(path, "app/desktop/internal/dropui/"), strings.HasPrefix(path, "app/desktop/internal/desktopmodel/drop/"):
		return "desktop.drop"
	case strings.HasPrefix(path, "app/desktop/internal/quickpanel"), strings.HasPrefix(path, "internal/quickopen/"):
		return "desktop.quick-panel"
	case strings.HasPrefix(path, "app/desktop/internal/windowchrome/"), path == "app/desktop/cmd/unic-desktop/roles_panel.go", path == "app/desktop/internal/desktophost/panel.go", path == "app/desktop/internal/helper/roles.go":
		return "desktop.drop,desktop,desktop.startup,desktop.idle-memory,desktop.helper-memory"
	case strings.HasPrefix(path, "app/desktop/"):
		return "desktop,desktop.startup,desktop.idle-memory,desktop.helper-memory"
	case strings.HasPrefix(path, "internal/preferences/"), strings.HasPrefix(path, "internal/diagnostics/"):
		return "desktop.settings,desktop.helper-memory,service.memory-gate"
	case strings.HasPrefix(path, "internal/localdata/"):
		return "desktop.interaction,desktop.quick-panel,service,sync.local,service.memory-gate,service.clipboard-latency"
	case strings.HasPrefix(path, "internal/localconfig/"), strings.HasPrefix(path, "internal/observability/"), strings.HasPrefix(path, "internal/pairnotice/"), strings.HasPrefix(path, "internal/plugins/builtin"):
		return "desktop.helper-memory,service.memory-gate"
	case path == ".github/workflows/full-checks.yml", path == "tools/ci/pr_owners.json", path == ".github/workflows/pr-checks.yml", path == ".github/workflows/unicd-memory-report.yml", path == "tools/ci/unicd_memory_report.py", path == "tools/ci/pr_changes.py":
		return "service.memory-gate,desktop.helper-memory,desktop.idle-memory,service.clipboard-latency"
	case strings.HasPrefix(path, "internal/benchstartup/"):
		return "desktop.startup"
	case strings.HasPrefix(path, "internal/audit/"):
		return "service.audit,desktop.audit,service.audit-memory,service.memory-gate"
	case strings.HasPrefix(path, "internal/engine/extapi/"), strings.HasPrefix(path, "internal/engine/exttoken/"):
		return "service.idle,service.lifecycle,service.memory-gate,service.clipboard-latency"
	case strings.HasPrefix(path, "internal/localcontent/"), strings.HasPrefix(path, "app/service/"), strings.HasPrefix(path, "internal/localapi/"), strings.HasPrefix(path, "internal/service"):
		return "service,sync.local,service.memory-gate,service.clipboard-latency"
	case strings.HasPrefix(path, "internal/image"):
		return "service.image,service.image-paired,desktop.interaction,service.memory-gate,service.clipboard-latency"
	case strings.HasPrefix(path, "plugins/examples/lua/"):
		return "service.memory-gate,service.reconnect"
	case strings.HasPrefix(path, "internal/tcnet/"):
		return "sync.local,service.memory-gate,service.reconnect"
	case path == "bench", path == "go.mod", path == "go.sum", strings.HasPrefix(path, "tools/bench/"):
		return "engine,service,desktop,sync,service.memory-gate,desktop.idle-memory,desktop.helper-memory,service.clipboard-latency," + mobile
	case strings.HasPrefix(path, "e2e/real"):
		return "sync.local"
	default:
		return ""
	}
}

func changed(ctx context.Context, ref string) (string, []string, error) {
	out, err := exec.CommandContext(ctx, "git", "rev-parse", "--verify", "--end-of-options", ref+"^{commit}").Output()
	if err != nil {
		return "", nil, &exitError{exitUsage, errors.New("cannot resolve --base")}
	}
	base := strings.TrimSpace(string(out))
	paths := map[string]bool{}
	for _, args := range [][]string{{"diff", "--no-ext-diff", "--no-renames", "--name-only", "-z", base, "--"}, {"ls-files", "--others", "--exclude-standard", "-z", "--"}} {
		data, err := exec.CommandContext(ctx, "git", args...).Output()
		if err != nil {
			return "", nil, errors.New("cannot enumerate changed paths")
		}
		for p := range strings.SplitSeq(string(data), "\x00") {
			if p != "" {
				paths[p] = true
			}
		}
	}
	return base, slices.Sorted(maps.Keys(paths)), nil
}

func affected(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("affected", flag.ContinueOnError)
	fs.SetOutput(stderr)
	base := fs.String("base", "", "revision to compare with the working tree")
	machine := fs.Bool("json", false, "machine-readable recommendations")
	var add stringSliceFlag
	fs.Var(&add, "add", "explicit group or scenario (repeatable)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return &exitError{exitUsage, err}
	}
	if fs.NArg() != 0 || *base == "" {
		return &exitError{exitUsage, errors.New("affected requires --base REV")}
	}
	commit, files, err := changed(ctx, *base)
	if err != nil {
		return err
	}
	result := impact{Base: commit, Scenarios: []recommendation{}, Unmatched: []string{}}
	reasons := map[string][]string{}
	for _, path := range files {
		group := recommend(path)
		if strings.Contains(group, "desktop.quick-panel") || strings.Contains(group, "desktop.idle-memory") || strings.Contains(group, "desktop.helper-memory") || strings.HasPrefix(path, "internal/image") {
			group += ",desktop.quick-panel-memory"
		}
		if strings.Contains(group, "service.memory-gate") {
			group += ",service.sync-memory,service.capture-memory,service.alloc-memory,service.auto-memory,service.text-memory,service.search-memory"
		}
		if group == "" {
			result.Unmatched = append(result.Unmatched, path)
			continue
		}
		reasons[group] = append(reasons[group], path)
	}
	for _, group := range add {
		reasons[group] = append(reasons[group], "explicit --add")
	}
	byID := map[string]recommendation{}
	for group, why := range reasons {
		work, err := selectWork(group)
		if err != nil {
			return &exitError{exitUsage, err}
		}
		for _, w := range work {
			byID[w.ID] = recommendation{ID: w.ID, Purpose: w.Purpose, Track: w.Track, Dataset: w.Dataset, Metrics: w.Metrics, Reasons: append(byID[w.ID].Reasons, why...)}
		}
	}
	for _, id := range slices.Sorted(maps.Keys(byID)) {
		sc := byID[id]
		slices.Sort(sc.Reasons)
		sc.Reasons = slices.Compact(sc.Reasons)
		result.Scenarios = append(result.Scenarios, sc)
	}
	if *machine {
		return json.NewEncoder(stdout).Encode(result)
	}
	for _, sc := range result.Scenarios {
		_, _ = fmt.Fprintln(stdout, sc.ID, strings.Join(sc.Reasons, ", "))
	}
	_, _ = fmt.Fprintln(stdout, "No workload mapping:", result.Unmatched)
	return nil
}

package main

import (
	"errors"
	"flag"
	"fmt"
	"strings"

	"github.com/uniclipboard/unic/tools/bench/internal/mobilebench"
	"github.com/uniclipboard/unic/tools/bench/internal/scenarios"
)

type profileFlags struct {
	quick, soak, explicit bool
	rounds                int
}

func (p *profileFlags) bind(fs *flag.FlagSet) {
	fs.BoolVar(&p.quick, "quick", false, "one exploratory round without a regression verdict")
	fs.BoolVar(&p.soak, "soak", false, "extended observation windows and six measured rounds")
	fs.IntVar(&p.rounds, "repetitions", 3, "standard measured rounds (minimum 3)")
}

func (p *profileFlags) resolve(fs *flag.FlagSet) (string, int, error) {
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "repetitions" {
			p.explicit = true
		}
	})
	switch {
	case p.quick && p.soak || p.explicit && (p.quick || p.soak):
		return "", 0, errors.New("choose only one of --quick, --soak and --repetitions")
	case p.quick:
		return "quick", 1, nil
	case p.soak:
		return "soak", 6, nil
	case p.rounds < 3:
		return "", 0, errors.New("standard requires at least three rounds, use --quick for exploration")
	default:
		return "standard", p.rounds, nil
	}
}

func configure(w *workload, profile string, rounds int) {
	w.Repetitions = rounds
	w.Warmups = 1
	if w.Fixed() {
		w.Warmups = 0
		w.Repetitions = 1
	}
	if w.Track == "production+probe" {
		w.Tags = []string{"unic_e2e", "bench_probe"}
	}
	if profile == "quick" {
		w.Warmups = 0
	}
	if w.Track == "interactive" || w.Track == "both" {
		w.Tags = []string{"bench_probe"}
		if strings.HasPrefix(w.ID, "desktop.") {
			w.Tags = append(w.Tags, "desktop_e2e")
		}
	}
	t := scenarios.TimingsForProfile(scenarios.Profile(profile))
	if profile == "soak" && strings.HasPrefix(w.ID, "desktop.") && w.ID != "desktop.drop" && w.ID != "desktop.startup" && w.ID != "desktop.audit" && w.ID != "desktop.settings" {
		w.Dataset = "soak"
	}
	w.Window = window(w, profile, &t)
}

func window(w *workload, profile string, t *scenarios.Timings) string {
	if mobilebench.Sync(w.ID) {
		return fmt.Sprintf("5s idle, three batches of three PNGs with %ds recovery each, 500ms between receiver reads", mobilebench.Recovery(profile))
	}
	if mobilebench.Action(w.ID) != "" {
		return "one verified D2 interaction flow per round, excluding setup"
	}
	switch w.ID {
	case mobilebench.AndroidEmpty, mobilebench.AndroidHistory:
		return "median of six foreground package PSS readings at 30–35s after restart"
	case "mobile.ios.home-empty", "mobile.ios.home-history":
		return "restart and same-process resume to visible home and confirmed menu open, median of 30–35s after restart"
	case "mobile.ios.welcome-memory":
		return "diagnostic welcome launch, then sample 5, 6, 7 (median) and 20 seconds after launch returns"
	case "service.clipboard-latency":
		return "one pass, 5 host phases with 6 transfers each, one first write per fresh pair of private macOS pasteboards"
	case "desktop.helper-memory":
		return fmt.Sprintf("%ds warm-up, %d one-second Helper samples", scenarios.HelperWarmup, scenarios.HelperSamples)
	case "desktop.idle-memory":
		return "108s observation, 24s warm-up, 12s after paint, 42 consecutive quiet samples"
	case "service.capture-memory":
		return "5ms process samples during native capture"
	case "service.text-memory", "service.search-memory":
		return "private daemon, 30s natural recovery, 11 samples at 500ms"
	case "service.alloc-memory":
		return "worst of three runs, four operations each"
	case "service.sync-soak", "service.auto-soak":
		return "52 cycles, 25ms transfer samples, 30s recovery and 5s settled per cycle"
	case "service.sync-memory", "service.auto-memory":
		return "3 cycles, 25ms transfer samples, 30s recovery and 5s settled per cycle"
	case "service.memory-gate":
		return "startup, settled audit, paired idle, send, 0-30s and 30-50s recovery per role, 1/8 online, after search, 8/8 online"
	case "service.audit-memory":
		return "ready + 6s startup, 30s settle, 5 samples"
	case "service.reconnect":
		return "30s settle per window, 240/20/20 samples at 250ms"
	case "desktop.idle", "desktop.lightweight", "service.idle":
		steady := t.BgSteady.String()
		if profile == "quick" && w.ID == "service.idle" {
			steady = "5s"
		}
		return fmt.Sprintf("%s warm-up, %s steady, %s sampling", t.BgWarmup, steady, t.SampleInterval)
	case "desktop.foreground":
		return fmt.Sprintf("%s warm-up, %s steady", t.FgWarmup, t.FgSteady)
	case "desktop.reclaim":
		return fmt.Sprintf("%d cycles, %s open, %s rest, %s hidden", t.FgCloseRounds, t.FgCloseHold, t.FgCloseRest, t.FgHideHold)
	case "desktop.quick-panel-memory":
		return "first open plus 10 warm cycles, 5 private WS samples per phase, 25 production hotkey reopens after reclamation"
	case "desktop.drop":
		return fmt.Sprintf("cold open, %d warm cycles, %s each for standby, visible and post-close", scenarios.DropCycles, scenarios.DropWindow)
	case "desktop.quick-panel":
		return fmt.Sprintf("%s cold, %s rest, %d warm cycles of %s open and %s rest", t.QpColdHold, t.QpColdRest, t.QpWarmRounds, t.QpWarmHold, t.QpWarmRest)
	case "desktop.audit", "desktop.settings":
		return "60s warm-up, 41 visits"
	case "desktop.interaction":
		return t.FgInteractiveSettle.String() + " settle"
	case "desktop.startup":
		return "one cold launch"
	case "service.image", "service.image-paired":
		if profile == "soak" {
			return "12s idle, 180s settle, 200ms sampling"
		}
		return "12s idle, 50s settle, 200ms sampling"
	case "service.lifecycle":
		if profile == "soak" {
			return "90 cold invocations"
		}
		return "30 cold invocations"
	case "service.audit":
		return map[string]string{"quick": "40 submissions, 5 queries", "standard": "400 submissions, 50 queries", "soak": "1200 submissions, 150 queries"}[profile]
	case "engine.commit":
		return "10 warm-ups, 100 timed calls"
	case "engine.retention":
		return "9 cells, 1 warm-up and 3 observations per cell"
	case "engine.selection":
		return "500 iterations per binding count"
	case "engine.subscription":
		return "50 iterations per device count"
	case "sync.devices", "sync.local":
		return "one transfer matrix per round"
	default:
		return w.Dataset
	}
}

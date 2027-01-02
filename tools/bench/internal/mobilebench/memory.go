package mobilebench

import (
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/uniclipboard/unic/tools/bench/internal/sample"
	"github.com/uniclipboard/unic/tools/bench/internal/sampler"
)

const ID = "mobile.ios.welcome-memory"
const Empty = "mobile.ios.home-empty"
const History = "mobile.ios.home-history"
const Flow = "app/mobile/e2e/perf/flows/welcome-memory.mjs"
const HomeFlow = "app/mobile/e2e/perf/flows/home-startup.mjs"
const Fixture = "app/mobile/e2e/fixtures/perf/history.mjs"
const Perf = "app/mobile/e2e/perf/"
const AndroidEmpty = "mobile.android.home-empty"
const AndroidHistory = "mobile.android.home-history"
const IOSSync = "mobile.ios.sync"
const AndroidSync = "mobile.android.sync"

func Sync(id string) bool { return id == IOSSync || id == AndroidSync }

var Actions = []string{"history-scroll", "tab-and-detail", "settings-subpages", "search-typing"}

func Android(id string) bool { return strings.HasPrefix(id, "mobile.android.") }

func Action(id string) string {
	for _, action := range Actions {
		if id == "mobile.ios."+action || id == "mobile.android."+action {
			return action
		}
	}
	return ""
}

func Track(id string) string {
	if Sync(id) {
		if Android(id) {
			return "avd-sync-pss"
		}
		return "simulator-sync-footprint"
	}
	if Android(id) {
		if Action(id) != "" {
			return "avd-gfxinfo"
		}
		return "avd-foreground-pss"
	}
	if Action(id) != "" {
		return "simulator-animation-hitches"
	}
	return "simulator-host"
}

func Dataset(id string) string {
	switch id {
	case IOSSync, AndroidSync:
		return "D5"
	case ID:
		return "D0"
	case Empty, AndroidEmpty:
		return "D1"
	case History, AndroidHistory:
		return "D2"
	}
	if Action(id) != "" {
		return "D2"
	}
	return ""
}

func IsMobile(id string) bool {
	return Dataset(id) != ""
}

var offsets = [...]int{5, 6, 7, 20}

type point struct {
	Target    int           `json:"target_s"`
	Begin     time.Duration `json:"begin_ns"`
	End       time.Duration `json:"end_ns"`
	PID       int           `json:"pid"`
	Start     uint64        `json:"start_ticks"`
	Footprint uint64        `json:"phys_footprint_bytes"`
	RSS       uint64        `json:"rss_bytes"`
}

func (p point) valid(initial sampler.ProcessSample, second int) bool {
	target := time.Duration(second) * time.Second
	return p.Target == second && p.Begin >= target && p.End >= p.Begin && p.End <= target+250*time.Millisecond &&
		p.PID > 0 && p.PID == initial.PID && p.Start != 0 && p.Start == initial.StartTicks && p.Footprint > 0 && p.RSS > 0
}

func metrics(initial sampler.ProcessSample, points []point) ([]sample.Metric, error) {
	if len(points) != len(offsets) {
		return nil, errors.New("missing welcome memory samples")
	}
	var footprint, rss []uint64
	for index, item := range points {
		if !item.valid(initial, offsets[index]) {
			return nil, errors.New("invalid process, time or memory counter")
		}
		footprint = append(footprint, item.Footprint)
		rss = append(rss, item.RSS)
	}
	slices.Sort(footprint[:3])
	slices.Sort(rss[:3])
	values := []uint64{footprint[1], footprint[3], rss[1], rss[3]}
	var result []sample.Metric
	for index, name := range Names() {
		result = append(result, sample.Metric{Name: name, Unit: "MiB", Value: float64(values[index]) / (1 << 20)})
	}
	return result, nil
}

func Names() []string {
	return []string{"phys_footprint_5_7s", "phys_footprint_20s", "rss_5_7s", "rss_20s"}
}

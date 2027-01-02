package mobilebench

import (
	"errors"
	"slices"
	"time"

	"github.com/uniclipboard/unic/tools/bench/internal/sample"
	"github.com/uniclipboard/unic/tools/bench/internal/sampler"
)

const ID = "mobile.ios.welcome-memory"
const Flow = "app/mobile/e2e/perf/flows/welcome-memory.mjs"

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

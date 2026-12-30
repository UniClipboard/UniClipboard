package scenarios

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/uniclipboard/unic/internal/procmetrics"
	"github.com/uniclipboard/unic/tools/bench/internal/fixture"
	"github.com/uniclipboard/unic/tools/bench/internal/sample"
)

type memoryPoint struct {
	Cycle            int
	Phase            string
	Millis           int64
	Sender, Receiver uint64
}

// SyncMemory keeps the same daemons alive between bursts. Each cycle uses
// different images and request IDs so deduplication cannot hide growth.
func SyncMemory(ctx context.Context, bins Binaries, out string, cycles int) (metrics []sample.Metric, err error) {
	f, err := os.Create(filepath.Join(out, "sync-memory.jsonl"))
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	enc := json.NewEncoder(f)
	if err := enc.Encode(map[string]string{"basis": procmetrics.PerformanceMemoryBasis()}); err != nil {
		return nil, err
	}
	r := runner{opts: Options{Binaries: bins}}
	err = r.withImagePair(ctx, TrackProduction, 1, func(sender, receiver *http.Client, pids map[string]int) error {
		rec := pairRecorder{start: time.Now(), pids: pids, enc: enc}
		for cycle := 1; cycle <= cycles; cycle++ {
			offset := (cycle - 1) * fixture.UnicdImageCount
			images, e := imageBatch(offset, fixture.UnicdImageCount)
			if e != nil {
				return e
			}
			for _, phase := range []string{"send", "settle_0_30", "settle_30_35"} {
				var work func(context.Context) error
				interval := 200 * time.Millisecond
				switch phase {
				case "send":
					interval = 25 * time.Millisecond
					work = func(c context.Context) error { _, e := transferImages(c, sender, receiver, images, offset); return e }
				case "settle_0_30":
					work = func(c context.Context) error { return sleepWindow(c, 30*time.Second) }
				default:
					work = func(c context.Context) error { return sleepWindow(c, 5*time.Second) }
				}
				if err := rec.window(ctx, cycle, phase, interval, work); err != nil {
					return err
				}
			}
		}
		metrics = rec.metrics
		for i, role := range pairRoles {
			metrics = append(metrics, sample.Metric{Name: role + "_growth_bytes", Unit: "bytes", Value: float64(rec.growth[i])})
		}
		return nil
	})
	return metrics, err
}

func sleepWindow(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

func measureWindow(ctx context.Context, interval time.Duration, take func() error, work func(context.Context) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if err := take(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- work(ctx) }()
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		select {
		case err := <-done:
			return errors.Join(err, take())
		case <-tick.C:
			if err := take(); err != nil {
				cancel()
				return errors.Join(err, <-done)
			}
		}
	}
}

var pairRoles = [...]string{"sender", "receiver"}

type pairRecorder struct {
	start         time.Time
	pids          map[string]int
	enc           *json.Encoder
	metrics       []sample.Metric
	first, growth [2]uint64
}

func (r *pairRecorder) window(ctx context.Context, cycle int, phase string, interval time.Duration, work func(context.Context) error) error {
	var samples [2][]uint64
	take := func() error {
		var values [2]uint64
		for i, role := range pairRoles {
			s := procmetrics.ReadPIDPerformanceSnapshot(r.pids["unicd-"+role])
			if s.MemoryStatus != procmetrics.StatusOK || s.MemoryFootprintBytes == 0 {
				return errors.New("missing footprint for " + role)
			}
			values[i] = s.MemoryFootprintBytes
			samples[i] = append(samples[i], values[i])
		}
		return r.enc.Encode(memoryPoint{cycle, phase, time.Since(r.start).Milliseconds(), values[0], values[1]})
	}
	if e := measureWindow(ctx, interval, take, work); e != nil {
		return e
	}
	for i, role := range pairRoles {
		vals := samples[i]
		if len(vals) < 3 {
			return errors.New("incomplete memory window")
		}
		slices.Sort(vals)
		r.metrics = append(r.metrics, sample.Metric{Name: fmt.Sprintf("cycle%d_%s_%s_peak_bytes", cycle, phase, role), Unit: "bytes", Value: float64(vals[len(vals)-1])})
		if phase == "settle_30_35" {
			median := vals[len(vals)/2]
			if cycle == 1 {
				r.first[i] = median
			} else if median > r.first[i] {
				r.growth[i] = max(r.growth[i], median-r.first[i])
			}
		}
	}
	return nil
}

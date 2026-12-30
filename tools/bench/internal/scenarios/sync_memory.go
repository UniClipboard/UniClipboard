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
	Readers          [2]uint64
}

// SyncMemory keeps the same daemons alive between bursts. Each cycle uses
// different images and request IDs so deduplication cannot hide growth.
func SyncMemory(ctx context.Context, bins Binaries, out string, cycles int, driver string) (metrics []sample.Metric, err error) {
	f, err := os.Create(filepath.Join(out, "sync-memory.jsonl"))
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	enc := json.NewEncoder(f)
	if err := enc.Encode(map[string]string{"basis": procmetrics.PerformanceMemoryBasis()}); err != nil {
		return nil, err
	}
	var boards *clipboardPair
	if driver != "" {
		boards, err = startClipboardPair(ctx, driver)
		if err != nil {
			return nil, err
		}
		defer func() { err = errors.Join(err, boards.close()) }()
	}
	r := runner{opts: Options{Binaries: bins}}
	err = r.withImagePair(ctx, TrackProduction, 1, boards, func(sender, receiver *http.Client, pids map[string]int) error {
		if boards != nil {
			if err := enableBoards(ctx, receiver, sender); err != nil {
				return err
			}
		}
		rec := pairRecorder{start: time.Now(), pids: pids, enc: enc}
		if boards != nil && newReaderSampler != nil {
			rec.readers = newReaderSampler()
		}
		for cycle := 1; cycle <= cycles; cycle++ {
			offset := (cycle - 1) * fixture.UnicdImageCount
			transfer, e := batchWork(boards, sender, receiver, offset)
			if e != nil {
				return e
			}
			if err := rec.burst(ctx, cycle, transfer); err != nil {
				return err
			}
		}
		metrics = rec.metrics
		for i, role := range pairRoles {
			if rec.readers != nil {
				metrics = append(metrics, sample.Metric{Name: role + "_reader_peak_bytes", Unit: "bytes", Value: float64(rec.readerMax[i])})
			}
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

type readerSample func(map[string]int) ([2]uint64, error)

var newReaderSampler func() readerSample

type pairRecorder struct {
	readers       readerSample
	readerMax     [2]uint64
	start         time.Time
	pids          map[string]int
	enc           *json.Encoder
	metrics       []sample.Metric
	first, growth [2]uint64
}

func (r *pairRecorder) window(ctx context.Context, cycle int, phase string, interval time.Duration, work func(context.Context) error) error {
	var samples [2][]uint64
	var peak [2]uint64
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
		var readers [2]uint64
		if r.readers != nil {
			var err error
			readers, err = r.readers(r.pids)
			if err != nil {
				return err
			}
			for i, v := range readers {
				peak[i] = max(peak[i], v)
			}
		}
		return r.enc.Encode(memoryPoint{cycle, phase, time.Since(r.start).Milliseconds(), values[0], values[1], readers})
	}
	if e := measureWindow(ctx, interval, take, work); e != nil {
		return e
	}
	for i, role := range pairRoles {
		if phase == "send" && r.readers != nil && peak[i] == 0 {
			return fmt.Errorf("missing %s reader samples", role)
		}
		r.readerMax[i] = max(r.readerMax[i], peak[i])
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

func (r *pairRecorder) burst(ctx context.Context, cycle int, transfer func(context.Context) error) error {
	for _, phase := range []string{"send", "settle_0_30", "settle_30_35"} {
		var work func(context.Context) error
		interval := 200 * time.Millisecond
		switch phase {
		case "send":
			interval = 25 * time.Millisecond
			work = transfer
		case "settle_0_30":
			work = func(c context.Context) error { return sleepWindow(c, 30*time.Second) }
		default:
			work = func(c context.Context) error { return sleepWindow(c, 5*time.Second) }
		}
		if err := r.window(ctx, cycle, phase, interval, work); err != nil {
			return err
		}
	}
	return nil
}

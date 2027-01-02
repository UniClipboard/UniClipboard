package mobilebench

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/uniclipboard/unic/tools/bench/internal/sample"
	"github.com/uniclipboard/unic/tools/bench/internal/sampler"
)

type proof struct {
	Diagnostic bool          `json:"diagnostic_welcome"`
	Build      Build         `json:"build"`
	PID        int           `json:"launch_pid"`
	Start      uint64        `json:"start_ticks"`
	Before     time.Duration `json:"welcome_before_ns,omitempty"`
	After      time.Duration `json:"welcome_after_ns,omitempty"`
	Stopped    bool          `json:"stopped"`
	Home       *homeProof    `json:"home,omitempty"`
}

func wait(ctx context.Context, start time.Time, second int) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Duration(second)*time.Second - time.Since(start)):
		return nil
	}
}

func (lab *Lab) Run(ctx context.Context, side, out, dataset string) (result []sample.Metric, err error) {
	raw := filepath.Join(out, "raw")
	if err := os.MkdirAll(raw, 0o700); err != nil {
		return nil, err
	}
	if Sync(lab.Scenario) {
		return lab.syncRound(ctx, side, raw)
	}
	if Android(lab.Scenario) {
		return lab.androidRound(ctx, side, raw)
	}
	record := proof{Build: lab.Builds[side]}
	defer func() {
		data, marshalErr := json.Marshal(record)
		err = errors.Join(err, marshalErr, os.WriteFile(filepath.Join(raw, "flow.json"), data, 0o600))
	}()
	executable, err := lab.install(ctx, side)
	if err != nil {
		return nil, err
	}
	bundle := record.Build.Bundle
	if err := lab.diagnose(ctx, bundle, dataset); err != nil {
		return nil, err
	}
	record.Diagnostic = true
	if dataset != "D0" {
		record.Home = &homeProof{Dataset: dataset}
		if err := lab.fixture(ctx, record.Home, "seed"); err != nil {
			return nil, err
		}
	}
	if err := checkHost(ctx); err != nil {
		return nil, err
	}
	issued := time.Now()
	output, err := lab.launch(ctx, bundle)
	start := time.Now()
	if err != nil {
		return nil, err
	}
	defer func() {
		_, stopErr := sim(context.Background(), "terminate", lab.device, bundle)
		record.Stopped = stopErr == nil
		err = errors.Join(err, stopErr)
	}()
	record.PID, err = strconv.Atoi(strings.TrimPrefix(output, bundle+": "))
	if err != nil || record.PID <= 0 || !strings.HasPrefix(output, bundle+": ") {
		return nil, errors.New("invalid simulator launch receipt")
	}
	initial, err := confirm(ctx, record.PID, executable)
	if err != nil {
		return nil, err
	}
	record.Start = initial.StartTicks
	if Action(lab.Scenario) != "" {
		if err := lab.checkpoint(ctx, "visible", dataset); err != nil {
			return nil, err
		}
		metrics, roundErr := lab.observe(ctx, side, raw, strconv.Itoa(record.PID))
		final, confirmErr := confirm(ctx, record.PID, executable)
		if confirmErr != nil || final.StartTicks != record.Start {
			return nil, errors.Join(roundErr, errors.New("interaction process replaced"))
		}
		if err := lab.checkpoint(ctx, "visible", dataset); err != nil {
			return nil, errors.Join(roundErr, err)
		}
		if err := lab.fixture(ctx, record.Home, "verify"); err != nil {
			return nil, errors.Join(roundErr, err)
		}
		record.Home.Verified = true
		return metrics, errors.Join(roundErr, checkHost(ctx))
	}
	if record.Home != nil {
		return lab.measureHome(ctx, raw, executable, bundle, initial, record.Home, issued)
	}
	if err := wait(ctx, start, 3); err != nil {
		return nil, err
	}
	if _, err = command(ctx, "node", lab.flow, "check", lab.device); err != nil {
		return nil, errors.New("foreground welcome verification failed before sampling")
	}
	record.Before = time.Since(start)
	if record.Before >= 5*time.Second {
		return nil, errors.New("welcome verification exceeded window")
	}
	points, err := collect(ctx, raw, start, initial, offsets[:])
	if err != nil {
		return nil, err
	}
	if _, err = command(ctx, "node", lab.flow, "check", lab.device); err != nil {
		return nil, errors.New("foreground welcome verification failed after sampling")
	}
	record.After = time.Since(start)
	final, err := confirm(ctx, record.PID, executable)
	if err != nil || final.StartTicks != record.Start {
		return nil, errors.New("welcome process replaced")
	}
	if err := checkHost(ctx); err != nil {
		return nil, err
	}
	return metrics(initial, points)
}

func collect(ctx context.Context, raw string, start time.Time, initial sampler.ProcessSample, targets []int) (points []point, err error) {
	file, err := os.OpenFile(filepath.Join(raw, "memory.jsonl"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	encoder := json.NewEncoder(file)
	for _, second := range targets {
		if err := wait(ctx, start, second); err != nil {
			return nil, err
		}
		begin := time.Since(start)
		reading, readErr := sampler.SampleProcess(initial.PID)
		item := point{second, begin, time.Since(start), reading.PID, reading.StartTicks, reading.PhysFootprintBytes, reading.RSSBytes}
		if err := encoder.Encode(item); err != nil {
			return nil, err
		}
		if readErr != nil || !item.valid(initial, second) {
			return nil, errors.New("invalid simulator memory sample")
		}
		points = append(points, item)
	}
	return points, nil
}

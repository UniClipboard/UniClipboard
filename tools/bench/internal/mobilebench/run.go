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
	Before     time.Duration `json:"welcome_before_ns"`
	After      time.Duration `json:"welcome_after_ns"`
	Stopped    bool          `json:"stopped"`
}

func wait(ctx context.Context, start time.Time, second int) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Duration(second)*time.Second - time.Since(start)):
		return nil
	}
}

func (lab *Lab) Run(ctx context.Context, side, out string) (result []sample.Metric, err error) {
	raw := filepath.Join(out, "raw")
	if err := os.MkdirAll(raw, 0o700); err != nil {
		return nil, err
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
	if err := lab.diagnose(ctx, bundle); err != nil {
		return nil, err
	}
	record.Diagnostic = true
	if err := checkHost(ctx); err != nil {
		return nil, err
	}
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
	file, err := os.OpenFile(filepath.Join(raw, "memory.jsonl"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	encoder := json.NewEncoder(file)
	var points []point
	for _, second := range offsets {
		if err := wait(ctx, start, second); err != nil {
			return nil, err
		}
		begin := time.Since(start)
		reading, readErr := sampler.SampleProcess(record.PID)
		item := point{second, begin, time.Since(start), reading.PID, reading.StartTicks, reading.PhysFootprintBytes, reading.RSSBytes}
		if err := encoder.Encode(item); err != nil {
			return nil, err
		}
		if readErr != nil || !item.valid(initial, second) {
			return nil, errors.New("invalid welcome memory sample")
		}
		points = append(points, item)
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

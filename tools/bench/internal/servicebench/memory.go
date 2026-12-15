package servicebench

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/uniclipboard/unic/tools/bench/internal/fixture"
	"github.com/uniclipboard/unic/tools/bench/internal/sample"
	"github.com/uniclipboard/unic/tools/bench/internal/sampler"
	"github.com/uniclipboard/unic/tools/bench/internal/scenarios"
)

func memoryName() string {
	if runtime.GOOS == "windows" {
		return "private_working_set"
	}
	return "physical_footprint"
}

func (r run) idle(ctx context.Context, bin string) (metrics []sample.Metric, err error) {
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	p, err := fixture.InitProfile(ctx, fixture.ProfileOptions{UnicBin: filepath.Join(bin, "unic"+ext), UnicdBin: filepath.Join(bin, "unicd"+ext)})
	if err != nil {
		return nil, errors.New("idle profile initialization failed")
	}
	defer func() { err = errors.Join(err, p.Cleanup()) }()
	pid, err := p.StartDaemon(ctx)
	if err != nil {
		return nil, errors.New("idle daemon startup failed")
	}
	f, err := os.Create(filepath.Join(r.out, "idle.jsonl"))
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	enc := json.NewEncoder(f)
	timing := scenarios.TimingsForProfile(scenarios.Profile(r.profile))
	if r.profile == "quick" {
		timing.BgSteady = 5 * time.Second
	}
	start := time.Now()
	tick := time.NewTicker(timing.SampleInterval)
	defer tick.Stop()
	roles := []string{"unicd"}
	var rows []sampler.GroupSample
	for {
		elapsed := time.Since(start)
		row, e := sampler.SampleGroup(len(rows), "idle", elapsed.Seconds(), map[string]int{"unicd": pid}, roles)
		if e != nil || row.TotalPrimaryMemoryBytes == 0 {
			return nil, errors.New("missing idle daemon sample")
		}
		if e := enc.Encode(row); e != nil {
			return nil, e
		}
		rows = append(rows, row)
		if elapsed >= timing.BgWarmup+timing.BgSteady {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-tick.C:
		}
	}
	phase := sampler.SummarizePhase("idle", rows, roles, timing.BgWarmup.Seconds(), timing.BgWarmup.Seconds())
	if phase.SampleCount < 2 || phase.WarmupTrimmedSamples == 0 {
		return nil, errors.New("incomplete idle window")
	}
	return []sample.Metric{
		{Name: memoryName() + "_median_bytes", Unit: "bytes", Value: phase.PrimaryMemoryBytes.Median},
		{Name: "idle_cpu_percent", Unit: "%", Value: phase.CPUPercentMean},
	}, nil
}

func (r run) images(ctx context.Context, id string) ([]sample.Metric, error) {
	suite, key := scenarios.ScenarioUnicdImage, "submit_and_read_ms"
	if id == "service.image-paired" {
		suite, key = scenarios.ScenarioUnicdImagePaired, "paired_image_ms"
	}
	opts := scenarios.Options{RepoRoot: r.root, OutputDir: r.out, Suite: []string{suite}, Track: scenarios.TrackBoth, Profile: scenarios.ProfileDefault, Repetitions: 1}
	if r.profile == "soak" {
		opts.Profile = scenarios.ProfileSoak
	}
	rep, err := scenarios.Run(ctx, opts)
	if err != nil || rep == nil || len(rep.Scenarios) != 2 {
		return nil, errors.New("image measurement failed or missing a build track")
	}
	var metrics []sample.Metric
	for i, track := range []string{"production", "interactive"} {
		s := rep.Scenarios[i]
		lat := s.Latencies[key]
		if s.ID != suite || s.Track != track || s.Status != "PASS" || s.Rounds != 1 || len(s.Phases) != 4 || s.DerivedMetrics["verified_images"] != fixture.UnicdImageCount || len(lat.SamplesMs) != fixture.UnicdImageCount {
			return nil, errors.New("incomplete image verification")
		}
		if i == 1 {
			track = "probe"
		}
		for _, ms := range lat.SamplesMs {
			metrics = append(metrics, sample.Metric{Name: track + "_" + key, Unit: "ms", Value: ms})
		}
		for _, phase := range s.Phases {
			if phase.SampleCount == 0 || len(phase.MissingRoles) > 0 || phase.PrimaryMemoryBytes.Median <= 0 {
				return nil, errors.New("incomplete image resource samples")
			}
			prefix := track + "_" + phase.Phase + "_"
			metrics = append(metrics,
				sample.Metric{Name: prefix + memoryName() + "_median_bytes", Unit: "bytes", Value: phase.PrimaryMemoryBytes.Median},
				sample.Metric{Name: prefix + memoryName() + "_peak_bytes", Unit: "bytes", Value: float64(phase.PeakPrimaryMemoryBytes)},
				sample.Metric{Name: prefix + "cpu_seconds", Unit: "s", Value: phase.CPUSeconds})
		}
	}
	return metrics, nil
}

package servicebench

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"github.com/uniclipboard/unic/tools/bench/internal/fixture"
	"github.com/uniclipboard/unic/tools/bench/internal/report"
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
	suite := scenarios.ScenarioUnicdImage
	if id == "service.image-paired" {
		suite = scenarios.ScenarioUnicdImagePaired
	}
	opts := scenarios.Options{RepoRoot: r.root, Suite: []string{suite}, Profile: scenarios.ProfileDefault, Repetitions: 1}
	if r.profile == "soak" {
		opts.Profile = scenarios.ProfileSoak
	}
	var metrics []sample.Metric
	var previous string
	// The headless runner normalizes TrackBoth to production.
	for _, track := range []scenarios.Track{scenarios.TrackProduction, scenarios.TrackInteractive} {
		opts.Track = track
		opts.OutputDir = filepath.Join(r.out, string(track))
		rep, err := runImages(ctx, opts)
		if err != nil {
			return nil, err
		}
		name, daemon := "production", "unicd"
		var tags []string
		if track == scenarios.TrackInteractive {
			name, daemon = "probe", "unicd-bench-probe"
			tags = []string{"bench_probe"}
		}
		binary := rep.Binaries[daemon]
		if len(binary.SHA256) != 64 || binary.SHA256 == previous || !slices.Equal(binary.BuildTags, tags) {
			return nil, errors.New("invalid image daemon evidence")
		}
		previous = binary.SHA256
		result := rep.Scenarios[0]
		rows, err := imageMetrics(name, &result)
		if err != nil {
			return nil, err
		}
		metrics = append(metrics, rows...)
	}
	return metrics, nil
}

// Both diagnostic runs and the production memory check require a verified pair
// or single daemon workload and an unchanged system clipboard.
func runImages(ctx context.Context, opts scenarios.Options) (*report.Report, error) {
	rep, err := scenarios.Run(ctx, opts)
	track := string(opts.Track)
	if rep != nil && !rep.ClipboardIntegrity.Available {
		return nil, errors.New("clipboard sequence unavailable: " + track)
	}
	if rep != nil && !rep.ClipboardIntegrity.Unchanged {
		return nil, errors.New("clipboard sequence changed during image measurement: " + track)
	}
	if err != nil || rep == nil || rep.Track != track || len(rep.Scenarios) != 1 {
		return nil, errors.New("incomplete image run: " + track)
	}
	result := rep.Scenarios[0]
	if result.ID != opts.Suite[0] || result.Track != track || result.Status != "PASS" || result.Rounds != 1 || result.DerivedMetrics["verified_images"] != fixture.UnicdImageCount {
		return nil, errors.New("unexpected image scenario result")
	}
	return rep, nil
}

func imageMetrics(track string, s *report.ScenarioResult) ([]sample.Metric, error) {
	key := "submit_and_read_ms"
	phases := []string{"idle", "image_load", "settle_0_30", "settle_30_50"}
	roles := []string{"unicd"}
	if s.ID == scenarios.ScenarioUnicdImagePaired {
		key = "paired_image_ms"
		phases[0], phases[1] = "connected_idle", "send"
		roles = []string{"unicd-sender", "unicd-receiver"}
	}
	lat := s.Latencies[key]
	if len(s.Phases) != len(phases) || lat.Count != fixture.UnicdImageCount || len(lat.SamplesMs) != fixture.UnicdImageCount {
		return nil, errors.New("incomplete image verification")
	}
	var metrics []sample.Metric
	for _, ms := range lat.SamplesMs {
		if ms <= 0 {
			return nil, errors.New("missing image latency")
		}
		metrics = append(metrics, sample.Metric{Name: track + "_" + key, Unit: "ms", Value: ms})
	}
	for i, phase := range s.Phases {
		if phase.Phase != phases[i] || phase.SampleCount == 0 || len(phase.MissingRoles) > 0 || phase.PrimaryMemoryBytes.Median <= 0 {
			return nil, errors.New("incomplete image resource samples")
		}
		for _, role := range roles {
			if phase.ByRole[role].SampleCount != phase.SampleCount {
				return nil, errors.New("missing image daemon samples")
			}
		}
		prefix := track + "_" + phase.Phase + "_"
		metrics = append(metrics,
			sample.Metric{Name: prefix + memoryName() + "_median_bytes", Unit: "bytes", Value: phase.PrimaryMemoryBytes.Median},
			sample.Metric{Name: prefix + memoryName() + "_peak_bytes", Unit: "bytes", Value: float64(phase.PeakPrimaryMemoryBytes)},
			sample.Metric{Name: prefix + "cpu_seconds", Unit: "s", Value: phase.CPUSeconds})
	}
	return metrics, nil
}

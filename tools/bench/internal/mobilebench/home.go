package mobilebench

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/uniclipboard/unic/tools/bench/internal/sample"
	"github.com/uniclipboard/unic/tools/bench/internal/sampler"
)

var steady = [...]int{30, 31, 32, 33, 34, 35}

type Manifest struct {
	Dataset string `json:"dataset"`
	SHA256  string `json:"sha256"`
	Texts   int    `json:"texts"`
	Images  int    `json:"images"`
	Newest  string `json:"newest"`
}

func Expected(dataset string) Manifest {
	switch dataset {
	case "D5":
		return Manifest{Dataset: dataset, Images: 9, SHA256: "9bb174fb98b15c5594ff9f3caed0ec60c1384acc38a79870bb52e9ad3230e224"}
	case "D1":
		return Manifest{Dataset: dataset, SHA256: "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"}
	case "D2":
		return Manifest{Dataset: dataset, SHA256: "e223d5dc69c96d46cb991fee468ef6357ebee9b0975b9f16420a750cfbe5315c", Texts: 400, Images: 100, Newest: "bench-499"}
	}
	return Manifest{}
}

type milestones struct {
	Visible     time.Duration `json:"visible_ns"`
	Interactive time.Duration `json:"interactive_ns"`
	Restored    time.Duration `json:"restored_ns"`
}

type homeProof struct {
	Dataset    string     `json:"dataset"`
	Seed       Manifest   `json:"cold_previews_manifest"`
	Restart    milestones `json:"restart"`
	Resume     milestones `json:"resume"`
	Background bool       `json:"background"`
	State      string     `json:"background_state"`
	Checks     int        `json:"background_observations"`
	Verified   bool       `json:"verified"`
}

func (lab *Lab) fixture(ctx context.Context, proof *homeProof, action string) error {
	output, err := command(ctx, "node", lab.home, action, lab.device, proof.Dataset)
	var actual Manifest
	if err != nil || json.Unmarshal([]byte(output), &actual) != nil || actual.SHA256 == "" || actual != Expected(proof.Dataset) {
		return fmt.Errorf("history %s failed", action)
	}
	if action == "seed" {
		proof.Seed = actual
	} else if actual != proof.Seed {
		return errors.New("history changed during measurement")
	}
	return nil
}

func (lab *Lab) checkpoint(ctx context.Context, action, dataset string) error {
	if _, err := command(ctx, "node", lab.home, action, lab.device, dataset); err != nil {
		return fmt.Errorf("home checkpoint %s failed", action)
	}
	return nil
}

func (lab *Lab) interact(ctx context.Context, start time.Time, dataset string, times *milestones) error {
	ctx, cancel := context.WithDeadline(ctx, start.Add(25*time.Second))
	defer cancel()
	if err := lab.checkpoint(ctx, "visible", dataset); err != nil {
		return err
	}
	times.Visible = time.Since(start)
	if err := lab.checkpoint(ctx, "open", dataset); err != nil {
		return err
	}
	times.Interactive = time.Since(start)
	if err := lab.checkpoint(ctx, "restore", dataset); err != nil {
		return err
	}
	times.Restored = time.Since(start)
	return ctx.Err()
}

func (lab *Lab) measureHome(ctx context.Context, raw, executable, bundle string, initial sampler.ProcessSample, proof *homeProof, start time.Time) ([]sample.Metric, error) {
	sameProcess := func() error {
		current, err := confirm(ctx, initial.PID, executable)
		if err != nil || current.StartTicks != initial.StartTicks {
			return errors.New("home process replaced")
		}
		return nil
	}
	if err := lab.interact(ctx, start, proof.Dataset, &proof.Restart); err != nil {
		return nil, err
	}
	points, err := collect(ctx, raw, start, initial, steady[:])
	if err != nil {
		return nil, err
	}
	if err := lab.checkpoint(ctx, "visible", proof.Dataset); err != nil {
		return nil, err
	}
	backgroundCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	state, err := command(backgroundCtx, "node", lab.home, "background", lab.device, proof.Dataset)
	cancel()
	var observation struct {
		State string `json:"state"`
		Count int    `json:"observations"`
	}
	if err != nil || json.Unmarshal([]byte(state), &observation) != nil ||
		(observation.State != "runningBackground" && observation.State != "runningBackgroundSuspended") || observation.Count < 1 || observation.Count > 10 {
		return nil, errors.New("home background state not confirmed")
	}
	proof.State, proof.Checks = observation.State, observation.Count
	if err := sameProcess(); err != nil {
		return nil, err
	}
	proof.Background = true
	resume := time.Now()
	output, err := lab.launch(ctx, bundle)
	if err != nil || output != fmt.Sprintf("%s: %d", bundle, initial.PID) {
		return nil, errors.New("resume did not return original PID")
	}
	if err := lab.interact(ctx, resume, proof.Dataset, &proof.Resume); err != nil {
		return nil, err
	}
	if err := sameProcess(); err != nil {
		return nil, err
	}
	if err := lab.fixture(ctx, proof, "verify"); err != nil {
		return nil, err
	}
	if err := checkHost(ctx); err != nil {
		return nil, err
	}
	proof.Verified = true
	return homeMetrics(initial, points, proof)
}

func MetricNames(id string) []string {
	if Sync(id) {
		return []string{"delivery_ms", "idle_cpu_pct", "sync_cpu_pct", "recovery_cpu_pct", "baseline_mib", "observed_peak_mib", "recovered_mib", "growth_mib", "idle_window_ms", "sync_window_ms", "recovery_window_ms"}
	}
	if Action(id) != "" {
		if Android(id) {
			return []string{"rendered_frames", "janky_pct", "frame_p50_ms"}
		}
		return []string{"rendered_frames", "hitch_ms_per_second"}
	}
	if Android(id) {
		return []string{"package_pss_30_35s", "ui_pss_30_35s", "sync_pss_30_35s"}
	}
	if id == ID {
		return Names()
	}
	return []string{"restart_visible_ms", "restart_interactive_ms", "resume_visible_ms", "resume_interactive_ms", "phys_footprint_30_35s", "rss_30_35s"}
}

func homeMetrics(initial sampler.ProcessSample, points []point, proof *homeProof) ([]sample.Metric, error) {
	if len(points) != len(steady) || !proof.Background || !proof.Verified {
		return nil, errors.New("incomplete home observations")
	}
	names := MetricNames(Empty)
	var result []sample.Metric
	for _, times := range []milestones{proof.Restart, proof.Resume} {
		if times.Visible <= 0 || times.Interactive <= times.Visible || times.Restored <= times.Interactive || times.Restored >= 25*time.Second {
			return nil, errors.New("invalid home checkpoints")
		}
		for _, elapsed := range []time.Duration{times.Visible, times.Interactive} {
			result = append(result, sample.Metric{Name: names[len(result)], Value: elapsed.Seconds() * 1000, Unit: "ms"})
		}
	}
	var footprint, rss []uint64
	for index, item := range points {
		if !item.valid(initial, steady[index]) {
			return nil, errors.New("invalid steady sample")
		}
		footprint = append(footprint, item.Footprint)
		rss = append(rss, item.RSS)
	}
	for _, values := range [][]uint64{footprint, rss} {
		slices.Sort(values)
		median := (float64(values[2]) + float64(values[3])) / 2
		result = append(result, sample.Metric{Name: names[len(result)], Unit: "MiB", Value: median / (1 << 20)})
	}
	return result, nil
}

package servicebench

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/uniclipboard/unic/e2e/realconfig"
	"github.com/uniclipboard/unic/tools/bench/internal/sample"
)

func deviceDependencies(path string) ([]string, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("provide --inventory with distinct devices")
	}
	lab, err := realconfig.Benchmark(path, false)
	if err != nil {
		return nil, err
	}
	var deps []string
	for _, n := range lab.Nodes {
		if n.Transport == "ssh" && !slices.Contains(deps, "ssh") {
			deps = append(deps, "ssh", "scp")
		}
		if n.Transport == "parallels" && !slices.Contains(deps, "prlctl") {
			deps = append(deps, "prlctl")
		}
	}
	slices.Sort(deps)
	return deps, nil
}

func (r run) sync(ctx context.Context, id, inventory string) (metrics []sample.Metric, err error) {
	local := id == "sync.local"
	tmp, err := os.MkdirTemp("", "bench-controller-")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(tmp)) }()
	if local {
		inventory = filepath.Join(r.root, "tools", "bench", "engine", "local.toml")
	} else if !filepath.IsAbs(inventory) || filepath.Base(inventory) != "lab.toml" {
		return nil, errors.New("expected a frozen device inventory")
	}
	program := filepath.Join(r.out, "controller")
	if runtime.GOOS == "windows" {
		program += ".exe"
	}
	if err := r.command(ctx, nil, "go", "build", "-mod=readonly", "-o", program, "./e2e/real"); err != nil {
		return nil, err
	}
	dir := filepath.Join(tmp, "run")
	args := []string{"run", "--benchmark", "--suite", "sync", "--lab", inventory, "--source", r.root, "--out", dir}
	if local {
		args = append(args, "--allow-shared-hosts")
	}
	runErr := r.command(ctx, nil, program, args...)
	// Publish only public evidence, even after interruption or cleanup failure.
	dest := filepath.Join(r.out, "sync", "public")
	copyErr := os.CopyFS(dest, os.DirFS(filepath.Join(dir, "public")))
	manifest := filepath.Join(dest, "manifest.json")
	if runErr != nil && copyErr == nil {
		var receipt struct{ Failure string }
		if read(manifest, &receipt) == nil {
			stage, _, _ := strings.Cut(receipt.Failure, ":")
			switch stage {
			case "pair_export", "pair_submit", "pair_approve_issuer", "pair_approve_joiner":
				return nil, fmt.Errorf("%w (%s)", runErr, stage)
			}
		}
	}
	if runErr != nil || copyErr != nil {
		return nil, errors.Join(runErr, copyErr)
	}
	return syncMetrics(manifest, local)
}

func syncMetrics(path string, local bool) ([]sample.Metric, error) {
	var receipt struct {
		Mode, Status string
		Removed      bool `json:"controller_private_removed"`
		Unchanged    bool `json:"snapshot_unchanged"`
		Shared       bool `json:"shared_host_control"`
		Machines     int  `json:"distinct_machine_identities"`
		Planned      int  `json:"planned_measurements"`
		Nodes        []struct {
			Name    string
			Machine string `json:"run_scoped_machine_identity"`
		}
		Samples []struct {
			Scenario, Kind, Sender, Receiver string
			Round                            int
			Size                             int64    `json:"nominal_size"`
			Count                            int      `json:"delivery_count"`
			Verified                         bool     `json:"hash_verified"`
			Estimate                         *float64 `json:"receive_estimate_ms"`
			Uncertainty                      *float64 `json:"uncertainty_ms"`
			Duration                         float64  `json:"verified_ms"`
			Submit                           float64  `json:"submit_ms"`
		}
	}
	if err := read(path, &receipt); err != nil {
		return nil, err
	}
	if receipt.Mode != "run" || receipt.Status != "passed" || !receipt.Removed || !receipt.Unchanged || receipt.Shared != local || receipt.Planned < 2 || len(receipt.Samples) != receipt.Planned {
		return nil, errors.New("incomplete sync receipt")
	}
	names, machines := map[string]bool{}, map[string]bool{}
	for _, node := range receipt.Nodes {
		if node.Machine == "" || names[node.Name] {
			return nil, errors.New("missing sync identity")
		}
		machines[node.Machine] = true
		names[node.Name] = true
	}
	want := len(names)
	if local {
		want = 1
	}
	if len(names) < 2 || len(machines) != want || receipt.Machines != want {
		return nil, errors.New("unexpected sync machine identities")
	}
	var metrics []sample.Metric
	for _, s := range receipt.Samples {
		if !s.Verified || s.Round != 1 || s.Count != 1 || !names[s.Sender] || !names[s.Receiver] || s.Sender == s.Receiver || s.Estimate == nil || s.Uncertainty == nil || *s.Uncertainty < 0 || s.Duration <= 0 || s.Submit <= 0 {
			return nil, errors.New("incomplete sync verification or calibration")
		}
		prefix := fmt.Sprintf("%s_%s_%s_%s_%d_", s.Sender, s.Receiver, s.Scenario, s.Kind, s.Size)
		metrics = append(metrics,
			sample.Metric{Name: prefix + "receive_estimate_ms", Unit: "ms", Value: *s.Estimate},
			sample.Metric{Name: prefix + "uncertainty_ms", Unit: "ms", Value: *s.Uncertainty},
			sample.Metric{Name: prefix + "verified_ms", Unit: "ms", Value: s.Duration},
			sample.Metric{Name: prefix + "submit_ms", Unit: "ms", Value: s.Submit})
	}
	return metrics, nil
}

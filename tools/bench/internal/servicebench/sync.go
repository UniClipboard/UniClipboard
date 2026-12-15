package servicebench

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/uniclipboard/unic/tools/bench/internal/sample"
)

const localLab = `version = 1
[nodes.a]
transport = "local"
[nodes.b]
transport = "local"
[suite]
repetitions = 1
scenarios = ["pairwise"]
text_bytes = [1024]
png_pixels = []
html_bytes = []
file_bytes = []
`

var label = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,31}$`)

func deviceLab(path string) ([]byte, []string, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, nil, errors.New("provide --inventory with distinct devices")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, errors.New("cannot read device inventory")
	}
	var lab struct {
		Version int
		Nodes   map[string]struct{ Transport, Host, VM string }
		Suite   map[string]any
	}
	md, err := toml.Decode(string(data), &lab)
	if err != nil || lab.Version != 1 || len(lab.Nodes) < 2 || len(md.Undecoded()) != 0 {
		return nil, nil, errors.New("expected a version 1 lab with at least two devices")
	}
	seen := map[string]bool{}
	for name, n := range lab.Nodes {
		valid := label.MatchString(name)
		switch n.Transport {
		case "local":
			valid = valid && n.Host == "" && n.VM == ""
		case "ssh":
			valid = valid && n.VM == "" && n.Host != "" && !strings.HasPrefix(n.Host, "-") && !strings.ContainsAny(n.Host, " \t\r\n\x00")
		case "parallels":
			valid = valid && n.Host == "" && n.VM != "" && !strings.HasPrefix(n.VM, "-") && !strings.ContainsAny(n.VM, "\r\n\x00")
		default:
			valid = false
		}
		key := n.Transport + ":" + n.Host + n.VM
		if !valid || seen[key] {
			return nil, nil, errors.New("invalid or duplicate device endpoint in inventory")
		}
		seen[key] = true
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
	return data, deps, nil
}

// The enclosing runner has already frozen this source tree. Bind the real
// controller's normal exit-time snapshot check to that same tree. A checkout
// still goes through the controller's Git capture.
const frozenSource = `c.snapshot = c.source
 source := sourceIdentity{Files:map[string]string{}}
 err := filepath.WalkDir(c.source,func(path string, entry os.DirEntry, err error) error {
  if err != nil || entry.IsDir(){return err}
  if err=ctx.Err();err!=nil{return err}
  if !entry.Type().IsRegular(){return errors.New("unexpected frozen source entry")}
  name,err:=filepath.Rel(c.source,path)
  if err!=nil{return err}
  data,err:=os.ReadFile(path)
  if err!=nil{return err}
  source.Files[filepath.ToSlash(name)]=digest(data)
  return nil
 })`

func (r run) sync(ctx context.Context, id, inventory string) ([]sample.Metric, error) {
	local := id == "sync.local"
	data := []byte(localLab)
	if !local {
		var err error
		data, _, err = deviceLab(inventory)
		if err != nil {
			return nil, err
		}
	}
	// Keep aliases and connection details out of the run artifacts.
	f, err := os.CreateTemp("", "bench-lab-*.toml")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(data)
	if err := errors.Join(err, f.Close()); err != nil {
		return nil, err
	}
	edits := [][2]string{{"names := labels(cfg)", "cfg.Suite.Repetitions = 1\n names := labels(cfg)"}}
	if _, err = os.Stat(filepath.Join(r.root, ".git")); os.IsNotExist(err) {
		edits = append(edits, [2]string{`c.snapshot = filepath.Join(c.private, "source")
	fmt.Println("SNAPSHOT freezing build inputs")
	source, err := freezeSource(ctx, c.source, c.snapshot)`, frozenSource})
	}
	overlay, err := r.overlay("e2e/real/main.go", edits...)
	if err != nil {
		return nil, err
	}
	program := filepath.Join(r.out, "controller")
	if runtime.GOOS == "windows" {
		program += ".exe"
	}
	if err := r.command(ctx, nil, "go", "build", "-mod=readonly", overlay, "-o", program, "./e2e/real"); err != nil {
		return nil, err
	}
	dir := filepath.Join(r.out, "sync")
	args := []string{"run", "--suite", "sync", "--lab", f.Name(), "--source", r.root, "--out", dir}
	if local {
		args = append(args, "--allow-shared-hosts")
	}
	if err := r.command(ctx, nil, program, args...); err != nil {
		return nil, err
	}
	return syncMetrics(filepath.Join(dir, "public", "manifest.json"), local)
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
		prefix := fmt.Sprintf("%s_%s_%d_", s.Scenario, s.Kind, s.Size)
		metrics = append(metrics,
			sample.Metric{Name: prefix + "receive_estimate_ms", Unit: "ms", Value: *s.Estimate},
			sample.Metric{Name: prefix + "uncertainty_ms", Unit: "ms", Value: *s.Uncertainty},
			sample.Metric{Name: prefix + "verified_ms", Unit: "ms", Value: s.Duration},
			sample.Metric{Name: prefix + "submit_ms", Unit: "ms", Value: s.Submit})
	}
	return metrics, nil
}

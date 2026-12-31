package servicebench

import (
	"context"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/tools/bench/internal/fixture"
	"github.com/uniclipboard/unic/tools/bench/internal/report"
	"github.com/uniclipboard/unic/tools/bench/internal/sample"
	"github.com/uniclipboard/unic/tools/bench/internal/sampler"
	"github.com/uniclipboard/unic/tools/bench/internal/scenarios"
)

const (
	budgetBytes    = report.ServiceLimit
	startupSamples = 6
	queryCount     = 3
	settleDelay    = 30 * time.Second
	settleSamples  = 5
)

type measurement struct {
	Phase          string `json:"phase"`
	ElapsedMS      int64  `json:"elapsed_ms"`
	FootprintBytes uint64 `json:"footprint_bytes"`
	CPUTotalNS     uint64 `json:"cpu_total_ns"`
	LifetimePeak   uint64 `json:"lifetime_peak_bytes"`
}

type receipt struct {
	Status            string        `json:"status"`
	Error             string        `json:"error,omitempty"`
	OS                string        `json:"os"`
	Arch              string        `json:"arch"`
	SourceRevision    string        `json:"source_revision,omitempty"`
	SourceModified    bool          `json:"source_modified"`
	BinarySHA256      string        `json:"binary_sha256,omitempty"`
	PID               int           `json:"pid,omitempty"`
	BudgetBytes       uint64        `json:"budget_bytes"`
	Segments          int           `json:"segments"`
	SamplesPerSegment int           `json:"samples_per_segment"`
	FixtureBytes      int64         `json:"fixture_bytes"`
	QueryMS           []int64       `json:"query_ms"`
	StartupMaxBytes   uint64        `json:"startup_max_bytes"`
	SettledMaxBytes   uint64        `json:"settled_max_bytes"`
	Memory            []measurement `json:"memory"`
}

// The gate runs the original production pair and a separate instrumented hub.
// Collect every window before the unified reporter evaluates the candidate.
func (r run) memoryGate(ctx context.Context, id string) (metrics []sample.Metric, err error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Minute)
	defer cancel()
	bin, err := os.MkdirTemp("", "unic-memory-")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(bin)) }()
	build := func(args ...string) error {
		return r.command(ctx, []string{"CGO_ENABLED=0"}, "go", append([]string{"build", "-mod=readonly", "-trimpath", "-buildvcs=false", "-ldflags=-s -w"}, args...)...)
	}
	if err := build("-o", bin+string(filepath.Separator), "./app/service/cmd/unic", "./app/service/cmd/unicd"); err != nil {
		return nil, err
	}
	if id != "service.audit-memory" {
		if err := build("-tags", "unic_e2e,bench_probe", "-o", filepath.Join(bin, "Probe.app", "Contents", "MacOS", "unicd"), "./app/service/cmd/unicd"); err != nil {
			return nil, err
		}
	}
	if id == "service.reconnect" {
		return r.reconnect(ctx, bin, r.out)
	}
	a := newReceipt()
	auditErr := measureAudit(ctx, bin, &a)
	switch {
	case auditErr != nil:
		a.Error = "audit measurement failed"
		auditErr = errors.New(a.Error)
	case max(a.StartupMaxBytes, a.SettledMaxBytes) >= budgetBytes:
		a.Error = "audit footprint at or above limit"
	default:
		a.Status = "pass"
	}

	err = errors.Join(auditErr, writeReceipt(r.out, a))
	metrics = []sample.Metric{peak("startup", a.StartupMaxBytes), peak("after_audit", a.SettledMaxBytes)}
	if id == "service.audit-memory" {
		return metrics, err
	}
	pair, pairErr := r.pairedMemory(ctx, bin, filepath.Join(r.out, "paired"))
	hub, hubErr := r.reconnect(ctx, bin, filepath.Join(r.out, "reconnect"))
	return append(append(metrics, pair...), hub...), errors.Join(err, pairErr, hubErr)
}

func peak(window string, value uint64) sample.Metric {
	return sample.Metric{Name: window + "_peak_bytes", Unit: "bytes", Value: float64(value)}
}

func measureAudit(ctx context.Context, binDir string, r *receipt) (err error) {
	unicd := filepath.Join(binDir, "unicd")
	if err := identifyBinary(unicd, r, ""); err != nil {
		return err
	}
	p, err := fixture.InitProfile(ctx, fixture.ProfileOptions{
		UnicBin: filepath.Join(binDir, "unic"), UnicdBin: unicd,
	})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, p.Cleanup()) }()
	for _, item := range os.Environ() {
		key, _, _ := strings.Cut(item, "=")
		if strings.HasPrefix(key, "UNIC_") {
			p.StripEnvKeys = append(p.StripEnvKeys, key)
		}
	}
	p.StripEnvKeys = append(p.StripEnvKeys, "GOGC", "GOMEMLIMIT", "GODEBUG", "GOMAXPROCS")
	if err := p.EnableAudit(); err != nil {
		return err
	}
	p.ExtraEnv = []string{"UNIC_RENDEZVOUS_URL=http://127.0.0.1:1"}
	r.FixtureBytes, err = seedAudit(ctx, p.HomeDir)
	if err != nil {
		return fmt.Errorf("seed audit fixture: %w", err)
	}

	started := time.Now()
	r.PID, err = p.StartDaemon(ctx)
	if err != nil {
		return err
	}
	if err := r.sample("ready", started); err != nil {
		return err
	}
	r.StartupMaxBytes = r.Memory[len(r.Memory)-1].FootprintBytes
	for range startupSamples {
		if err := wait(ctx, time.Second); err != nil {
			return err
		}
		if err := r.sample("startup_idle", started); err != nil {
			return err
		}
		r.StartupMaxBytes = max(r.StartupMaxBytes, r.Memory[len(r.Memory)-1].FootprintBytes)
	}
	if err := queryAudit(ctx, api.NewClient(p.SocketPath), r, started); err != nil {
		return err
	}
	if err := wait(ctx, settleDelay); err != nil {
		return err
	}
	for i := range settleSamples {
		if i > 0 {
			if err := wait(ctx, time.Second); err != nil {
				return err
			}
		}
		if err := r.sample("settled", started); err != nil {
			return err
		}
		r.SettledMaxBytes = max(r.SettledMaxBytes, r.Memory[len(r.Memory)-1].FootprintBytes)
	}
	return nil
}

func (r run) pairedMemory(ctx context.Context, binDir, output string) ([]sample.Metric, error) {
	rep, err := runImages(ctx, scenarios.Options{
		RepoRoot:    r.root,
		Suite:       []string{scenarios.ScenarioUnicdImagePaired},
		Track:       scenarios.TrackProduction,
		Profile:     scenarios.ProfileDefault,
		Repetitions: 1,
		OutputDir:   output,
		Binaries: scenarios.Binaries{
			Unic:  filepath.Join(binDir, "unic"),
			Unicd: filepath.Join(binDir, "unicd"),
		},
	})
	if err != nil {
		return nil, err
	}
	sc := rep.Scenarios[0]
	var metrics []sample.Metric
	for _, phase := range sc.Phases {
		if phase.Phase != "connected_idle" && phase.Phase != "settle_30_50" && phase.Phase != "send" && phase.Phase != "settle_0_30" {
			continue
		}
		for _, role := range []string{"sender", "receiver"} {
			stats := phase.ByRole["unicd-"+role].PrimaryMemoryBytes
			if len(phase.MissingRoles) != 0 || stats.Count == 0 || stats.Count != phase.SampleCount || stats.Min <= 0 {
				return nil, errors.New("missing paired footprint samples")
			}
			metrics = append(metrics, peak(phase.Phase+"_"+role, uint64(stats.Max)))
		}
	}
	return metrics, nil
}

func queryAudit(ctx context.Context, client *api.Client, r *receipt, started time.Time) error {
	for i := range queryCount {
		began := time.Now()
		result, err := client.GetAuditPluginPerf(ctx, engineapi.AuditPluginPerfQuery{Window: "7d", Runtime: "all"})
		if err != nil {
			return fmt.Errorf("audit performance query %d: %w", i+1, err)
		}
		r.QueryMS = append(r.QueryMS, time.Since(began).Milliseconds())
		if result.Window != "7d" || len(result.TimestampsMs) == 0 {
			return errors.New("audit performance query did not return the seeded window")
		}
		for segment := range auditSegments {
			if !slices.ContainsFunc(result.Plugins, func(row engineapi.AuditPluginPerfSeries) bool {
				return row.ID == markerID(segment) && row.PeakCPUPercent == 1
			}) {
				return fmt.Errorf("audit performance query %d missing sample from segment %d", i+1, segment)
			}
		}
		if err := r.sample("query", started); err != nil {
			return err
		}
	}
	return nil
}

func (r *receipt) sample(phase string, started time.Time) error {
	s, err := sampler.SampleProcess(r.PID)
	if err != nil {
		return fmt.Errorf("measure %s footprint: %w", phase, err)
	}
	if s.PhysFootprintBytes == 0 {
		return fmt.Errorf("missing %s physical footprint", phase)
	}
	r.Memory = append(r.Memory, measurement{
		Phase: phase, ElapsedMS: time.Since(started).Milliseconds(),
		CPUTotalNS: s.CPUTotalNS, FootprintBytes: s.PhysFootprintBytes, LifetimePeak: s.LifetimeMaxPhysFootprintBytes,
	})
	return nil
}

func wait(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func identifyBinary(path string, r *receipt, wantTags string) error {
	info, err := buildinfo.ReadFile(path)
	if err != nil {
		return err
	}
	if info.Path != "github.com/uniclipboard/unic/app/service/cmd/unicd" {
		return fmt.Errorf("unexpected daemon package %q", info.Path)
	}
	var tags string
	for _, setting := range info.Settings {
		switch setting.Key {
		case "-tags":
			tags = setting.Value
		case "-race":
			if setting.Value != "" && setting.Value != "false" {
				return fmt.Errorf("daemon has instrumentation: %s=%s", setting.Key, setting.Value)
			}
		case "vcs.revision":
			r.SourceRevision = setting.Value
		case "vcs.modified":
			r.SourceModified = setting.Value == "true"
		}
	}
	if tags != wantTags {
		return fmt.Errorf("unexpected daemon tags %q, expected %q", tags, wantTags)
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil {
		return err
	}
	r.BinarySHA256 = hex.EncodeToString(hash.Sum(nil))
	return nil
}

func writeReceipt(dir string, r any) error {
	raw, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	const name = "report.json"
	if err := os.WriteFile(filepath.Join(dir, name), append(raw, '\n'), 0o600); err != nil {
		return err
	}
	_, err = report.WriteSHA256SUMS(dir, name)
	return err
}

func newReceipt() receipt {
	return receipt{
		Status: "fail", OS: runtime.GOOS, Arch: runtime.GOARCH, BudgetBytes: budgetBytes,
		Segments: auditSegments, SamplesPerSegment: samplesPerSegment,
	}
}

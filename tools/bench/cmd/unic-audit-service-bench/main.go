// unic-audit-service-bench compares real unicd processes on isolated profiles.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/tools/bench/internal/fixture"
	"github.com/uniclipboard/unic/tools/bench/internal/sampler"
)

const (
	sampleInterval = 100 * time.Millisecond
	payloadBytes   = 1024
)

type workload struct {
	Rounds       int           `json:"rounds"`
	Submissions  int           `json:"submissions_per_arm"`
	Rate         int           `json:"target_submissions_per_second"`
	Warmup       time.Duration `json:"warmup_ns"`
	Idle         time.Duration `json:"idle_ns"`
	Recovery     time.Duration `json:"recovery_ns"`
	QueryRepeats int           `json:"query_repeats"`
	SampleEvery  time.Duration `json:"target_sample_interval_ns"`
	PayloadBytes int           `json:"text_bytes"`
}

type binary struct {
	Path      string               `json:"path"`
	SHA256    string               `json:"sha256"`
	BuildInfo *buildinfo.BuildInfo `json:"build_info"`
}

type arm struct {
	Name   string `json:"name"`
	CLI    binary `json:"cli"`
	Daemon binary `json:"daemon"`
}

type report struct {
	SchemaVersion int              `json:"schema_version"`
	StartedUTC    time.Time        `json:"started_utc"`
	Host          sampler.HostInfo `json:"host"`
	Workload      workload         `json:"workload"`
	Arms          []arm            `json:"arms"`
	Runs          []result         `json:"runs"`
}

type result struct {
	Arm            string                      `json:"arm"`
	Round          int                         `json:"round"`
	PID            int                         `json:"pid,omitempty"`
	Error          string                      `json:"error,omitempty"`
	Phases         []phase                     `json:"phases"`
	Submissions    []observation               `json:"submissions"`
	SubmitMS       sampler.MetricStats         `json:"submit_ms"`
	SubmitLagMS    sampler.MetricStats         `json:"submit_start_lag_ms"`
	HistoryCount   int                         `json:"history_count"`
	AuditTraces    int                         `json:"audit_traces"`
	AuditStatus    engineapi.AuditAvailability `json:"audit_status"`
	AuditLiveBytes map[string]int64            `json:"audit_live_bytes"`
	AuditStopBytes map[string]int64            `json:"audit_after_stop_bytes"`
	AuditListMS    []float64                   `json:"audit_list_ms"`
	AuditDetailMS  []float64                   `json:"audit_detail_ms"`
}

type phase struct {
	Samples    []sampler.GroupSample `json:"samples"`
	Summary    sampler.PhaseSummary  `json:"summary"`
	IntervalMS sampler.MetricStats   `json:"sample_interval_ms"`
}

type observation struct {
	HistoryID string  `json:"history_id"`
	LatencyMS float64 `json:"latency_ms"`
	LagMS     float64 `json:"start_lag_ms"`
}

func main() {
	w := workload{SampleEvery: sampleInterval, PayloadBytes: payloadBytes}
	var baselineDir, currentDir, offPath, output string
	currentOnly := flag.Bool("current-only", false, "measure only the current audit-enabled daemon")
	flag.StringVar(&baselineDir, "baseline-bin", "", "directory with pre-Audit unic and unicd")
	flag.StringVar(&currentDir, "current-bin", "", "directory with current production unic and unicd")
	flag.StringVar(&offPath, "audit-off", "", "current unicd built with the audit-disabled overlay")
	flag.StringVar(&output, "output", "", "new artifact directory")
	flag.IntVar(&w.Rounds, "rounds", 3, "number of repetitions per arm")
	flag.IntVar(&w.Submissions, "submissions", 400, "distinct text submissions per arm")
	flag.IntVar(&w.Rate, "rate", 20, "target submissions per second, one request at a time")
	flag.DurationVar(&w.Warmup, "warmup", 10*time.Second, "settling time after service readiness")
	flag.DurationVar(&w.Idle, "idle", 8*time.Second, "idle sample duration before load")
	flag.DurationVar(&w.Recovery, "recovery", 8*time.Second, "sample duration after load")
	flag.IntVar(&w.QueryRepeats, "queries", 50, "repetitions of Audit list and detail after recovery")
	flag.Parse()
	validArms := baselineDir != "" && offPath != ""
	if *currentOnly {
		validArms = baselineDir == "" && offPath == ""
	}
	if flag.NArg() != 0 || !validArms || currentDir == "" || output == "" ||
		w.Rounds < 1 || w.Submissions < 1 || w.Rate < 1 || w.Rate > 10000 || w.Warmup < 0 ||
		w.Idle < sampleInterval || w.Recovery < sampleInterval || w.QueryRepeats < 1 {
		flag.Usage()
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, w, baselineDir, currentDir, offPath, output)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "audit benchmark failed")
		os.Exit(1)
	}
}

func run(ctx context.Context, w workload, baselineDir, currentDir, offPath, output string) error {
	rep := report{SchemaVersion: 1, StartedUTC: time.Now().UTC(), Host: sampler.CollectHostInfo(ctx), Workload: w}
	type armSpec struct{ name, cli, daemon string }
	var specs []armSpec
	if baselineDir != "" {
		specs = append(specs,
			armSpec{"pre-audit", filepath.Join(baselineDir, "unic"), filepath.Join(baselineDir, "unicd")},
			armSpec{"current-off", filepath.Join(currentDir, "unic"), offPath})
	}
	specs = append(specs, armSpec{"current-on", filepath.Join(currentDir, "unic"), filepath.Join(currentDir, "unicd")})
	for _, spec := range specs {
		cli, err := identifyBinary(spec.cli)
		if err != nil {
			return err
		}
		daemon, err := identifyBinary(spec.daemon)
		if err != nil {
			return err
		}
		rep.Arms = append(rep.Arms, arm{Name: spec.name, CLI: cli, Daemon: daemon})
	}
	if err := verifyDaemonBuildSettings(rep.Arms); err != nil {
		return err
	}
	if err := os.Mkdir(output, 0o700); err != nil {
		return fmt.Errorf("create new artifact directory: %w", err)
	}
	for round := range w.Rounds {
		for i := range rep.Arms {
			a := rep.Arms[(round+i)%len(rep.Arms)]
			r := result{Arm: a.Name, Round: round + 1}
			runErr := measureArm(ctx, a, w, &r)
			if runErr != nil {
				r.Error = "audit measurement or verification failed"
			}
			rep.Runs = append(rep.Runs, r)
			if err := writeReport(output, rep); err != nil {
				return errors.Join(runErr, err)
			}
			if runErr != nil {
				return fmt.Errorf("round %d %s: %w", r.Round, a.Name, runErr)
			}
		}
	}
	return nil
}

func identifyBinary(path string) (binary, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return binary{}, err
	}
	f, err := os.Open(path)
	if err != nil {
		return binary{}, err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return binary{}, err
	}
	b, err := buildinfo.Read(f)
	if err != nil {
		return binary{}, fmt.Errorf("go build identity for %s: %w", path, err)
	}
	return binary{Path: path, SHA256: hex.EncodeToString(h.Sum(nil)), BuildInfo: b}, nil
}

func verifyDaemonBuildSettings(arms []arm) error {
	settings := make([]map[string]string, len(arms))
	keys := make(map[string]struct{})
	for i, a := range arms {
		info := a.Daemon.BuildInfo
		settings[i] = map[string]string{"GoVersion": info.GoVersion}
		for _, s := range info.Settings {
			if s.Key == "vcs" || strings.HasPrefix(s.Key, "vcs.") {
				continue
			}
			settings[i][s.Key] = s.Value
		}
		for key := range settings[i] {
			keys[key] = struct{}{}
		}
	}
	var differences []string
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		want, present := settings[0][key]
		for i := 1; i < len(settings); i++ {
			value, found := settings[i][key]
			if value != want || found != present {
				differences = append(differences, fmt.Sprintf(
					"%s %s=%q (present=%t); %s %s=%q (present=%t)",
					arms[0].Name, key, want, present, arms[i].Name, key, value, found))
			}
		}
	}
	if len(differences) != 0 {
		return fmt.Errorf("daemon build settings differ:\n%s", strings.Join(differences, "\n"))
	}
	return nil
}

func writeReport(output string, r report) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	dst := filepath.Join(output, "service-report.json")
	if err := os.WriteFile(dst+".tmp", append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(dst+".tmp", dst)
}

func measureArm(ctx context.Context, a arm, w workload, r *result) (err error) {
	p, err := fixture.InitProfile(ctx, fixture.ProfileOptions{UnicBin: a.CLI.Path, UnicdBin: a.Daemon.Path})
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, p.StopDaemon(context.Background()))
		err = errors.Join(err, p.Cleanup())
	}()
	if a.Name == "current-on" {
		if err := p.EnableAudit(); err != nil {
			return err
		}
	}
	p.ExtraEnv = []string{"UNIC_RENDEZVOUS_URL=http://127.0.0.1:1"}
	r.PID, err = p.StartDaemon(ctx)
	if err != nil {
		return err
	}
	client := api.NewClient(p.SocketPath)
	if err := waitUntil(ctx, time.Now().Add(w.Warmup)); err != nil {
		return err
	}
	collect := func(name string, work func(context.Context) error) error {
		result, err := measurePhase(ctx, r.PID, name, work)
		r.Phases = append(r.Phases, result)
		return err
	}
	if err := collect("idle", func(ctx context.Context) error {
		return waitUntil(ctx, time.Now().Add(w.Idle))
	}); err != nil {
		return err
	}
	err = collect("submission", func(ctx context.Context) error {
		observations, err := submit(ctx, client, w)
		r.Submissions = observations
		return err
	})
	var latencies, lags []float64
	for _, obs := range r.Submissions {
		latencies = append(latencies, obs.LatencyMS)
		lags = append(lags, obs.LagMS)
	}
	r.SubmitMS = sampler.SummarizeValues(latencies)
	r.SubmitLagMS = sampler.SummarizeValues(lags)
	if err != nil {
		return err
	}
	if err := collect("recovery", func(ctx context.Context) error {
		return waitUntil(ctx, time.Now().Add(w.Recovery))
	}); err != nil {
		return err
	}
	verifyCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := verifyArm(verifyCtx, a.Name, client, r, w.QueryRepeats); err != nil {
		return err
	}
	r.AuditLiveBytes, err = auditFiles(p.HomeDir)
	if err != nil {
		return err
	}
	if err := p.StopDaemon(ctx); err != nil {
		return err
	}
	r.AuditStopBytes, err = auditFiles(p.HomeDir)
	if err != nil {
		return err
	}
	if _, found := r.AuditStopBytes["audit-catalog.sqlite"]; found != (a.Name == "current-on") {
		return errors.New("audit catalogue presence differs from the expected audit mode")
	}
	return nil
}

func measurePhase(ctx context.Context, pid int, name string, work func(context.Context) error) (phase, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var out phase
	roles := []string{"unicd"}
	pids := map[string]int{"unicd": pid}
	started := time.Now()
	sample := func() error {
		s, err := sampler.SampleGroup(len(out.Samples), name, time.Since(started).Seconds(), pids, roles)
		out.Samples = append(out.Samples, s)
		return err
	}
	if err := sample(); err != nil {
		return out, err
	}
	done := make(chan error, 1)
	go func() { done <- work(ctx) }()
	ticker := time.NewTicker(sampleInterval)
	defer ticker.Stop()
	for {
		select {
		case err := <-done:
			err = errors.Join(err, sample())
			out.Summary = sampler.SummarizePhase(name, out.Samples, roles, 0, 0)
			var intervals []float64
			for i := 1; i < len(out.Samples); i++ {
				intervals = append(intervals, 1000*(out.Samples[i].ElapsedSec-out.Samples[i-1].ElapsedSec))
			}
			out.IntervalMS = sampler.SummarizeValues(intervals)
			return out, err
		case <-ticker.C:
			if err := sample(); err != nil {
				cancel()
				return out, errors.Join(err, <-done)
			}
		}
	}
}

func submit(ctx context.Context, c *api.Client, w workload) ([]observation, error) {
	out := make([]observation, 0, w.Submissions)
	period := time.Second / time.Duration(w.Rate)
	started := time.Now()
	template := bytes.Repeat([]byte("Audit benchmark synthetic text. "), payloadBytes)[:payloadBytes]
	for i := range w.Submissions {
		due := started.Add(time.Duration(i) * period)
		if err := waitUntil(ctx, due); err != nil {
			return out, err
		}
		content := bytes.Clone(template)
		copy(content, fmt.Appendf(nil, "%08d ", i))
		req := api.SubmitInput{
			RequestID: fmt.Sprintf("audit-bench-%06d", i),
			Snapshot: clip.Snapshot{Parts: []clip.Part{{
				Format: clip.Text,
				Data:   content,
			}}},
		}
		reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		begin := time.Now()
		res, err := c.Submit(reqCtx, req)
		if elapsed := time.Since(begin); err == nil && res.Phase == engineapi.SubmissionCommitted &&
			res.HistoryID != "" && res.SyncDisposition == engineapi.SyncDisabled {
			out = append(out, observation{string(res.HistoryID), millis(elapsed), millis(begin.Sub(due))})
		} else {
			cancel()
			return out, fmt.Errorf("submit %d: phase=%s sync=%s history=%q error=%w", i, res.Phase, res.SyncDisposition, res.HistoryID, err)
		}
		cancel()
	}
	return out, waitUntil(ctx, started.Add(time.Duration(w.Submissions)*period))
}

func waitUntil(ctx context.Context, deadline time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	d := time.Until(deadline)
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func millis(d time.Duration) float64 {
	return float64(d) / float64(time.Millisecond)
}

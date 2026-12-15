// Package enginebench runs one isolated Engine workload per invocation.
package enginebench

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/uniclipboard/unic/tools/bench/internal/sample"
)

const concurrent = "TestConcurrentCommitsKeepTheLimitAndNeverDuplicate"

// Missing checks only tools used by this local workload.
func Missing(id, _ string) []string {
	var missing []string
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		missing = append(missing, "Engine benchmarks require macOS or Linux")
	}
	tools := []string{"go"}
	if id == "engine.commit" {
		tools = append(tools, "ps", "/usr/bin/time")
	}
	for _, tool := range tools {
		if _, err := exec.LookPath(tool); err != nil {
			missing = append(missing, "missing executable: "+tool)
		}
	}
	if id == "engine.contention" && len(missing) == 0 {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := command(ctx, ".", "go", "tool", "-n", "pprof").Run(); err != nil {
			missing = append(missing, "go tool pprof unavailable")
		}
	}
	return missing
}

func command(ctx context.Context, dir, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(), "GOMAXPROCS=4", "GOFLAGS=", "GOWORK=off", "LC_ALL=C")
	if runtime.GOOS == "darwin" {
		cmd.Env = append(cmd.Env, "TMPDIR=/private/tmp")
	}
	return cmd
}

type run struct{ root, out, binary string }

func (r run) execute(ctx context.Context, log, dir, name string, args ...string) (string, error) {
	path := filepath.Join(r.out, log)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	cmd := command(ctx, dir, name, args...)
	cmd.Stdout, cmd.Stderr = f, f
	err = errors.Join(cmd.Run(), f.Close())
	if err != nil {
		return "", fmt.Errorf("see %s: %w", log, errors.Join(ctx.Err(), err))
	}
	data, err := os.ReadFile(path)
	return string(data), err
}

// Run returns raw observations. All profiles preserve the fixture's inner
// sample counts. The caller controls warm-up and repetition across processes.
func Run(ctx context.Context, root, out, id, binDir string) ([]sample.Metric, error) {
	var test string
	var extra []string
	switch id {
	case "engine.commit":
		test = "TestCommitProbe"
	case "engine.selection":
		test = "TestSelectionProbe"
	case "engine.subscription":
		extra = []string{"-test.bench=^BenchmarkSubscribeDevices$", "-test.benchtime=50x"}
	case "engine.retention":
		test = "TestRetentionProbe"
	case "engine.contention":
		test = concurrent
		extra = []string{"-test.count=3", "-test.mutexprofile=" + filepath.Join(out, "contention.mutex"), "-test.blockprofile=" + filepath.Join(out, "contention.block")}
	case "engine.lifecycle":
	default:
		return nil, fmt.Errorf("unknown Engine workload %q", id)
	}
	// Each source owns three binaries. The general Engine probe is shared by
	// commit, selection, subscription and contention. Never cache a process.
	binary := "engine"
	if id == "engine.lifecycle" || id == "engine.retention" {
		binary = id
	}
	r := run{root, out, filepath.Join(binDir, binary)}
	if _, err := os.Stat(r.binary); os.IsNotExist(err) {
		if err := os.MkdirAll(binDir, 0o700); err != nil {
			return nil, err
		}
		if err := r.build(ctx, id); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	if err := r.recordHash(); err != nil {
		return nil, err
	}
	return r.measure(ctx, id, test, extra)
}

func (r run) measure(ctx context.Context, id, test string, extra []string) ([]sample.Metric, error) {
	if id == "engine.lifecycle" {
		ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		log, err := r.execute(ctx, "reopen.log", r.root, r.binary)
		if err != nil {
			return nil, err
		}
		return lifecycle(log)
	}
	args := append([]string{"-test.v", "-test.timeout=150s", "-test.run=^" + test + "$"}, extra...)
	name := r.binary
	if id == "engine.commit" {
		flag := "-v"
		if runtime.GOOS == "darwin" {
			flag = "-l"
		}
		args = append([]string{flag, name}, args...)
		name = "/usr/bin/time"
	}
	log, err := r.execute(ctx, "measurement.log", filepath.Join(r.root, "engine"), name, args...)
	if err != nil {
		return nil, err
	}
	passes := 1
	if test == concurrent {
		passes = 3
	}
	if strings.Contains(log, "--- SKIP:") || (test != "" && strings.Count(log, "--- PASS: "+test+" ") != passes) {
		return nil, errors.New("skipped or incomplete Engine workload")
	}
	switch id {
	case "engine.commit":
		return commit(log)
	case "engine.retention":
		return retention(log)
	case "engine.selection":
		return allocations(log, false)
	case "engine.subscription":
		return allocations(log, true)
	case "engine.contention":
		return r.contention(ctx)
	default:
		return nil, fmt.Errorf("unknown Engine workload %q", id)
	}
}

func (r run) build(ctx context.Context, id string) error {
	var args []string
	if id == "engine.lifecycle" {
		src, err := r.copyFixture("lifecycle.go")
		if err != nil {
			return err
		}
		args = []string{"build", "-trimpath", "-o", r.binary, src}
	} else {
		pkg, spec, err := r.overlay(id)
		if err != nil {
			return err
		}
		args = []string{"test", "-c", "-trimpath", "-overlay", spec, "-o", r.binary, pkg}
	}
	if _, err := r.execute(ctx, "build.log", r.root, "go", args...); err != nil {
		return err
	}
	return nil
}

func (r run) recordHash() error {
	f, err := os.Open(r.binary)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(h, f)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(r.out, "binary.sha256"), fmt.Appendf(nil, "%x\n", h.Sum(nil)), 0o600)
}

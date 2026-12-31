// Package servicebench measures one service or synchronization workload.
package servicebench

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/uniclipboard/unic/tools/bench/internal/report"
	"github.com/uniclipboard/unic/tools/bench/internal/sample"
	"github.com/uniclipboard/unic/tools/bench/internal/scenarios"
)

// Missing performs local checks only. The controller checks machine identities
// on the workers before pairing any devices.
func Missing(id, inventory string) []string {
	tools := []string{"go"}
	var missing []string
	switch id {
	case report.ClipboardLatency:
		if runtime.GOOS != "darwin" {
			missing = append(missing, "named pasteboards require macOS")
		}
	case "service.idle", "service.image", "service.image-paired", "service.audit":
		if runtime.GOOS != "darwin" && (runtime.GOOS != "windows" || id == "service.audit") {
			missing = append(missing, "native service sampling requires macOS or Windows (audit requires macOS)")
		}
	case "service.lifecycle":
		if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
			missing = append(missing, "service lifecycle requires macOS or Linux")
		}
		tools = append(tools, "pgrep")
	case "sync.devices":
		deps, err := deviceDependencies(inventory)
		if err != nil {
			missing = append(missing, err.Error())
		}
		tools = append(tools, deps...)
	case "service.capture-memory", "service.auto-memory", "service.auto-soak":
		if runtime.GOOS == "linux" {
			tools = append(tools, "xvfb-run", "Xvfb", "xauth")
		}
	case "service.text-memory", "service.search-memory", "service.alloc-memory", "service.sync-memory", "service.sync-soak", "sync.local", "service.memory-gate", "service.audit-memory", "service.reconnect":
	default:
		return []string{"unknown service or sync scenario"}
	}
	for _, tool := range tools {
		if _, err := exec.LookPath(tool); err != nil {
			missing = append(missing, "missing executable: "+tool)
		}
	}
	return missing
}

type run struct{ root, out, profile string }

// Run executes a single workload in a fresh directory owned by the caller.
func Run(ctx context.Context, root, out, id, profile, inventory string) ([]sample.Metric, error) {
	if profile != "quick" && profile != "standard" && profile != "soak" {
		return nil, errors.New("invalid measurement profile")
	}
	if missing := Missing(id, inventory); len(missing) > 0 {
		return nil, errors.New(strings.Join(missing, ", "))
	}
	r := run{root, out, profile}
	switch id {
	case "service.capture-memory":
		return r.captureMemory(ctx)
	case "service.alloc-memory":
		return r.allocationMemory(ctx)
	case report.ClipboardLatency:
		return r.clipboardLatency(ctx)
	case "service.memory-gate", "service.audit-memory", "service.reconnect":
		return r.memoryGate(ctx, id)
	case "sync.local", "sync.devices":
		return r.sync(ctx, id, inventory)
	case "service.image", "service.image-paired":
		return r.images(ctx, id)
	}
	bin := filepath.Join(out, "bin")
	targets := []string{"build", "-mod=readonly", "-trimpath", "-buildvcs=false", "-ldflags=-s -w", "-o", bin + string(filepath.Separator)}
	driver := ""
	if id == "service.auto-memory" || id == "service.auto-soak" {
		targets = append(targets, "-tags", "unic_e2e", "./tools/bench/cmd/clipboard-memory")
		driver = filepath.Join(bin, "clipboard-memory")
		if runtime.GOOS == "windows" {
			driver += ".exe"
		}
	}
	targets = append(targets, "./app/service/cmd/unic", "./app/service/cmd/unicd")
	if err := r.command(ctx, nil, "go", targets...); err != nil {
		return nil, err
	}
	switch id {
	case "service.text-memory", "service.search-memory", "service.sync-memory", "service.sync-soak", "service.auto-memory", "service.auto-soak":
		ext := ""
		if runtime.GOOS == "windows" {
			ext = ".exe"
		}
		bins := scenarios.Binaries{Unic: filepath.Join(bin, "unic"+ext), Unicd: filepath.Join(bin, "unicd"+ext)}
		if report.SyncCycles(id) == 0 {
			return r.historyMemory(ctx, bins, id)
		}
		return scenarios.SyncMemory(ctx, bins, r.out, report.SyncCycles(id), driver)
	case "service.lifecycle":
		return r.lifecycle(ctx, bin)
	case "service.audit":
		return r.audit(ctx, bin)
	default:
		return r.idle(ctx, bin)
	}
}

// Keep child output private. CLI failures can contain payloads or addresses.
func (r run) command(ctx context.Context, env []string, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = r.root
	for _, item := range cmd.Environ() {
		if !strings.HasPrefix(item, "UNIC_") {
			cmd.Env = append(cmd.Env, item)
		}
	}
	cmd.Env = append(cmd.Env, "GOFLAGS=", "GOWORK=off")
	cmd.Env = append(cmd.Env, env...)
	if name != "go" && runtime.GOOS != "windows" {
		cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
		cmd.WaitDelay = 30 * time.Second
	}
	err := cmd.Run()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("%s failed: %w", filepath.Base(name), err)
	}
	return nil
}

func read(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if json.Unmarshal(b, v) != nil {
		return errors.New("invalid " + filepath.Base(path))
	}
	return nil
}

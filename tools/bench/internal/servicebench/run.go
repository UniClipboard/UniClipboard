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

	"github.com/uniclipboard/unic/tools/bench/internal/sample"
)

// Missing performs local checks only. The controller checks machine identities
// on the workers before pairing any devices.
func Missing(id, inventory string) []string {
	tools := []string{"go"}
	var missing []string
	switch id {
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
	case "sync.local":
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
	case "sync.local", "sync.devices":
		return r.sync(ctx, id, inventory)
	case "service.image", "service.image-paired":
		return r.images(ctx, id)
	}
	bin := filepath.Join(out, "bin")
	if err := r.command(ctx, nil, "go", "build", "-mod=readonly", "-trimpath", "-buildvcs=false", "-ldflags=-s -w", "-o", bin+string(filepath.Separator), "./app/service/cmd/unic", "./app/service/cmd/unicd"); err != nil {
		return nil, err
	}
	switch id {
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

// Adapt the legacy package-main entry points at build time. Match each edit
// exactly once so changes to a fixture cannot silently restore extra arms.
func (r run) overlay(file string, edits ...[2]string) (string, error) {
	path := filepath.Join(r.root, file)
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	src := string(b)
	for _, e := range edits {
		if strings.Count(src, e[0]) != 1 {
			return "", errors.New("incompatible benchmark harness: " + file)
		}
		src = strings.Replace(src, e[0], e[1], 1)
	}
	target := filepath.Join(r.out, "fixture.go.txt")
	if err := os.WriteFile(target, []byte(src), 0o600); err != nil {
		return "", err
	}
	data, err := json.Marshal(map[string]map[string]string{"Replace": {path: target}})
	if err != nil {
		return "", err
	}
	overlay := filepath.Join(r.out, "overlay.json")
	return "-overlay=" + overlay, os.WriteFile(overlay, data, 0o600)
}

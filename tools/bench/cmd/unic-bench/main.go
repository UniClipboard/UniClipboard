// Command unic-bench measures cross-platform Windows and macOS desktop resource
// consumption, generates deterministic corpora, verifies benchmark environments,
// and compares reports against relative thresholds and absolute budgets.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
)

const usageText = `unic-bench - Engine, Service, Desktop, Mobile and Sync benchmarks

Usage:
  ./bench list [--json]
  ./bench plan|doctor|run GROUP_OR_IDS [--quick|--soak|--repetitions N] [--json]
  ./bench compare GROUP_OR_IDS --base REV [--candidate REV] [--budget FILE] [--json]
  ./bench compare BASE.json CANDIDATE.json [--budget FILE] [--json]
  ./bench verify-d5 RUN_DIRECTORY
  ./bench energy-d5 export|verify PRIVATE_DIRECTORY
  ./bench press [--run DIR]... [--size RECEIPT[,RECEIPT]]... [--json]
  ./bench run sync.devices --inventory LAB.toml
  ./bench run mobile.ios.welcome-memory --candidate REV (see docs/architecture/mobile-benchmark.md)

Use comma-separated scenario IDs. Groups select their defaults.
Use --output DIR to put each run in a new subdirectory.

Commands:
  list      List registered workloads and default membership
  affected  Recommend scenarios for changed paths with --base REV and optional --add ID
  plan      Resolve a group or scenario without running it
  doctor    Verify OS tools, native sampling, clipboard sequence, and binary architectures
  seed      Generate deterministic synthetic corpus and optionally seed an isolated profile
  compare   Compare candidate report.json against baseline and optional budget file
  render    Render one or more report.json files into an offline single-file HTML dashboard
  run       Run a registered workload or a legacy desktop suite

Run 'unic-bench <command> --help' for command-specific flags.
`

const (
	exitOK           = 0
	exitFailed       = 1
	exitUsage        = 2
	exitRegression   = 3
	exitUnavailable  = 4
	exitIncompatible = 5
)

type exitError struct {
	code int
	err  error
}

func (e *exitError) Error() string { return e.err.Error() }
func (e *exitError) Unwrap() error { return e.err }

func main() {
	os.Exit(runCLI(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
}

func runCLI(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	if !slices.Contains(args, "--json") {
		return finish(dispatch(ctx, args, stdout, stderr), stderr)
	}
	var buf bytes.Buffer
	err := dispatch(ctx, args, &buf, stderr)
	code := finish(err, stderr)
	result := map[string]any{"schema_version": 1, "scenarios": []string{}, "skipped": []string{}, "findings": []string{}, "artifacts": map[string]string{}}
	decoder := json.NewDecoder(&buf)
	decoder.UseNumber()
	if buf.Len() > 0 && buf.Bytes()[0] == '{' {
		if decodeErr := decoder.Decode(&result); decodeErr != nil {
			return finish(decodeErr, stderr)
		}
	}
	result["status"] = []string{"ok", "failed", "invalid", "regression", "unavailable", "incompatible"}[code]
	if err != nil {
		result["reason"] = err.Error()
	}
	if encodeErr := json.NewEncoder(stdout).Encode(result); encodeErr != nil {
		return finish(encodeErr, stderr)
	}
	return code
}

func finish(err error, stderr io.Writer) int {
	if err == nil {
		return exitOK
	}
	_, _ = fmt.Fprintln(stderr, "error:", err)
	if ee, ok := errors.AsType[*exitError](err); ok {
		return ee.code
	}
	return exitFailed
}

func dispatch(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return &exitError{exitUsage, errors.New(strings.TrimSpace(usageText))}
	}
	cmd, rest := args[0], args[1:]
	switch strings.ToLower(cmd) {
	case "help", "-h", "--help":
		_, _ = fmt.Fprint(stdout, usageText)
		return nil
	case "affected":
		return affected(ctx, rest, stdout, stderr)
	case "press":
		return press(rest, stdout, stderr)
	case "energy-d5":
		return energyD5(rest, stdout)
	case "verify-d5":
		if len(rest) != 1 {
			return &exitError{exitUsage, errors.New("expected D5 run directory")}
		}
		return verifyD5(rest[0], stdout)
	case "list", "plan":
		return discover(ctx, cmd, rest, stdout, stderr)
	case "doctor":
		if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
			return discover(ctx, cmd, rest, stdout, stderr)
		}
		return cmdDoctor(ctx, rest, stdout, stderr)
	case "seed":
		return cmdSeed(ctx, rest, stdout, stderr)
	case "compare":
		if slices.ContainsFunc(rest, func(a string) bool {
			return a == "--base" || strings.HasPrefix(a, "--base=") || a == "--candidate" || strings.HasPrefix(a, "--candidate=")
		}) {
			return discover(ctx, cmd, rest, stdout, stderr)
		}
		return cmdCompare(rest, stdout, stderr)
	case "render":
		return cmdRender(rest, stdout, stderr)
	case "run":
		if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
			return discover(ctx, cmd, rest, stdout, stderr)
		}
		return cmdRun(ctx, rest, stdout, stderr)
	default:
		return &exitError{exitUsage, errors.New("unknown command, see ./bench help")}
	}
}

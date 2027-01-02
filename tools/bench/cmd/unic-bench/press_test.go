package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/uniclipboard/unic/tools/bench/internal/mobilebench"
	"github.com/uniclipboard/unic/tools/bench/internal/snapshot"
)

func TestPressExitCodes(t *testing.T) {
	for _, test := range []struct {
		args   string
		code   int
		status string
	}{
		{"--help", exitOK, "ok"},
		{"", exitUsage, "invalid"},
		{"--unknown", exitUsage, "invalid"},
		{"unexpected", exitUsage, "invalid"},
		{"--size a,b,c", exitUsage, "invalid"},
		{"--run missing --help", exitOK, "ok"},
		{"--run missing", exitIncompatible, "incompatible"},
		{"--size missing", exitIncompatible, "incompatible"},
	} {
		var output bytes.Buffer
		args := append([]string{"press", "--json"}, strings.Fields(test.args)...)
		code := runCLI(t.Context(), args, &output, io.Discard)
		var result struct {
			Status string `json:"status"`
		}
		if json.Unmarshal(output.Bytes(), &result) != nil || code != test.code || result.Status != test.status {
			t.Errorf("%v returned %d %s", args, code, output.String())
		}
	}
}

func pairedRun(t *testing.T, self bool) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "run-123")
	id := mobilebench.ID
	lab := &mobilebench.Lab{Scenario: id, Model: "iPhone 16 Pro", Runtime: "com.apple.CoreSimulator.SimRuntime.iOS-26-5", Host: "26B131", Power: "AC", Thermal: "nominal", Cleaned: true, ClipboardIsolated: true, Builds: map[string]mobilebench.Build{}}
	work := workload{ID: id, Track: mobilebench.Track(id), Dataset: "D0", Repetitions: 3, Warmups: 1}
	settings := request{Profile: "standard", Work: []workload{work}, Mobile: lab, Base: "old"}
	manifest := receipt{Version: 1, OS: "darwin", Arch: "arm64", Go: "go1.27", Sources: map[string]snapshot.Identity{}, request: settings,
		Artifacts: map[string]string{"manifest": filepath.Join(dir, "manifest.json")}, Completed: []string{id}}
	for index := range 8 {
		side := []string{"base", "candidate"}[(index+index/2)%2]
		letter := "a"
		if side == "candidate" && !self {
			letter = "b"
		}
		build := mobilebench.Build{Commit: strings.Repeat(letter, 40), SHA256: strings.Repeat(letter, 64), Bundle: "app.uniclipboard.UniClipboard.dev", Configuration: "Release", Arch: "arm64", Name: "Unic", Version: "1.0.0", Number: "1"}
		lab.Builds[side] = build
		manifest.Sources[side] = snapshot.Identity{Commit: build.Commit, Hash: build.SHA256, Harness: strings.Repeat("c", 64)}
		name := fmt.Sprintf("%s/%s/%d", side, id, index/2)
		manifest.Order = append(manifest.Order, name)
		raw := filepath.Join(dir, name, "raw")
		if err := os.MkdirAll(raw, 0o700); err != nil {
			t.Fatal(err)
		}
		flow := map[string]any{"diagnostic_welcome": true, "build": build, "launch_pid": 7, "start_ticks": 8, "welcome_before_ns": 4 * time.Second, "welcome_after_ns": 21 * time.Second, "stopped": true}
		if err := writeData(filepath.Join(raw, "flow.json"), flow); err != nil {
			t.Fatal(err)
		}
		var points bytes.Buffer
		for _, second := range []int{5, 6, 7, 20} {
			elapsed := time.Duration(second) * time.Second
			if err := json.NewEncoder(&points).Encode(map[string]any{"target_s": second, "begin_ns": elapsed, "end_ns": elapsed, "pid": 7, "start_ticks": 8, "phys_footprint_bytes": (index + 1) << 20, "rss_bytes": 2 << 20}); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(raw, "memory.jsonl"), points.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		values, err := lab.Replay(side, raw)
		if err != nil {
			t.Fatal(err)
		}
		if err := writeData(filepath.Join(dir, name, "samples.json"), values); err != nil {
			t.Fatal(err)
		}
	}
	if err := manifest.finish(dir, nil); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestPressReplay(t *testing.T) {
	dir := pairedRun(t, false)
	before, err := checksumData(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	var output bytes.Buffer
	if err := press([]string{"--run", dir}, &output, &output); err != nil {
		t.Fatal(err, output.String())
	}
	brief, err := os.ReadFile(filepath.Join(strings.TrimSpace(output.String()), "简报.md"))
	if err != nil || !bytes.Contains(brief, []byte("unassessed")) || !bytes.Contains(brief, []byte("RSS")) {
		t.Fatal(err, string(brief))
	}
	after, err := checksumData(dir)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("modified original")
	}
	if _, err := verifyRun(pairedRun(t, true)); err == nil {
		t.Fatal("accepted self comparison")
	}
	for _, change := range []func(*receipt){
		func(item *receipt) { item.Profile = "quick" },
		func(item *receipt) { item.Complete = false },
		func(item *receipt) { item.Skipped = map[string]string{mobilebench.ID: "NOT_RUN"} },
		func(item *receipt) { item.Mobile.Cleaned = false },
		func(item *receipt) { item.Order[0] = item.Order[1] },
	} {
		var item receipt
		if err := readData(filepath.Join(dir, "manifest.json"), &item); err != nil {
			t.Fatal(err)
		}
		change(&item)
		if err := item.replay(dir); err == nil {
			t.Fatal("accepted incomplete or quick run")
		}
	}
	for _, name := range []string{"comparison.json", "base.json", "base/" + mobilebench.ID + "/1/raw/memory.jsonl", "candidate/" + mobilebench.ID + "/0/samples.json"} {
		t.Run(name, func(t *testing.T) {
			broken := pairedRun(t, false)
			if err := os.WriteFile(filepath.Join(broken, name), []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := verifyRun(broken); err == nil {
				t.Fatal("accepted corrupt checksum")
			}
			if err := checksums(broken); err != nil {
				t.Fatal(err)
			}
			if _, err := verifyRun(broken); err == nil {
				t.Fatal("accepted corrupt evidence")
			}
		})
	}
}

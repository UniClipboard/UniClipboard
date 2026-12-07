package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/uniclipboard/unic/internal/audit"
)

// Failure inventory precedes this case in cases/audit-perf-shared-cap.txtar.
// This is a storage-level E2E, with the same Recorder used by production unicd.
func scenarioAuditPerfSharedCap(t *testing.T) {
	private := os.Getenv("UNIC_DESKTOP_E2E_CASE_PRIVATE")
	if private == "" {
		private = t.TempDir()
	}
	must(t, os.MkdirAll(private, 0o700))
	base, err := os.MkdirTemp("", "uc-audit-perf-cap-")
	must(t, err)
	base, err = filepath.EvalSymlinks(base)
	must(t, err)
	const capBytes int64 = 16 << 20
	receipt := map[string]any{
		"status": "FAIL", "source_head": os.Getenv("UNIC_DESKTOP_E2E_SOURCE_HEAD"),
		"os": runtime.GOOS, "arch": runtime.GOARCH,
		"disk_limit_bytes": capBytes,
		"fixture":          "isolated production audit Recorder with mixed trace and raw performance writes",
		"not_run":          []string{"production_unicd_process", "native_gui_window", "system_clipboard", "cross_os_vm"},
	}
	checks := []string{}
	var recorder *audit.Recorder
	defer func() {
		clean := true
		if recorder != nil {
			if closeErr := recorder.Close(); closeErr != nil {
				t.Error(closeErr)
				clean = false
			}
		}
		if removeErr := os.RemoveAll(base); removeErr != nil {
			t.Error(removeErr)
			clean = false
		}
		receipt["checks"] = checks
		receipt["cleanup"] = "PASS"
		if !clean {
			receipt["cleanup"] = "FAIL"
		}
		if !t.Failed() {
			receipt["status"] = "PASS"
		}
		raw, _ := json.MarshalIndent(receipt, "", "  ")
		must(t, os.WriteFile(filepath.Join(private, "manifest.json"), append(raw, '\n'), 0o600))
	}()
	recorder, err = audit.Open(audit.Config{DataDir: base, MaxDiskBytes: capBytes})
	must(t, err)
	gen := recorder.Generation()
	baseMs := time.Now().Add(-time.Minute).UnixMilli()
	oldTraceID := audit.NewID("trc_")
	recorder.UpsertTrace(audit.TraceSummary{
		Generation: gen, TraceID: oldTraceID, Kind: audit.KindCopy,
		Origin: "local_system", Impact: audit.ImpactLocalOnly,
		CreatedMs: baseMs, UpdatedMs: baseMs,
	})
	if !recorder.RecordPerfSample(audit.PerfSample{
		Generation: gen, RunID: "cap-run", Seq: 1, AtMs: baseMs, Kind: "tick",
		Entries: []audit.PerfEntry{{ID: "system.unicd", Runtime: "core", Running: true,
			PID: os.Getpid(), CPUValid: true, CPUPercent: 1.25,
			MemorySupported: true, MemoryBytes: 64 << 20}},
	}) {
		t.Fatal("old performance sample was rejected")
	}
	flushCtx, flushCancel := context.WithTimeout(context.Background(), 15*time.Second)
	must(t, recorder.Flush(flushCtx))
	flushCancel()
	_, oldTracePresent, err := recorder.GetTrace(context.Background(), oldTraceID)
	must(t, err)
	if !oldTracePresent {
		t.Fatal("old trace was not committed before capacity pressure")
	}
	oldSamples, _, err := recorder.QueryPerfSamples(context.Background(), baseMs, baseMs, "", 10)
	must(t, err)
	if !auditPerfContainsSeq(oldSamples, 1) {
		t.Fatal("old performance sample was not committed before capacity pressure")
	}
	initialFiles, initialBytes := auditPerfDiskFiles(t, base)
	receipt["initial_files"] = initialFiles
	receipt["initial_disk_bytes"] = initialBytes
	checks = append(checks, "old trace and old raw sample were committed before pressure")

	entries := make([]audit.PerfEntry, 400)
	for i := range entries {
		entries[i] = audit.PerfEntry{
			ID: fmt.Sprintf("plugin.role%04d", i), Runtime: "proc", Running: true,
			PID: i + 1, CPUValid: true, CPUPercent: float64(i%100) / 2,
			MemorySupported: true, MemoryBytes: uint64((64+i)%256) << 20,
		}
	}
	var lastSeq uint64 = 1
	retired := false
	for batch := range 20 {
		for i := range 25 {
			seq := uint64(batch*25 + i + 2)
			if !recorder.RecordPerfSample(audit.PerfSample{
				Generation: gen, RunID: "cap-run", Seq: seq,
				AtMs: baseMs + int64(seq), ElapsedNs: int64(seq) * int64(time.Millisecond),
				Kind: "tick", Entries: entries,
			}) {
				t.Fatalf("pressure performance sample %d was rejected", seq)
			}
			lastSeq = seq
		}
		flushCtx, flushCancel = context.WithTimeout(context.Background(), 20*time.Second)
		flushErr := recorder.Flush(flushCtx)
		flushCancel()
		must(t, flushErr)
		_, used := auditPerfDiskFiles(t, base)
		if used > capBytes {
			t.Fatalf("audit physical disk bytes %d exceed shared cap %d", used, capBytes)
		}
		_, oldTracePresent, err = recorder.GetTrace(context.Background(), oldTraceID)
		must(t, err)
		oldSamples, _, err = recorder.QueryPerfSamples(context.Background(), baseMs, baseMs, "", 10)
		must(t, err)
		if !oldTracePresent && !auditPerfContainsSeq(oldSamples, 1) {
			retired = true
			break
		}
	}
	if !retired {
		t.Fatalf("old mixed trace/performance segment did not retire after %d pressure samples", lastSeq-1)
	}
	checks = append(checks, "oldest mixed segment retired its trace and raw sample together")

	recent, _, err := recorder.QueryPerfSamples(context.Background(), baseMs, baseMs+int64(lastSeq), "", 2048)
	must(t, err)
	if !auditPerfContainsSeq(recent, lastSeq) {
		t.Fatalf("newest performance sample %d was lost during segment retirement", lastSeq)
	}
	newTraceID := audit.NewID("trc_")
	enqueueStart := time.Now()
	recorder.UpsertTrace(audit.TraceSummary{
		Generation: gen, TraceID: newTraceID, Kind: audit.KindCopy,
		Origin: "local_system", Impact: audit.ImpactLocalOnly,
		CreatedMs: baseMs + int64(lastSeq), UpdatedMs: baseMs + int64(lastSeq),
	})
	enqueueDuration := time.Since(enqueueStart)
	if enqueueDuration > time.Second {
		t.Fatalf("trace enqueue blocked for %s under performance pressure", enqueueDuration)
	}
	flushCtx, flushCancel = context.WithTimeout(context.Background(), 20*time.Second)
	must(t, recorder.Flush(flushCtx))
	flushCancel()
	_, newTracePresent, err := recorder.GetTrace(context.Background(), newTraceID)
	must(t, err)
	if !newTracePresent {
		t.Fatal("new trace was not committed after performance pressure")
	}
	finalFiles, finalBytes := auditPerfDiskFiles(t, base)
	availability := recorder.Availability(context.Background())
	if finalBytes > capBytes || availability.DiskBytes > capBytes || availability.DiskLimitBytes != capBytes {
		t.Fatalf("shared audit cap exceeded: physical=%d availability=%+v", finalBytes, availability)
	}
	receipt["final_files"] = finalFiles
	receipt["final_disk_bytes"] = finalBytes
	receipt["audit_availability"] = availability
	receipt["pressure_samples"] = lastSeq - 1
	receipt["latest_sample_seq"] = lastSeq
	receipt["trace_enqueue_ms"] = enqueueDuration.Milliseconds()
	checks = append(checks, "new performance and trace records remain readable and physical audit files fit the shared cap")
}

func auditPerfContainsSeq(samples []audit.PerfSample, want uint64) bool {
	for _, sample := range samples {
		if sample.Seq == want {
			return true
		}
	}
	return false
}

func auditPerfDiskFiles(t *testing.T, root string) (map[string]int64, int64) {
	t.Helper()
	files := make(map[string]int64)
	var total int64
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			return infoErr
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("audit directory contains nonregular file %s", entry.Name())
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		files[rel] = info.Size()
		total += info.Size()
		return nil
	})
	must(t, err)
	return files, total
}

package engine

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/uniclipboard/unic/internal/procmetrics"
	"github.com/uniclipboard/unic/plugin"
)

type fakeProcPlugin struct {
	id  string
	pid int
}

func (f fakeProcPlugin) Spec() plugin.Spec {
	return plugin.Spec{ID: f.id, Version: "1.0.0", APIVersion: 1}
}
func (f fakeProcPlugin) Init(context.Context, plugin.Host, plugin.Config) error { return nil }
func (f fakeProcPlugin) Start(context.Context) error                            { return nil }
func (f fakeProcPlugin) Close(context.Context) error                            { return nil }
func (f fakeProcPlugin) ProcessPID() int                                        { return f.pid }

type fakeBuiltinPlugin struct {
	id string
}

func (f fakeBuiltinPlugin) Spec() plugin.Spec {
	return plugin.Spec{ID: f.id, Version: "1.0.0", APIVersion: 1}
}
func (f fakeBuiltinPlugin) Init(context.Context, plugin.Host, plugin.Config) error { return nil }
func (f fakeBuiltinPlugin) Start(context.Context) error                            { return nil }
func (f fakeBuiltinPlugin) Close(context.Context) error                            { return nil }

func TestPluginPerfSamplingAndFiltering(t *testing.T) {
	e := &Engine{
		pluginRegistry: pluginRegistry{instances: map[PluginID]plugin.Plugin{
			"ext.ocr":         fakeProcPlugin{id: "ext.ocr", pid: 4242},
			"builtin.preview": fakeBuiltinPlugin{id: "builtin.preview"},
		}},
	}
	e.perf = e.newPluginPerfTracker()

	e.RegisterHostProcess("gui", 5001)
	e.RegisterHostProcess("tray", 5002)

	selfPID := os.Getpid()
	cpuVal := 1.0
	memVal := uint64(64 * 1024 * 1024)
	e.perf.probePID = func(pid int) procmetrics.Snapshot {
		switch pid {
		case 4242:
			return procmetrics.Snapshot{
				CPUStatus:            procmetrics.StatusOK,
				CPUTime:              cpuVal,
				MemoryStatus:         procmetrics.StatusOK,
				MemoryFootprintBytes: memVal,
			}
		case selfPID:
			return procmetrics.Snapshot{
				CPUStatus:            procmetrics.StatusOK,
				CPUTime:              cpuVal * 0.4,
				MemoryStatus:         procmetrics.StatusOK,
				MemoryFootprintBytes: 28 * 1024 * 1024,
			}
		case 5001:
			return procmetrics.Snapshot{
				CPUStatus:            procmetrics.StatusOK,
				CPUTime:              cpuVal * 0.6,
				MemoryStatus:         procmetrics.StatusOK,
				MemoryFootprintBytes: 48 * 1024 * 1024,
			}
		case 5002:
			return procmetrics.Snapshot{
				CPUStatus:            procmetrics.StatusOK,
				CPUTime:              cpuVal * 0.2,
				MemoryStatus:         procmetrics.StatusOK,
				MemoryFootprintBytes: 18 * 1024 * 1024,
			}
		default:
			return procmetrics.Snapshot{CPUStatus: procmetrics.StatusError, MemoryStatus: procmetrics.StatusError}
		}
	}

	t0 := time.Now().Add(-5500 * time.Millisecond)
	e.perf.sampleAt(t0, true)

	// Simulate 5 seconds elapsed: ext.ocr used 0.25s CPU (5% CPU), memory grew to 72 MB;
	// builtin.preview executed for 50ms (1% CPU).
	cpuVal = 1.25
	memVal = 72 * 1024 * 1024
	e.perf.recordExec("builtin.preview", 50*time.Millisecond)
	e.perf.sampleAt(t0.Add(5*time.Second), true)

	res, err := e.GetAuditPluginPerf(context.Background(), AuditPluginPerfQuery{Window: "1h", Runtime: "all"})
	if err != nil {
		t.Fatalf("GetAuditPluginPerf error: %v", err)
	}
	if len(res.Plugins) != 5 {
		t.Fatalf("expected 5 entries (unicd, gui, helper, ext.ocr, builtin.preview), got %d", len(res.Plugins))
	}
	if res.Plugins[0].ID != "ext.ocr" {
		t.Fatalf("expected ext.ocr ranked first by CPU, got %q", res.Plugins[0].ID)
	}
	if res.Plugins[0].Runtime != "proc" || res.Plugins[0].PID != 4242 {
		t.Fatalf("unexpected ext.ocr runtime/pid: %+v", res.Plugins[0])
	}
	if !res.Plugins[0].MemorySupported || res.Plugins[0].CurrentMemoryBytes != 72*1024*1024 {
		t.Fatalf("expected ext.ocr memory 72MB, got %+v", res.Plugins[0])
	}
	if res.Plugins[0].CurrentCPUPercent < 4.5 || res.Plugins[0].CurrentCPUPercent > 5.5 {
		t.Fatalf("expected ext.ocr CPU ~5%%, got %.2f%%", res.Plugins[0].CurrentCPUPercent)
	}

	// Filter by runtime = core (unicd, gui, helper).
	coreOnly, err := e.GetAuditPluginPerf(context.Background(), AuditPluginPerfQuery{Window: "15m", Runtime: "core"})
	if err != nil {
		t.Fatalf("GetAuditPluginPerf(core) error: %v", err)
	}
	if len(coreOnly.Plugins) != 3 {
		t.Fatalf("expected 3 core processes (unicd, gui, helper), got %+v", coreOnly.Plugins)
	}

	// Filter by runtime = proc.
	procOnly, err := e.GetAuditPluginPerf(context.Background(), AuditPluginPerfQuery{Window: "15m", Runtime: "proc"})
	if err != nil {
		t.Fatalf("GetAuditPluginPerf(proc) error: %v", err)
	}
	if len(procOnly.Plugins) != 1 || procOnly.Plugins[0].ID != "ext.ocr" {
		t.Fatalf("expected only ext.ocr for runtime=proc, got %+v", procOnly.Plugins)
	}
}

func TestPluginPerfDiscardsHostSampleAfterReplacement(t *testing.T) {
	e := &Engine{}
	e.perf = e.newPluginPerfTracker()
	const oldPID, newPID = 5001, 5002
	started, resume := make(chan struct{}), make(chan struct{})
	waitForReplacement := false
	e.perf.probePID = func(pid int) procmetrics.Snapshot {
		if pid == oldPID && waitForReplacement {
			close(started)
			<-resume
		}
		return procmetrics.Snapshot{
			CPUStatus:            procmetrics.StatusOK,
			MemoryStatus:         procmetrics.StatusOK,
			MemoryFootprintBytes: uint64(pid),
		}
	}
	if !e.RegisterHostProcess("gui", oldPID) {
		t.Fatal("register older process")
	}
	waitForReplacement = true
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.perf.sampleAt(time.Now(), true)
	}()
	defer func() {
		close(resume)
		<-done
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("sampler did not probe the old process")
	}
	registered := make(chan bool, 1)
	go func() { registered <- e.RegisterHostProcess("gui", newPID) }()
	select {
	case ok := <-registered:
		if !ok {
			t.Fatal("register replacement process")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("replacement waited for the in-flight probe")
	}
	resume <- struct{}{}
	<-done

	e.perf.mu.Lock()
	defer e.perf.mu.Unlock()
	rec := e.perf.records["system.gui"]
	last := rec.points[len(rec.points)-1]
	if last.pid != newPID || !last.running || last.memoryBytes != newPID {
		t.Fatalf("sample replaced a newer process: pid=%d running=%t bytes=%d", last.pid, last.running, last.memoryBytes)
	}
}

package engine

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/plugins"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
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
	obs, _ := observability.Open(observability.Config{Audit: &observability.AuditOptions{Disabled: true}})
	rt := lifecycle.New[lifecycle.Lifecycle, lifecycle.RuntimeState]()
	reg := &plugins.Registry[delivery.Backend]{
		Index: map[ids.Plugin]plugin.Plugin{
			"ext.ocr":         fakeProcPlugin{id: "ext.ocr", pid: 4242},
			"builtin.preview": fakeBuiltinPlugin{id: "builtin.preview"},
		},
	}
	e := &Engine{rt: rt, obs: obs}
	obs.SetPluginSnapshot(func() map[string]plugin.Plugin {
		out := make(map[string]plugin.Plugin, len(reg.Index))
		for id, p := range reg.Index {
			out[string(id)] = p
		}
		return out
	})

	e.RegisterHostProcess("gui", 5001)
	e.RegisterHostProcess("tray", 5002)

	selfPID := os.Getpid()
	cpuVal := 1.0
	memVal := uint64(64 * 1024 * 1024)
	e.obs.SetProbePID(func(pid int) procmetrics.Snapshot {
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
	})

	t0 := time.Now().Add(-5500 * time.Millisecond)
	e.obs.SampleNow(t0, true)

	// Simulate 5 seconds elapsed: ext.ocr used 0.25s CPU (5% CPU), memory grew to 72 MB;
	// builtin.preview executed for 50ms (1% CPU).
	cpuVal = 1.25
	memVal = 72 * 1024 * 1024
	e.obs.RecordPluginExec("builtin.preview", 50*time.Millisecond)
	e.obs.SampleNow(t0.Add(5*time.Second), true)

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

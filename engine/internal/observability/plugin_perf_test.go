package observability

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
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
	obs, err := Open(Config{DataDir: t.TempDir(), Audit: &api.AuditOptions{Enabled: true}})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = obs.Close() }()

	obs.SetPluginSnapshot(func() map[string]plugin.Plugin {
		return map[string]plugin.Plugin{
			"ext.ocr":         fakeProcPlugin{id: "ext.ocr", pid: 4242},
			"builtin.preview": fakeBuiltinPlugin{id: "builtin.preview"},
		}
	})

	obs.RegisterHostProcess("gui", 5001)
	obs.RegisterHostProcess("tray", 5002)

	selfPID := os.Getpid()
	cpuVal := 1.0
	memVal := uint64(64 * 1024 * 1024)
	obs.SetProbePID(func(pid int) procmetrics.Snapshot {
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
	obs.active.Load().SampleNow(t0, true)

	// Simulate 5 seconds elapsed: ext.ocr used 0.25s CPU (5% CPU), memory grew to 72 MB;
	// builtin.preview executed for 50ms (1% CPU).
	cpuVal = 1.25
	memVal = 72 * 1024 * 1024
	obs.RecordPluginExec("builtin.preview", 50*time.Millisecond)
	obs.active.Load().SampleNow(t0.Add(5*time.Second), true)

	res, _, err := obs.GetAuditPluginPerf(context.Background(), "1h", "all", 0, 0)
	if err != nil {
		t.Fatalf("GetAuditPluginPerf error: %v", err)
	}
	if len(res.Series) != 5 {
		t.Fatalf("expected 5 entries (unicd, gui, helper, ext.ocr, builtin.preview), got %d", len(res.Series))
	}
	top := res.Series[0]
	if top.Current.ID != "ext.ocr" {
		t.Fatalf("expected ext.ocr ranked first by CPU, got %q", top.Current.ID)
	}
	if top.Current.Runtime != "proc" || top.Current.PID != 4242 {
		t.Fatalf("unexpected ext.ocr runtime/pid: %+v", top.Current)
	}
	if !top.MemorySupported || top.Current.MemoryBytes != 72*1024*1024 {
		t.Fatalf("expected ext.ocr memory 72MB, got %+v", top)
	}
	if top.Current.CPUPercent < 4.5 || top.Current.CPUPercent > 5.5 {
		t.Fatalf("expected ext.ocr CPU ~5%%, got %.2f%%", top.Current.CPUPercent)
	}

	// Filter by runtime = core (unicd, gui, helper).
	coreOnly, _, err := obs.GetAuditPluginPerf(context.Background(), "15m", "core", 0, 0)
	if err != nil {
		t.Fatalf("GetAuditPluginPerf(core) error: %v", err)
	}
	if len(coreOnly.Series) != 3 {
		t.Fatalf("expected 3 core processes (unicd, gui, helper), got %+v", coreOnly.Series)
	}

	// Filter by runtime = proc.
	procOnly, _, err := obs.GetAuditPluginPerf(context.Background(), "15m", "proc", 0, 0)
	if err != nil {
		t.Fatalf("GetAuditPluginPerf(proc) error: %v", err)
	}
	if len(procOnly.Series) != 1 || procOnly.Series[0].Current.ID != "ext.ocr" {
		t.Fatalf("expected only ext.ocr for runtime=proc, got %+v", procOnly.Series)
	}
}

func (s *Service) SetPluginSnapshot(fn func() map[string]plugin.Plugin) {
	local := s.active.Load()
	local.probeMu.Lock()
	local.snapshotPlugins = fn
	local.probeMu.Unlock()
}

func (s *Service) SetProbePID(fn func(int) procmetrics.Snapshot) {
	if fn == nil {
		return
	}
	local := s.active.Load()
	local.probeMu.Lock()
	local.probePID = fn
	local.probeMu.Unlock()
}

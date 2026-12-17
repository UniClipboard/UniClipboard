package observability

import (
	"context"
	"maps"
	"math"
	"testing"

	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func TestDesktopPowerSaturation(testingT *testing.T) {
	for _, mode := range []metricdata.Temporality{metricdata.DeltaTemporality, metricdata.CumulativeTemporality} {
		worker := &generation{}
		if err := worker.desktop.init(mode, nil); err != nil {
			testingT.Fatal(err)
		}
		testingT.Cleanup(worker.cleanup)
		for minute := 1; minute <= 15; minute++ {
			value, present := map[int]uint64{1: math.MaxInt64, 2: 1, 6: 2, 11: math.MaxUint64}[minute]
			if present {
				worker.recordResource(ResourceSample{ProcessRole: "tray", AppState: "background",
					WakeupsProbeStatus: "ok", ContextSwitchesStatus: "ok", Wakeups: value, ContextSwitches: value})
			}
			var data metricdata.ResourceMetrics
			if err := worker.desktop.collect(context.Background(), &data, false); err != nil {
				testingT.Fatal(err)
			}
			if minute%5 != 0 {
				continue
			}
			want := int64(math.MaxInt64)
			if minute == 10 && mode == metricdata.DeltaTemporality {
				want = 2
			}
			got := map[string]int64{}
			for _, scope := range data.ScopeMetrics {
				for _, instrument := range scope.Metrics {
					got[instrument.Name] = instrument.Data.(metricdata.Sum[int64]).DataPoints[0].Value
				}
			}
			if got["unic.power.wakeups"] != want || got["unic.power.context_switches"] != want {
				testingT.Fatalf("%s minute %d got %v, want %d", mode, minute, got, want)
			}
		}
	}
}

func TestDesktopProbeBurst(testingT *testing.T) {
	for _, mode := range []metricdata.Temporality{metricdata.DeltaTemporality, metricdata.CumulativeTemporality} {
		windows := desktopWindows{temporality: mode, probes: make(map[probeKey]*probeRun)}
		for range 3 {
			windows.observe("gui", "wakeups", "unsupported")
		}
		for minute := 1; minute <= 60; minute++ {
			windows.minute = minute % 60
			points := windows.statuses(false).DataPoints
			want := int64(1)
			switch minute {
			case 1:
			case 60:
				want = 2
				if mode == metricdata.CumulativeTemporality {
					want = 3
				}
			default:
				if len(points) != 0 {
					testingT.Fatalf("unexpected points at minute %d", minute)
				}
				continue
			}
			if len(points) != 1 || points[0].Value != want {
				testingT.Fatalf("%s minute %d got %v, want %d", mode, minute, points, want)
			}
		}
	}
}

func TestDesktopProbeTransitions(testingT *testing.T) {
	for _, temporality := range []metricdata.Temporality{metricdata.DeltaTemporality, metricdata.CumulativeTemporality} {
		testingT.Run(temporality.String(), func(testingT *testing.T) {
			worker := &generation{}
			if err := worker.desktop.init(temporality, nil); err != nil {
				testingT.Fatal(err)
			}
			defer worker.cleanup()
			expected := []map[string]int64{
				{"unsupported": 1}, {}, {"unsupported": 1, "error": 1}, {"error": 1}, {}, {"unsupported": 1}, {}, {"unsupported": 1},
			}
			if temporality == metricdata.CumulativeTemporality {
				expected[2] = map[string]int64{"unsupported": 2, "error": 1}
				expected[3]["error"] = 2
				expected[5]["unsupported"] = 3
				expected[7]["unsupported"] = 4
			}
			for index, status := range []string{"unsupported", "unsupported", "error", "error", "ok", "unsupported", "unsupported", "ok"} {
				worker.desktop.minute = index + 1
				worker.recordResource(ResourceSample{ProcessRole: "gui", AppState: "background", WakeupsProbeStatus: status})
				got := map[string]int64{}
				for _, point := range worker.desktop.statuses(false).DataPoints {
					label, _ := point.Attributes.Value("status")
					got[label.AsString()] += point.Value
				}
				if !maps.Equal(got, expected[index]) {
					testingT.Fatalf("step %d got %v, want %v", index, got, expected[index])
				}
			}
		})
	}
}

func TestDesktopResourcePartialWindows(testingT *testing.T) {
	for _, temporality := range []metricdata.Temporality{metricdata.DeltaTemporality, metricdata.CumulativeTemporality} {
		testingT.Run(temporality.String(), func(testingT *testing.T) {
			worker := &generation{}
			if err := worker.desktop.init(temporality, nil); err != nil {
				testingT.Fatal(err)
			}
			defer worker.cleanup()
			collect := func() map[string]float64 {
				var data metricdata.ResourceMetrics
				if err := worker.desktop.collect(context.Background(), &data, true); err != nil {
					testingT.Fatal(err)
				}
				got := map[string]float64{}
				for _, scope := range data.ScopeMetrics {
					for _, instrument := range scope.Metrics {
						switch values := instrument.Data.(type) {
						case metricdata.Sum[float64]:
							for _, point := range values.DataPoints {
								state, _ := point.Attributes.Value("app_state")
								got[instrument.Name+"/"+state.AsString()] += point.Value
							}
						case metricdata.Histogram[float64]:
							for _, point := range values.DataPoints {
								got[instrument.Name] += float64(point.Count)
							}
						default:
							testingT.Fatalf("invented probe %s", instrument.Name)
						}
					}
				}
				return got
			}
			sample := ResourceSample{ProcessRole: "tray", AppState: "foreground", PowerSource: "battery", WindowSeconds: 60}
			worker.recordResource(sample)
			sample.AppState, sample.CPUSeconds, sample.WindowSeconds = "background", 1, 5
			worker.recordResource(sample)
			sample.SleepJumped, sample.WindowSeconds, sample.MemoryFootprintBytes = true, 120, 1024
			worker.recordResource(sample)
			want := map[string]float64{
				"unic.resource.cpu.time/foreground": 0, "unic.resource.window.time/foreground": 60,
				"unic.resource.cpu.time/background": 1, "unic.resource.window.time/background": 5,
				"unic.resource.cpu.utilization": 1, "unic.resource.memory.footprint": 1,
			}
			if got := collect(); !maps.Equal(got, want) {
				testingT.Fatalf("partial window %v, want %v", got, want)
			}
			if got := collect(); len(got) != 0 {
				testingT.Fatalf("repeated partial window %v", got)
			}
		})
	}
}

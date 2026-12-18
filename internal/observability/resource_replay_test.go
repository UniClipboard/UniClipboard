package observability

import (
	"context"
	"crypto/x509"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	collector "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	common "go.opentelemetry.io/proto/otlp/common/v1"
	metrics "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/proto"
)

const replayControl = "unic.sync.remote_applications"

func replayReceiver(testingTB testing.TB, failAt int) (*httptest.Server, chan []byte) {
	testingTB.Helper()
	bodies := make(chan []byte, 61)
	server := httptest.NewTLSServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		body, err := io.ReadAll(request.Body)
		if err != nil {
			testingTB.Error(err)
		}
		select {
		case bodies <- body:
		default:
			testingTB.Error("extra OTLP request")
		}
		response.Header().Set("Content-Type", "application/x-protobuf")
		if len(bodies) == failAt {
			response.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		response.WriteHeader(http.StatusOK)
	}))
	return server, bodies
}

func replayWorker(testingTB testing.TB, server *httptest.Server, delta bool) *generation {
	testingTB.Helper()
	controller := &Controller{
		endpoint: server.URL,
		localLog: &localLog{opts: Options{MetricsInterval: time.Hour}},
	}
	if delta {
		controller.endpoint += "/i"
		controller.opts.Token = func(context.Context) (string, error) { return "phc_local_fixture", nil }
	}
	worker, err := controller.newGeneration(2)
	if err != nil {
		testingTB.Fatal(err)
	}
	worker.transport.TLSClientConfig.RootCAs = x509.NewCertPool()
	worker.transport.TLSClientConfig.RootCAs.AddCert(server.Certificate())
	return worker
}

func replayHour(testingTB testing.TB, delta bool) [][]byte {
	testingTB.Helper()
	server, bodies := replayReceiver(testingTB, 0)
	defer server.Close()
	worker := replayWorker(testingTB, server, delta)
	defer worker.stop(false, context.Background())
	for minute := 1; minute <= 60; minute++ {
		for _, role := range []string{"service", "tray", "gui", "quick_panel", "mobile_app"} {
			sample := ResourceSample{
				ProcessRole: role, AppState: "foreground", PowerSource: "unknown",
				WindowSeconds: 60, CPUSeconds: 3, CPUProbeStatus: "ok",
				MemoryFootprintBytes: 32 << 20, MemoryProbeStatus: "ok", GoHeapBytes: 8 << 20,
				Wakeups: 2, WakeupsProbeStatus: "ok", ContextSwitches: 4, ContextSwitchesStatus: "ok",
			}
			switch minute {
			case 1:
				sample.CPUSeconds, sample.Wakeups, sample.ContextSwitches = 0, 0, 0
			case 23:
				sample.CPUSeconds = 90
			}
			if role == "quick_panel" {
				sample.Wakeups, sample.WakeupsProbeStatus = 0, "unsupported"
			}
			worker.record(metricRecord{resource: &sample})
		}
		worker.record(metricRecord{remoteApplication: true})
		worker.exportMetrics(worker.ctx, false)
		if len(bodies) != minute {
			testingTB.Fatalf("minute %d got %d requests", minute, len(bodies))
		}
	}
	close(bodies)
	var result [][]byte
	for body := range bodies {
		result = append(result, body)
	}
	return result
}

type replaySeries struct {
	name, role string
}

type replayTotal struct {
	points, count int
	sum           float64
	buckets       []uint64
	bounds        []float64
}

func replayRole(attributes []*common.KeyValue) string {
	for _, label := range attributes {
		if label.Key == "process_role" {
			return label.Value.GetStringValue()
		}
	}
	return ""
}

func readReplay(testingT *testing.T, bodies [][]byte, delta bool) map[replaySeries]*replayTotal {
	testingT.Helper()
	totals := make(map[replaySeries]*replayTotal)
	families := make(map[string]int)
	payload := 0
	for index, body := range bodies {
		payload += len(body)
		var batch collector.ExportMetricsServiceRequest
		if err := proto.Unmarshal(body, &batch); err != nil {
			testingT.Fatal(err)
		}
		for _, instrument := range batch.ResourceMetrics[0].ScopeMetrics[0].Metrics {
			add := func(labels []*common.KeyValue, temporality metrics.AggregationTemporality) *replayTotal {
				expected := metrics.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE
				if delta {
					expected = metrics.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA
				}
				if temporality != expected {
					testingT.Fatalf("wrong temporality %v", temporality)
				}
				key := replaySeries{instrument.Name, replayRole(labels)}
				total := totals[key]
				if total == nil {
					total = &replayTotal{}
					totals[key] = total
				}
				if !delta {
					*total = replayTotal{points: total.points}
				}
				total.points++
				families[key.name]++
				minute := total.points * 5
				switch {
				case key.name == replayControl || key.role == "mobile_app":
					minute = total.points
				case key.name == "unic.resource.probe_status":
					minute = 1 + (total.points-1)*59
				}
				if index+1 != minute {
					testingT.Fatalf("%v point %d arrived at minute %d, want %d", key, total.points, index+1, minute)
				}
				return total
			}
			for _, point := range instrument.GetSum().GetDataPoints() {
				total := add(point.Attributes, instrument.GetSum().AggregationTemporality)
				total.sum += point.GetAsDouble() + float64(point.GetAsInt())
			}
			for _, point := range instrument.GetHistogram().GetDataPoints() {
				total := add(point.Attributes, instrument.GetHistogram().AggregationTemporality)
				total.sum += point.GetSum()
				total.count += int(point.Count)
				if total.buckets == nil {
					total.buckets = make([]uint64, len(point.BucketCounts))
					total.bounds = point.ExplicitBounds
				}
				if !slices.Equal(total.bounds, point.ExplicitBounds) {
					testingT.Fatal("histogram boundaries changed")
				}
				for bucket, population := range point.BucketCounts {
					total.buckets[bucket] += population
				}
			}
		}
	}
	testingT.Logf("requests=%d bytes=%d points=%v", len(bodies), payload, families)
	return totals
}

func TestResourceReplay(testingT *testing.T) {
	for _, mode := range []string{"delta", "cumulative"} {
		testingT.Run(mode, func(testingT *testing.T) {
			delta := mode == "delta"
			totals := readReplay(testingT, replayHour(testingT, delta), delta)
			if len(totals) != 36 {
				testingT.Fatalf("got %d series", len(totals))
			}
			check := func(name, role string, points int, sum float64, buckets ...uint64) {
				testingT.Helper()
				total := totals[replaySeries{name, role}]
				if total == nil || total.points != points || total.sum < sum-1e-9 || total.sum > sum+1e-9 ||
					!slices.Equal(total.buckets, buckets) || (buckets != nil && total.count != 60) {
					testingT.Fatalf("%s %s got %+v, want %d points sum %g buckets %v", name, role, total, points, sum, buckets)
				}
			}
			check(replayControl, "", 60, 60)
			check("unic.resource.probe_status", "quick_panel", 2, 60)
			for _, role := range []string{"service", "tray", "gui", "quick_panel", "mobile_app"} {
				points := 12
				if role == "mobile_app" {
					points = 60
				}
				check("unic.resource.cpu.time", role, points, 264)
				check("unic.resource.window.time", role, points, 3600)
				check("unic.resource.cpu.utilization", role, points, 4.4, 1, 0, 0, 0, 58, 0, 0, 0, 0, 1, 0, 0)
				check("unic.resource.memory.footprint", role, points, 60*32<<20, 0, 0, 0, 0, 60, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)
				check("unic.resource.memory.go_heap", role, points, 60*8<<20, 0, 0, 0, 60, 0, 0, 0, 0, 0, 0, 0)
				check("unic.power.context_switches", role, points, 236)
				if role != "quick_panel" {
					check("unic.power.wakeups", role, points, 118)
				}
			}
		})
	}
}

func BenchmarkResourceReplay(benchmark *testing.B) {
	for _, mode := range []string{"delta", "cumulative"} {
		benchmark.Run(mode, func(benchmark *testing.B) {
			benchmark.ReportAllocs()
			for benchmark.Loop() {
				replayHour(benchmark, mode == "delta")
			}
		})
	}
}

func TestResourceReplayShutdown(testingT *testing.T) {
	for _, mode := range []string{"delta", "cumulative"} {
		testingT.Run(mode, func(testingT *testing.T) {
			server, bodies := replayReceiver(testingT, 0)
			defer server.Close()
			config := Config{Telemetry: Telemetry{Enabled: true, Metrics: Metrics{Enabled: true}, Endpoint: server.URL}}
			options := Options{MetricsInterval: time.Hour}
			if mode == "delta" {
				config.Telemetry.Endpoint += "/i"
				options.Token = func(context.Context) (string, error) { return "phc_local_fixture", nil }
			}
			options.Config = config
			controller := New(options)
			defer controller.Close(context.Background())
			record := func(seconds float64) {
				testingT.Helper()
				worker := controller.metrics
				if worker == nil {
					testingT.Fatal("metrics generation unavailable")
				}
				worker.transport.TLSClientConfig.RootCAs = x509.NewCertPool()
				worker.transport.TLSClientConfig.RootCAs.AddCert(server.Certificate())
				worker.recordResource(ResourceSample{
					ProcessRole: "tray", AppState: "background", PowerSource: "unknown",
					WindowSeconds: 60, CPUSeconds: seconds, WakeupsProbeStatus: "unsupported",
				})
			}
			record(42)
			config.Telemetry.Metrics.Enabled = false
			controller.Apply(config)
			if len(bodies) != 0 {
				testingT.Fatal("disable exported pending data")
			}
			config.Telemetry.Metrics.Enabled = true
			controller.Apply(config)
			record(3)
			controller.Close(context.Background())
			controller.Close(context.Background())
			if len(bodies) != 1 {
				testingT.Fatalf("shutdown sent %d requests", len(bodies))
			}
			var batch collector.ExportMetricsServiceRequest
			if err := proto.Unmarshal(<-bodies, &batch); err != nil {
				testingT.Fatal(err)
			}
			got := map[string]float64{}
			for _, instrument := range batch.ResourceMetrics[0].ScopeMetrics[0].Metrics {
				for _, point := range instrument.GetSum().GetDataPoints() {
					got[instrument.Name] += point.GetAsDouble() + float64(point.GetAsInt())
				}
			}
			if got["unic.resource.cpu.time"] != 3 || got["unic.resource.window.time"] != 60 || got["unic.resource.probe_status"] != 1 {
				testingT.Fatalf("unexpected partial window %v", got)
			}
		})
	}
}

func TestResourceReplayFailedNotification(testingT *testing.T) {
	server, bodies := replayReceiver(testingT, 1)
	defer server.Close()
	worker := replayWorker(testingT, server, false)
	defer worker.stop(false, context.Background())
	for range 60 {
		worker.recordResource(ResourceSample{ProcessRole: "gui", WakeupsProbeStatus: "unsupported"})
		worker.record(metricRecord{remoteApplication: true})
		worker.exportMetrics(worker.ctx, false)
	}
	if len(bodies) != 60 || worker.c.states[2].Failures != 1 {
		testingT.Fatalf("requests=%d failures=%d", len(bodies), worker.c.states[2].Failures)
	}
	for minute := 1; minute <= 60; minute++ {
		var batch collector.ExportMetricsServiceRequest
		if err := proto.Unmarshal(<-bodies, &batch); err != nil {
			testingT.Fatal(err)
		}
		var got []int64
		for _, instrument := range batch.ResourceMetrics[0].ScopeMetrics[0].Metrics {
			if instrument.Name == "unic.resource.probe_status" {
				for _, point := range instrument.GetSum().DataPoints {
					got = append(got, point.GetAsInt())
				}
			}
		}
		want := map[int][]int64{1: {1}, 2: {1}, 60: {60}}[minute]
		if !slices.Equal(got, want) {
			testingT.Errorf("minute %d got %v, want %v", minute, got, want)
		}
	}
}

func TestResourceReplayFailedInactiveSeries(testingT *testing.T) {
	for _, mode := range []string{"delta", "cumulative"} {
		testingT.Run(mode, func(testingT *testing.T) {
			server, bodies := replayReceiver(testingT, 5)
			defer server.Close()
			worker := replayWorker(testingT, server, mode == "delta")
			defer worker.stop(false, context.Background())
			for minute := 1; minute <= 15; minute++ {
				if minute == 5 {
					worker.recordResource(ResourceSample{ProcessRole: "tray", AppState: "foreground",
						WindowSeconds: 60, CPUSeconds: 7, WakeupsProbeStatus: "error"})
				}
				if minute == 6 {
					worker.recordResource(ResourceSample{ProcessRole: "tray", AppState: "background", WakeupsProbeStatus: "ok"})
				}
				worker.record(metricRecord{remoteApplication: true})
				worker.exportMetrics(worker.ctx, false)
			}
			if len(bodies) != 15 || worker.c.states[2].Failures != 1 {
				testingT.Fatalf("requests=%d failures=%d", len(bodies), worker.c.states[2].Failures)
			}
			for minute := 1; minute <= 15; minute++ {
				var batch collector.ExportMetricsServiceRequest
				if err := proto.Unmarshal(<-bodies, &batch); err != nil {
					testingT.Fatal(err)
				}
				var cpu float64
				var errors int64
				for _, instrument := range batch.ResourceMetrics[0].ScopeMetrics[0].Metrics {
					switch instrument.Name {
					case "unic.resource.cpu.time":
						cpu = instrument.GetSum().DataPoints[0].GetAsDouble()
					case "unic.resource.probe_status":
						errors = instrument.GetSum().DataPoints[0].GetAsInt()
					}
				}
				wantCPU, wantErrors := 0.0, int64(0)
				if minute == 5 || mode == "cumulative" && minute == 10 {
					wantCPU = 7
				}
				if minute == 5 || mode == "cumulative" && minute == 6 {
					wantErrors = 1
				}
				if cpu != wantCPU || errors != wantErrors {
					testingT.Errorf("minute %d CPU=%v errors=%d, want %v and %d", minute, cpu, errors, wantCPU, wantErrors)
				}
			}
		})
	}
}

func TestResourceReplayFailedWindow(testingT *testing.T) {
	for _, mode := range []string{"delta", "cumulative"} {
		testingT.Run(mode, func(testingT *testing.T) {
			server, bodies := replayReceiver(testingT, 5)
			defer server.Close()
			worker := replayWorker(testingT, server, mode == "delta")
			defer worker.stop(false, context.Background())
			for minute := 1; minute <= 10; minute++ {
				worker.recordResource(ResourceSample{
					ProcessRole: "service", AppState: "background", PowerSource: "unknown",
					WindowSeconds: 60, CPUSeconds: float64(minute),
				})
				worker.record(metricRecord{remoteApplication: true})
				worker.exportMetrics(worker.ctx, false)
			}
			if len(bodies) != 10 || worker.c.states[2].Failures != 1 {
				testingT.Fatalf("requests=%d failures=%d", len(bodies), worker.c.states[2].Failures)
			}
			got := map[int]float64{}
			for minute := 1; minute <= 10; minute++ {
				var batch collector.ExportMetricsServiceRequest
				if err := proto.Unmarshal(<-bodies, &batch); err != nil {
					testingT.Fatal(err)
				}
				for _, instrument := range batch.ResourceMetrics[0].ScopeMetrics[0].Metrics {
					if instrument.Name == "unic.resource.cpu.time" {
						got[minute] = instrument.GetSum().DataPoints[0].GetAsDouble()
					}
				}
			}
			want := 40.0
			if mode == "cumulative" {
				want = 55
			}
			if len(got) != 2 || got[5] != 15 || got[10] != want {
				testingT.Fatalf("unexpected CPU windows after failure %v", got)
			}
		})
	}
}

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

	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	collector "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	common "go.opentelemetry.io/proto/otlp/common/v1"
	metrics "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/proto"
)

const replayControl = "unic.sync.remote_applications"

func replayTick(worker *generation) {
	worker.collectStartup()
	worker.collectHealth()
	worker.collectResources()
	var data metricdata.ResourceMetrics
	err := worker.reader.Collect(worker.ctx, &data)
	if err == nil {
		data.Resource = worker.resource
		err = worker.metricExporter.Export(worker.ctx, &data)
	}
	worker.c.exported(2, err, worker.ctx, int(worker.wire.status.Load()))
}

func replayHour(testingTB testing.TB, delta bool) [][]byte {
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
		response.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	controller := &Controller{endpoint: server.URL, opts: Options{MetricsInterval: time.Hour}}
	if delta {
		controller.endpoint += "/i"
		controller.opts.Token = func(context.Context) (string, error) { return "phc_local_fixture", nil }
	}
	worker, err := controller.newGeneration(2)
	if err != nil {
		testingTB.Fatal(err)
	}
	defer worker.stop(false, context.Background())
	worker.transport.TLSClientConfig.RootCAs = x509.NewCertPool()
	worker.transport.TLSClientConfig.RootCAs.AddCert(server.Certificate())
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
		replayTick(worker)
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
				if delta != (temporality == metrics.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA) {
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
				if key.name == replayControl && index+1 != total.points {
					testingT.Fatal("missing minute control")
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
			check("unic.resource.probe_status", "quick_panel", 60, 60)
			for _, role := range []string{"service", "tray", "gui", "quick_panel", "mobile_app"} {
				points := 60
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

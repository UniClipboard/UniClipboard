//go:build !unic_client

package observability

import (
	"context"
	"maps"
	"math"
	"slices"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/sdk/instrumentation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/exemplar"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/resource"
)

type resourceSeries struct {
	name   string
	labels attribute.Distinct
}

func (inst *resourceInstruments) addPower(ctx context.Context, counter metric.Int64Counter, name string, value uint64, attrs ...attribute.KeyValue) {
	if inst.powerTotals != nil {
		set := attribute.NewSet(attrs...)
		key := resourceSeries{name, set.Equivalent()}
		value = min(value, math.MaxInt64-inst.powerTotals[key])
		inst.powerTotals[key] += value
	}
	counter.Add(ctx, int64(value), inst.labels(name, attrs...))
}

func (inst *resourceInstruments) labels(name string, attrs ...attribute.KeyValue) metric.MeasurementOption {
	set := attribute.NewSet(attrs...)
	if inst.dirty != nil {
		inst.dirty[resourceSeries{name, set.Equivalent()}] = true
	}
	return metric.WithAttributeSet(set)
}

type probeKey struct {
	role, probe string
}

type probeCounts struct {
	pending, total int64
	undelivered    bool
	collected      bool
	start          time.Time
}

type probeRun struct {
	last                string
	prompt              int64
	promptOutstanding   bool
	unsupported, errors probeCounts
}

type desktopWindows struct {
	mu          sync.Mutex
	meter       *sdkmetric.MeterProvider
	reader      *sdkmetric.ManualReader
	inst        resourceInstruments
	collected   map[resourceSeries]bool
	temporality metricdata.Temporality
	minute      int
	start       time.Time
	probes      map[probeKey]*probeRun
}

func (windows *desktopWindows) init(temporality metricdata.Temporality, host *resource.Resource) error {
	windows.start = time.Now()
	windows.temporality = temporality
	windows.probes = make(map[probeKey]*probeRun)
	windows.inst.powerTotals = make(map[resourceSeries]uint64)
	if temporality == metricdata.CumulativeTemporality {
		windows.inst.dirty = make(map[resourceSeries]bool)
		windows.collected = make(map[resourceSeries]bool)
	}
	windows.reader = sdkmetric.NewManualReader(sdkmetric.WithTemporalitySelector(func(sdkmetric.InstrumentKind) metricdata.Temporality { return temporality }))
	windows.meter = sdkmetric.NewMeterProvider(sdkmetric.WithResource(host), sdkmetric.WithReader(windows.reader), sdkmetric.WithCardinalityLimit(1024), sdkmetric.WithExemplarFilter(exemplar.AlwaysOffFilter))
	return windows.inst.init(windows.meter.Meter("unic.observability", metric.WithInstrumentationVersion("1")))
}

func (windows *desktopWindows) observe(role, probe, status string) {
	key := probeKey{role, probe}
	run := windows.probes[key]
	if run == nil {
		if status != "unsupported" && status != "error" {
			return
		}
		run = &probeRun{}
		run.unsupported.start, run.errors.start = windows.start, windows.start
		windows.probes[key] = run
	}
	if status == "" && (probe == "wakeups" || probe == "context_switches") {
		return
	}
	switch status {
	case "unsupported":
		run.unsupported.pending++
	case "error":
		run.errors.pending++
	}
	if status != run.last {
		run.prompt = run.unsupported.pending
		run.last = status
	}
}

func (windows *desktopWindows) statuses(flush bool) metricdata.Sum[int64] {
	now := time.Now()
	sum := metricdata.Sum[int64]{Temporality: windows.temporality, IsMonotonic: true}
	for key, run := range windows.probes {
		emit := func(status string, counts *probeCounts, value int64) {
			if value == 0 && !counts.undelivered {
				return
			}
			counts.pending -= value
			if windows.temporality == metricdata.CumulativeTemporality {
				counts.total += value
				value = counts.total
				counts.collected = true
			}
			sum.DataPoints = append(sum.DataPoints, metricdata.DataPoint[int64]{
				Attributes: attribute.NewSet(attribute.String("process_role", key.role), attribute.String("probe", key.probe), attribute.String("status", status)),
				StartTime:  counts.start, Time: now, Value: value,
			})
			if windows.temporality == metricdata.DeltaTemporality {
				counts.start = now
			}
		}
		if run.prompt > 0 && windows.temporality == metricdata.CumulativeTemporality {
			run.promptOutstanding = true
		}
		if flush || windows.minute == 0 {
			run.prompt = run.unsupported.pending
		}
		if flush || windows.minute == 0 || run.prompt > 0 || run.promptOutstanding {
			emit("unsupported", &run.unsupported, run.prompt)
		}
		emit("error", &run.errors, run.errors.pending)
		run.prompt = 0
	}
	return sum
}

func (windows *desktopWindows) collect(ctx context.Context, data *metricdata.ResourceMetrics, flush bool) error {
	if windows.reader == nil {
		return nil
	}
	windows.mu.Lock()
	defer windows.mu.Unlock()
	if !flush {
		windows.minute = (windows.minute + 1) % 60
	}
	if flush || windows.minute%5 == 0 {
		var resources metricdata.ResourceMetrics
		if err := windows.reader.Collect(ctx, &resources); err != nil {
			return err
		}
		for _, scope := range resources.ScopeMetrics {
			for _, instrument := range scope.Metrics {
				windows.appendMetric(data, instrument)
			}
		}
		windows.collected, windows.inst.dirty = windows.inst.dirty, windows.collected
		clear(windows.inst.dirty)
		if windows.temporality == metricdata.DeltaTemporality {
			clear(windows.inst.powerTotals)
		}
	}
	status := windows.statuses(flush)
	if len(status.DataPoints) > 0 {
		windows.appendMetric(data, metricdata.Metrics{Name: "unic.resource.probe_status", Unit: "{sample}", Data: status})
	}
	return nil
}

func (windows *desktopWindows) finishExport(success bool) {
	if windows.temporality != metricdata.CumulativeTemporality {
		return
	}
	windows.mu.Lock()
	defer windows.mu.Unlock()
	if !success {
		maps.Copy(windows.inst.dirty, windows.collected)
	}
	clear(windows.collected)
	for _, run := range windows.probes {
		if success {
			run.promptOutstanding = false
		}
		for _, counts := range []*probeCounts{&run.unsupported, &run.errors} {
			if counts.collected {
				counts.undelivered = !success
				counts.collected = false
			}
		}
	}
}

func (windows *desktopWindows) appendMetric(data *metricdata.ResourceMetrics, instrument metricdata.Metrics) {
	var existing *metricdata.Metrics
	if len(data.ScopeMetrics) != 0 {
		for index := range data.ScopeMetrics[0].Metrics {
			candidate := &data.ScopeMetrics[0].Metrics[index]
			if candidate.Name == instrument.Name {
				existing = candidate
				break
			}
		}
	}
	skip := func(attrs attribute.Set) bool {
		return windows.inst.dirty != nil && instrument.Name != "unic.resource.probe_status" && !windows.inst.dirty[resourceSeries{instrument.Name, attrs.Equivalent()}]
	}
	switch values := instrument.Data.(type) {
	case metricdata.Sum[int64]:
		values.DataPoints = slices.DeleteFunc(values.DataPoints, func(point metricdata.DataPoint[int64]) bool { return skip(point.Attributes) })
		if len(values.DataPoints) == 0 {
			return
		}
		if existing != nil {
			values.DataPoints = append(values.DataPoints, existing.Data.(metricdata.Sum[int64]).DataPoints...)
		}
		instrument.Data = values
	case metricdata.Sum[float64]:
		values.DataPoints = slices.DeleteFunc(values.DataPoints, func(point metricdata.DataPoint[float64]) bool { return skip(point.Attributes) })
		if len(values.DataPoints) == 0 {
			return
		}
		if existing != nil {
			values.DataPoints = append(values.DataPoints, existing.Data.(metricdata.Sum[float64]).DataPoints...)
		}
		instrument.Data = values
	case metricdata.Histogram[float64]:
		values.DataPoints = slices.DeleteFunc(values.DataPoints, func(point metricdata.HistogramDataPoint[float64]) bool { return skip(point.Attributes) })
		if len(values.DataPoints) == 0 {
			return
		}
		if existing != nil {
			values.DataPoints = append(values.DataPoints, existing.Data.(metricdata.Histogram[float64]).DataPoints...)
		}
		instrument.Data = values
	}
	if existing != nil {
		*existing = instrument
		return
	}
	if len(data.ScopeMetrics) == 0 {
		data.ScopeMetrics = append(data.ScopeMetrics, metricdata.ScopeMetrics{Scope: instrumentation.Scope{Name: "unic.observability", Version: "1"}})
	}
	scope := &data.ScopeMetrics[0]
	scope.Metrics = append(scope.Metrics, instrument)
}

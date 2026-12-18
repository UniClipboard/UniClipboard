//go:build !unic_client

package observability

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

type startupInstruments struct {
	attempts metric.Int64Counter
	slow     metric.Int64Counter
	total    metric.Float64Histogram
	stage    metric.Float64Histogram
}

func (s *startupInstruments) init(m metric.Meter) error {
	var err error
	s.attempts, err = m.Int64Counter("unic.startup.attempts", metric.WithUnit("{attempt}"))
	if err != nil {
		return err
	}
	s.slow, err = m.Int64Counter("unic.startup.slow", metric.WithUnit("{attempt}"))
	if err != nil {
		return err
	}
	buckets := metric.WithExplicitBucketBoundaries(.025, .05, .1, .25, .5, 1, 1.5, 2, 3, 5, 10, 20, 30, 60, 120, 300)
	s.total, err = m.Float64Histogram("unic.startup.duration", metric.WithUnit("s"), buckets)
	if err != nil {
		return err
	}
	s.stage, err = m.Float64Histogram("unic.startup.stage.duration", metric.WithUnit("s"), buckets)
	return err
}

func (s *startupInstruments) record(ctx context.Context, m startupMeasurement) {
	base := []attribute.KeyValue{
		attribute.String("product", m.Product), attribute.String("product_version", m.Version),
		attribute.String("launch_kind", m.Kind), attribute.String("service_state", m.Service),
	}
	phase := attribute.String("phase", m.Phase)
	if m.Result == "slow" {
		s.slow.Add(ctx, 1, metric.WithAttributes(append(base, phase)...))
		return
	}
	base = append(base, attribute.String("result", m.Result))
	s.attempts.Add(ctx, 1, metric.WithAttributes(append(base, phase, attribute.String("code", m.Code))...))
	if m.Result == "interrupted" {
		return
	}
	s.total.Record(ctx, float64(m.DurationMS)/1000, metric.WithAttributes(base...))
	for _, stage := range m.Stages {
		s.stage.Record(ctx, float64(stage.DurationMS)/1000, metric.WithAttributes(append(base, attribute.String("phase", stage.Phase))...))
	}
}

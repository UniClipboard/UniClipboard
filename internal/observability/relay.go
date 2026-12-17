//go:build !unic_client

package observability

import (
	"context"
	"net/netip"
	"net/url"
	"runtime"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/uniclipboard/unic/internal/syncdiag"
)

// Until fleet-wide pre-billing admission is verified, only an explicit
// loopback collector may receive Relay metrics. Never use a release sink.
func localRelayMetrics(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Path != "" && u.Path != "/" || endpoint == releaseEndpoint() {
		return false
	}
	ip, err := netip.ParseAddr(u.Hostname())
	return err == nil && ip.IsLoopback()
}

func (c *Controller) RelayEpoch() uint64 {
	if !c.relayLocal {
		return 0
	}
	return c.SyncEpoch()
}

type relayInstruments struct {
	operations metric.Int64Counter
	duration   metric.Float64Histogram
	speed      metric.Float64Histogram
}

func (i *relayInstruments) init(m metric.Meter) error {
	var err error
	i.operations, err = m.Int64Counter("unic.relay.operations")
	if err != nil {
		return err
	}
	i.duration, err = m.Float64Histogram("unic.relay.duration", metric.WithUnit("s"), metric.WithExplicitBucketBoundaries(.001, .005, .01, .025, .05, .1, .25, .5, 1, 2, 5, 10, 20, 30, 60, 120, 300, 900))
	if err != nil {
		return err
	}
	i.speed, err = m.Float64Histogram("unic.relay.bytes_per_second", metric.WithExplicitBucketBoundaries(16384, 65536, 262144, 1048576, 4194304, 16777216, 67108864, 268435456))
	return err
}

func (i *relayInstruments) record(r syncdiag.Record) {
	if i.operations == nil {
		return
	}
	ctx := context.Background()
	attrs := []attribute.KeyValue{attribute.String("node", r.Node), attribute.String("platform", runtime.GOOS), attribute.String("phase", r.Phase)}
	switch r.Phase {
	case "store", "receive":
		attrs = append(attrs, attribute.String("size_class", syncdiag.SizeClass(r.Bytes)))
	}
	i.operations.Add(ctx, 1, metric.WithAttributes(append(attrs, attribute.String("result", r.Result))...))
	if r.Result != "succeeded" {
		return
	}
	switch r.Phase {
	case "heartbeat", "retry", "reconnect", "fallback":
		return
	}
	if r.Bytes > 0 && r.Phase != "store" && r.Phase != "receive" {
		attrs = append(attrs, attribute.String("size_class", syncdiag.SizeClass(r.Bytes)))
	}
	opt := metric.WithAttributes(attrs...)
	i.duration.Record(ctx, r.Duration.Seconds(), opt)
	if (r.Phase == "upload" || r.Phase == "download") && r.Bytes > 0 && r.Duration > 0 {
		i.speed.Record(ctx, float64(r.Bytes)/r.Duration.Seconds(), opt)
	}
}

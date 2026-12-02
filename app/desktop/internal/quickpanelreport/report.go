// Package quickpanelreport submits bounded, anonymous Quick Panel latency and
// reliability samples to the profile's single unicd OTLP exporter.
package quickpanelreport

import (
	"context"
	"sync"
	"time"

	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/observability"
)

const (
	queueCap    = 64
	sendTimeout = time.Second
)

type sendItem struct {
	epoch  uint64
	ctx    context.Context
	sample observability.QuickPanelSample
}

// Options configures a Quick Panel telemetry reporter.
type Options struct {
	Socket   string
	Settings *config.Manager
	Client   *api.Client
	SendFunc func(context.Context, observability.QuickPanelSample) error // optional test hook
}

// Reporter forwards bounded Quick Panel samples to POST /v1/diagnostics/quick-panel-sample
// only while telemetry.enabled && telemetry.metrics.enabled is true.
// Submit never blocks UI or shortcut callbacks and drops silently when disabled or full.
type Reporter struct {
	rootCtx context.Context
	sendFn  func(context.Context, observability.QuickPanelSample) error

	queue chan sendItem
	stop  chan struct{}
	done  chan struct{}

	mu         sync.Mutex
	enabled    bool
	epoch      uint64
	stopped    bool
	sendCtx    context.Context
	sendCancel context.CancelFunc
}

// New creates and starts a Reporter bound to ctx. Call Close on role shutdown.
func New(ctx context.Context, opts Options) *Reporter {
	sendFn := opts.SendFunc
	if sendFn == nil {
		client := opts.Client
		if client == nil {
			client = api.NewClient(opts.Socket)
		}
		sendFn = client.SendQuickPanelSample
	}
	enabled := false
	if opts.Settings != nil {
		cfg := opts.Settings.Current()
		enabled = cfg.Telemetry.Enabled && cfg.Telemetry.Metrics.Enabled
	}
	r := &Reporter{
		rootCtx: ctx,
		sendFn:  sendFn,
		queue:   make(chan sendItem, queueCap),
		stop:    make(chan struct{}),
		done:    make(chan struct{}),
		enabled: enabled,
	}
	if enabled {
		r.epoch = 1
		r.sendCtx, r.sendCancel = context.WithCancel(ctx)
	}
	go r.run()
	return r
}

// SetEnabled updates whether reporting is active. Disabling immediately cancels
// in-flight IPC and discards queued samples.
func (r *Reporter) SetEnabled(enabled bool) {
	if r == nil {
		return
	}
	r.mu.Lock()
	if r.stopped || r.enabled == enabled {
		r.mu.Unlock()
		return
	}
	r.enabled = enabled
	r.epoch++
	if r.sendCancel != nil {
		r.sendCancel()
		r.sendCancel = nil
		r.sendCtx = nil
	}
	if enabled {
		r.sendCtx, r.sendCancel = context.WithCancel(r.rootCtx)
	}
	r.mu.Unlock()
	if !enabled {
		r.drainQueue()
	}
}

// Submit enqueues a Quick Panel sample without blocking. Drops silently when
// disabled, stopped, invalid, or when the 64-item queue is full.
func (r *Reporter) Submit(sample observability.QuickPanelSample) {
	if r == nil {
		return
	}
	if !observability.ValidateQuickPanelSample(&sample) {
		return
	}
	r.mu.Lock()
	if r.stopped || !r.enabled || r.sendCtx == nil {
		r.mu.Unlock()
		return
	}
	item := sendItem{epoch: r.epoch, ctx: r.sendCtx, sample: sample}
	r.mu.Unlock()
	select {
	case r.queue <- item:
	default:
	}
}

// Close cancels in-flight IPC, discards queued samples, and waits for the worker to exit.
func (r *Reporter) Close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	if r.stopped {
		r.mu.Unlock()
		return
	}
	r.stopped = true
	r.enabled = false
	r.epoch++
	if r.sendCancel != nil {
		r.sendCancel()
		r.sendCancel = nil
		r.sendCtx = nil
	}
	close(r.stop)
	r.mu.Unlock()
	r.drainQueue()
	<-r.done
}

func (r *Reporter) drainQueue() {
	for {
		select {
		case <-r.queue:
		default:
			return
		}
	}
}

func (r *Reporter) run() {
	defer close(r.done)
	for {
		select {
		case <-r.stop:
			return
		case <-r.rootCtx.Done():
			return
		case item := <-r.queue:
			r.mu.Lock()
			active := !r.stopped && r.enabled && r.epoch == item.epoch
			r.mu.Unlock()
			if !active || item.ctx.Err() != nil {
				continue
			}
			callCtx, cancel := context.WithTimeout(item.ctx, sendTimeout)
			_ = r.sendFn(callCtx, item.sample)
			cancel()
		}
	}
}

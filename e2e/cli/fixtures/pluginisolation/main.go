// Command pluginisolation records callback entry outside the service profile.
// Each file contains one byte per event. No request data leaves the process.
package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/uniclipboard/unic/plugin"
)

var counters string

type instance struct{ id string }
type callbacks struct{ instance }
type backend struct{ instance }
type processor struct{ instance }

func (p instance) count(event string) {
	f, err := os.OpenFile(filepath.Join(counters, p.id+"."+event), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		os.Exit(2)
	}
	_, err = f.WriteString("1")
	if f.Close() != nil || err != nil {
		os.Exit(2)
	}
}

func flag(name string) bool {
	_, err := os.Stat(filepath.Join(counters, name))
	return err == nil
}

func (p instance) Init(context.Context, plugin.Host, plugin.Config) error {
	p.count("init")
	if p.id == "example.sender" && flag("hold-update") {
		p.count("updating")
		for range 500 {
			if !flag("hold-update") {
				return nil
			}
			time.Sleep(5 * time.Millisecond)
		}
		return context.DeadlineExceeded
	}
	return nil
}

func (p instance) Start(ctx context.Context) error {
	p.count("start")
	if p.id == "example.callbacks" && flag("hold-start") {
		p.count("starting")
		for flag("hold-start") && ctx.Err() == nil {
			time.Sleep(5 * time.Millisecond)
		}
	}
	return ctx.Err()
}

func (p instance) Close(ctx context.Context) error {
	p.count("close")
	if p.id == "example.sender.alias" && flag("stall-close") {
		p.count("stalled")
		// Ignore cancellation past the host's entire stop budget.
		time.Sleep(6 * time.Second)
	}
	return ctx.Err()
}

func (p callbacks) Spec() plugin.Spec {
	return plugin.Spec{ID: p.id, Version: "1.0.0", APIVersion: 1,
		Capabilities: []string{plugin.CapAction, plugin.CapObserver, plugin.CapEnricher},
		Actions: []plugin.ActionSpec{{ID: "probe", Title: "Probe", Accepts: []string{"text"},
			Placements: []string{"history.item_menu"}, PostActions: []string{"none"}}},
		Enricher:   &plugin.EnricherSpec{Accepts: []string{"text"}, Triggers: []string{plugin.EnrichTriggerManual}},
		Management: []plugin.ManagementOperation{{ID: "probe", Label: "Probe"}}}
}

// Try to return success after cancellation. The host must discard the result.
func (p callbacks) enter(ctx context.Context, op string) bool {
	block := p.id == "example.callbacks" && flag("hold")
	p.count(op)
	if block {
		<-ctx.Done()
		if op == "manage" {
			// Cooperative cleanup takes less than the cancellation grace.
			p.count("manage-cancelling")
			time.Sleep(50 * time.Millisecond)
		}
		p.count(op + "-cancelled")
	}
	return block
}

func (p callbacks) Run(ctx context.Context, a plugin.ActionContext) error {
	if p.id == "example.restart" {
		p.count("crash")
		os.Exit(3)
	}
	if p.enter(ctx, "action") {
		return a.SetText("late-action")
	}
	return a.SetText("completed-action")
}

func (p callbacks) Enrich(ctx context.Context, e plugin.EnrichContext) error {
	tag := "completed-enrichment"
	if p.enter(ctx, "enrich") {
		tag = "late-enrichment"
	}
	return e.SetResult(plugin.EnrichmentResult{Status: plugin.EnrichStatusOK, AddTags: []string{tag}})
}

func (p callbacks) Manage(ctx context.Context, in plugin.ManagementRequest) (plugin.ManagementResult, error) {
	if in.Method != "describe" {
		return plugin.ManagementResult{}, plugin.ErrInvalidArgument
	}
	p.enter(ctx, "manage")
	return plugin.ManagementResult{Available: []string{"probe"}}, nil
}

func (p callbacks) OnEvent(ctx context.Context, ev plugin.Event) error {
	if ev.Kind == plugin.EventCommitted {
		p.count("observe")
	}
	return ctx.Err()
}

func (p processor) Spec() plugin.Spec {
	return plugin.Spec{ID: p.id, Version: "1.0.0", APIVersion: 1, Capabilities: []string{plugin.CapProcessor}}
}

func (p processor) Process(ctx context.Context, item plugin.ProcessContext) error {
	p.count("process")
	if !flag("hold-processor") {
		return item.AddTag("processor-ready")
	}
	if err := item.AddTag("late-processor"); err != nil {
		return err
	}
	p.count("holding")
	<-ctx.Done()
	p.count("cancelled")
	return nil
}

func (p backend) Spec() plugin.Spec {
	return plugin.Spec{ID: "example.sender", Version: "1.0.0", APIVersion: 1, Capabilities: []string{plugin.CapSyncBackend},
		ExternalChannels: true, TransportKind: plugin.TransportObjectStore}
}
func (backend) SetReceiver(plugin.Receiver) {}
func (p backend) PairChannel(ctx context.Context, _ string) ([]byte, string, error) {
	p.count("pair")
	return []byte("synthetic-group"), "Synthetic group", ctx.Err()
}
func (p backend) Submit(_ context.Context, v plugin.SyncView, h plugin.SyncHost) (bool, error) {
	p.count("submit")
	// The transfer stays queued until the host retires this process.
	if err := h.Register(v.Targets); err != nil {
		return false, err
	}
	if p.id == "example.sender" && flag("crash-armed") {
		go func() {
			for flag("crash-armed") {
				time.Sleep(5 * time.Millisecond)
			}
			p.count("crash")
			os.Exit(3)
		}()
	}
	return true, nil
}

func main() {
	dir, err := os.Getwd()
	if err != nil {
		os.Exit(2)
	}
	i := instance{filepath.Base(dir)}
	i.count("launch")
	var p plugin.Plugin = callbacks{i}
	if strings.HasPrefix(i.id, "example.sender") {
		p = backend{i}
	}
	if i.id == "example.processor" {
		p = processor{i}
	}
	if plugin.Serve(p) != nil {
		os.Exit(1)
	}
}

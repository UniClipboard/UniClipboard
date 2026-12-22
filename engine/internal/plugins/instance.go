package plugins

import (
	"iter"
	"slices"
	"sync/atomic"

	"github.com/uniclipboard/unic/plugin"
)

// Instance contains only the capabilities of one running implementation.
// A single gate covers actions, processors and observers. An enricher uses
// its own slot so background work cannot block the processing chain.
type Instance struct {
	Plugin   plugin.Plugin
	Actions  []Action
	Enricher *Enricher
	Gate     *Gate
}

// Chain is assembled before the first event. Detachment publishes a filtered
// copy so dispatchers can finish walking their original snapshot.
type Chain struct {
	current atomic.Pointer[callbacks]
}

type callbacks struct {
	processors [2][]*Processor
	observers  []*observer
}

type Processor struct {
	ID, Stage string
	BlockSync bool
	Impl      plugin.Processor
	events    []string
	gate      *Gate
}

// Activate binds validated capabilities only after a successful Start.
// Backends are dispatched exclusively through their transport adapters.
func (c *Chain) Activate(impl plugin.Plugin, spec plugin.Spec, events []string, blockSync bool, actions []Action) Instance {
	in := Instance{Plugin: impl}
	if spec.TransportKind != "" {
		return in
	}
	in.Actions = actions
	if enr, ok := impl.(plugin.Enricher); ok {
		in.Enricher = NewEnricher(spec, enr)
	}
	proc, processes := impl.(plugin.Processor)
	obs, observes := impl.(plugin.Observer)
	if processes || observes || len(actions) != 0 {
		in.Gate = NewGate()
	}
	if processes || observes {
		events = slices.Clone(events)
		if c.current.Load() == nil {
			c.current.Store(&callbacks{})
		}
	}
	live := c.current.Load()
	if processes {
		p := &Processor{ID: spec.ID, Stage: plugin.EffectiveProcessorStage(spec.ProcessorStage), BlockSync: blockSync, Impl: proc, events: events, gate: in.Gate}
		stage := 1
		if p.Stage == plugin.ProcessorStageGuard {
			stage = 0
		}
		live.processors[stage] = append(live.processors[stage], p)
	}
	if observes {
		live.observers = append(live.observers, newObserver(events, obs, in.Gate))
	}
	return in
}

// Processors preserves activation order inside each stage.
func (c *Chain) Processors(event string) iter.Seq[*Processor] {
	return func(yield func(*Processor) bool) {
		live := c.current.Load()
		if live == nil {
			return
		}
		for _, stage := range live.processors {
			for _, p := range stage {
				if (len(p.events) == 0 || slices.Contains(p.events, event)) && !yield(p) {
					return
				}
			}
		}
	}
}

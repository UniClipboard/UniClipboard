package plugins

import (
	"context"
	"errors"

	"github.com/uniclipboard/unic/engine/api"
)

// Retire detaches the host-selected group without running a settings commit.
// The change lock serializes removal with replacement, rollback and shutdown.
func (m *Manager[B, P]) Retire(ctx context.Context, ids []string) error {
	m.reg.Changes.Lock()
	defer m.reg.Changes.Unlock()
	selected := make(map[api.PluginID]bool, len(ids))
	for _, id := range ids {
		selected[api.PluginID(id)] = true
	}
	_, current := m.Snapshot()
	var removed, remaining Slots[B]
	hasBackend := false
	for _, in := range current {
		if !selected[in.ID] {
			remaining = append(remaining, in)
			continue
		}
		removed = append(removed, in)
		if in.Gate != nil {
			in.Gate.retire()
		}
		if in.Enricher != nil {
			in.Enricher.Retire()
		}
		if !m.host.IsZero(in.Backend) {
			hasBackend = true
			m.host.PrepareClose(in.Backend)
		}
		if p, ok := in.Plugin.(interface{ Revoke() }); ok {
			p.Revoke()
		}
	}
	if len(removed) == 0 {
		return nil
	}
	m.rt.Lock()
	for _, in := range removed {
		if !m.host.IsZero(in.Backend) {
			m.host.DeleteBackendPolicyLocked(in.ID)
		}
	}
	observers := m.reg.Chain.detach()
	m.publishLocked(remaining)
	m.host.OnMembershipChangedLocked(hasBackend)
	m.rt.Unlock()

	// Close independent runtimes concurrently within one shutdown budget.
	// Keep the directory lock until the corresponding process has exited.
	done := make(chan error, len(removed)+len(observers))
	for _, o := range observers {
		close(o.stop)
		go func() {
			<-o.done
			done <- nil
		}()
	}
	for _, in := range removed {
		go func() {
			// A callback may own the gate before entering the Lua VM. Wait for
			// its exit even if the outer cleanup budget has already elapsed.
			if in.Gate != nil {
				in.Gate.slot <- struct{}{}
				<-in.Gate.slot
			}
			err := in.Plugin.Close(ctx)
			if in.Dir != nil {
				err = errors.Join(err, in.Dir.Release())
			}
			done <- err
		}()
	}
	var err error
	for range cap(done) {
		select {
		case result := <-done:
			err = errors.Join(err, result)
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return err
}

func (c *Chain) detach() []*observer {
	old := c.current.Load()
	if old == nil {
		return nil
	}
	next := &callbacks{}
	for i, stage := range old.processors {
		for _, proc := range stage {
			if !proc.gate.Retired() {
				next.processors[i] = append(next.processors[i], proc)
			}
		}
	}
	var removed []*observer
	for _, o := range old.observers {
		if o.gate.Retired() {
			removed = append(removed, o)
		} else {
			next.observers = append(next.observers, o)
		}
	}
	c.current.Store(next)
	return removed
}

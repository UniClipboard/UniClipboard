package usecase

import (
	"context"

	"github.com/uniclipboard/unic/engine/internal/events"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
)

// Subscription is a test-only adapter so existing usecase white-box tests can
// keep calling SubscribeEvents until those suites move to their target owners.
type Subscription struct {
	sub *events.Subscription[State, EventKind, ObjectRef]
}

func (e *Node) SubscribeEvents(ctx context.Context) (*Subscription, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return nil, gerr
	}
	defer release()
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	sub, err := events.SubscribeWithSnapshot(&e.events, e.StateSnapshotLocked, func(s State) State { return s.clone() })
	if err != nil {
		return nil, err
	}
	return &Subscription{sub: sub}, nil
}

func (s *Subscription) Snapshot() State { return s.sub.Snapshot() }

func (s *Subscription) Next(ctx context.Context) (Event, error) {
	change, err := s.sub.Next(ctx)
	if err != nil {
		return Event{}, err
	}
	return Event{
		InstanceID: s.sub.Snapshot().InstanceID,
		Revision:   change.Revision,
		AtMs:       change.AtMs,
		Kind:       change.Kind,
		Objects:    change.Objects,
	}, nil
}

func (s *Subscription) Close() error { return s.sub.Close() }

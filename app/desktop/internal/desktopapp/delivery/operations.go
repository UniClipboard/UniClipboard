// Package delivery owns sends and the operations that report their outcomes.
package delivery

import (
	"context"
	"slices"
	"time"

	port "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/delivery"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// A window and a Quick Panel each own a Session. All mutations run on the
// owner. One in-flight read can have one coalesced request behind it.
type Session struct {
	ctx    context.Context
	client *api.Client
	post   func(func())

	pending    bool
	cancelRead context.CancelFunc
	generation uint64
	next       time.Time

	send      *send
	active    []engine.Operation
	byHistory map[string]engine.Operation
	retries   map[engineapi.RequestID]retry
}

func New(ctx context.Context, client *api.Client, post func(func())) *Session {
	return &Session{ctx: ctx, client: client, post: post, pending: true}
}

func (s *Session) Request()            { s.pending = true }
func (s *Session) Busy() bool          { return s.pending || s.cancelRead != nil }
func (s *Session) Deadline() time.Time { return s.next }

func (s *Session) Recover() {
	if s.cancelRead != nil {
		s.cancelRead()
		s.generation++
	}
	s.Request()
}

func (s *Session) Update() {
	ctx, client, post := s.ctx, s.client, s.post
	if s.cancelRead != nil || client == nil || ctx.Err() != nil {
		return
	}
	if !s.pending && (s.next.IsZero() || time.Now().Before(s.next)) {
		return
	}
	work, cancel := context.WithTimeout(ctx, 5*time.Second)
	generation, scheduled := s.generation, s.next
	s.cancelRead, s.pending, s.next = cancel, false, time.Time{}
	go func() {
		defer cancel()
		ops, err := client.Operations(work, api.OperationsFilter{})
		post(func() {
			s.cancelRead = nil
			if generation != s.generation || ctx.Err() != nil {
				return
			}
			if err != nil {
				s.next = scheduled
				if !s.next.After(time.Now()) {
					s.next = time.Now().Add(2 * time.Second)
				}
				return
			}
			s.Observe(ops)
		})
	}()
}

const recentWindow = 8 * time.Second

type retry struct {
	targets   []engine.TargetStatus
	sources   []engineapi.OperationID
	seen      bool
	expiresAt time.Time
}

// Operation returns the most recent send for this record. Treat its targets as read-only.
func (s *Session) Operation(id string) (engine.Operation, bool) {
	op, ok := s.byHistory[id]
	return op, ok
}

func (s *Session) ActiveCount() int { return len(s.active) }

// Observe consumes a newest-first service snapshot. A retry replaces only
// matching targets. Older operations can still report receipts for other peers.
func (s *Session) Observe(ops []engine.Operation) {
	now := time.Now()
	byHistory := make(map[string]engine.Operation, len(ops))
	active := make([]engine.Operation, 0, len(ops))
	seenRetries := make(map[engineapi.RequestID]struct{}, len(s.retries))
	operationsByID := indexRetryOperations(ops, s.retries)
	hasInFlight := false
	var nextExpiry time.Time

	for _, op := range ops {
		if op.Kind == engineapi.OperationReceive && !op.Done() {
			hasInFlight = true
		}
		if op.Kind != engineapi.OperationSend {
			continue
		}
		projected := op
		if r, ok := s.retries[op.RequestID]; ok {
			seenRetries[op.RequestID] = struct{}{}
			projected.Targets = r.reconcile(operationsByID, op.Targets)
			s.retries[op.RequestID] = r
		}
		id := string(op.HistoryID)
		if _, exists := byHistory[id]; id != "" && !exists {
			byHistory[id] = projected
		}
		if !op.Done() {
			hasInFlight = true
			active = append(active, op)
			continue
		}
		updated := time.UnixMilli(op.UpdatedAtMs)
		if age := now.Sub(updated); age < 0 || age > recentWindow {
			continue
		}
		active = append(active, op)
		if exp := updated.Add(recentWindow); nextExpiry.IsZero() || exp.Before(nextExpiry) {
			nextExpiry = exp
		}
	}

	for req, retry := range s.retries {
		if _, ok := seenRetries[req]; !ok && (retry.seen || (!retry.expiresAt.IsZero() && now.After(retry.expiresAt))) {
			delete(s.retries, req)
		}
	}
	s.byHistory = byHistory
	s.active = active
	s.next = nextExpiry
	if hasInFlight {
		s.next = now.Add(500 * time.Millisecond)
	}
}

func (r *retry) reconcile(operations map[engineapi.OperationID]engine.Operation, current []engine.TargetStatus) []engine.TargetStatus {
	r.seen = true
	for _, id := range r.sources {
		if op, ok := operations[id]; ok {
			r.targets = mergeRetryTargets(r.targets, op.Targets)
		}
	}
	return mergeRetryTargets(r.targets, current)
}

func indexRetryOperations(ops []engine.Operation, retries map[engineapi.RequestID]retry) map[engineapi.OperationID]engine.Operation {
	if len(retries) == 0 {
		return nil
	}
	index := make(map[engineapi.OperationID]engine.Operation, len(ops))
	for _, op := range ops {
		index[op.ID] = op
	}
	return index
}

func mergeRetryTargets(previous, current []engine.TargetStatus) []engine.TargetStatus {
	targets := slices.Clone(previous)
	for _, target := range current {
		index := slices.IndexFunc(targets, func(prior engine.TargetStatus) bool {
			return prior.BackendID == target.BackendID && prior.TargetID == target.TargetID
		})
		if index < 0 {
			targets = append(targets, target)
		} else {
			targets[index] = target
		}
	}
	return targets
}

// record falls back to the persisted delivery when the live operation has expired.
func (s *Session) record(id string, stored []api.HistoryTargetSync) (engine.Operation, bool) {
	if op, ok := s.Operation(id); ok && len(op.Targets) > 0 {
		return op, true
	}
	if len(stored) == 0 {
		return engine.Operation{}, false
	}
	targets := make([]engine.TargetStatus, 0, len(stored))
	for _, t := range stored {
		if t.BackendID == "" || t.TargetID == "" {
			continue
		}
		st := engine.TargetStatus{
			BackendID:      engineapi.PluginID(t.BackendID),
			TargetKind:     engineapi.SyncTargetKind(t.TargetKind),
			TargetID:       t.TargetID,
			PeerID:         engineapi.DeviceID(t.PeerID),
			State:          engineapi.TargetState(t.State),
			ReceiptStage:   engineapi.ReceiptStage(t.ReceiptStage),
			TransportRoute: engineapi.TransportRoute(t.TransportRoute),
		}
		if t.ErrorCode != "" {
			st.Error = &engine.Error{Code: engineapi.Code(t.ErrorCode)}
		}
		targets = append(targets, st)
	}
	if len(targets) == 0 {
		return engine.Operation{}, false
	}
	return engine.Operation{
		Kind:      engineapi.OperationSend,
		HistoryID: engineapi.HistoryID(id),
		Targets:   targets,
	}, true
}

// Record exposes the selected operation without copying its target list or
// passing an Engine error, message or receive payload to the renderer.
func (s *Session) Record(id string, stored []api.HistoryTargetSync) (port.Record, bool) {
	op, ok := s.record(id, stored)
	if !ok {
		return port.Record{}, false
	}
	targets := op.Targets
	return port.Record{RequestID: op.RequestID, Count: len(targets), Targets: func(yield func(port.Target) bool) {
		for _, t := range targets {
			if !yield(Target(t)) {
				return
			}
		}
	}}, true
}

func Target(t engine.TargetStatus) port.Target {
	out := port.Target{BackendID: t.BackendID, TargetKind: t.TargetKind, TargetID: t.TargetID, PeerID: t.PeerID, State: t.State,
		TransportRoute: t.TransportRoute, ReceiptStage: t.ReceiptStage, Progress: t.Progress}
	if t.Error != nil {
		out.Code = t.Error.Code
		out.NeedsUpgrade = t.Error.Message == engine.OriginalImageUpgradeMessage
	}
	return out
}

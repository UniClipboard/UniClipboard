// Package delivery owns target membership, state transitions, and outcome
// derivation for one send dispatch. No caller mutates target slices directly.
package delivery

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/operations"
)

// Result groups target states by how they contribute to a send. Partial is
// only an aggregate. Discarded and interrupted targets count as failures.
type Result uint8

const (
	Queued Result = iota
	Sending
	Sent
	Failed
	Superseded
	Partial
)

// Counts supports both a running operation and a persisted set of targets.
// An empty registration never produces a successful operation.
type Counts [Partial]int

func (c Counts) Result() Result {
	switch {
	case c[Queued]+c[Sending] > 0:
		if c[Sending]+c[Sent]+c[Failed]+c[Superseded] == 0 {
			return Queued
		}
		return Sending
	case c[Sent] > 0 && c[Failed]+c[Superseded] == 0:
		return Sent
	case c[Sent] > 0:
		return Partial
	case c[Superseded] > 0 && c[Failed] == 0:
		return Superseded
	default:
		return Failed
	}
}

var phaseOutcomes = [...]struct {
	phase   string
	outcome api.Outcome
}{
	Queued:     {"queued", ""},
	Sending:    {"sending", ""},
	Sent:       {"completed", api.OutcomeSuccess},
	Failed:     {"completed", api.OutcomeFailed},
	Superseded: {"completed", api.OutcomeSuperseded},
	Partial:    {"completed", api.OutcomePartial},
}

// PhaseAndOutcome maps Delivery's aggregate Result to the public phase and
// terminal outcome strings.
func PhaseAndOutcome(result Result) (phase string, outcome api.Outcome) {
	if int(result) < len(phaseOutcomes) {
		po := phaseOutcomes[result]
		return po.phase, po.outcome
	}
	return "completed", api.OutcomeFailed
}

// Task owns a send's ordered target list and state transitions until the
// dispatch publishes its terminal snapshot. Reports can arrive synchronously
// from Submit while further targets may still join.
type Task struct {
	Content            *content.Object
	Cancel             context.CancelFunc
	Results            []operations.BackendSubmissionResult
	ManualKind         string
	TraceID, AttemptID string

	targets   []operations.TargetStatus
	index     map[key]location
	counts    Counts
	lastEvent time.Time
	sealed    bool
}

type location struct {
	index int
	path  string
}

// Targets returns a deep copy of the ordered target projections.
func (t *Task) Targets() []operations.TargetStatus {
	if t == nil || t.targets == nil {
		return nil
	}
	out := make([]operations.TargetStatus, len(t.targets))
	for i, s := range t.targets {
		if s.Progress != nil {
			p := *s.Progress
			s.Progress = &p
		}
		if s.Error != nil {
			e := *s.Error
			s.Error = &e
		}
		out[i] = s
	}
	return out
}

func (t *Task) Register(target Target) bool {
	k := target.identity()
	if _, exists := t.index[k]; t.sealed || exists {
		return false
	}
	if t.index == nil {
		t.index = make(map[key]location)
	}
	t.index[k] = location{index: len(t.targets)}
	status := operations.TargetStatus{BackendID: k.Backend, TargetKind: k.Kind, TargetID: k.ID, State: api.TargetQueued}
	if k.Kind == api.TargetDevice {
		status.PeerID = api.DeviceID(k.ID)
	}
	t.targets = append(t.targets, status)
	t.counts[Queued]++
	return true
}

// Seal ends registration. Reporting the last receipt before Seal must not
// release content that other backends are still examining.
func (t *Task) Seal() Result {
	t.sealed = true
	return t.counts.Result()
}

// Update carries one route selection, byte report or state change. A receipt
// can accompany bytes or a terminal state. Relay storage and remote delivery
// retain their different meanings throughout the operation.
type Update struct {
	routeReason string
	source      Backend // Plugin instance that registered this offer, if any.
	Route       api.TransportRoute
	Path        string
	Progress    *api.TransferProgress
	Receipt     api.ReceiptStage
	State       api.TargetState
	Cause       error
}

// Change is a snapshot of the accepted report for publication outside the
// operation lock. A zero change has no effects.
type Change struct {
	Status         operations.TargetStatus
	Path           string
	Result         Result
	Notify         bool
	ReceiptChanged bool
}

func (t *Task) Apply(target Target, u Update, now time.Time, env Environment) Change {
	k := target.identity()
	loc, ok := t.index[k]
	if !ok || operations.Final(t.targets[loc.index].State) {
		return Change{}
	}
	status := &t.targets[loc.index]
	c := Change{Notify: true, Path: loc.path}
	switch {
	case u.Route != "":
		c.Path = t.selectRoute(k, loc, u)
		if status.TransportRoute == u.Route {
			return Change{}
		}
		status.TransportRoute = u.Route
	case u.Progress != nil:
		if !advanceTargetProgress(status, u.Progress) {
			return Change{}
		}
		c.ReceiptChanged = u.Receipt != "" && u.Receipt != status.ReceiptStage
		c.Notify = c.ReceiptChanged || t.lastEvent.IsZero() || now.Sub(t.lastEvent) >= 200*time.Millisecond
		if c.Notify {
			t.lastEvent = now
		}
	case u.State != "":
		c.Result = t.applyState(status, u, env)
	default:
		return Change{}
	}
	if u.Receipt != "" {
		status.ReceiptStage = u.Receipt
	}
	c.Status = *status
	return c
}

func (t *Task) applyState(status *operations.TargetStatus, u Update, env Environment) Result {
	t.counts[targetResult(status.State)]--
	t.counts[targetResult(u.State)]++
	status.State = u.State
	if u.State == api.TargetFailed || (u.State == api.TargetDiscarded && u.Cause != nil) {
		status.Error = env.Failure(u.Cause)
	}
	if (u.State == api.TargetSent || u.State == api.TargetDiscarded) && status.Progress != nil {
		status.Progress.BytesSent = status.Progress.TotalBytes
	}
	res := t.counts.Result()
	if !t.sealed && res != Queued {
		return Sending
	}
	return res
}

func advanceTargetProgress(s *operations.TargetStatus, p *api.TransferProgress) bool {
	var previous int64
	if s.Progress != nil {
		previous = s.Progress.BytesSent
	}
	if p.BytesSent < previous || p.BytesSent > p.TotalBytes {
		return false
	}
	s.Progress = p
	return true
}

func (t *Task) selectRoute(k key, loc location, u Update) string {
	switch {
	case u.Path != "" || u.Route == api.RouteRelay || u.Route == api.RouteLANDirect:
		loc.path = u.Path
		t.index[k] = loc
	case u.Route == api.RouteHybrid:
		return loc.path
	}
	return u.Path
}

// ResolvePath caches late audit evidence only while that same route is live.
func (t *Task) ResolvePath(target Target, route api.TransportRoute, path string) {
	k := target.identity()
	loc, ok := t.index[k]
	if !ok {
		return
	}
	s := &t.targets[loc.index]
	if loc.path == "" && s.TransportRoute == route && !operations.Final(s.State) {
		loc.path = path
		t.index[k] = loc
	}
}

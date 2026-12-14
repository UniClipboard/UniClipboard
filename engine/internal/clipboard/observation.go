// Package clipboard owns the host clipboard protocol. The host publishes
// its transitions under the same lock as receipts and submissions.
package clipboard

import (
	"context"
	"crypto/sha256"
	"strconv"
	"sync"

	"github.com/uniclipboard/unic/engine/internal/fault"
)

type ObserveMode string

const (
	Baseline ObserveMode = "baseline"
	Change   ObserveMode = "change"
)

type Observation[L ~string] struct {
	Epoch           string
	Sequence        uint64
	Mode            ObserveMode
	LeaseID         L
	CopyID          string `json:",omitempty"`
	LocalOnly       bool   `json:",omitempty"`
	UserInitiated   bool   `json:",omitempty"`
	CancelOnContext bool   `json:",omitempty"`
	AppliedToken    ApplyToken
}

type Disposition string

const (
	SetBaseline Disposition = "baseline"
	Unchanged   Disposition = "unchanged"
	Empty       Disposition = "empty"
	Echo        Disposition = "echo"
	Submitted   Disposition = "submitted"
	LocalOnly   Disposition = "local_only"
	Preparing   Disposition = "preparing"
	Disabled    Disposition = "disabled"
	NoTargets   Disposition = "no_targets"
	TooLarge    Disposition = "too_large"
)

// Serial excludes observation and application during read-back I/O. The
// caller takes Serial before the instance lock and releases both before
// waiting. Invalidation and worker completion only take the instance lock.
type State[L ~string, T any] struct {
	Serial sync.Mutex
	observations
	writes[T]
	echoes
}

// The admitted position includes pending and failed captures. A read-back
// advances it without creating an observation to replay.
type observations struct {
	epoch    string
	sequence uint64
	baseline snapshot
	latest   *Record
}

func (s *observations) Checkpoint() (string, uint64) { return s.epoch, s.sequence }

func (s *observations) ResetObservations() { *s = observations{} }

type snapshot struct {
	key, copyID string
	peerEcho    bool
}

func (s snapshot) matches(previous snapshot) bool {
	return s.key == previous.key && (s.copyID == "" || s.copyID == previous.copyID)
}

// Record is shared by every waiter on the same admission. Only the latest
// record can install a baseline. No lease or host context is retained.
type Record struct {
	params [sha256.Size]byte
	done   chan struct{}
	result Result
	err    *fault.Error

	pending         snapshot
	localOnly       bool
	userInitiated   bool
	directoryCancel context.CancelFunc
}

type Result struct {
	Disposition Disposition
	OperationID string
	HistoryID   string
}

// Admission carries only effects that the host has to publish or wait for.
type Admission struct {
	Record      *Record
	Advanced    bool
	Invalidated bool
	Diagnostic  string
	Preparing   bool
}

func (o Observation[L]) Validate() *fault.Error {
	if o.Epoch == "" || len(o.Epoch) > 64 || o.Sequence == 0 || len(o.CopyID) > maxCopyID ||
		(o.Mode != Baseline && o.Mode != Change) ||
		(o.Mode == Baseline && (o.AppliedToken != "" || o.LocalOnly || o.UserInitiated)) ||
		(o.LocalOnly && o.AppliedToken != "") {
		return fault.New(fault.InvalidArgument, "invalid observation")
	}
	return nil
}

// Cancellation ownership is fixed at admission and is not part of identity.
func (o Observation[L]) identity() [sha256.Size]byte {
	return sha256.Sum256([]byte(string(o.Mode) + "\x00" + string(o.LeaseID) + "\x00" + string(o.AppliedToken) +
		"\x00" + o.CopyID + "\x00" + strconv.FormatBool(o.LocalOnly) + "\x00" + strconv.FormatBool(o.UserInitiated)))
}

// Check precedes lease resolution. A replay survives both lease release and
// eviction from the submission cache.
func (s *State[L, T]) Check(o Observation[L], running, suspended bool) (*Record, *fault.Error) {
	switch {
	case o.Epoch != s.epoch:
		if o.Mode != Baseline || o.Sequence != 1 {
			return nil, fault.New(fault.InvalidArgument, "a new epoch starts with a baseline at sequence 1")
		}
	case s.latest != nil && o.Sequence == s.sequence:
		if s.latest.params != o.identity() {
			return nil, fault.New(fault.Conflict, "that sequence number was used for another observation")
		}
		return s.latest, nil
	case o.Sequence <= s.sequence:
		return nil, fault.New(fault.Conflict, "stale sequence number")
	case o.Mode == Baseline:
		return nil, fault.New(fault.InvalidArgument, "only the first observation of an epoch is a baseline")
	}
	if !running {
		return nil, fault.New(fault.InvalidState, "the engine is not running")
	}
	if suspended && o.Mode != Baseline {
		return nil, fault.New(fault.Suspended, "the host suspended networking; start a new epoch when resuming")
	}
	return nil, nil
}

// Only the first caller may return Preparing without rechecking its lease.
// Replays and joins after release must wait for the terminal result.
func (a Admission) ReusedDirectory() bool {
	return !a.Preparing && a.Record != nil && a.Record.result.Disposition == Preparing
}

func (r *Record) PrepareDirectory(cancel context.CancelFunc) {
	r.result.Disposition, r.directoryCancel = Preparing, cancel
}

// Pending is exactly the lifetime of the record's wait channel. A terminal
// failure is replayable, but it cannot be joined by a new sequence.
func (s *observations) pending() *Record {
	if s.latest == nil {
		return nil
	}
	select {
	case <-s.latest.done:
		return nil
	default:
		return s.latest
	}
}

func (o Observation[L]) unchanged(next, baseline snapshot) bool {
	if o.UserInitiated && baseline.peerEcho || o.LocalOnly && o.CopyID == "" {
		return false
	}
	return next.matches(baseline)
}

// Supersession cancels directory work even if replacement admission fails.
// A join changes only the sequence and replay identity, never cancellation
// ownership. All other changes publish after submission admission succeeds.
func (s *State[L, T]) Admit(o Observation[L], key string, start func(*Record) *fault.Error) (Admission, *fault.Error) {
	next := snapshot{key: key, copyID: o.CopyID}
	prev := s.pending()
	supersedes := prev != nil && !next.matches(prev.pending)
	if supersedes && prev.directoryCancel != nil {
		prev.directoryCancel()
	}
	a := Admission{Advanced: true}
	var disposition Disposition
	switch {
	case o.Mode == Baseline:
		disposition, a.Diagnostic = SetBaseline, "baseline"
		a.Invalidated = s.Invalidate(false) != nil
	case o.AppliedToken != "":
		if s.active == nil || s.active.Invalidated() || s.active.Token != o.AppliedToken {
			return Admission{}, fault.New(fault.Conflict, "that apply token is not current")
		}
		disposition, a.Diagnostic = Echo, "loop_prevented"
	case prev != nil && !supersedes && o.CopyID != "":
		if o.LocalOnly != prev.localOnly || o.UserInitiated != prev.userInitiated {
			return Admission{}, fault.New(fault.Conflict, "that copy is already being observed under another policy")
		}
		s.sequence, prev.params = o.Sequence, o.identity()
		a.Record = prev
		return a, nil
	case !supersedes && o.unchanged(next, s.baseline):
		disposition, next = Unchanged, s.baseline
	case o.LeaseID == "":
		disposition = Empty
	}
	r := &Record{params: o.identity(), done: make(chan struct{})}
	if disposition == "" {
		r.pending, r.localOnly, r.userInitiated = next, o.LocalOnly, o.UserInitiated
		if err := start(r); err != nil {
			return Admission{}, err
		}
		a.Diagnostic, a.Preparing = "accepted", r.result.Disposition == Preparing
	} else {
		s.baseline, r.result.Disposition = next, disposition
		close(r.done)
	}
	if s.active != nil && (disposition == Empty || disposition == "") {
		s.active.changed = true
	}
	s.epoch, s.sequence, s.latest, a.Record = o.Epoch, o.Sequence, r, r
	return a, nil
}

// A capture can commit locally while dispatch fails. Only a committed
// local-only capture bypasses the ordinary submission result.
type Submission struct {
	OperationID, HistoryID string
	LocalOnly, Committed   bool
	Failure                *fault.Error
}

// Complete also wakes detached waiters. Neither a late result nor a failed
// submission may move the current baseline.
func (s *observations) Complete(r *Record, active bool, sub Submission) {
	r.result = Result{HistoryID: sub.HistoryID}
	switch {
	case sub.LocalOnly && sub.Committed:
		r.result.Disposition = LocalOnly
	case sub.Failure == nil || sub.Failure.Code == "":
		r.result.Disposition, r.result.OperationID = Submitted, sub.OperationID
	case sub.Failure.Code == fault.NoTargets:
		r.result.Disposition = NoTargets
	case sub.Failure.Code == fault.SyncDisabled:
		r.result.Disposition = Disabled
	case sub.Failure.Code == fault.LimitExceeded:
		r.result.Disposition = TooLarge
	default:
		r.err = sub.Failure
	}
	if s.latest == r && active && r.err == nil {
		s.baseline = r.pending
		s.baseline.peerEcho = sub.LocalOnly && !r.localOnly
	}
	r.directoryCancel = nil
	close(r.done)
}

func (a Admission) Wait(ctx context.Context) (Result, error) {
	if a.Preparing {
		return Result{Disposition: Preparing}, nil
	}
	select {
	case <-a.Record.done:
		if a.Record.err != nil {
			err := *a.Record.err
			return a.Record.result, &err
		}
		return a.Record.result, nil
	case <-ctx.Done():
		return Result{}, fault.Context(ctx.Err())
	}
}

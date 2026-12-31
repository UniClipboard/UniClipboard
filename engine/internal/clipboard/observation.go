// Package clipboard owns the host clipboard protocol. The host publishes
// its transitions under the same lock as receipts and submissions.
package clipboard

import (
	"context"
	"crypto/sha256"
	"strconv"
	"sync"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/operations"
)

// Serial excludes observation and application during read-back I/O. The
// caller takes Serial before the instance lock and releases both before
// waiting. Invalidation and worker completion only take the instance lock.
type State struct {
	Serial sync.Mutex
	observations
	writes
	echoes
}

// The admitted position includes pending and failed captures. A read-back
// advances it without creating an observation to replay.
type observations struct {
	epoch      string
	sequence   uint64
	baseline   snapshot
	imageWrite *imageWrite
	latest     *Record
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

	local           Receipt
	capture         *Capture
	pending         snapshot
	localOnly       bool
	appleHandoff    bool
	userInitiated   bool
	directoryCancel context.CancelFunc
}

type Result struct {
	Disposition api.Disposition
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

func validateObservation(o api.Observation) *fault.Error {
	if o.Epoch == "" || len(o.Epoch) > 64 || o.Sequence == 0 || len(o.CopyID) > maxCopyID ||
		(o.Mode != api.ObserveBaseline && o.Mode != api.ObserveChange) ||
		(o.Mode == api.ObserveBaseline && (o.AppliedToken != "" || o.LocalOnly || o.UserInitiated)) ||
		(o.LocalOnly && o.AppliedToken != "") {
		return fault.New(api.CodeInvalidArgument, "invalid observation")
	}
	return nil
}

// Cancellation ownership is fixed at admission and is not part of identity.
func observationIdentity(o api.Observation) [sha256.Size]byte {
	return sha256.Sum256([]byte(string(o.Mode) + "\x00" + string(o.LeaseID) + "\x00" + string(o.AppliedToken) +
		"\x00" + o.CopyID + "\x00" + strconv.FormatBool(o.LocalOnly) + "\x00" + strconv.FormatBool(o.UserInitiated) + "\x00" + strconv.FormatBool(o.AppleHandoff)))
}

// Check precedes lease resolution. A replay survives both lease release and
// eviction from the submission cache.
func (s *State) Check(o api.Observation, running, suspended bool) (*Record, *fault.Error) {
	switch {
	case o.Epoch != s.epoch:
		if o.Mode != api.ObserveBaseline || o.Sequence != 1 {
			return nil, fault.New(api.CodeInvalidArgument, "a new epoch starts with a baseline at sequence 1")
		}
	case s.latest != nil && o.Sequence == s.sequence:
		if s.latest.params != observationIdentity(o) {
			return nil, fault.New(api.CodeConflict, "that sequence number was used for another observation")
		}
		return s.latest, nil
	case o.Sequence <= s.sequence:
		return nil, fault.New(api.CodeConflict, "stale sequence number")
	case o.Mode == api.ObserveBaseline:
		return nil, fault.New(api.CodeInvalidArgument, "only the first observation of an epoch is a baseline")
	}
	if !running {
		return nil, fault.New(api.CodeInvalidState, "the engine is not running")
	}
	if suspended && o.Mode != api.ObserveBaseline {
		return nil, fault.New(api.CodeSuspended, "the host suspended networking; start a new epoch when resuming")
	}
	return nil, nil
}

// Only the first caller may return Preparing without rechecking its lease.
// Replays and joins after release must wait for the terminal result.
func (a Admission) ReusedDirectory() bool {
	return !a.Preparing && a.Record != nil && a.Record.result.Disposition == api.DispPreparing
}

func (r *Record) PrepareDirectory(cancel context.CancelFunc) {
	r.result.Disposition, r.directoryCancel = api.DispPreparing, cancel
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

func unchanged(o api.Observation, next, baseline snapshot) bool {
	if o.UserInitiated && baseline.peerEcho || o.LocalOnly && o.CopyID == "" {
		return false
	}
	return next.matches(baseline)
}

// Supersession cancels directory work even if replacement admission fails.
// A join changes only the sequence and replay identity, never cancellation
// ownership. All other changes publish after submission admission succeeds.
func (s *State) Admit(o api.Observation, key string, imageEcho, explicitImage bool, start func(*Record) *fault.Error) (Admission, *fault.Error) {
	next := snapshot{key: key, copyID: o.CopyID}
	prev := s.pending()
	supersedes := prev != nil && !next.matches(prev.pending)
	if supersedes && prev.directoryCancel != nil {
		prev.directoryCancel()
	}
	a := Admission{Advanced: true}
	var disposition api.Disposition
	switch {
	case o.Mode == api.ObserveBaseline:
		disposition, a.Diagnostic = api.DispBaseline, "baseline"
		a.Invalidated = s.Invalidate(false) != nil
	case o.AppliedToken != "":
		if s.active == nil || s.active.Invalidated() || s.active.Token != o.AppliedToken {
			return Admission{}, fault.New(api.CodeConflict, "that apply token is not current")
		}
		disposition, a.Diagnostic = api.DispEcho, "loop_prevented"
	case prev != nil && !supersedes && o.CopyID != "":
		if o.AppleHandoff != prev.appleHandoff || o.LocalOnly != prev.localOnly || o.UserInitiated != prev.userInitiated {
			return Admission{}, fault.New(api.CodeConflict, "that copy is already being observed under another policy")
		}
		s.sequence, prev.params = o.Sequence, observationIdentity(o)
		a.Record = prev
		return a, nil
	case !explicitImage && !supersedes && unchanged(o, next, s.baseline):
		disposition, next = api.DispUnchanged, s.baseline
	case imageEcho:
		disposition, a.Diagnostic = api.DispEcho, "loop_prevented"
		next.peerEcho = true
	case o.LeaseID == "":
		disposition = api.DispEmpty
	}
	r := &Record{params: observationIdentity(o), done: make(chan struct{})}
	if disposition == "" {
		r.pending, r.localOnly, r.userInitiated, r.appleHandoff = next, o.LocalOnly, o.UserInitiated, o.AppleHandoff
		if err := start(r); err != nil {
			return Admission{}, err
		}
		s.claimReceipts(r)
		a.Diagnostic, a.Preparing = "accepted", r.result.Disposition == api.DispPreparing
	} else {
		if disposition == api.DispUnchanged && s.latest != nil {
			r.local, r.capture = s.latest.local, s.latest.capture
		}
		s.baseline, r.result.Disposition = next, disposition
		close(r.done)
	}
	if !imageEcho && disposition != api.DispUnchanged {
		s.imageWrite = nil
	}
	if s.active != nil && (disposition == api.DispEmpty || disposition == "") {
		s.active.changed = true
	}
	s.epoch, s.sequence, s.latest, a.Record = o.Epoch, o.Sequence, r, r
	return a, nil
}

// Complete also wakes detached waiters. Neither a late result nor a failed
// submission may move the current baseline.
func (s *observations) Complete(r *Record, active bool, sub *operations.SubmissionEntry) {
	r.result = Result{HistoryID: string(sub.HistoryID)}
	failure := sub.Error
	if failure == nil && sub.SyncDisposition == api.SyncFailed {
		failure = sub.SyncError
	}
	switch {
	case sub.LocalOnly && sub.Error == nil:
		r.result.Disposition = api.DispLocalOnly
	case failure != nil:
		switch failure.Code {
		case api.CodeNoTargets:
			r.result.Disposition = api.DispNoTargets
		case api.CodeSyncDisabled:
			r.result.Disposition = api.DispDisabled
		case api.CodeLimitExceeded:
			r.result.Disposition = api.DispTooLarge
		default:
			r.err = failure
		}
	case sub.SyncDisposition == api.SyncNoTargets:
		r.result.Disposition = api.DispNoTargets
	case sub.SyncDisposition == api.SyncQueued || sub.SyncDisposition == "":
		r.result.Disposition, r.result.OperationID = api.DispSubmitted, string(sub.OperationID)
	default:
		r.result.Disposition = api.DispDisabled
	}
	if r.capture != nil {
		r.capture.failed = !active || failure != nil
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
		return Result{Disposition: api.DispPreparing}, nil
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

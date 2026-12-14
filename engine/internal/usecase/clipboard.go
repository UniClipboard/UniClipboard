package usecase

import (
	"context"
	"strconv"

	"github.com/uniclipboard/unic/engine/internal/clipboard"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
)

type ObserveMode = clipboard.ObserveMode
type Observation = clipboard.Observation[content.LeaseID]
type Disposition = clipboard.Disposition

const (
	ObserveBaseline = clipboard.Baseline
	ObserveChange   = clipboard.Change
	DispBaseline    = clipboard.SetBaseline
	DispUnchanged   = clipboard.Unchanged
	DispEmpty       = clipboard.Empty
	DispEcho        = clipboard.Echo
	DispSubmitted   = clipboard.Submitted
	DispLocalOnly   = clipboard.LocalOnly
	DispPreparing   = clipboard.Preparing
	DispDisabled    = clipboard.Disabled
	DispNoTargets   = clipboard.NoTargets
	DispTooLarge    = clipboard.TooLarge
)

// ObservationResult is the answer to an observation. Every disposition other
// than an error advances the observation. Preparing admits asynchronous
// directory work; its baseline completes with that work. No reconnect replay occurs.
type ObservationResult struct {
	Disposition Disposition
	OperationID OperationID // set for DispSubmitted
	HistoryID   HistoryID   `json:",omitempty"` // set for a persisted observation
}

// ApplyToken identifies one application of received content.
type ApplyToken = clipboard.ApplyToken

// ApplyRequest asks to put received content to use. ExpectedEpoch and
// ExpectedSequence are the host's latest observation: if the clipboard moved
// on since, the request conflicts instead of overwriting a newer copy.
type ApplyRequest struct {
	ReceiptID        ReceiptID
	ExpectedEpoch    string
	ExpectedSequence uint64
	Automatic        bool // enforce peer send ordering for this automatic write
}

// ApplyTicket entitles the host to write the content. LeaseID keeps it
// readable (and its files in place) until the host releases it; a host that
// put files on the clipboard keeps the lease until they are replaced.
type ApplyTicket struct {
	Token     ApplyToken
	ContentID content.ID
	LeaseID   content.LeaseID
}

type ApplyOutcome = clipboard.ApplyState
type ApplyResult = clipboard.ApplyResult[content.LeaseID]

const (
	ApplyOutcomeApplied  = clipboard.Applied
	ApplyOutcomeFailed   = clipboard.Failed
	ApplyOutcomeDeferred = clipboard.Deferred
)

func contentKey(c *content.Object) string { return content.Key(c) }

// ---- observation ----

// ObserveClipboard tells the engine what the host's clipboard holds. See
// Observation for the protocol. Changes are sent (or not) according to the
// sync settings; the baseline moves in every case that is not an error.
func (e *Node) ObserveClipboard(ctx context.Context, o Observation) (ObservationResult, error) {
	defer e.emitCancelledApply(ctx)
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return ObservationResult{}, gerr
	}
	defer release()
	if err := o.Validate(); err != nil {
		return ObservationResult{}, err
	}
	e.clipboardLifecycle.Serial.Lock()
	e.lifetime.Lock()
	admission, err := e.admitObservationLocked(ctx, o)
	if admission.Advanced {
		e.deferCatchupApplicationsLocked()
	}
	if admission.ReusedDirectory() {
		_, leaseErr := e.cs.Lookup(o.LeaseID, false)
		admission.Preparing = leaseErr == nil
	}
	e.lifetime.Unlock()
	e.clipboardLifecycle.Serial.Unlock()
	if err != nil {
		return ObservationResult{}, err
	}
	if admission.Diagnostic != "" {
		e.diagnostic(ctx, DiagnosticRecord{Stage: "observe", Result: DiagnosticResult(admission.Diagnostic), Backend: "none", ContentKind: "unknown"})
	}
	result, waitErr := admission.Wait(ctx)
	return ObservationResult{
		Disposition: result.Disposition, OperationID: OperationID(result.OperationID), HistoryID: HistoryID(result.HistoryID),
	}, waitErr
}

func (e *Node) admitObservationLocked(ctx context.Context, o Observation) (clipboard.Admission, *fault.Error) {
	replay, err := e.clipboardLifecycle.Check(o, e.lifetime.Phase() == LifecycleRunning, e.lifetime.Mode() == RuntimeSuspended)
	if err != nil || replay != nil {
		return clipboard.Admission{Record: replay}, err
	}
	c, err := e.cs.Lookup(o.LeaseID, true)
	if err != nil {
		return clipboard.Admission{}, err
	}
	if c != nil {
		defer e.cs.Drop(c)
	}
	a, err := e.clipboardLifecycle.Admit(o, contentKey(c), func(record *clipboard.Record) *fault.Error {
		return e.startObservationLocked(ctx, o, c, record)
	})
	if a.Invalidated {
		e.publishInvalidationLocked(e.clipboardLifecycle.Current())
	}
	return a, err
}

func (e *Node) startObservationLocked(ctx context.Context, o Observation, c *content.Object, record *clipboard.Record) *fault.Error {
	req := SubmitRequest{
		RequestID: RequestID("obs:" + string(e.instance) + ":" + o.Epoch + ":" + strconv.FormatUint(o.Sequence, 10)),
		LeaseID:   o.LeaseID, Origin: OriginClipboard, localOnly: o.LocalOnly, userInitiated: o.UserInitiated,
	}
	entry, err := e.admitSubmissionLocked(submissionLifetime(ctx, o.CancelOnContext), req, false)
	if err != nil {
		return err
	}
	if content.DirectoryReference(c) {
		var cancel context.CancelFunc
		if automaticDirectory(o.LocalOnly, e.settings.Sync) {
			cancel = entry.Cancel
		}
		record.PrepareDirectory(cancel)
	}
	// Stop and admission share mu. Register the waiter before releasing it.
	e.lifetime.Workers.Go(func() {
		<-entry.Done
		sub := clipboard.Submission{
			OperationID: string(entry.OperationID), HistoryID: string(entry.HistoryID),
			LocalOnly: entry.LocalOnly, Committed: entry.Error == nil, Failure: entry.LegacyErr(),
		}
		e.lifetime.Lock()
		e.clipboardLifecycle.Complete(record, e.lifetime.Active(), sub)
		e.lifetime.Unlock()
	})
	return nil
}

func automaticDirectory(localOnly bool, sy SyncSettings) bool {
	return !localOnly && sy.Enabled && sy.Files && sy.Automatic && sy.Directories.Automatic
}

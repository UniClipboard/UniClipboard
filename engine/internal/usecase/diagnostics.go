package usecase

import (
	"context"
	"errors"
	"net"
	"time"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/plugin/rpc"
)

type DiagnosticStage string
type DiagnosticResult string
type DiagnosticBackend string
type DiagnosticContentKind string

// DiagnosticRecord contains only bounded categories, never content or IDs.
type DiagnosticRecord struct {
	Stage       DiagnosticStage
	Result      DiagnosticResult
	Backend     DiagnosticBackend
	ContentKind DiagnosticContentKind
	Code        fault.Code
	Duration    time.Duration
}

func (e *Node) diagnostic(ctx context.Context, r DiagnosticRecord) {
	if e.opts.Diagnostics == nil {
		return
	}
	defer isolateDiagnosticPanic()
	e.opts.Diagnostics(ctx, r)
}

func diagnosticBackend(id ids.Plugin) DiagnosticBackend {
	if id == "" {
		return "none"
	}
	if id == BackendTailcat {
		return "tailcat"
	}
	return "external"
}

// Only audit needs sizes and counts after the diagnostic kind is known.
func describeContent(c *content.Object, kindOnly bool) observability.Content {
	var result observability.Content
	if c == nil {
		return result
	}
	for _, part := range c.Parts {
		d := &part.Desc
		if result.Add(d.Kind == content.PartFile, d.MIME, d.Size) && kindOnly {
			break
		}
	}
	return result
}

func diagnosticKind(c *content.Object) DiagnosticContentKind {
	return DiagnosticContentKind(describeContent(c, true).Kind())
}

func diagnosticOutcome(err error) (DiagnosticResult, fault.Code) {
	if err != nil {
		if failure := fault.As(err); failure != nil {
			return failureOutcome(failure.Code, false)
		}
	}
	return "succeeded", ""
}

// Rejection is specific to inbound admission. Engine errors and matching
// allowlisted RPC codes must produce the same category.
func failureOutcome(code fault.Code, receive bool) (DiagnosticResult, fault.Code) {
	switch code {
	case fault.Cancelled:
		return "cancelled", code
	case fault.LimitExceeded, fault.ResourceExhausted, fault.PermissionDenied:
		if receive {
			return "rejected", code
		}
	}
	return "failed", code
}

func receiveFailureOutcome(err error) (DiagnosticResult, fault.Code) {
	return failureOutcome(receiveFailureCode(err), true)
}

func receiveFailureCode(err error) fault.Code {
	var ee *fault.Error
	var ne net.Error
	var re *rpc.Error
	switch {
	case errors.As(err, &ee) && ee != nil:
		return ee.Code
	case errors.Is(err, context.Canceled):
		return fault.Cancelled
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		return fault.Timeout
	case errors.As(err, &re):
		switch re.Code {
		case rpc.CodeCancelled, rpc.CodeTimeout, rpc.CodeInvalidArgument, rpc.CodeInvalidState,
			rpc.CodeLimitExceeded, rpc.CodeExhausted, rpc.CodePermission, rpc.CodeInternal:
			return fault.Code(re.Code)
		}
	}
	return fault.Unavailable
}

func (e *Node) logPipelineFailure(ctx context.Context, stage DiagnosticStage, result DiagnosticResult, backend DiagnosticBackend, kind DiagnosticContentKind, code fault.Code) {
	if e.log == nil {
		return
	}
	if code == "" {
		code = fault.Internal
	}
	e.log.WarnContext(ctx, "pipeline.failed",
		"stage", string(stage),
		"result", string(result),
		"backend", string(backend),
		"content_kind", string(kind),
		"code", string(code),
	)
}

func (e *Node) claimApplyDiagnosticLocked(write *applyTicket, result DiagnosticResult, code fault.Code) (*DiagnosticRecord, func(TraceSpanFinish)) {
	t := &write.Host
	if t.diagnosticRecorded {
		return nil, nil
	}
	t.diagnosticRecorded = true
	endTrace := t.traceEnd
	t.traceEnd = nil
	end := write.InvalidatedAt
	if end.IsZero() {
		end = time.Now()
	}
	return &DiagnosticRecord{Stage: "apply", Result: result, Backend: "none", ContentKind: t.kind, Code: code, Duration: end.Sub(t.started)}, endTrace
}

func (e *Node) attachApplyTrace(t *applyTicket, kind DiagnosticContentKind, end func(TraceSpanFinish)) {
	if end == nil {
		return
	}
	e.lifetime.Lock()
	alreadyRecorded := t.Host.diagnosticRecorded
	if !alreadyRecorded {
		t.Host.traceEnd = end
	}
	e.lifetime.Unlock()
	if alreadyRecorded {
		end(TraceSpanFinish{Result: "cancelled", Code: fault.Cancelled, ContentKind: kind})
	}
}

func (e *Node) emitCancelledApply(ctx context.Context) {
	e.lifetime.Lock()
	var r *DiagnosticRecord
	var endTrace func(TraceSpanFinish)
	if t := e.clipboardLifecycle.Current(); t != nil && t.Invalidated() {
		r, endTrace = e.claimApplyDiagnosticLocked(t, "cancelled", fault.Cancelled)
	}
	e.lifetime.Unlock()
	if endTrace != nil && r != nil {
		endTrace(TraceSpanFinish{Result: r.Result, Code: r.Code, ContentKind: r.ContentKind})
	}
	if r != nil {
		e.diagnostic(ctx, *r)
	}
}

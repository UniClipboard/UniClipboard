package usecase

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/observability"
)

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

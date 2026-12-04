package host

import (
	"context"

	"github.com/uniclipboard/unic/engine"
)

func (n *Node) ListAuditTraces(ctx context.Context, q engine.AuditListQuery) (engine.AuditListResult, error) {
	return n.e.ListAuditTraces(ctx, q)
}

func (n *Node) GetAuditTrace(ctx context.Context, traceID string) (engine.AuditTraceDetail, bool, error) {
	return n.e.GetAuditTrace(ctx, traceID)
}

func (n *Node) RecordCaptureBlock(ctx context.Context, rep engine.CaptureBlockReport) (string, error) {
	return n.e.RecordCaptureBlock(ctx, rep)
}

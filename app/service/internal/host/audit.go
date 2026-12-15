package host

import (
	"context"
	"io"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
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

func (n *Node) ExportAudit(ctx context.Context, format string, q engine.AuditListQuery, dst io.Writer) error {
	return n.e.ExportAudit(ctx, format, q, dst)
}

func (n *Node) ClearAudit(ctx context.Context) (engine.AuditTraceDetail, error) {
	return n.e.ClearAudit(ctx)
}

func (n *Node) SetAuditRetention(ctx context.Context, days int) error {
	return n.e.SetAuditRetention(ctx, days)
}

func (n *Node) GetAuditPluginPerf(ctx context.Context, q engine.AuditPluginPerfQuery) (engine.AuditPluginPerfResult, error) {
	defer n.beginHeapAuditRead()()
	return n.e.GetAuditPluginPerf(ctx, q)
}

func (n *Node) GetAuditBackgroundPerf(ctx context.Context, q engine.AuditBackgroundPerfQuery) (engineapi.AuditBackgroundPerfResult, error) {
	defer n.beginHeapAuditRead()()
	return n.e.GetAuditBackgroundPerf(ctx, q)
}

func (n *Node) RegisterAuditPerfProcess(role string, pid int) bool {
	return n.e.RegisterHostProcess(role, pid)
}

func (n *Node) UnregisterAuditPerfProcess(role string, expectedPID int) bool {
	return n.e.UnregisterHostProcess(role, expectedPID)
}

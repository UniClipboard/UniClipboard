package host

import (
	"context"
	"io"

	engineapi "github.com/uniclipboard/unic/engine/api"
)

func (n *Node) ListAuditTraces(ctx context.Context, q engineapi.AuditListQuery) (engineapi.AuditListResult, error) {
	return n.e.ListAuditTraces(ctx, q)
}

func (n *Node) GetAuditTrace(ctx context.Context, traceID string) (engineapi.AuditTraceDetail, bool, error) {
	return n.e.GetAuditTrace(ctx, traceID)
}

func (n *Node) RecordCaptureBlock(ctx context.Context, rep engineapi.CaptureBlockReport) (string, error) {
	return n.e.RecordCaptureBlock(ctx, rep)
}

func (n *Node) ExportAudit(ctx context.Context, format string, q engineapi.AuditListQuery, dst io.Writer) error {
	return n.e.ExportAudit(ctx, format, q, dst)
}

func (n *Node) ClearAudit(ctx context.Context) (engineapi.AuditTraceDetail, error) {
	return n.e.ClearAudit(ctx)
}

func (n *Node) SetAuditRetention(ctx context.Context, days int) error {
	return n.e.SetAuditRetention(ctx, days)
}

func (n *Node) GetAuditPluginPerf(ctx context.Context, q engineapi.AuditPluginPerfQuery) (engineapi.AuditPluginPerfResult, error) {
	defer n.beginHeapAuditRead()()
	return n.e.GetAuditPluginPerf(ctx, q)
}

func (n *Node) GetAuditBackgroundPerf(ctx context.Context, q engineapi.AuditBackgroundPerfQuery) (engineapi.AuditBackgroundPerfResult, error) {
	defer n.beginHeapAuditRead()()
	return n.e.GetAuditBackgroundPerf(ctx, q)
}

func (n *Node) RegisterAuditPerfProcess(role string, pid int) bool {
	return n.e.RegisterHostProcess(role, pid)
}

func (n *Node) UnregisterAuditPerfProcess(role string, expectedPID int) bool {
	return n.e.UnregisterHostProcess(role, expectedPID)
}

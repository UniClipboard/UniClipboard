package usecase

import (
	"context"
	"log/slog"
	"strconv"
	"time"

	"github.com/uniclipboard/unic/engine/internal/delivery"
)

type peerSendLog struct {
	logger       *slog.Logger
	backend      DiagnosticBackend
	kind         DiagnosticContentKind
	started      time.Time
	progressSeen bool
}

func (l *peerSendLog) queue(ctx context.Context, result DiagnosticResult, wait time.Duration) {
	l.record(ctx, "queue", wait, slog.String("result", string(result)))
}

func (l *peerSendLog) route(ctx context.Context, route delivery.TransportRoute, reason string) {
	l.record(ctx, "route", time.Since(l.started), slog.String("route", string(route)), slog.String("reason", reason))
}

func (l *peerSendLog) firstProgress(ctx context.Context, route delivery.TransportRoute, reason string) {
	if l.progressSeen {
		return
	}
	l.progressSeen = true
	l.record(ctx, "first_progress", time.Since(l.started), slog.String("route", string(route)), slog.String("reason", reason))
}

func (l *peerSendLog) record(ctx context.Context, stage string, elapsed time.Duration, fields ...slog.Attr) {
	if l.logger == nil || !l.logger.Enabled(ctx, slog.LevelInfo) {
		return
	}
	// Four common fields and at most two stage-specific fields.
	attrs := make([]slog.Attr, 0, 6)
	attrs = append(attrs,
		slog.String("stage", stage),
		slog.String("backend", string(l.backend)),
		slog.String("content_kind", string(l.kind)),
		slog.String("duration_ms", strconv.FormatInt(elapsed.Milliseconds(), 10)),
	)
	l.logger.LogAttrs(ctx, slog.LevelInfo, "sync.peer_send", append(attrs, fields...)...)
}

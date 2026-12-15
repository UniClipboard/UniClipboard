package observability

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net"
	"strconv"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// Tracer is an optional host-owned tracing hook using bounded attributes only.
type Tracer interface {
	StartSpan(ctx context.Context, spec api.TraceSpanSpec) (context.Context, func(api.TraceSpanFinish))
	InheritTrace(dst, src context.Context) context.Context
	TraceParent(ctx context.Context) string
}

// IsolatePanic recovers panics from host-supplied telemetry hooks.
func IsolatePanic() { _ = recover() }

// NoopTraceEnd is a no-op span finish callback.
func NoopTraceEnd(api.TraceSpanFinish) {}

var productSources = map[string]string{
	"local_system":  "local",
	"explicit":      "local",
	"remote_device": "remote",
	"external":      "external",
	"action":        "action",
	"migration":     "migration",
}

// ProductSource reduces a stored origin without retaining device identity.
func ProductSource(origin string) string {
	return cmp.Or(productSources[origin], "unknown")
}

func DiagnosticBackendFor(id string, isTailcat bool) api.DiagnosticBackend {
	if id == "" {
		return "none"
	}
	if isTailcat {
		return "tailcat"
	}
	return "external"
}

func DiagnosticOutcome(err error) (api.DiagnosticResult, api.Code) {
	if err != nil {
		if failure := fault.As(err); failure != nil {
			return FailureOutcome(failure.Code, false)
		}
	}
	return "succeeded", ""
}

// FailureOutcome maps a fault code to a diagnostic outcome; inbound receive
// admission distinguishes rejection from generic failure.
func FailureOutcome(code api.Code, receive bool) (api.DiagnosticResult, api.Code) {
	switch code {
	case api.CodeCancelled:
		return "cancelled", code
	case api.CodeLimitExceeded, api.CodeResourceExhausted, api.CodePermissionDenied:
		if receive {
			return "rejected", code
		}
	}
	return "failed", code
}

func ReceiveFailureOutcome(err error) (api.DiagnosticResult, api.Code) {
	return FailureOutcome(ReceiveFailureCode(err), true)
}

var rpcFaultCodes = map[string]api.Code{
	rpc.CodeCancelled:       api.CodeCancelled,
	rpc.CodeTimeout:         api.CodeTimeout,
	rpc.CodeInvalidArgument: api.CodeInvalidArgument,
	rpc.CodeInvalidState:    api.CodeInvalidState,
	rpc.CodeLimitExceeded:   api.CodeLimitExceeded,
	rpc.CodeExhausted:       api.CodeResourceExhausted,
	rpc.CodePermission:      api.CodePermissionDenied,
	rpc.CodeInternal:        api.CodeInternal,
}

func ReceiveFailureCode(err error) api.Code {
	if ee, ok := errors.AsType[*fault.Error](err); ok && ee != nil {
		return ee.Code
	}
	if errors.Is(err, context.Canceled) {
		return api.CodeCancelled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return api.CodeTimeout
	}
	if ne, ok := errors.AsType[net.Error](err); ok && ne.Timeout() {
		return api.CodeTimeout
	}
	if re, ok := errors.AsType[*rpc.Error](err); ok && re != nil {
		return cmp.Or(rpcFaultCodes[re.Code], api.CodeUnavailable)
	}
	return api.CodeUnavailable
}

var codeToReason = map[api.Code]string{
	api.CodeSyncDisabled:   audit.ReasonSyncDisabled,
	api.CodeNoTargets:      audit.ReasonNoTargets,
	api.CodeLimitExceeded:  audit.ReasonSizeLimit,
	api.CodeTimeout:        audit.ReasonTimeout,
	api.CodeCancelled:      audit.ReasonCancelled,
	api.CodeSourceChanged:  audit.ReasonSourceChanged,
	api.CodeUnavailable:    audit.ReasonTransportError,
	api.CodeSuspended:      audit.ReasonTransportError,
	api.CodeLANUnreachable: audit.ReasonTransportError,
}

func MapCodeToReason(code api.Code) string {
	return cmp.Or(codeToReason[code], audit.ReasonUnknown)
}

func FailureReason(failure *fault.Error) string {
	if failure == nil {
		return ""
	}
	return MapCodeToReason(failure.Code)
}

var applyCodeReasons = map[api.Code]string{
	api.CodeConflict:         audit.ReasonClipboardConflict,
	api.CodePermissionDenied: audit.ReasonClipboardPermission,
}

func ApplyReason(code api.Code) string {
	if code == "" {
		return ""
	}
	return cmp.Or(applyCodeReasons[code], MapCodeToReason(code))
}

// PeerSendLog emits bounded structured peer-send stage timings.
type PeerSendLog struct {
	logger       *slog.Logger
	backend      api.DiagnosticBackend
	kind         api.DiagnosticContentKind
	started      time.Time
	progressSeen bool
}

func NewPeerSendLog(logger *slog.Logger, backend api.DiagnosticBackend, kind api.DiagnosticContentKind, started time.Time) *PeerSendLog {
	return &PeerSendLog{logger: logger, backend: backend, kind: kind, started: started}
}

func (l *PeerSendLog) Backend() api.DiagnosticBackend  { return l.backend }
func (l *PeerSendLog) Kind() api.DiagnosticContentKind { return l.kind }
func (l *PeerSendLog) Started() time.Time              { return l.started }
func (l *PeerSendLog) SetStarted(t time.Time)          { l.started = t }

func (l *PeerSendLog) Queue(ctx context.Context, result api.DiagnosticResult, wait time.Duration) {
	l.record(ctx, "queue", wait, slog.String("result", string(result)))
}

func (l *PeerSendLog) Route(ctx context.Context, route, reason string) {
	l.record(ctx, "route", time.Since(l.started), slog.String("route", route), slog.String("reason", reason))
}

func (l *PeerSendLog) FirstProgress(ctx context.Context, route, reason string) {
	if l.progressSeen {
		return
	}
	l.progressSeen = true
	l.record(ctx, "first_progress", time.Since(l.started), slog.String("route", route), slog.String("reason", reason))
}

func (l *PeerSendLog) record(ctx context.Context, stage string, elapsed time.Duration, fields ...slog.Attr) {
	if l == nil || l.logger == nil || !l.logger.Enabled(ctx, slog.LevelInfo) {
		return
	}
	attrs := make([]slog.Attr, 0, 6)
	attrs = append(attrs,
		slog.String("stage", stage),
		slog.String("backend", string(l.backend)),
		slog.String("content_kind", string(l.kind)),
		slog.String("duration_ms", strconv.FormatInt(elapsed.Milliseconds(), 10)),
	)
	l.logger.LogAttrs(ctx, slog.LevelInfo, "sync.peer_send", append(attrs, fields...)...)
}

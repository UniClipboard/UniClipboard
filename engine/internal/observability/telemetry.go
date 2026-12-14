package observability

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net"
	"strconv"
	"time"

	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/plugin/rpc"
)

type (
	DiagnosticStage       string
	DiagnosticResult      string
	DiagnosticBackend     string
	DiagnosticContentKind string
)

// DiagnosticRecord contains only bounded categories, never content or IDs.
type DiagnosticRecord struct {
	Stage       DiagnosticStage
	Result      DiagnosticResult
	Backend     DiagnosticBackend
	ContentKind DiagnosticContentKind
	Code        fault.Code
	Duration    time.Duration
}

// ProductEvent describes a completed product action using finite categories.
type ProductEvent struct {
	Name           string
	Product        string
	Result         string
	Code           fault.Code
	ContentKind    DiagnosticContentKind
	ActionCategory string
	SourceKind     string
}

// TraceSpanKind classifies a traced span using standard-library strings only.
type TraceSpanKind string

const (
	TraceSpanInternal TraceSpanKind = "internal"
	TraceSpanClient   TraceSpanKind = "client"
	TraceSpanServer   TraceSpanKind = "server"
	TraceSpanProducer TraceSpanKind = "producer"
	TraceSpanConsumer TraceSpanKind = "consumer"
)

// TraceSpanSpec describes a bounded, allowlisted span started by Engine or its host.
type TraceSpanSpec struct {
	Name         string
	Kind         TraceSpanKind
	RemoteParent string
	Backend      DiagnosticBackend
	ContentKind  DiagnosticContentKind
}

// TraceSpanFinish supplies the terminal finite attributes of a span.
type TraceSpanFinish struct {
	Result         DiagnosticResult
	Code           fault.Code
	Backend        DiagnosticBackend
	ContentKind    DiagnosticContentKind
	ActionCategory string
}

// Tracer is an optional host-owned tracing hook using bounded attributes only.
type Tracer interface {
	StartSpan(ctx context.Context, spec TraceSpanSpec) (context.Context, func(TraceSpanFinish))
	InheritTrace(dst, src context.Context) context.Context
	TraceParent(ctx context.Context) string
}

// IsolatePanic recovers panics from host-supplied telemetry hooks.
func IsolatePanic() { _ = recover() }

// NoopTraceEnd is a no-op span finish callback.
func NoopTraceEnd(TraceSpanFinish) {}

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

func DiagnosticBackendFor(id string, isTailcat bool) DiagnosticBackend {
	if id == "" {
		return "none"
	}
	if isTailcat {
		return "tailcat"
	}
	return "external"
}

func DiagnosticOutcome(err error) (DiagnosticResult, fault.Code) {
	if err != nil {
		if failure := fault.As(err); failure != nil {
			return FailureOutcome(failure.Code, false)
		}
	}
	return "succeeded", ""
}

// FailureOutcome maps a fault code to a diagnostic outcome; inbound receive
// admission distinguishes rejection from generic failure.
func FailureOutcome(code fault.Code, receive bool) (DiagnosticResult, fault.Code) {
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

func ReceiveFailureOutcome(err error) (DiagnosticResult, fault.Code) {
	return FailureOutcome(ReceiveFailureCode(err), true)
}

var rpcFaultCodes = map[string]fault.Code{
	rpc.CodeCancelled:       fault.Cancelled,
	rpc.CodeTimeout:         fault.Timeout,
	rpc.CodeInvalidArgument: fault.InvalidArgument,
	rpc.CodeInvalidState:    fault.InvalidState,
	rpc.CodeLimitExceeded:   fault.LimitExceeded,
	rpc.CodeExhausted:       fault.ResourceExhausted,
	rpc.CodePermission:      fault.PermissionDenied,
	rpc.CodeInternal:        fault.Internal,
}

func ReceiveFailureCode(err error) fault.Code {
	if ee, ok := errors.AsType[*fault.Error](err); ok && ee != nil {
		return ee.Code
	}
	if errors.Is(err, context.Canceled) {
		return fault.Cancelled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fault.Timeout
	}
	if ne, ok := errors.AsType[net.Error](err); ok && ne.Timeout() {
		return fault.Timeout
	}
	if re, ok := errors.AsType[*rpc.Error](err); ok && re != nil {
		return cmp.Or(rpcFaultCodes[re.Code], fault.Unavailable)
	}
	return fault.Unavailable
}

var codeToReason = map[fault.Code]string{
	fault.SyncDisabled:   audit.ReasonSyncDisabled,
	fault.NoTargets:      audit.ReasonNoTargets,
	fault.LimitExceeded:  audit.ReasonSizeLimit,
	fault.Timeout:        audit.ReasonTimeout,
	fault.Cancelled:      audit.ReasonCancelled,
	fault.SourceChanged:  audit.ReasonSourceChanged,
	fault.Unavailable:    audit.ReasonTransportError,
	fault.Suspended:      audit.ReasonTransportError,
	fault.LANUnreachable: audit.ReasonTransportError,
}

func MapCodeToReason(code fault.Code) string {
	return cmp.Or(codeToReason[code], audit.ReasonUnknown)
}

func FailureReason(failure *fault.Error) string {
	if failure == nil {
		return ""
	}
	return MapCodeToReason(failure.Code)
}

var applyCodeReasons = map[fault.Code]string{
	fault.Conflict:         audit.ReasonClipboardConflict,
	fault.PermissionDenied: audit.ReasonClipboardPermission,
}

func ApplyReason(code fault.Code) string {
	if code == "" {
		return ""
	}
	return cmp.Or(applyCodeReasons[code], MapCodeToReason(code))
}

// PeerSendLog emits bounded structured peer-send stage timings.
type PeerSendLog struct {
	logger       *slog.Logger
	backend      DiagnosticBackend
	kind         DiagnosticContentKind
	started      time.Time
	progressSeen bool
}

func NewPeerSendLog(logger *slog.Logger, backend DiagnosticBackend, kind DiagnosticContentKind, started time.Time) *PeerSendLog {
	return &PeerSendLog{logger: logger, backend: backend, kind: kind, started: started}
}

func (l *PeerSendLog) Backend() DiagnosticBackend  { return l.backend }
func (l *PeerSendLog) Kind() DiagnosticContentKind { return l.kind }
func (l *PeerSendLog) Started() time.Time          { return l.started }
func (l *PeerSendLog) SetStarted(t time.Time)      { l.started = t }

func (l *PeerSendLog) Queue(ctx context.Context, result DiagnosticResult, wait time.Duration) {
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

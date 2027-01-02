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
	"github.com/uniclipboard/unic/internal/syncdiag"
	"github.com/uniclipboard/unic/plugin/rpc"
)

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

func MapCodeToReason(code api.Code) string {
	switch code {
	case api.CodeSyncDisabled:
		return audit.ReasonSyncDisabled
	case api.CodeNoTargets:
		return audit.ReasonNoTargets
	case api.CodeLimitExceeded:
		return audit.ReasonSizeLimit
	case api.CodeTimeout:
		return audit.ReasonTimeout
	case api.CodeCancelled:
		return audit.ReasonCancelled
	case api.CodeSourceChanged:
		return audit.ReasonSourceChanged
	case api.CodeUnavailable, api.CodeSuspended:
		return audit.ReasonTransportError
	case api.CodeLANUnreachable:
		return audit.ReasonLANUnreachable
	}
	return audit.ReasonUnknown
}

func FailureReason(failure *fault.Error) string {
	if failure == nil {
		return ""
	}
	return MapCodeToReason(failure.Code)
}

func ApplyReason(code api.Code) string {
	switch code {
	case "":
		return ""
	case api.CodeConflict:
		return audit.ReasonClipboardConflict
	case api.CodePermissionDenied:
		return audit.ReasonClipboardPermission
	}
	return MapCodeToReason(code)
}

// PeerSendLog emits bounded structured peer-send stage timings.
type PeerSendLog struct {
	// Local-only evidence captured before fallback. Never include peer identifiers.
	LANResult                      string
	LANTime                        time.Duration
	LANNetwork, LANDBWait, LANAuth time.Duration
	FallbackStarted                time.Time
	P2PPath                        string
	P2PDetail                      string
	logger                         *slog.Logger
	backend                        api.DiagnosticBackend
	kind                           api.DiagnosticContentKind
	started                        time.Time
	progressSeen                   bool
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

func (l *PeerSendLog) Failure(ctx context.Context, result api.DiagnosticResult, code api.Code, route api.TransportRoute) {
	l.record(ctx, "failure", time.Since(l.started), slog.String("result", string(result)),
		slog.String("code", string(code)), slog.String("route", string(route)))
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
	size := 4 + len(fields)
	if stage == "route" || stage == "failure" {
		size += 4
		if l.LANNetwork > 0 {
			size += 4
		}
	}
	attrs := make([]slog.Attr, 0, size)
	attrs = append(attrs,
		slog.String("stage", stage),
		slog.String("backend", string(l.backend)),
		slog.String("content_kind", string(l.kind)),
		slog.String("duration_ms", strconv.FormatInt(elapsed.Milliseconds(), 10)),
	)
	if stage == "route" || stage == "failure" {
		if l.LANResult != "" {
			attrs = append(attrs, slog.String("lan_result", l.LANResult), slog.String("lan_ms", strconv.FormatInt(l.LANTime.Milliseconds(), 10)))
		}
		addMS := func(key string, d time.Duration) {
			attrs = append(attrs, slog.String(key, strconv.FormatInt(d.Milliseconds(), 10)))
		}
		if l.LANNetwork > 0 {
			addMS("lan_network_ms", l.LANNetwork)
		}
		if l.LANDBWait+l.LANAuth > 0 {
			addMS("lan_db_wait_ms", l.LANDBWait)
			addMS("lan_auth_ms", l.LANAuth)
		}
		if stage == "route" && !l.FallbackStarted.IsZero() {
			addMS("fallback_ms", time.Since(l.FallbackStarted))
			l.FallbackStarted = time.Time{}
		}
		if syncdiag.Path(l.P2PPath) {
			attrs = append(attrs, slog.String("initial_p2p_path", l.P2PPath))
		}
		if l.P2PPath == rpc.LinkPathUnknown && syncdiag.PathDetail(l.P2PDetail) {
			attrs = append(attrs, slog.String("initial_p2p_detail", l.P2PDetail))
		}
	}
	l.logger.LogAttrs(ctx, slog.LevelInfo, "sync.peer_send", append(attrs, fields...)...)
}

package discovery

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"strconv"
	"syscall"

	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/syncdiag"
)

// Log once when the operation ends. OS errors may embed addresses and
// interface names, so only fixed categories reach the host logger.
func logFailure(ctx context.Context, logger *slog.Logger, stage string, addr netip.Addr, err error) {
	if err == nil || logger == nil || ctx.Err() != nil || errors.Is(err, context.Canceled) {
		return
	}
	family := "unknown"
	if addr.Is4() {
		family = "ipv4"
	} else if addr.Is6() {
		family = "ipv6"
	}
	reason := "io_failure"
	switch {
	case errors.Is(err, os.ErrPermission), errors.Is(err, socketDenied):
		reason = "denied"
	case errors.Is(err, socketInUse):
		reason = "in_use"
	case errors.Is(err, net.ErrClosed), errors.Is(err, landirect.ErrEndpointUnavailable), errors.Is(err, socketUnavailable):
		reason = "unavailable"
	case errors.Is(err, errors.ErrUnsupported), errors.Is(err, socketOptionUnsupported), errors.Is(err, socketFamilyUnsupported), errors.Is(err, socketOpUnsupported):
		reason = "unsupported"
	case errors.Is(err, os.ErrDeadlineExceeded), errors.Is(err, socketTimeout):
		reason = "timeout"
	}
	fields := []slog.Attr{slog.String("stage", stage), slog.String("family", family), slog.String("reason", reason)}
	if op := socketOperation(err); syncdiag.LANOperation(op) {
		fields = append(fields, slog.String("operation", op))
	}
	if errno, ok := errors.AsType[syscall.Errno](err); ok {
		fields = append(fields, slog.String("errno", strconv.FormatUint(uint64(errno), 10)))
	}
	if native, ok := errors.AsType[*landirect.NativeDiscoveryError](err); ok && native.Code != 0 {
		fields = append(fields, slog.String("native_code", strconv.FormatInt(int64(native.Code), 10)))
	}
	logger.LogAttrs(ctx, slog.LevelWarn, "sync.lan_discovery", fields...)
}

func socketOperation(err error) string {
	if call, ok := errors.AsType[*os.SyscallError](err); ok {
		return call.Syscall
	}
	if op, ok := errors.AsType[*net.OpError](err); ok {
		return op.Op
	}
	return ""
}

func (l *Link) trace(ctx context.Context, stage, reason string) {
	if l.logger == nil || ctx.Err() != nil {
		return
	}
	family := "ipv4"
	if l.prefix.Addr().Is6() {
		family = "ipv6"
	}
	l.logger.DebugContext(ctx, "sync.lan_discovery", "stage", stage, "family", family, "reason", reason)
}

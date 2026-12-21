package discovery

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"os"

	"github.com/uniclipboard/unic/internal/landirect"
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
	logger.Warn("sync.lan_discovery", "stage", stage, "family", family, "reason", reason)
}

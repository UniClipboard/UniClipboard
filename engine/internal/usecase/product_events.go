package usecase

import (
	"context"

	"github.com/uniclipboard/unic/engine/internal/fault"
)

// ProductEvent describes a completed product action using finite categories.
// It contains no identity, request ID, content, path or arbitrary property map.
// The host owns consent/configuration, installation identity and delivery.
type ProductEvent struct {
	Name           string
	Product        string
	Result         string
	Code           fault.Code
	ContentKind    DiagnosticContentKind
	ActionCategory string
	SourceKind     string
}

func (e *Node) productEvent(ctx context.Context, event ProductEvent) {
	if e.opts.ProductEvents == nil {
		return
	}
	defer func() { _ = recover() }()
	e.opts.ProductEvents(ctx, event)
}

// productSource reduces stored origin without retaining the originating device.
func productSource(origin string) string {
	switch origin {
	case "local_system", "explicit":
		return "local"
	case "remote_device":
		return "remote"
	case "external", "action", "migration":
		return origin
	default:
		return "unknown"
	}
}

package delivery

import (
	"context"
	"errors"

	"github.com/uniclipboard/unic/engine/internal/fault"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/peerbackend"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// Environment captures policy and host suspension at the time of the report.
type Environment struct {
	SyncEnabled bool
	Suspended   bool
}

// Failure classifies why a transfer failed, without forwarding text.
func (env Environment) Failure(cause error) *fault.Error {
	if ee, ok := errors.AsType[*fault.Error](cause); ok {
		return ee
	}
	var code string
	if re, ok := errors.AsType[*rpc.Error](cause); ok {
		code = re.Code
	}
	switch {
	case code == string(fault.SyncDisabled):
		return fault.New(fault.SyncDisabled, "local sync policy did not allow this transfer")
	case errors.Is(cause, lifecycle.ErrSyncDisabled), !env.SyncEnabled:
		return fault.New(fault.SyncDisabled, "sync was turned off during the transfer")
	case code == string(fault.SourceChanged):
		return fault.New(fault.SourceChanged, "the content changed after it was added")
	case code == string(fault.ResourceExpired):
		return fault.New(fault.ResourceExpired, "the content is no longer available")
	case env.Suspended:
		return fault.New(fault.Suspended, "the host suspended networking during the transfer")
	case code == string(fault.Timeout), errors.Is(cause, context.DeadlineExceeded):
		return fault.Retryable(fault.New(fault.Timeout, "the transfer timed out"))
	case code == string(fault.Cancelled), errors.Is(cause, context.Canceled):
		return fault.New(fault.Cancelled, "the transfer was cancelled")
	case errors.Is(cause, peerbackend.ErrSessionClosed):
		return fault.Retryable(fault.New(fault.Unavailable, "the connection ended before the content was sent"))
	}
	return fault.Retryable(fault.New(fault.Unavailable, "the transfer failed"))
}

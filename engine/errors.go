package engine

import (
	"errors"

	"github.com/uniclipboard/unic/engine/internal/fault"
)

// Code is a stable, machine-readable error class. Programs branch on Code;
// Message is for people only.
type Code string

const (
	CodeInvalidArgument   = Code(fault.InvalidArgument)
	CodeInvalidState      = Code(fault.InvalidState)
	CodeClosed            = Code(fault.Closed)
	CodeInUse             = Code(fault.InUse)
	CodeConflict          = Code(fault.Conflict)
	CodeNotFound          = Code(fault.NotFound)
	CodeResourceExpired   = Code(fault.ResourceExpired)
	CodeUnsupported       = Code(fault.Unsupported)
	CodePermissionDenied  = Code(fault.PermissionDenied)
	CodeSyncDisabled      = Code(fault.SyncDisabled)
	CodeSuspended         = Code(fault.Suspended)
	CodeNoTargets         = Code(fault.NoTargets)
	CodeLimitExceeded     = Code(fault.LimitExceeded)
	CodeResourceExhausted = Code(fault.ResourceExhausted)
	CodeUnavailable       = Code(fault.Unavailable)
	CodeLANUnreachable    = Code(fault.LANUnreachable)
	CodeTimeout           = Code(fault.Timeout)
	CodeCancelled         = Code(fault.Cancelled)
	CodeIdentityMismatch  = Code(fault.IdentityMismatch)
	CodeProtocolMismatch  = Code(fault.ProtocolMismatch)
	CodeSourceChanged     = Code(fault.SourceChanged)
	CodeIncomplete        = Code(fault.Incomplete)
	CodeInvalid           = Code(fault.Invalid)
	CodeExpired           = Code(fault.Expired)
	CodeRateLimited       = Code(fault.RateLimited)
	CodeResyncRequired    = Code(fault.ResyncRequired)
	CodeInternal          = Code(fault.Internal)
)

// Error is the only error type the engine returns (use errors.As). Message is
// redacted: it never carries addresses, tickets, clipboard text, paths or the
// text of lower-level errors.
type Error struct {
	Code         Code   `json:"code"`
	Message      string `json:"message"`
	Retryable    bool   `json:"retryable,omitempty"`
	RetryAfterMs int64  `json:"retry_after_ms,omitempty"`

	cause error // only ever context.Canceled / DeadlineExceeded
}

func (e *Error) Error() string { return string(e.Code) + ": " + e.Message }

// Unwrap exposes context cancellation and deadline expiry.
func (e *Error) Unwrap() error { return e.cause }

func outError(e *fault.Error) *Error {
	if e == nil {
		return nil
	}
	return &Error{Code: Code(e.Code), Message: e.Message, Retryable: e.Retryable, RetryAfterMs: e.RetryAfterMs, cause: e.Unwrap()}
}

var closed = outError(fault.EngineClosed)

// Streams can also return standard errors such as io.EOF.
func publicError(err error) error {
	if e, ok := errors.AsType[*fault.Error](err); ok {
		if e == nil {
			return nil
		}
		if e == fault.EngineClosed {
			return closed
		}
		return outError(e)
	}
	return err
}

func internalError(err error) error {
	if e, ok := errors.AsType[*Error](err); ok && e != nil {
		return &fault.Error{Code: fault.Code(e.Code), Message: e.Message, Retryable: e.Retryable, RetryAfterMs: e.RetryAfterMs, Cause: e.Unwrap()}
	}
	return err
}

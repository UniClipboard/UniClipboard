// Package fault defines stable, redacted failures shared by Engine use cases.
package fault

import (
	"context"
	"errors"
	"fmt"
)

// Code is a stable, machine-readable error class. Programs branch on Code;
// Message is for people only.
type Code string

const (
	InvalidArgument   Code = "invalid_argument"
	InvalidState      Code = "invalid_state"
	Closed            Code = "closed"
	InUse             Code = "in_use"
	Conflict          Code = "conflict"
	NotFound          Code = "not_found"
	ResourceExpired   Code = "resource_expired"
	Unsupported       Code = "unsupported"
	PermissionDenied  Code = "permission_denied"
	SyncDisabled      Code = "sync_disabled"
	Suspended         Code = "suspended"
	NoTargets         Code = "no_targets"
	LimitExceeded     Code = "limit_exceeded"
	ResourceExhausted Code = "resource_exhausted"
	Unavailable       Code = "unavailable"
	LANUnreachable    Code = "lan_unreachable"
	Timeout           Code = "timeout"
	Cancelled         Code = "cancelled"
	IdentityMismatch  Code = "identity_mismatch"
	ProtocolMismatch  Code = "protocol_mismatch"
	SourceChanged     Code = "source_changed"
	Incomplete        Code = "incomplete"   // pairing code: not six digits
	Invalid           Code = "invalid"      // pairing code: not a unic code
	Expired           Code = "expired"      // pairing code: unknown, expired or used
	RateLimited       Code = "rate_limited" // pairing code: too many tries
	ResyncRequired    Code = "resync_required"
	Internal          Code = "internal"
)

// Error is the only error type the engine returns (use errors.As). Message is
// redacted: it never carries addresses, tickets, clipboard text, paths or the
// text of lower-level errors.
type Error struct {
	Code         Code   `json:"code"`
	Message      string `json:"message"`
	Retryable    bool   `json:"retryable,omitempty"`
	RetryAfterMs int64  `json:"retry_after_ms,omitempty"`

	Cause error `json:"-"` // only ever context.Canceled / DeadlineExceeded
}

func (e *Error) Error() string { return string(e.Code) + ": " + e.Message }

// Unwrap exposes context.Canceled and context.DeadlineExceeded so that
// errors.Is works for them; no other cause is ever attached.
func (e *Error) Unwrap() error { return e.Cause }

func New(code Code, msg string) *Error { return &Error{Code: code, Message: msg} }

func Invalidf(format string, a ...any) *Error {
	return New(InvalidArgument, fmt.Sprintf(format, a...))
}

func Retryable(e *Error) *Error { e.Retryable = true; return e }

var EngineClosed = New(Closed, "the engine is closed")

// ctxErr maps a context failure.
func Context(err error) *Error {
	if errors.Is(err, context.DeadlineExceeded) {
		e := Retryable(New(Timeout, "the operation timed out"))
		e.Cause = context.DeadlineExceeded
		return e
	}
	e := New(Cancelled, "the operation was cancelled")
	e.Cause = context.Canceled
	return e
}

// asError returns err as an *Error, replacing anything else by a redacted one.
func As(err error) *Error {
	if e, ok := errors.AsType[*Error](err); ok {
		return e
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return Context(err)
	}
	return New(Internal, "internal error")
}

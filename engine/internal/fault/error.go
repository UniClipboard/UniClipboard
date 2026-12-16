// Package fault defines stable, redacted failures shared by Engine use cases.
package fault

import (
	"context"
	"errors"
	"fmt"

	"github.com/uniclipboard/unic/engine/api"
)

// Error is the only error type the engine returns (use errors.As). Message is
// redacted: it never carries addresses, tickets, clipboard text, paths or the
// text of lower-level errors.
type Error struct {
	Code         api.Code `json:"code"`
	Message      string   `json:"message"`
	Retryable    bool     `json:"retryable,omitempty"`
	RetryAfterMs int64    `json:"retry_after_ms,omitempty"`

	Cause error `json:"-"` // only ever context.Canceled / DeadlineExceeded
}

func (e *Error) Error() string { return string(e.Code) + ": " + e.Message }

// Unwrap exposes context.Canceled and context.DeadlineExceeded so that
// errors.Is works for them; no other cause is ever attached.
func (e *Error) Unwrap() error { return e.Cause }

// Clone isolates a retained failure from changes by its caller.
func (e *Error) Clone() *Error {
	if e == nil {
		return nil
	}
	cp := *e
	return &cp
}

func New(code api.Code, msg string) *Error { return &Error{Code: code, Message: msg} }

func Invalidf(format string, a ...any) *Error {
	return New(api.CodeInvalidArgument, fmt.Sprintf(format, a...))
}

func Retryable(e *Error) *Error { e.Retryable = true; return e }

var EngineClosed = New(api.CodeClosed, "the engine is closed")

// ctxErr maps a context failure.
func Context(err error) *Error {
	if errors.Is(err, context.DeadlineExceeded) {
		e := Retryable(New(api.CodeTimeout, "the operation timed out"))
		e.Cause = context.DeadlineExceeded
		return e
	}
	e := New(api.CodeCancelled, "the operation was cancelled")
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
	return New(api.CodeInternal, "internal error")
}

package engine

import (
	"errors"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
)

// Error is the only error type the engine returns (use errors.As). Message is
// redacted: it never carries addresses, tickets, clipboard text, paths or the
// text of lower-level errors.
type Error struct {
	Code         api.Code `json:"code"`
	Message      string   `json:"message"`
	Retryable    bool     `json:"retryable,omitempty"`
	RetryAfterMs int64    `json:"retry_after_ms,omitempty"`

	cause error // only ever context.Canceled / DeadlineExceeded
}

func (e *Error) Error() string { return string(e.Code) + ": " + e.Message }

// Unwrap exposes context cancellation and deadline expiry.
func (e *Error) Unwrap() error { return e.cause }

func outError(e *fault.Error) *Error {
	if e == nil {
		return nil
	}
	return &Error{Code: e.Code, Message: e.Message, Retryable: e.Retryable, RetryAfterMs: e.RetryAfterMs, cause: e.Unwrap()}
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
		return &fault.Error{Code: e.Code, Message: e.Message, Retryable: e.Retryable, RetryAfterMs: e.RetryAfterMs, Cause: e.Unwrap()}
	}
	return err
}

package commands

import (
	"context"
	"time"
)

// SessionState is borrowed read-only on the serial owner.
type SessionState struct {
	State
	Read, Install, Remove Action
}

type Session struct {
	*SessionState
	SessionActions
}

type SessionActions interface {
	Configure(read, install, remove Action)
	Hide()
	Refresh(parent context.Context, post func(func()), now time.Time, manual bool, done func(failed bool))
	Change(parent context.Context, post func(func()), now time.Time, remove bool, done func(success bool))
}

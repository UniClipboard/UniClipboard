package settings

import (
	"context"
)

// ExternalSessionState is borrowed read-only on the serial owner.
type ExternalSessionState struct {
	Token        string
	Loaded, Busy bool
	LANAddress   string
}

type ExternalSession struct {
	*ExternalSessionState
	ExternalSessionActions
}

type ExternalSessionActions interface {
	Show(parent context.Context, enqueue func(func(context.Context) func()) bool)
	Hide()
	ResolveLAN(lookup func() string, post func(func()))
	ChangeToken(rotate bool, done func(bool))
}

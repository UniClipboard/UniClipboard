package about

import (
	"context"
)

// SponsorsState is borrowed read-only on the serial owner.
type SponsorsState struct {
	Loaded bool
	Items  []Sponsor
}

type Sponsors struct {
	*SponsorsState
	SponsorsActions
}

type SponsorsActions interface {
	Hide()
	Show(parent context.Context, post func(func()), decode func(string, []byte) func())
}

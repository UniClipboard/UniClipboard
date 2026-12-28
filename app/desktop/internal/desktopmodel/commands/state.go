package commands

import (
	"context"
	"errors"
	"time"
)

var (
	ErrConflict       = errors.New("existing CLI command")
	ErrMissingBundle  = errors.New("bundled CLI pair unavailable")
	ErrManagedPackage = errors.New("package cannot expose its private CLI")
)

type Problem struct {
	Kind   error
	Detail string
}

func (p *Problem) Error() string { return p.Kind.Error() }
func (p *Problem) Unwrap() error { return p.Kind }

type Status struct {
	Bin string
	// Installed includes an incomplete installation that can be removed.
	Installed bool
	Complete  bool
}

type Action func(context.Context) (Status, error)

// State is the comparable command status presented by a settings page.
type State struct {
	Status                                Status
	Managed, Missing, Conflict            bool
	Detail                                string
	WriteFailed                           bool
	Loaded, Loading, Mutating, Removing   bool
	FirstReadAt, ManualReadAt, MutatingAt time.Time
}

package storage

import (
	"context"
	"errors"
	"slices"
	"time"

	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
)

type Queue func(func(context.Context) func(), time.Duration) bool

func ReceiveDirectory(state *model.Snapshot) (path string, pending bool) {
	path = state.Config.Storage.Inbox
	pending = slices.Contains(state.RestartRequired, "storage.inbox")
	if path == "" && !pending {
		path = state.ResolvedInbox
	}
	return path, pending
}

var (
	ErrPick    = errors.New("receive folder unavailable")
	ErrChanged = errors.New("receive folder changed")
)

// Leave discards an unconfirmed dialog result. It cannot cancel a history
// deletion that the user already confirmed.

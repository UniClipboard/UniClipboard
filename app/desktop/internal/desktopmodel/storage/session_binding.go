package storage

import (
	"context"

	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
)

// SessionState is borrowed read-only on the serial owner.
type SessionState struct {
	Requested, Loaded, Loading, Failed bool
	StoredBytes, ReservedBytes         int64
	FileCount, HeldCount               int
	Opening, Picking, Clearing         bool
	OpenDirectory                      func() error
	PickDirectory                      func(title, start string) (string, error)
}

type Session struct {
	*SessionState
	SessionActions
}

type SessionActions interface {
	Refresh(enqueue Queue, failed func())
	Recover()
	Clear(enqueue Queue, entries interface{ Reload() }, inventoryFailed func(), done func(deleted, total int, failed bool)) bool
	Open(enqueue func(func(context.Context) func()) bool, failed func())
	Leave()
	Choose(parent context.Context, post func(func()), title string, done func(model.Edit, error))
}

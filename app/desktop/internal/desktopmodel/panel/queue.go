package panel

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/internal/localdata"
)

type Queue interface {
	ReadResume(ctx context.Context, r Resume) []string
	IDs() []string
	Order(id string) int
	Busy() bool
	Started() time.Time
	Generation() uint64
	RequestID() string
	CommittedID() string
	Separator() string
	Invalidate()
	Clear()
	Add(id string, item Item) bool
	Refresh(id string, item Item)
	Remove(id string)
	Toggle(id string, item Item) bool
	Move(idx, delta int) bool
	Reorder(id string, to int) bool
	Reverse() bool
	SetSeparator(id string) bool
	Blocker() Blocker
	FailedPaste(failed bool) *Resume
	Restore(r Resume)
	Merge(ctx context.Context, items map[string]localdata.HistoryItem, now time.Time, post func(context.Context, func()), done func(string, uint64))
}

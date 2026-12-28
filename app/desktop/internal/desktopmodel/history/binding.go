package history

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/localdata"
)

// Prepare converts a newly fetched batch on a worker. The owner calls
// Publish only after validating the generation and all required metadata.
type Output struct {
	Publish    func(desktopmodel.HistoryPage)
	CurrentKey func() string
	Viewport   func() Viewport
	Prepare    func([]desktopmodel.HistoryRow, []localdata.HistorySearchHit)
}

type Session interface {
	Browser
	Completions
	Edits
}

type Browser interface {
	Browse(desktopmodel.HistoryCriteria, Direction, func() Output)
	Range(first, last, total int) Direction
	RevealOnLoad(string)
	ActiveID() string
	Select(string)
	Busy() bool
	HasMore() bool
	ServiceID() string
	Items() map[string]localdata.HistoryItem
	Deadline() time.Time
	Invalidate()
	Changed()
	Reload()
	Recover()
}

type Completions interface {
	Count(engineapi.HistorySearchQuery) (uint64, bool)
	ScopeCount(string) (uint64, bool)
	SidebarCounts([]string)
	RequestCounts([]engineapi.HistorySearchQuery)
	InvalidateCatalogue()
	LoadCatalogue(field, prefix string, publish func(map[string][]engineapi.HistorySearchCandidate))
}

type Edits interface {
	AllFavorited([]string) bool
	PrepareFavorites(ids []string, publish func(map[string][]string)) (func(context.Context) error, bool)
	PrepareTags(id string, tags []string, publish func(map[string][]string)) func(context.Context) error
	PrepareDelete([]string) func(context.Context) error
	ConfirmDeleted([]string)
	CopySample(string, func(error))
	PrepareAction([]localdata.Action, string, string) Action
	PrepareImageCopy(string) func(context.Context) error
	PrepareRestore(string, func() bool, func(context.Context, string) error) func(context.Context) error
	ResolveReveal(context.Context, string) (string, bool)
}

const DetailReadLimit = 4

// Previews exposes demand and borrowed results. Mutable jobs, stream
// handles and the content cache stay with the reader.
type Previews interface {
	Cached(string) (Detail, bool)
	Viewport() []string
	CacheSize() int
	Pending() int
	Visible(int, int, int, func(int) string)
	Reset()
	Drop(string, func(string, bool))
	ReleaseOriginals(func(string, bool))
	Reconcile(map[string]localdata.HistoryItem, map[string]localdata.HistoryItem, func(string, bool))
	Update(context.Context, DetailOutput)
}

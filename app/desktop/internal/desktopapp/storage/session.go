// Package storage coordinates the managed cache inventory, receive folder
// selection and explicitly confirmed history cleanup.
package storage

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

// Session keeps aggregate ledger values only. The service owns the file list.
type Session struct {
	Requested, Loaded, Loading, Failed bool
	StoredBytes, ReservedBytes         int64
	FileCount, HeldCount               int
	Opening, Picking, Clearing         bool
	OpenDirectory                      func() error
	PickDirectory                      func(title, start string) (string, error)
	picker, inventory                  uint64
}

type Queue func(func(context.Context) func(), time.Duration) bool

func (s *Session) Refresh(client *api.Client, enqueue Queue, failed func()) {
	if s.Loading || client == nil {
		return
	}
	s.Requested, s.Loading = true, true
	generation := s.inventory
	if !enqueue(func(ctx context.Context) func() {
		state, err := client.FileCache(ctx)
		stored, reserved, count, held := state.StoredBytes, state.ReservedBytes, len(state.Files), 0
		for _, file := range state.Files {
			if file.Held {
				held++
			}
		}
		return func() {
			if generation != s.inventory {
				return
			}
			s.Loading, s.Failed = false, err != nil
			if err != nil {
				failed()
				return
			}
			s.Loaded = true
			s.StoredBytes, s.ReservedBytes = stored, reserved
			s.FileCount, s.HeldCount = count, held
		}
	}, 5*time.Second) {
		s.Loading, s.Failed = false, true
		failed()
	}
}

// Recover rejects late inventory results and any pending folder selection.
// Keep the last successful totals until the replacement service responds.
func (s *Session) Recover() {
	s.Leave()
	s.inventory++
	s.Requested, s.Loading = false, false
}

// Clear runs only after confirmation. Refresh both views after partial
// deletion, including when the user has since left the storage page.
func (s *Session) Clear(client *api.Client, enqueue Queue, entries *history.Session, inventoryFailed func(), done func(deleted, total int, failed bool)) bool {
	if s.Clearing || client == nil {
		return false
	}
	s.Clearing = true
	if !enqueue(func(ctx context.Context) func() {
		deleted, total, err := history.ClearSnapshot(ctx, client)
		return func() {
			s.Clearing = false
			entries.Reload()
			if deleted > 0 {
				s.Refresh(client, enqueue, inventoryFailed)
			}
			done(deleted, total, err != nil)
		}
	}, 10*time.Minute) {
		s.Clearing = false
		return false
	}
	return true
}

// Only a success flag crosses the native boundary. File manager errors can
// contain the user's profile directory.
func (s *Session) Open(enqueue func(func(context.Context) func()) bool, failed func()) {
	open := s.OpenDirectory
	if open == nil || s.Opening {
		return
	}
	s.Opening = true
	if !enqueue(func(context.Context) func() {
		ok := open() == nil
		return func() {
			s.Opening = false
			if !ok {
				failed()
			}
		}
	}) {
		s.Opening = false
		failed()
	}
}

// ReceiveDirectory resolves the saved destination for display and the picker.
// When a reset awaits restart the old active folder must stay out of the draft.
func ReceiveDirectory(state *config.State) (path string, pending bool) {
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
func (s *Session) Leave() {
	s.picker++
	s.Picking = false
}

func (s *Session) Choose(parent context.Context, post func(func()), title string, prefs *settings.Session, done func(settings.Edit, error)) {
	pick := s.PickDirectory
	if pick == nil || s.Picking || parent.Err() != nil {
		return
	}
	s.Picking = true
	generation := s.picker
	current := prefs.Current().Config.Storage.Inbox
	start, _ := ReceiveDirectory(prefs.Current())
	go func() {
		selected, err := pick(title, start)
		post(func() {
			if generation != s.picker || parent.Err() != nil {
				return
			}
			s.Picking = false
			switch {
			case err != nil:
				done(settings.Edit{}, ErrPick)
			case selected == "":
			case prefs.Current().Config.Storage.Inbox != current:
				done(settings.Edit{}, ErrChanged)
			case selected != current:
				done(settings.Inbox(selected), nil)
			}
		})
	}()
}

// Package about owns the optional sponsor and announcement feeds.
package about

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/announcements"
)

type AnnouncementSource func(ctx context.Context, version, channel, locale string) ([]announcements.Announcement, error)

type Audience struct {
	Version, Channel, Locale string
}

// Announcements belongs to one window. Dismissal persistence stays with
// the host that also owns the setup state.
type Announcements struct {
	items     []announcements.Announcement
	dismissed map[string]bool
	persist   func(string)
	fetch     AnnouncementSource
	target    Audience
	next      time.Time
	cancel    context.CancelFunc
}

// NewAnnouncements enables the release feed for a production main window.
// A zero-value session has no network source.
func NewAnnouncements() Announcements {
	return Announcements{fetch: func(ctx context.Context, version, channel, locale string) ([]announcements.Announcement, error) {
		return announcements.Fetch(ctx, nil, "", version, channel, locale)
	}}
}

func (a *Announcements) Restore(ids []string, persist func(string)) {
	a.dismissed = make(map[string]bool, len(ids))
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" {
			a.dismissed[id] = true
		}
	}
	a.persist = persist
}

func (a *Announcements) Dismiss(id string) {
	id = strings.TrimSpace(id)
	if id == "" || a.dismissed[id] {
		return
	}
	if a.dismissed == nil {
		a.dismissed = make(map[string]bool)
	}
	a.dismissed[id] = true
	if a.persist != nil {
		a.persist(id)
	}
}

// Directly supplied lists remain offline until the host supplies a source.
func (a *Announcements) Supply(items []announcements.Announcement) {
	a.SetSource(nil)
	a.items = slices.Clone(items)
}

func (a *Announcements) SetSource(fetch AnnouncementSource) {
	a.Hide()
	a.fetch = fetch
}

func (a *Announcements) Hide() {
	if a.cancel != nil {
		a.cancel()
		a.cancel = nil
	}
	a.next = time.Time{}
}

func (a *Announcements) Find(id string) (announcements.Announcement, bool) {
	for _, item := range a.items {
		if item.ID == id && !a.dismissed[id] {
			return item, true
		}
	}
	return announcements.Announcement{}, false
}

// Next keeps server order within the critical/warning and info tiers.
func (a *Announcements) Next() (announcements.Announcement, bool) {
	var first *announcements.Announcement
	for i := range a.items {
		item := &a.items[i]
		if a.dismissed[item.ID] {
			continue
		}
		if item.Severity == "critical" || item.Severity == "warning" {
			return *item, true
		}
		if first == nil {
			first = item
		}
	}
	if first != nil {
		return *first, true
	}
	return announcements.Announcement{}, false
}

func (a *Announcements) Deadline() time.Time {
	if a.cancel != nil {
		return time.Time{}
	}
	return a.next
}

func (a *Announcements) Observe(parent context.Context, audience Audience, post func(func())) {
	if a.fetch == nil || parent.Err() != nil {
		return
	}
	if a.target != audience {
		if a.cancel != nil {
			a.cancel()
		}
		a.items = nil
		a.target = audience
	} else if a.cancel != nil || time.Now().Before(a.next) {
		return
	}

	fetch := a.fetch
	ctx, cancel := context.WithCancel(parent)
	a.cancel = cancel
	a.next = time.Now().Add(5 * time.Minute)
	go func() {
		items, err := fetch(ctx, audience.Version, audience.Channel, audience.Locale)
		if ctx.Err() != nil {
			return
		}
		post(func() {
			if ctx.Err() != nil {
				return
			}
			cancel()
			a.cancel = nil
			if err == nil {
				a.items = items
			}
		})
	}()
}

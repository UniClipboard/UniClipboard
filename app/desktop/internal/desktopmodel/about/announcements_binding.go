package about

import (
	"context"
	"time"
)

type Announcements interface {
	Restore(ids []string, persist func(string))
	Dismiss(id string)
	Supply(items []Announcement)
	SetSource(fetch AnnouncementSource)
	Hide()
	Find(id string) (Announcement, bool)
	Next() (Announcement, bool)
	Deadline() time.Time
	Observe(parent context.Context, audience Audience, post func(func()))
}

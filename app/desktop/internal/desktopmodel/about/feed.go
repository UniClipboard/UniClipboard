package about

import (
	"context"
)

type AnnouncementSource func(ctx context.Context, version, channel, locale string) ([]Announcement, error)

type Audience struct {
	Version, Channel, Locale string
}

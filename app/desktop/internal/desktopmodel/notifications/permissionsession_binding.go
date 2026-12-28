package notifications

import (
	"context"
	"time"
)

// PermissionSessionState is borrowed read-only on the serial owner.
type PermissionSessionState struct {
	PermissionActions
	Status                                          string
	Loaded, Loading, Opening, Testing               bool
	FirstReadAt, ManualReadAt, OpeningAt, TestingAt time.Time
}

type PermissionSession struct {
	*PermissionSessionState
	PermissionSessionActions
}

type PermissionSessionActions interface {
	Show(parent context.Context, post func(func()), now time.Time, after func(time.Duration, func()) func(), readFailed func())
	Hide()
	Refresh(manualAt time.Time)
	OpenSettings(now time.Time, done func(error))
	Test(now time.Time, done func(error))
	Configure(actions PermissionActions)
}

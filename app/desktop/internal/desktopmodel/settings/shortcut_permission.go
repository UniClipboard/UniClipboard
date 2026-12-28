package settings

import (
	"context"
	"time"
)

// ShortcutPermission is the passive host receipt for one Desktop opening.
// Opening System Settings does not grant or change the permission.
type ShortcutPermission struct {
	*ShortcutStatus
	Configure    func(read func(context.Context) (string, error), open func(context.Context) error)
	Refresh      func(failed func())
	OpenSettings func(done func(bool))
}

// ShortcutStatus is borrowed read-only on the serial owner.
type ShortcutStatus struct {
	Status                            string
	Loading, Loaded, Opening, CanOpen bool
	NextRead                          time.Time
}

//go:build !darwin && !windows

package notifications

import (
	"context"
	"errors"

	"github.com/godbus/dbus/v5"
)

// PermissionStatus reports whether desktop notifications are available on this host.
func PermissionStatus(context.Context) string {
	if _, err := dbus.SessionBus(); err == nil {
		return "supported"
	}
	return "unsupported"
}

// OpenSystemSettings is unsupported on generic Unix desktops.
func OpenSystemSettings(context.Context) error {
	return errors.ErrUnsupported
}

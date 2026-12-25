//go:build windows

package notifications

import (
	"context"
	"os/exec"
)

// PermissionStatus reports whether native notifications are available on Windows.
func PermissionStatus(context.Context) string {
	return "supported"
}

// OpenSystemSettings opens Windows Settings to Notifications.
func OpenSystemSettings(ctx context.Context) error {
	return exec.CommandContext(ctx, "rundll32", "url.dll,FileProtocolHandler", "ms-settings:notifications").Run()
}

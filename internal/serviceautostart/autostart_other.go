//go:build !darwin && !linux && !windows

package serviceautostart

import (
	"context"
	"errors"
)

var errUnsupported = errors.New("unicd login startup requires macOS, a Linux systemd user session, or Windows Task Scheduler; use unic daemon start for this session")

func inspect(context.Context, string) (Registration, error) { return Registration{}, errUnsupported }

func install(context.Context, string, string) error { return errUnsupported }

func uninstall(context.Context, string) error { return errUnsupported }

func disable(context.Context, string) error { return errUnsupported }

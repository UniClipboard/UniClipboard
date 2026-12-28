//go:build !linux

package desktopprocess

import (
	"context"
	"net"
)

func releaseReplacedHelper(context.Context, string) error { return ErrStaleBuild }

func retireUnlinked(context.Context, net.Conn, string, Info) error { return ErrStaleBuild }

//go:build !linux

package desktopprocess

import (
	"context"
	"net"
)

func releaseReplacedHelper(context.Context, string) (Info, error) { return Info{}, ErrStaleBuild }

func retireUnlinked(context.Context, net.Conn, string, Info) error { return ErrStaleBuild }

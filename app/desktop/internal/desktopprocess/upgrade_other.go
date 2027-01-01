//go:build !linux

package desktopprocess

import (
	"context"
	"net"
)

func helperAfterProbe(_ context.Context, _ string, err error) (Info, error) { return Info{}, err }

func retireUnlinked(context.Context, net.Conn, string, Info) error { return ErrStaleBuild }

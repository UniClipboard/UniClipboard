//go:build unic_split && !unic_helper

package main

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	paths "github.com/uniclipboard/unic/internal/localpaths"
)

// Windows cannot replace the caller's image. Use the ordinary launcher to
// wait for authenticated ownership and propagate early child failures.
func execHelper(args, env []string) error {
	dir, err := paths.Dir()
	if err != nil {
		return err
	}
	socket, err := paths.Socket()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	_, err = desktopprocess.LaunchEnv(ctx, dir, socket, desktopprocess.Helper, env, args...)
	return err
}

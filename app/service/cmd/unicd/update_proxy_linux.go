package main

import (
	"context"
	"errors"
	"net/url"
	"os"

	"github.com/uniclipboard/unic/internal/downloadproxy"
)

func init() {
	downloadproxy.RegisterUpdateResolver(func(ctx context.Context, origin *url.URL) ([]string, error) {
		program, err := desktopUpdateProgram()
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, downloadproxy.ErrLookup
		}
		return downloadproxy.LookupViaDesktop(ctx, program, origin)
	})
}

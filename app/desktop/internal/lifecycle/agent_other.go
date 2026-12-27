//go:build !darwin

package lifecycle

import (
	"context"
	"os"
)

func startAgent(context.Context, string, string, string, *os.File, bool) (int, *os.File, error) {
	return 0, nil, nil
}

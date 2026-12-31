//go:build !windows

package scenarios

import (
	"context"
	"errors"
)

func (*panelReceipt) timeHotkeys(context.Context, *benchSession) error {
	return errors.New("quick panel hotkey measurement requires Windows")
}

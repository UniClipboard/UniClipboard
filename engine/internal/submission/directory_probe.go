//go:build !unic_e2e

package submission

import "context"

type directoryProbe struct{}

func (*directoryProbe) observe(context.Context, string) error { return nil }

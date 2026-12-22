// Package pluginlifetime connects a service generation to its own plugin
// manager during construction, without adding host policy to the Engine SDK.
package pluginlifetime

import "context"

// Retire removes a group of running instances without changing configuration.
// A non-nil cleanup error leaves the group permanently detached.
type Retire func(ctx context.Context, ids []string) error

type key struct{}

// Capture is scoped to one synchronous Engine construction.
func Capture(ctx context.Context, target *Retire) context.Context {
	return context.WithValue(ctx, key{}, target)
}

func Bind(ctx context.Context, retire Retire) {
	if target, ok := ctx.Value(key{}).(*Retire); ok {
		*target = retire
	}
}

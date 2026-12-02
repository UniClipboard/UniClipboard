// Package startuptrace carries an optional startup-phase observer through
// context so lower-level packages such as engine can emit bounded startup
// timings without depending on internal/observability.
package startuptrace

import "context"

// PhaseFunc starts a named startup phase and returns a finisher called with
// the phase outcome error (or nil on success).
type PhaseFunc func(ctx context.Context, phase string) func(error)

type key struct{}

// With attaches fn to ctx so Phase calls report into the active startup log.
func With(ctx context.Context, fn PhaseFunc) context.Context {
	if fn == nil {
		return ctx
	}
	return context.WithValue(ctx, key{}, fn)
}

// Phase starts phase if ctx carries a startup-phase observer; otherwise it
// returns a no-op finisher.
func Phase(ctx context.Context, phase string) func(error) {
	fn, _ := ctx.Value(key{}).(PhaseFunc)
	if fn == nil {
		return func(error) {}
	}
	return fn(ctx, phase)
}

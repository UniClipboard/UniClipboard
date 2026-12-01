package peerbackend

import "context"

type hedgeContextKey struct{}

// WithHedge associates a negotiated delivery view with a local built-in
// dispatch. It does not add fields to the plugin RPC contract.
func WithHedge(ctx context.Context, view string) context.Context {
	return context.WithValue(ctx, hedgeContextKey{}, view)
}

func HedgeView(ctx context.Context) string {
	view, _ := ctx.Value(hedgeContextKey{}).(string)
	return view
}

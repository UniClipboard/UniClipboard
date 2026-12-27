package clip

import "context"

const (
	SendIntentAutomatic = "automatic"
	SendIntentExplicit  = "explicit"
	SendIntentShare     = "share"
)

// ValidSendIntent accepts an omitted intent or a known protocol value.
func ValidSendIntent(intent string) bool {
	switch intent {
	case "", SendIntentAutomatic, SendIntentExplicit, SendIntentShare:
		return true
	default:
		return false
	}
}

type systemShareKey struct{}

// WithSystemShare marks a single mobile share-sheet submission. The same
// history item can also be sent normally, so provenance belongs to the call.
func WithSystemShare(ctx context.Context) context.Context {
	return context.WithValue(ctx, systemShareKey{}, true)
}

func FromSystemShare(ctx context.Context) bool {
	return ctx.Value(systemShareKey{}) == true
}

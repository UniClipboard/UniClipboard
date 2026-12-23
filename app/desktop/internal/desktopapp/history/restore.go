package history

import (
	"context"
	"errors"

	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/wire"
)

var (
	ErrCopy            = errors.New("history copy failed")
	ErrCopyUnsupported = errors.New("history copy unsupported")
)

// PrepareRestore samples adapter availability on the owner. The worker uses
// exactly one path for the selected history ID, even if availability changes.
func (s *Session) PrepareRestore(id string, unavailable func() bool, fallback func(context.Context, string) error) func(context.Context) error {
	useFallback := unavailable != nil && unavailable()
	request := "desktop-" + wire.NewID()
	return func(ctx context.Context) error {
		var err error
		if useFallback {
			err = fallback(ctx, id)
		} else {
			_, err = s.client.RestoreHistory(ctx, id, request)
		}
		switch api.ReasonOf(err) {
		case "unsupported":
			return ErrCopyUnsupported
		case "unavailable":
			return ErrCopy
		}
		return err
	}
}

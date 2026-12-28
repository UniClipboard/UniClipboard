package history

import (
	"context"

	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/wire"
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
			return model.ErrCopyUnsupported
		case "unavailable":
			return model.ErrCopy
		}
		return err
	}
}

// PrepareImageCopy applies the original file through the desktop adapter.
// An unconfirmed image write must never fall back to an ordinary restore.
func (s *Session) PrepareImageCopy(id string) func(context.Context) error {
	client := s.client
	return func(ctx context.Context) error {
		if err := client.CopyHistoryImage(ctx, id); err != nil {
			return model.ErrImageCopyUnconfirmed
		}
		return nil
	}
}

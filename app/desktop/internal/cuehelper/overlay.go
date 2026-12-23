package cuehelper

import (
	"context"
	"errors"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cue"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
)

// Overlay owns private IPC and on-demand launch of the Cue window for one profile.
type Overlay struct {
	Dir, Socket string
}

func (o Overlay) Status(ctx context.Context, visible *cue.Visibility) error {
	return desktopprocess.Call(ctx, o.Dir, desktopprocess.Cue, "status", nil, visible)
}

func (o Overlay) Clear(ctx context.Context, cueID string) {
	_ = desktopprocess.Call(ctx, o.Dir, desktopprocess.Cue, "clear", cue.Visibility{CueID: cueID}, nil)
}

func (o Overlay) Show(ctx context.Context, in cue.Visibility, visible *cue.Visibility) error {
	err := desktopprocess.Call(ctx, o.Dir, desktopprocess.Cue, "refresh", in, visible)
	if errors.Is(err, desktopprocess.ErrStaleBuild) {
		if retired, retireErr := desktopprocess.RetireStale(ctx, o.Dir, desktopprocess.Cue); retireErr != nil {
			return retireErr
		} else if retired {
			err = desktopprocess.ErrUnavailable
		}
	}
	if !errors.Is(err, desktopprocess.ErrUnavailable) {
		return err
	}
	if _, err := desktopprocess.Launch(ctx, o.Dir, o.Socket, desktopprocess.Cue); err != nil {
		return err
	}
	return desktopprocess.Call(ctx, o.Dir, desktopprocess.Cue, "refresh", in, visible)
}

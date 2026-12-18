package desktophost

import (
	"context"
	"errors"
	"time"

	"github.com/egoist/mygo"

	"github.com/uniclipboard/unic/app/desktop/internal/appupdates"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/releaseinfo"
)

func InstalledUpdate(ctx context.Context) (string, *api.DesktopUpdateRequest) {
	program, err := desktopprocess.Executable(desktopprocess.Update)
	if err != nil {
		return "", nil
	}
	owner := appupdates.Owner(ctx, program)
	return owner, UpdateIdentity(owner)
}

func UpdateIdentity(owner string) *api.DesktopUpdateRequest {
	if appupdates.PublicKey == "" || !appupdates.SelfManaged(owner) {
		return nil
	}
	return &api.DesktopUpdateRequest{
		CurrentVersion: releaseinfo.Version + "-build." + releaseinfo.BuildNumber,
		PublicKey:      appupdates.PublicKey,
	}
}

func RegisterUpdate(ctx context.Context, socket string, identity api.DesktopUpdateRequest) {
	if !mygo.Updater.Enabled() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if _, err := api.NewClient(socket).RegisterDesktopUpdate(ctx, identity); err != nil {
		LogFailure()
	}
}

func OpenUpdate(ctx context.Context, dir, socket string) error {
	for {
		info, err := Launch(ctx, dir, socket, desktopprocess.Update)
		if err != nil {
			return err
		}
		quickpanel.AllowForeground(info.PID)
		err = desktopprocess.Call(ctx, dir, desktopprocess.Update, "check", nil, nil)
		if !errors.Is(err, desktopprocess.ErrUnavailable) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

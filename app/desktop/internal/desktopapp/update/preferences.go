package update

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func RefreshStatus(ctx context.Context, client *api.Client, status desktopmodel.UpdateStatus) desktopmodel.UpdateStatus {
	if current, err := client.DesktopUpdateStatus(ctx); err == nil {
		return withStatus(status, current)
	}
	return status
}

func withStatus(status desktopmodel.UpdateStatus, current api.DesktopUpdateStatus) desktopmodel.UpdateStatus {
	status.AutoCheckUpdate = current.AutoCheckUpdate
	status.AutoDownloadUpdate = current.AutoDownloadUpdate
	status.AvailableVersion = current.AvailableVersion
	return status
}

// SavePreferences preserves the install owner and reads back the current
// daemon settings if the write fails. An unsupported installation never writes.
func SavePreferences(ctx context.Context, client *api.Client, base desktopmodel.UpdateStatus, req desktopmodel.UpdatePrefsRequest) desktopmodel.UpdateStatus {
	if !base.Supported {
		return base
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	prefs, err := client.SetDesktopUpdatePreferences(ctx, api.DesktopUpdatePreferences{
		AutoCheckUpdate: req.AutoCheckUpdate, AutoDownloadUpdate: req.AutoDownloadUpdate,
	})
	if err != nil {
		return RefreshStatus(ctx, client, base)
	}
	return withStatus(base, prefs)
}

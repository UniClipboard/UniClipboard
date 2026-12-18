package main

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

func installedDesktopUpdate(ctx context.Context) (string, *api.DesktopUpdateRequest) {
	program, err := desktopprocess.Executable(desktopprocess.Update)
	if err != nil {
		return "", nil
	}
	owner := appupdates.Owner(ctx, program)
	return owner, desktopUpdateIdentity(owner)
}

func desktopUpdateIdentity(owner string) *api.DesktopUpdateRequest {
	if appupdates.PublicKey == "" || !appupdates.SelfManaged(owner) {
		return nil
	}
	return &api.DesktopUpdateRequest{
		CurrentVersion: releaseinfo.Version + "-build." + releaseinfo.BuildNumber,
		PublicKey:      appupdates.PublicKey,
	}
}

func registerDesktopUpdate(ctx context.Context, socket string, identity api.DesktopUpdateRequest) {
	if !mygo.Updater.Enabled() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if _, err := api.NewClient(socket).RegisterDesktopUpdate(ctx, identity); err != nil {
		logHostFailure()
	}
}

func desktopUpdateStatus(ctx context.Context, socket string, status updateStatus) updateStatus {
	if current, err := api.NewClient(socket).DesktopUpdateStatus(ctx); err == nil {
		return withDesktopUpdateStatus(status, current)
	}
	return status
}

func withDesktopUpdateStatus(status updateStatus, current api.DesktopUpdateStatus) updateStatus {
	status.AutoCheckUpdate = current.AutoCheckUpdate
	status.AutoDownloadUpdate = current.AutoDownloadUpdate
	status.AvailableVersion = current.AvailableVersion
	return status
}

func openDesktopUpdate(ctx context.Context, dir, socket string) error {
	for {
		info, err := launchDesktopRole(ctx, dir, socket, desktopprocess.Update)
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

type desktopUpdateProbe struct {
	done       chan struct{}
	background bool
	retry      *desktopUpdateProbe // guarded by trayRuntime.mu
}

func (r *trayRuntime) currentUpdater() updateStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state.Updates
}

func (r *trayRuntime) probeUpdateOwner(background bool, after *desktopUpdateProbe) *desktopUpdateProbe {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state.Updates.Owner != "" {
		return nil
	}
	if after != nil && after.retry != nil {
		return after.retry
	}
	probe := r.updateProbe
	if probe == nil {
		probe = &desktopUpdateProbe{done: make(chan struct{}), background: background}
		r.updateProbe = probe
		go r.runUpdateOwnerProbe(probe)
	}
	if after != nil {
		after.retry = probe
	}
	return probe
}

func (r *trayRuntime) runUpdateOwnerProbe(probe *desktopUpdateProbe) {
	owner, identity := installedDesktopUpdate(r.ctx)
	r.mu.Lock()
	r.state.Updates.Owner = owner
	r.state.Updates.Supported = identity != nil
	r.updateProbe = nil
	close(probe.done)
	r.mu.Unlock()
	if identity != nil && r.updateOwnerChanged != nil {
		r.updateOwnerChanged()
	}
}

func waitForUpdateProbe(ctx context.Context, probe *desktopUpdateProbe) error {
	if probe == nil {
		return ctx.Err()
	}
	select {
	case <-probe.done:
		return ctx.Err()
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *trayRuntime) registerRuntimeUpdates(ctx context.Context) {
	if waitForUpdateProbe(ctx, r.probeUpdateOwner(true, nil)) == nil {
		if identity := desktopUpdateIdentity(r.currentUpdater().Owner); identity != nil {
			registerDesktopUpdate(ctx, r.socket, *identity)
		}
	}
}

func (r *trayRuntime) resolveUpdateOwner(ctx context.Context) (updateStatus, error) {
	probe := r.probeUpdateOwner(false, nil)
	if err := waitForUpdateProbe(ctx, probe); err != nil {
		return r.currentUpdater(), err
	}
	if probe != nil && probe.background {
		if err := waitForUpdateProbe(ctx, r.probeUpdateOwner(false, probe)); err != nil {
			return r.currentUpdater(), err
		}
	}
	status := r.currentUpdater()
	if identity := desktopUpdateIdentity(status.Owner); identity != nil {
		registerDesktopUpdate(ctx, r.socket, *identity)
	}
	return status, nil
}

func (r *trayRuntime) checkForUpdates(ctx context.Context) (updateStatus, error) {
	status, err := r.resolveUpdateOwner(ctx)
	if err == nil && status.Supported {
		err = openDesktopUpdate(ctx, r.dir, r.socket)
	}
	return status, err
}

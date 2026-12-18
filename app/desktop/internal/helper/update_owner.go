package helper

import (
	"context"

	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func desktopUpdateStatus(ctx context.Context, socket string, status host.UpdateStatus) host.UpdateStatus {
	if current, err := api.NewClient(socket).DesktopUpdateStatus(ctx); err == nil {
		return withDesktopUpdateStatus(status, current)
	}
	return status
}

func withDesktopUpdateStatus(status host.UpdateStatus, current api.DesktopUpdateStatus) host.UpdateStatus {
	status.AutoCheckUpdate = current.AutoCheckUpdate
	status.AutoDownloadUpdate = current.AutoDownloadUpdate
	status.AvailableVersion = current.AvailableVersion
	return status
}

type desktopUpdateProbe struct {
	done       chan struct{}
	background bool
	retry      *desktopUpdateProbe // guarded by trayRuntime.mu
}

func (r *trayRuntime) currentUpdater() host.UpdateStatus {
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
	owner, identity := host.InstalledUpdate(r.ctx)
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
		if identity := host.UpdateIdentity(r.currentUpdater().Owner); identity != nil {
			host.RegisterUpdate(ctx, r.socket, *identity)
		}
	}
}

func (r *trayRuntime) resolveUpdateOwner(ctx context.Context) (host.UpdateStatus, error) {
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
	if identity := host.UpdateIdentity(status.Owner); identity != nil {
		host.RegisterUpdate(ctx, r.socket, *identity)
	}
	return status, nil
}

func (r *trayRuntime) checkForUpdates(ctx context.Context) (host.UpdateStatus, error) {
	status, err := r.resolveUpdateOwner(ctx)
	if err == nil && status.Supported {
		err = host.OpenUpdate(ctx, r.dir, r.socket)
	}
	return status, err
}

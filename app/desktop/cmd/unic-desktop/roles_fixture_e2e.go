//go:build desktop_e2e

package main

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	"github.com/uniclipboard/unic/app/desktop/internal/setupflow"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	paths "github.com/uniclipboard/unic/internal/localpaths"
)

var runViewFixture func(context.Context, context.CancelFunc, string, string, desktopprocess.Role, *config.Manager) error

// Only the canonical E2E build can replace native event loops. Role IPC,
// processes, service ownership, adapter protocol and persistence stay real.
func init() {
	if os.Getenv("UNIC_DESKTOP_E2E_PROCESS_FIXTURE") == "1" {
		runRole = runProcessFixture
	}
	if d, err := time.ParseDuration(os.Getenv("UNIC_DESKTOP_E2E_RESOURCE_INTERVAL")); err == nil && d > 0 {
		resourceReportInterval = d
	}
}
func runProcessFixture(role desktopprocess.Role, settings *config.Manager) error {
	ctx, cancel := roleContext()
	defer cancel()
	dir, err := paths.Dir()
	if err != nil {
		return err
	}
	socket, err := paths.Socket()
	if err != nil {
		return err
	}
	if role == desktopprocess.Helper {
		r, err := newTrayRuntime(ctx, cancel, settings)
		if err != nil {
			return err
		}
		close(r.nativeReady)
		owner, err := desktopprocess.Acquire(ctx, dir, role, r.handler)
		if errors.Is(err, desktopprocess.ErrRunning) {
			return nil
		}
		if err != nil {
			return err
		}
		defer func() { _ = owner.Close() }()
		defer r.close()
		reporter := startRoleResourceReporter(ctx, "tray", socket, settings, "background")
		defer reporter.Close()
		settings.OnChange = func(previous, current config.Config, err error) {
			if err == nil {
				reporter.ApplySettings(current)
				if previous.Audit.Enabled != current.Audit.Enabled {
					go notifyAuditChange(ctx, r.dir)
				}
			}
		}
		go func() { _ = settings.Watch(ctx) }()
		r.mu.Lock()
		r.state.Shortcut = shortcutStatus{Requested: settings.Current().Desktop.QuickPanelShortcutForPlatform()}
		r.mu.Unlock()
		flow, err := setupflow.Open(dir)
		if err != nil {
			return err
		}
		go r.watchPanelCopies()
		go func() {
			client := api.NewClient(socket)
			for ctx.Err() == nil {
				_ = client.Events(ctx, r.observePanelCopy)
				select {
				case <-ctx.Done():
					return
				case <-time.After(100 * time.Millisecond):
				}
			}
		}()
		if !flow.Required() {
			if err = r.start(ctx, startNormally); err != nil {
				return err
			}
		}
		go r.supervise()
		<-ctx.Done()
		return nil
	}
	if runViewFixture == nil {
		return errors.New("invalid Helper fixture role")
	}
	return runViewFixture(ctx, cancel, dir, socket, role, settings)
}

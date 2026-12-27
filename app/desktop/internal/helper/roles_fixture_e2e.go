//go:build desktop_e2e

package helper

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"time"

	shortcutpolicy "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/shortcuts"

	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/app/desktop/internal/setupflow"
	"github.com/uniclipboard/unic/internal/clipboardintegration"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	paths "github.com/uniclipboard/unic/internal/localpaths"
)

// Only the isolated E2E build can replace the native loop. Role IPC, service
// ownership, adapter protocol and persistence stay real.
func init() {
	if os.Getenv("UNIC_DESKTOP_E2E_PROCESS_FIXTURE") == "1" {
		run = runProcessFixture
	}
	if !host.UseDaemonClipboard {
		runTrayClipboardFixture = func(ctx context.Context, client *api.Client) {
			_ = clipboardintegration.RunRemote(ctx, client, clipboardintegration.NewTrackedBoard(host.FixtureBoard()), nil)
		}
	}
}

func runProcessFixture(settings *config.Manager, _ bool) error {
	const role = desktopprocess.Helper
	ctx, cancel := host.RoleContext()
	defer cancel()
	dir, err := paths.Dir()
	if err != nil {
		return err
	}
	socket, err := paths.Socket()
	if err != nil {
		return err
	}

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
	reporter := host.StartResourceReporter(ctx, "tray", socket, settings, "background")
	defer reporter.Close()
	shortcuts := globalShortcuts{
		ctx: ctx, holdSource: fixtureHoldSource(dir),
		holdRing: &holdRing{onMain: func(f func()) { f() }, open: fixtureHoldSource(dir).OpenHoldSurface},
	}
	shortcuts.policy = shortcutpolicy.Session{
		RegisterHold: shortcuts.registerHold,
		Register: func(string, shortcutpolicy.Spec, func(), func(string)) (func(), error) {
			return nil, errors.New("no native accelerators in the process fixture")
		},
	}
	handlers := r.shortcutHandlers()
	settings.OnChange = func(previous, current config.Config, err error) {
		if err == nil {
			if os.Getenv("UNIC_DESKTOP_E2E_HOLDS") == "1" {
				result := shortcuts.policy.Apply(current.Desktop, false, handlers)
				r.mu.Lock()
				r.state.Shortcut = host.ShortcutStatus{Effective: result.EffectiveQuickPanel, Conflicts: result.Conflicts}
				r.mu.Unlock()
			}
			reporter.ApplySettings(current)
			if previous.Audit.Enabled != current.Audit.Enabled {
				go notifyAuditChange(ctx, r.dir)
			}
		}
	}
	go func() { _ = settings.Watch(ctx) }()
	r.mu.Lock()
	r.state.Shortcut = host.ShortcutStatus{Requested: settings.Current().Desktop.QuickPanelShortcutForPlatform()}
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
		if err = r.start(ctx, host.StartNormally); err != nil {
			return err
		}
	}
	go r.supervise()
	<-ctx.Done()
	return nil

}

// Only the private process fixture reads synthetic key levels. Acknowledge
// each transition so a slow test host cannot silently skip a short press.
type fixtureHoldSource string

// Replace only the display. Keep the reader, frame selection and rasterizer
// live, with one atomic snapshot so a reader never decodes a partial frame.
func (dir fixtureHoldSource) OpenHoldSurface() *quickpanel.HoldSurface {
	path := filepath.Join(string(dir), "fixture-ring.png")
	const pixels = 2 * quickpanel.HoldRingSize
	frame := image.NewRGBA(image.Rect(0, 0, pixels, pixels))
	return &quickpanel.HoldSurface{
		Frame: frame,
		Present: func() {
			var data bytes.Buffer
			if err := png.Encode(&data, frame); err != nil {
				return
			}
			if err := os.WriteFile(path+".next", data.Bytes(), 0o600); err == nil {
				_ = os.Rename(path+".next", path)
			}
		},
		Close: func() { _ = os.Remove(path) },
	}
}

func (dir fixtureHoldSource) HoldKey(key string) func() (bool, bool) {
	if key != "alt" && key != "f8" {
		return nil
	}
	path := filepath.Join(string(dir), "fixture-"+key)
	last := ""
	return func() (bool, bool) {
		data, err := os.ReadFile(path)
		if err != nil {
			return false, false
		}
		if string(data) != last {
			last = string(data)
			if err := os.WriteFile(path+".observed", data, 0o600); err != nil {
				return false, false
			}
		}
		return last == "down", last == "down" || last == "up"
	}
}

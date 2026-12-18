//go:build !unic_helper

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"slices"
	"time"

	"github.com/egoist/mygo"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanelreport"
	"github.com/uniclipboard/unic/app/desktop/internal/stackhelper"
	"github.com/uniclipboard/unic/internal/clipboardintegration"
	config "github.com/uniclipboard/unic/internal/localconfig"
	paths "github.com/uniclipboard/unic/internal/localpaths"
	"github.com/uniclipboard/unic/internal/observability"
)

func runNativeRole(role desktopprocess.Role, settings *config.Manager) error {
	switch role {
	case desktopprocess.Helper:
		return runTray(settings)
	case desktopprocess.GUI:
		return runGUI(settings)
	case desktopprocess.QuickPanel:
		return runPanel(settings)
	case desktopprocess.Cue:
		return runCueRole(settings)
	case desktopprocess.Stack:
		return runStackRole(settings)
	case desktopprocess.Update:
		return runUpdate(settings)
	default:
		return errors.New("unknown desktop role")
	}
}

// The owner starts accepting requests before AppKit can create the panel.
// Wait for ready before reading panel, then serialize commands with retirement.
type panelCommands struct {
	ctx   context.Context
	ready chan struct{}
	panel *desktopui.ProcessPanel
	idle  panelIdleLifetime
}

func (p *panelCommands) handle(requestCtx context.Context, command string, raw json.RawMessage) (any, error) {
	if command == "status" {
		select {
		case <-p.ready:
		default:
			return roleStatus{}, nil
		}
	}
	select {
	case <-p.ready:
	case <-requestCtx.Done():
		return nil, requestCtx.Err()
	}
	if command == "quit" {
		return desktopprocess.ReplyAfter(nil, mygo.App.Quit), nil
	}
	ipcRecvAt := time.Now()
	var activation panelActivation
	if command == "activate" {
		if err := json.Unmarshal(raw, &activation); err != nil {
			return nil, err
		}
	}
	var result any
	commandErr := desktopprocess.ErrRetiring
	mygo.RunOnMain(func() {
		if p.idle.retiring || p.ctx.Err() != nil {
			return
		}
		commandErr = nil
		switch command {
		case "status":
			result = roleStatus{PanelPID: os.Getpid(), Ready: true, Visible: p.panel.Visible(), Focused: p.panel.Focused()}
		case "prewarm":
			p.idle.touch()
		case "activate":
			p.idle.touch()
			p.activate(activation, ipcRecvAt)
		case "focus":
			p.idle.touch()
			p.panel.Focus()
		case "favorites":
			p.idle.touch()
			p.panel.FilterFavorites()
		case "close":
			p.panel.Hide()
		default:
			commandErr = errors.New("unknown panel command")
		}
	})
	return result, commandErr
}

func (p *panelCommands) activate(activation panelActivation, ipcRecvAt time.Time) {
	if p.panel.Visible() {
		switch activation.Action {
		case panelActionToggle:
			p.panel.Hide()
		case panelActionFavorites:
			p.panel.FilterFavorites()
			p.panel.Focus()
		default:
			p.panel.Focus()
		}
		return
	}
	p.panel.OpenWithTelemetry(activation.Target, activation.Error, activation.Favorites, desktopui.OpenTelemetryMeta{
		Trigger:         activation.Trigger,
		Warmth:          activation.Warmth,
		Action:          string(activation.Action),
		PreIPCNs:        activation.PreIPCNs,
		TargetCaptureNs: activation.TargetCaptureNs,
		ProcessLaunchNs: activation.ProcessLaunchNs,
		IPCReceivedAt:   ipcRecvAt,
	})
	if p.panel.Visible() {
		observability.StartupStatus(p.ctx, "panel_open", "succeeded", "")
	} else {
		observability.StartupStatus(p.ctx, "panel_open", "failed", "unavailable")
	}
}

func runPanel(settings *config.Manager) error {
	dir, err := paths.Dir()
	if err != nil {
		return err
	}
	socket, err := paths.Socket()
	if err != nil {
		return err
	}
	ctx, cancel := roleContext()
	defer cancel()
	if runtime.GOOS == "windows" {
		var closeLog func()
		ctx, closeLog = observability.WithStartupLog(ctx, dir, observability.StartupQuickPanel)
		defer closeLog()
	}
	p := panelCommands{ctx: ctx, ready: make(chan struct{})}
	var localClipboard *clipboardintegration.PanelClipboard
	p.idle = panelIdleLifetime{
		dispatch: func(fn func()) { mygo.RunOnMain(fn) },
		canRetire: func() bool {
			return !p.panel.HasView() && (localClipboard == nil || !localClipboard.RetainsClipboard())
		},
	}

	owner, err := desktopprocess.Acquire(ctx, dir, desktopprocess.QuickPanel, p.handle)
	if errors.Is(err, desktopprocess.ErrRunning) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = owner.Close() }()
	p.idle.retire = func() {
		go func() {
			owner.Drain()
			mygo.App.Quit()
		}()
	}
	reporter := startRoleResourceReporter(ctx, "quick_panel", socket, settings, "background")
	defer reporter.Close()
	qpReporter := quickpanelreport.New(ctx, quickpanelreport.Options{Socket: socket, Settings: settings})
	defer qpReporter.Close()
	configureNativeRole(dir, settings.Current().Desktop.ColorMode)
	c, err := client()
	if err != nil {
		return err
	}
	mygo.App.OnWindowAllClosed(func() {})
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		p.idle.stop()
		cancel()
		notifyCtx, notifyCancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		_ = desktopprocess.Call(notifyCtx, dir, desktopprocess.Helper, "panel-visibility", struct {
			Visible bool `json:"visible"`
		}{Visible: false}, nil)
		notifyCancel()
		if p.panel != nil {
			p.panel.Close()
		}
	})
	mygo.App.WhenReady(func() {
		var clipboard desktopui.PanelClipboard
		if useDaemonClipboard {
			adapter := daemonClipboard{daemon: c}
			if runtime.GOOS == "linux" {
				localClipboard = clipboardintegration.NewPanelClipboard(dir, newDesktopBoard())
				adapter.fallback = localClipboard
			}
			clipboard = adapter
		} else {
			localClipboard = clipboardintegration.NewPanelClipboard(dir, newDesktopBoard())
			clipboard = localClipboard
		}
		p.panel = desktopui.NewProcessPanel(ctx, c, clipboard, settings.Current, func(action string) {
			nativeAsync(func(ctx context.Context) error {
				return openMainFromPanel(ctx, dir, socket, action)
			})
		})
		p.panel.SetPreferredLanguages(mygo.App.PreferredLanguages())
		p.panel.SetProfileDir(dir)
		p.panel.SetVisibilityCallback(func(visible bool) {
			if visible {
				reporter.SetAppState("foreground")
			} else {
				reporter.SetAppState("background")
			}
			go func(v bool) {
				notifyCtx, notifyCancel := context.WithTimeout(context.Background(), time.Second)
				defer notifyCancel()
				_ = desktopprocess.Call(notifyCtx, dir, desktopprocess.Helper, "panel-visibility", struct {
					Visible bool `json:"visible"`
				}{Visible: v}, nil)
			}(visible)
		})
		p.panel.SetStackCallback(func(ids []string) {
			go func(selected []string) {
				callCtx, callCancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer callCancel()
				mode := stackhelper.ModeMultiSelect
				if len(selected) == 0 {
					mode = stackhelper.ModeEmptyCollect
				}
				_ = desktopprocess.Call(callCtx, dir, desktopprocess.Helper, "stack-start", stackhelper.StartRequest{
					Mode:       mode,
					HistoryIDs: selected,
				}, nil)
			}(slices.Clone(ids))
		})
		p.panel.SetTelemetryCallback(qpReporter.Submit)
		p.panel.SetViewReleasedCallback(p.idle.touch)
		if localClipboard != nil {
			localClipboard.SetOwnershipChanged(func() { go mygo.RunOnMain(p.idle.expire) })
		}
		p.idle.touch()
		close(p.ready)
		settings.OnChange = func(_, current config.Config, err error) {
			if err == nil {
				enabled := current.Telemetry.Enabled && current.Telemetry.Metrics.Enabled
				reporter.ApplySettings(current)
				qpReporter.SetEnabled(enabled)
				mygo.Theme.SetSource(mygo.ThemeSource(current.Desktop.ColorMode))
			}
		}
		go func() { _ = settings.Watch(ctx) }()
		go func() { <-ctx.Done(); mygo.App.Quit() }()
	})
	return mygo.App.Run()
}

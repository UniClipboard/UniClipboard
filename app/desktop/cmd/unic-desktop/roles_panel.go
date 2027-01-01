package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"runtime/debug"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"

	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
	cuemodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cue"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/stack"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	panelui "github.com/uniclipboard/unic/app/desktop/internal/desktopui/panel"
	"github.com/uniclipboard/unic/app/desktop/internal/display"
	"github.com/uniclipboard/unic/app/desktop/internal/drophost"
	"github.com/uniclipboard/unic/app/desktop/internal/panelhost"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanelreport"
	"github.com/uniclipboard/unic/internal/clipboardintegration"
	config "github.com/uniclipboard/unic/internal/localconfig"
	paths "github.com/uniclipboard/unic/internal/localpaths"
	"github.com/uniclipboard/unic/internal/observability"
	"github.com/uniclipboard/unic/internal/preferences"
)

// The owner starts accepting requests before AppKit can create the panel.
// Wait for ready before reading panel, then serialize commands with retirement.
type panelCommands struct {
	dir             string
	ctx             context.Context
	ready           chan struct{}
	panel           *panelui.ProcessPanel
	drop            *mygo.Window
	openDrop        func(bool) error
	usedClipboard   bool
	pendingSettings int
	native          *panelhost.Host
	idle            panelIdleLifetime
}

func (p *panelCommands) handle(requestCtx context.Context, command string, raw json.RawMessage) (any, error) {
	if command == "status" {
		select {
		case <-p.ready:
		default:
			return host.RoleStatus{}, nil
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
	var activation host.PanelActivation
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
			result = host.RoleStatus{PanelPID: os.Getpid(), Ready: true, Visible: p.panel.Visible(), Focused: p.panel.Focused()}
		case "prewarm":
			p.usedClipboard = true
			p.idle.touch()
		case "open-drop", "open-drop-held":
			commandErr = requestCtx.Err()
			if commandErr == nil {
				commandErr = p.openDrop(command == "open-drop-held")
			}
			if p.drop == nil {
				p.releaseDrop()
			}
		case "activate":
			p.usedClipboard = true
			p.idle.touch()
			commandErr = p.activate(requestCtx, activation, ipcRecvAt)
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

func (p *panelCommands) canRetire(clipboard *clipboardintegration.PanelClipboard) bool {
	return p.drop == nil && p.pendingSettings == 0 && !p.panel.HasView() && (clipboard == nil || !clipboard.RetainsClipboard())
}

// A cold Drop opening owns no clipboard cache. Preserve the previous
// standby deadline if a clipboard window already used the role.
func (p *panelCommands) releaseDrop() {
	if p.idle.retiring || !p.idle.canRetire() {
		return
	}
	if !p.usedClipboard && !p.idle.keepAlive {
		p.idle.stop()
		p.idle.retire()
		return
	}
	p.idle.expire()
}

func (p *panelCommands) activate(requestCtx context.Context, activation host.PanelActivation, ipcRecvAt time.Time) error {
	if p.panel.Visible() {
		switch activation.Action {
		case host.PanelToggle, host.PanelKeepFocus:
			p.panel.Hide()
		case host.PanelFavorites:
			p.panel.FilterFavorites()
			p.panel.Focus()
		default:
			p.panel.Focus()
		}
		return nil
	}
	keepFocus := activation.Action == host.PanelKeepFocus
	p.native.SetKeepFocus(keepFocus)
	if keepFocus {
		activation.Action = host.PanelToggle // Both shortcuts count as toggles in telemetry.
	}
	p.panel.Present(func() { p.native.Prepare(activation.Target, activation.Error) }, activation.Favorites, panelui.OpenTelemetryMeta{
		Trigger:         activation.Trigger,
		Warmth:          activation.Warmth,
		Action:          string(activation.Action),
		PreIPCNs:        activation.PreIPCNs,
		TargetCaptureNs: activation.TargetCaptureNs,
		ProcessLaunchNs: activation.ProcessLaunchNs,
		IPCReceivedAt:   ipcRecvAt,
	})
	if keepFocus && activation.Opening != "" && p.panel.Visible() {
		var prefix []quickpanel.PanelKey
		req := host.PanelActivation{Opening: activation.Opening, Target: activation.Target}
		call, cancel := context.WithTimeout(requestCtx, time.Second)
		err := desktopprocess.Call(call, p.dir, desktopprocess.Helper, "take-opening", req, &prefix)
		cancel()
		if err != nil {
			p.panel.Hide()
			return err
		}
		p.panel.ReplayOpening(prefix)
	}
	if p.panel.Visible() {
		observability.StartupStatus(p.ctx, "panel_open", "succeeded", "")
	} else {
		observability.StartupStatus(p.ctx, "panel_open", "failed", "unavailable")
	}
	return nil
}

// Serialize private visibility calls without waiting for the Helper on the
// panel thread. A queued hide must never overtake a subsequent reopen.
func panelVisibility(ctx context.Context, dir string) func(bool) {
	var sending sync.Mutex
	var latest atomic.Bool
	return func(visible bool) {
		if latest.Swap(visible) == visible {
			return
		}
		go func() {
			sending.Lock()
			defer sending.Unlock()
			if ctx.Err() != nil || latest.Load() != visible {
				return
			}
			call, stop := context.WithTimeout(ctx, time.Second)
			defer stop()
			notifyPanelVisibility(call, dir, visible)
		}()
	}
}

func notifyPanelVisibility(ctx context.Context, dir string, visible bool) {
	_ = desktopprocess.Call(ctx, dir, desktopprocess.Helper, "panel-visibility", struct {
		Visible bool `json:"visible"`
	}{Visible: visible}, nil)
}

func runPanel(settings *config.Manager) error {
	// Preview reads are serialized. On large machines extra workers for
	// thumbnail scaling and GC leave stacks and per-P caches in standby.
	if _, configured := os.LookupEnv("GOMAXPROCS"); !configured && runtime.GOMAXPROCS(0) > 6 {
		runtime.GOMAXPROCS(6)
	}
	// A single preview burst can allocate several full-size rasters. Keep
	// less heap headroom between collections in this dedicated process.
	if _, configured := os.LookupEnv("GOGC"); !configured {
		debug.SetGCPercent(50)
	}
	dir, err := paths.Dir()
	if err != nil {
		return err
	}
	socket, err := paths.Socket()
	if err != nil {
		return err
	}
	ctx, cancel := host.RoleContext()
	defer cancel()
	if runtime.GOOS == "windows" {
		var closeLog func()
		ctx, closeLog = observability.WithStartupLog(ctx, dir, observability.StartupQuickPanel)
		defer closeLog()
	}
	p := panelCommands{dir: dir, ctx: ctx, ready: make(chan struct{})}
	var localClipboard *clipboardintegration.PanelClipboard
	p.idle = panelIdleLifetime{
		dispatch: func(fn func()) { mygo.RunOnMain(fn) },
		canRetire: func() bool {
			return p.canRetire(localClipboard)
		},
		keepAlive: settings.Current().Desktop.QuickPanelCacheOrDefault() == config.QuickPanelCacheHot,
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
	reporter := host.StartResourceReporter(ctx, "quick_panel", socket, settings, "background")
	defer reporter.Close()
	qpReporter := quickpanelreport.New(ctx, quickpanelreport.Options{Socket: socket, Settings: settings})
	defer qpReporter.Close()
	configureNativeRole(dir, settings.Current().Desktop.ColorMode)
	c, err := host.Client()
	if err != nil {
		return err
	}
	mygo.App.OnWindowAllClosed(func() {})
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		p.idle.stop()
		cancel()
		if p.drop != nil {
			p.drop.Destroy()
		}
		notifyCtx, notifyCancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		notifyPanelVisibility(notifyCtx, dir, false)
		notifyCancel()
		if p.panel != nil {
			p.panel.Close()
		}
	})
	mygo.App.WhenReady(func() {
		var clipboard panelhost.PanelClipboard
		if host.UseDaemonClipboard {
			adapter := host.DaemonClipboard{Daemon: c}
			if runtime.GOOS == "linux" {
				localClipboard = clipboardintegration.NewPanelClipboard(dir, newWindowBoard())
				adapter.Fallback = localClipboard
			}
			clipboard = adapter
		} else {
			localClipboard = clipboardintegration.NewPanelClipboard(dir, newWindowBoard())
			clipboard = localClipboard
		}
		p.native = panelhost.New(ctx, c, clipboard, settings.Current, quickpanel.NewNative())
		p.openDrop = func(held bool) error {
			cfg := settings.Current().Desktop
			if !cfg.Drop.Enabled || !preferences.DropSupported(runtime.GOOS, display.Detect(runtime.GOOS) == display.Wayland) {
				return errors.New("drop unavailable")
			}
			var pressed func() bool
			if held {
				mouse, ok := p.native.Platform.(interface {
					DropButtonDown() bool
					HoldKey(string) func() (bool, bool)
				})
				if !ok || !mouse.DropButtonDown() {
					return nil
				}
				escape := mouse.HoldKey("escape")
				pressed = func() bool {
					if escape != nil {
						if down, available := escape(); available && down {
							return false
						}
					}
					return mouse.DropButtonDown()
				}
			}
			if p.drop != nil {
				p.drop.ShowInactive()
				return nil
			}
			pos, _ := p.native.DropPosition(drophost.Width, drophost.Height)
			if held && pos == nil {
				return nil
			}
			p.idle.cancelReclaim()
			p.drop = drophost.Open(ctx, c, cfg.Language, pos, pressed, func(openSettings bool) {
				p.drop = nil
				if !openSettings || ctx.Err() != nil {
					p.releaseDrop()
					return
				}
				// A cold panel would otherwise exit before the helper accepts the route.
				p.pendingSettings++
				host.NativeAsync(func(requestCtx context.Context) error {
					err := openMainFromPanel(requestCtx, dir, socket, "settings:drop")
					mygo.RunOnMain(func() {
						p.pendingSettings--
						p.releaseDrop()
					})
					return err
				})
			})
			return nil
		}
		p.panel = panelui.NewProcessPanel(p.native, func(action string) {
			host.NativeAsync(func(ctx context.Context) error {
				return openMainFromPanel(ctx, dir, socket, action)
			})
		})
		p.panel.SetTextClipboard(func(text string) error { mygo.Clipboard.WriteText(text); return nil })
		p.panel.SetPreferredLanguages(mygo.App.PreferredLanguages())
		p.panel.SetOpenExternal(openHTTPURL)
		p.native.SetProfileDir(dir)
		notifyVisibility := panelVisibility(ctx, dir)
		p.panel.SetVisibilityCallback(func(visible bool) {
			if visible {
				p.idle.cancelReclaim()
				reporter.SetAppState("foreground")
			} else {
				reporter.SetAppState("background")
			}
			notifyVisibility(visible)
		})
		p.panel.SetStackCallback(func(ids []string) {
			go func(selected []string) {
				callCtx, callCancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer callCancel()
				mode := stack.ModeMultiSelect
				if len(selected) == 0 {
					mode = stack.ModeEmptyCollect
				}
				_ = desktopprocess.Call(callCtx, dir, desktopprocess.Helper, "stack-start", stack.StartRequest{
					Mode:       mode,
					HistoryIDs: selected,
				}, nil)
			}(slices.Clone(ids))
		})
		p.panel.SetSendQueuedCallback(func(notice cuemodel.SendNotice) {
			go func(n cuemodel.SendNotice) {
				callCtx, callCancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer callCancel()
				err := desktopprocess.Call(callCtx, dir, desktopprocess.Helper, "send-cue", n, nil)
				if !errors.Is(err, desktopprocess.ErrUnavailable) || !settings.Current().Desktop.Cue.EnabledOrDefault() {
					return
				}
				var visible cuemodel.Visibility
				cueErr := desktopprocess.Call(callCtx, dir, desktopprocess.Cue, "refresh", cuemodel.Visibility{Send: &n}, &visible)
				if errors.Is(cueErr, desktopprocess.ErrUnavailable) {
					_, _ = desktopprocess.LaunchEnv(callCtx, dir, socket, desktopprocess.Cue, []string{
						"UNIC_CUE_SEND_OP=" + n.OperationID,
						"UNIC_CUE_SEND_REQ=" + n.RequestID,
					})
				}
			}(notice)
		})
		p.panel.SetTelemetryCallback(qpReporter.Submit)
		p.panel.SetViewReleasedCallback(func() { p.idle.viewReleased(debug.FreeOSMemory) })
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
				mygo.RunOnMain(func() {
					if !current.Desktop.Drop.Enabled && p.drop != nil {
						p.drop.Close()
					}
					p.idle.setKeepAlive(current.Desktop.QuickPanelCacheOrDefault() == config.QuickPanelCacheHot)
				})
			}
		}
		go func() { _ = settings.Watch(ctx) }()
		go func() { <-ctx.Done(); mygo.App.Quit() }()
	})
	return mygo.App.Run()
}

var capturePublicTarget = func() host.PanelActivation {
	p := quickpanel.NewNative()
	if closer, ok := p.(interface{ Close() }); ok {
		defer closer.Close()
	}
	target, err := p.Capture()
	a := host.PanelActivation{Target: target}
	if err != nil {
		a.Error = quickpanel.FailureCode(err)
	}
	return a
}

// openMainFromPanel activates the main GUI via an online tray, or starts the
// standard Desktop launcher flow (tray + GUI) when Quick Panel runs standalone.
func openMainFromPanel(ctx context.Context, dir, socket, action string) error {
	err := desktopprocess.Call(ctx, dir, desktopprocess.Helper, "open-gui", action, nil)
	if !errors.Is(err, desktopprocess.ErrUnavailable) {
		return err
	}
	for {
		if _, err = host.Launch(ctx, dir, socket, desktopprocess.Helper); err != nil {
			return err
		}
		err = desktopprocess.Call(ctx, dir, desktopprocess.Helper, "startup", nil, nil)
		if errors.Is(err, desktopprocess.ErrUnavailable) {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(50 * time.Millisecond):
				continue
			}
		}
		if err != nil {
			return err
		}
		if action != "" {
			return desktopprocess.Call(ctx, dir, desktopprocess.Helper, "open-gui", action, nil)
		}
		return nil
	}
}

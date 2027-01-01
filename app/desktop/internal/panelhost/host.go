// Package panelhost owns native Quick Panel actions for one process.
package panelhost

import (
	"context"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/permissionflow"

	win "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/window"
	panelmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/panel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/window"
	"github.com/uniclipboard/unic/app/desktop/internal/previewhost"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/internal/diagnostics"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

// PanelClipboard delegates application to the single adapter owner.
type PanelClipboard interface {
	Apply(context.Context, *api.Client, string, bool) (string, error)
	Matches(string) bool
}

// Host lives in the panel process. Only its controller may access the
// captured native target, permission prompts and clipboard adapter.
type Host struct {
	ctx       context.Context
	client    *api.Client
	clipboard PanelClipboard
	settings  func() config.Config

	quickpanel.Platform
	target       quickpanel.Target
	captureError error
	keepFocus    bool
}

func (p *Host) Capture() (quickpanel.Target, error) { return p.target, p.captureError }

// OwnsForeground lets a panel that kept the target's focus hand off to it.
// Activate then only confirms that the target is still in front.
func (p *Host) OwnsForeground() bool {
	return p.keepFocus || p.Platform.OwnsForeground()
}

func (p *Host) ActivateBeforeHide() bool {
	handoff, ok := p.Platform.(quickpanel.ForegroundHandoff)
	return ok && handoff.ActivateBeforeHide()
}

func (p *Host) MayPromptPortalConsent() bool {
	prep, ok := p.Platform.(quickpanel.PortalConsentPreparer)
	return ok && prep.MayPromptPortalConsent()
}

func (p *Host) PreparePaste(ctx context.Context) error {
	if prep, ok := p.Platform.(quickpanel.PastePreparer); ok {
		return prep.PreparePaste(ctx)
	}
	return nil
}

func New(ctx context.Context, client *api.Client, clipboard PanelClipboard, settings func() config.Config, platform quickpanel.Platform) *Host {
	return &Host{ctx: ctx, client: client, clipboard: clipboard, settings: settings, Platform: platform}
}

func (p *Host) BindFocus(focused func() bool) {
	if fc, ok := p.Platform.(interface{ SetFocusChecker(func() bool) }); ok {
		fc.SetFocusChecker(focused)
	}
}

func (p *Host) SetProfileDir(dir string) {
	if cfg, ok := p.Platform.(interface{ SetProfileDir(string) }); ok {
		cfg.SetProfileDir(dir)
	}
}

// Prepare runs only after the previous opening has released its target.
func (p *Host) Prepare(target quickpanel.Target, code string) {
	p.target, p.captureError = target, nil
	if code != "" {
		p.captureError = quickpanel.FailureFromCode(code)
	}
}

func (p *Host) Release()             { p.target, p.captureError = quickpanel.Target{}, nil }
func (p *Host) SetKeepFocus(on bool) { p.keepFocus = on }
func (p *Host) KeepFocus() bool      { return p.keepFocus }
func (p *Host) NewSession() window.Panel {
	return win.NewPanel(p.ctx, p.client, config.State{Config: p.settings()}, previewhost.Originals)
}

func (p *Host) Controller(ctx context.Context, visible func(bool), changed func(), telemetry func(diagnostics.QuickPanelSample)) panelmodel.System {
	opts := quickpanel.Options{
		Context: ctx, Client: p.client, Clipboard: p.clipboard, Platform: p,
		Dispatch: mygo.RunOnMain, Visible: visible, Changed: changed, Telemetry: telemetry,
	}
	if runtime.GOOS == "darwin" {
		opts.RequestPastePermission = func() {
			if ctx.Err() != nil {
				return
			}
			// macOS may suppress repeat prompts. Always provide a route to the switch.
			status, err := permissionflow.Request(ctx, permissionflow.Accessibility)
			if err != nil || status != permissionflow.Granted {
				_ = permissionflow.OpenSettings(permissionflow.Accessibility)
			}
		}
	}
	return quickpanel.New(opts)
}

func (p *Host) Listen(accept func(panelmodel.PanelKey)) (func(), error) {
	keys, ok := p.Platform.(quickpanel.KeyListener)
	if !ok {
		return nil, quickpanel.ErrUnsupported
	}
	return keys.ListenKeys(p.target, func(key panelmodel.PanelKey) { mygo.RunOnMain(func() { accept(key) }) })
}

func (p *Host) Position(mode string, panelW, panelH int) (*mygo.Point, bool) {
	return p.position(mode, panelW, panelH, false)
}

func (p *Host) DropPosition(w, h int) (*mygo.Point, bool) {
	return p.position(quickpanel.PositionCursor, w, h, true)
}

func (p *Host) position(mode string, panelW, panelH int, drop bool) (*mygo.Point, bool) {
	resolver, ok := p.Platform.(quickpanel.PositionResolver)
	if !ok {
		return nil, false
	}
	anchor, captured := resolver.CapturePlacement(mode, p.target)
	if !captured {
		return nil, false
	}
	rawDisplays := mygo.Screen.Displays()
	displays := make([]quickpanel.Display, len(rawDisplays))
	for i, d := range rawDisplays {
		displays[i] = quickpanel.Display{
			ID: d.ID,
			Bounds: quickpanel.Rect{
				X: d.Bounds.X, Y: d.Bounds.Y, Width: d.Bounds.Width, Height: d.Bounds.Height,
			},
			WorkArea: quickpanel.Rect{
				X: d.WorkArea.X, Y: d.WorkArea.Y, Width: d.WorkArea.Width, Height: d.WorkArea.Height,
			},
			ScaleFactor: d.ScaleFactor,
			Primary:     d.Primary,
		}
	}
	resolve := quickpanel.ResolvePlacementResult
	if drop {
		resolve = quickpanel.ResolveDropPlacement
	}
	res, resolved := resolve(mode, panelW, panelH, anchor, displays)
	if !resolved {
		return nil, false
	}
	return &mygo.Point{X: res.X, Y: res.Y}, res.AboveAnchor
}

func (p *Host) Close() {
	if closer, ok := p.clipboard.(interface{ Close() }); ok {
		closer.Close()
	}
	if closer, ok := p.Platform.(interface{ Close() }); ok {
		closer.Close()
	}
}

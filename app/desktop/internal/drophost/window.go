package drophost

import (
	"context"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/dropui"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	"github.com/uniclipboard/unic/app/desktop/internal/windowchrome"
	api "github.com/uniclipboard/unic/internal/localapi"
)

const (
	Width  = dropui.Width
	Height = dropui.Height
)

func Open(parent context.Context, client *api.Client, language string, pos *mygo.Point, pressed func() bool, closed func(openSettings bool)) *mygo.Window {
	return openWithRuntime(parent, serviceRuntime{client: client}, language, pos, pressed, closed)
}

func openWithRuntime(parent context.Context, backend dropRuntime, language string, pos *mygo.Point, pressed func() bool, closed func(openSettings bool)) *mygo.Window {
	ctx, cancel := context.WithCancel(parent)
	revision := ui.NewSignal(0)
	state := &session{ctx: ctx, backend: backend, post: func(fn func()) { mygo.RunOnMain(fn) }, update: func() { revision.Set(revision.Peek() + 1) }}
	state.Result.Message = "正在读取设备…"
	lang := i18n.ResolveLanguage(language, mygo.App.PreferredLanguages())
	tr := func(source string) string { return i18n.Translate(lang, source) }
	var win *mygo.Window
	var radar dropui.View
	actions := state.actions(func() { win.Close() })
	var openSettings bool
	actions.Settings = func() { openSettings = true; win.Close() }
	opts := mygo.WindowOptions{
		Title: "Unic · " + tr("闪传"), Width: Width, Height: Height, UseContentSize: true,
		Hidden: true, DisableFocus: true, AlwaysOnTop: true, DisableResize: true,
		Content: ui.View(func() {
			k := desktopkit.For(ui.Untrack(func() bool { return ui.Current().Theme().Dark }))
			k.Apply()
			observeFirstFrame()
			ui.DynamicOn(revision.Get, func(_ int) { radar.Render(k, tr, state.State, actions) })
		}),
	}
	if pos != nil {
		opts.X, opts.Y = pos.X, pos.Y
	}
	win = windowchrome.NewPanelWindow(opts, desktopkit.RadarPanel)
	if pos != nil && pos.X == 0 && pos.Y == 0 {
		win.SetPosition(0, 0)
	}
	// Mouse-up may precede the platform Drop callback. It can only
	// dismiss a window, never submit content or choose a target.
	var timer *time.Timer
	var token uint64
	stop := func() {
		token++
		if timer != nil {
			timer.Stop()
			timer = nil
		}
	}
	schedule := func(delay time.Duration, fn func()) {
		stop()
		scheduled := token
		timer = time.AfterFunc(delay, func() {
			state.post(func() {
				if ctx.Err() == nil && scheduled == token {
					fn()
				}
			})
		})
	}
	state.dismiss = func(delay time.Duration) {
		if delay == 0 {
			stop()
			return
		}
		schedule(delay, func() { win.Close() })
	}
	// Reuse the window timer after receive stops the release check.
	state.delayBusy = func() {
		schedule(desktopkit.LazyLoadDelay, func() { state.ShowBusy = true; state.update() })
	}
	if pressed != nil {
		var check func()
		check = func() {
			if !pressed() {
				state.dismiss(300 * time.Millisecond)
				return
			}
			schedule(60*time.Millisecond, check)
		}
		check()
	}
	win.OnClosed(func() { stop(); cancel(); closed(openSettings) })
	win.ShowInactive()
	go state.load()
	return win
}

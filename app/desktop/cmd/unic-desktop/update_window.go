package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"runtime"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/update"
	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/updatewindow"
	"github.com/uniclipboard/unic/app/desktop/internal/setupflow"
	"github.com/uniclipboard/unic/app/desktop/internal/windowchrome"
	"github.com/uniclipboard/unic/internal/desktopupdate"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	paths "github.com/uniclipboard/unic/internal/localpaths"
	"github.com/uniclipboard/unic/internal/servicelaunch"
)

// A profile has one Update role. Its window and model belong to the mygo
// thread and are independent of the lifetimes of the GUI and tray.
type desktopUpdateWindow struct {
	ctx         context.Context
	dir, socket string
	settings    *config.Manager
	client      *api.Client
	identity    api.DesktopUpdateRequest

	win     *mygo.Window
	modelUI *ui.Signal[desktopmodel.UpdateState]
	session *update.Session

	// Read and written only by the active installer worker.
	restoreTray    bool
	releaseInstall func()
}

func runUpdate(settings *config.Manager) error {
	dir, err := paths.Dir()
	if err != nil {
		return err
	}
	socket, err := paths.Socket()
	if err != nil {
		return err
	}
	flow, err := setupflow.Open(dir)
	if err != nil {
		return err
	}
	if flow.Required() {
		return errors.New("desktop setup is required")
	}
	ctx, cancel := host.RoleContext()
	defer cancel()
	// The manual entry point already resolved ownership in the tray.
	// A service-owned offer can also start while only unicd is running.
	var installOwner string
	probe, done := context.WithTimeout(ctx, 3*time.Second)
	err = desktopprocess.Call(probe, dir, desktopprocess.Helper, "update-owner", nil, &installOwner)
	var identity *api.DesktopUpdateRequest
	if desktopLaunchBackground && (errors.Is(err, desktopprocess.ErrUnavailable) || err == nil && installOwner == "") {
		_, identity = host.InstalledUpdate(probe)
	} else if err == nil {
		identity = host.UpdateIdentity(installOwner)
	}
	done()
	if identity == nil {
		return errors.ErrUnsupported
	}
	u := &desktopUpdateWindow{
		ctx: ctx, dir: dir, socket: socket, settings: settings,
		client: api.NewClient(socket), identity: *identity,
	}
	u.session = update.New(ctx, u.client, update.Host{
		Dispatch: mygo.RunOnMain, Check: u.checkCandidate, Show: u.show, Publish: u.present,
		LogFailure: host.LogFailure, Quit: mygo.App.Quit,
		Relaunch: func() { mygo.App.Relaunch("--mode", settings.Current().Desktop.Mode) },
	})
	ready := make(chan struct{})
	owner, err := desktopprocess.Acquire(ctx, dir, desktopprocess.Update, func(ctx context.Context, command string, _ json.RawMessage) (any, error) {
		select {
		case <-ready:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		switch command {
		case "check":
			return desktopprocess.ReplyAfter(nil, func() { mygo.RunOnMain(func() { u.session.Check(true) }) }), nil
		case "offer":
			return desktopprocess.ReplyAfter(nil, func() { mygo.RunOnMain(func() { u.session.Check(false) }) }), nil
		case "raise":
			return desktopprocess.ReplyAfter(nil, func() { mygo.RunOnMain(u.raise) }), nil
		case "quit":
			return desktopprocess.ReplyAfter(nil, mygo.App.Quit), nil
		default:
			return nil, errors.New("unknown update window command")
		}
	})
	if errors.Is(err, desktopprocess.ErrRunning) {
		if desktopLaunchBackground {
			return desktopprocess.Call(ctx, dir, desktopprocess.Update, "offer", nil, nil)
		}
		return nil
	}
	if err != nil {
		return err
	}
	defer func() {
		cancel()
		u.session.Close()
		_ = owner.Close()
	}()
	host.ConfigureNativeRole(dir, settings.Current().Desktop.ColorMode)
	mygo.App.OnWindowAllClosed(mygo.App.Quit)
	stop := context.AfterFunc(ctx, mygo.App.Quit)
	defer stop()
	mygo.App.WhenReady(func() {
		close(ready)
		if desktopLaunchBackground {
			u.session.Check(false)
		} else {
			// A caller that launched the role must deliver its command.
			timer := time.AfterFunc(30*time.Second, func() {
				mygo.RunOnMain(func() {
					if !u.session.Manual() && u.win == nil {
						mygo.App.Quit()
					}
				})
			})
			mygo.App.OnWillQuit(func(*mygo.QuitEvent) { timer.Stop() })
		}
	})
	return mygo.App.Run()
}

func (u *desktopUpdateWindow) checkCandidate(ctx context.Context, cached bool, confirm func(context.Context) error) (*update.Candidate, error) {
	source := &desktopupdate.DaemonSource{
		Client: u.client, CurrentVersion: u.identity.CurrentVersion, Key: u.identity.PublicKey, Cached: cached,
	}
	if runtime.GOOS != "darwin" {
		source.DirectTarget = runtime.GOOS + "-" + runtime.GOARCH
	}
	mygo.Updater.SetSource(&desktopUpdateSource{UpdateSource: source, prepare: func(ctx context.Context) error {
		if err := confirm(ctx); err != nil {
			return err
		}
		return u.prepareInstall(ctx)
	}})
	up, err := mygo.Updater.Check(ctx)
	if errors.Is(err, mygo.ErrUpdatesDisabled) {
		return nil, update.ErrDisabled
	}
	if err != nil || up == nil {
		return nil, err
	}
	return &update.Candidate{
		Version: up.Version, Notes: up.Notes,
		Install: func(ctx context.Context) error { return u.install(ctx, up) },
	}, nil
}

func (u *desktopUpdateWindow) show(state desktopmodel.UpdateState, user bool) {
	if u.win == nil {
		language := resolvedDesktopLanguage(u.settings.Current().Desktop.Language)
		u.modelUI = ui.NewSignal(state)
		width, height := updatewindow.ContentSize(state)
		u.win = windowchrome.NewWindow(mygo.WindowOptions{
			Title: updatewindow.Title(language, host.AppName), Width: width, Height: height, UseContentSize: true,
			Hidden: true, DisableMaximize: true, DisableFullScreen: true,
			Content: updatewindow.View(language, host.AppName, u.modelUI.Get, u.session.Handle),
		}, true)
		u.win.SetMenu(mygo.NewMenu(nil))
		u.win.Center()
		u.win.OnReadyToShow(u.raise)
		u.win.OnClose(func(e *mygo.CloseEvent) {
			if u.session.Installing() {
				e.PreventDefault()
			}
		})
	}
	if user {
		u.win.Show()
		u.win.Focus()
	} else if !u.win.IsVisible() {
		u.win.ShowInactive()
	}
	u.raise()
}

func (u *desktopUpdateWindow) present(state desktopmodel.UpdateState) {
	if u.modelUI != nil {
		oldWidth, oldHeight := updatewindow.ContentSize(u.modelUI.Peek())
		width, height := updatewindow.ContentSize(state)
		u.modelUI.Set(state)
		if width != oldWidth || height != oldHeight {
			resizeContentCentered(u.win, width, height)
		}
	}
}

func (u *desktopUpdateWindow) install(ctx context.Context, up *mygo.Update) error {
	u.restoreTray = false
	err := up.Install(ctx, nil)
	unlock := u.releaseInstall
	u.releaseInstall = nil
	if unlock != nil && runtime.GOOS == "darwin" && err == nil {
		// The SDK stages the bundle until this process exits. If the
		// main loop has stopped, release the lock here instead.
		mygo.RunOnMain(func() {
			mygo.App.OnQuit(unlock)
			unlock = nil
		})
	}
	if unlock != nil {
		unlock()
	}
	if err != nil && u.restoreTray {
		u.resumeTray()
	}
	return err
}

func (u *desktopUpdateWindow) prepareInstall(ctx context.Context) error {
	if u.releaseInstall != nil {
		return errors.New("update installation is already prepared")
	}
	lockCtx, stop := context.WithTimeout(ctx, 25*time.Second)
	unlock, err := desktopprocess.HoldUpdateInstallation(lockCtx, u.dir)
	stop()
	if err != nil {
		return err
	}
	u.releaseInstall = unlock
	ctx, cancel := context.WithTimeout(ctx, 29*time.Second)
	defer cancel()
	err = desktopprocess.Call(ctx, u.dir, desktopprocess.Helper, "prepare-update", nil, nil)
	if errors.Is(err, desktopprocess.ErrUnavailable) {
		// In lightweight mode the updater and unicd can run without a tray.
		return host.CloseViews(ctx, u.dir, desktopprocess.QuickPanel, desktopprocess.GUI)
	}
	if err != nil {
		return err
	}
	u.restoreTray = true
	return servicelaunch.Wait(ctx, func() (bool, error) {
		_, err := desktopprocess.Probe(ctx, u.dir, desktopprocess.Helper)
		if errors.Is(err, desktopprocess.ErrUnavailable) {
			return true, nil
		}
		return false, err
	})
}

func (u *desktopUpdateWindow) resumeTray() {
	ctx, cancel := context.WithTimeout(u.ctx, 25*time.Second)
	defer cancel()
	_, err := host.Launch(ctx, u.dir, u.socket, desktopprocess.Helper, "--background")
	if err == nil {
		err = desktopprocess.Call(ctx, u.dir, desktopprocess.Helper, "background", nil, nil)
	}
	if err != nil {
		host.LogFailure()
	}
}

type desktopUpdateSource struct {
	mygo.UpdateSource
	prepare func(context.Context) error
}

// Complete signature verification before the installer may retire any roles.
func (s *desktopUpdateSource) Open(ctx context.Context, url string) (io.ReadCloser, error) {
	archive, err := s.UpdateSource.Open(ctx, url)
	if err != nil {
		return nil, err
	}
	if err = s.prepare(ctx); err != nil {
		_ = archive.Close()
		return nil, err
	}
	return archive, nil
}

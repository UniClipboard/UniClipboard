package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/appupdates"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/updatewindow"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/app/desktop/internal/setupflow"
	"github.com/uniclipboard/unic/app/desktop/internal/windowchrome"
	"github.com/uniclipboard/unic/internal/desktopupdate"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	paths "github.com/uniclipboard/unic/internal/localpaths"
	"github.com/uniclipboard/unic/internal/releaseinfo"
	"github.com/uniclipboard/unic/internal/servicelaunch"
)

func installedDesktopUpdate(ctx context.Context) (string, *api.DesktopUpdateRequest) {
	program, err := os.Executable()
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

// A profile has one Update role. Its window and model belong to the mygo
// thread and are independent of the lifetimes of the GUI and tray.
type desktopUpdateWindow struct {
	ctx         context.Context
	cancel      context.CancelFunc
	dir, socket string
	settings    *config.Manager
	client      *api.Client
	identity    api.DesktopUpdateRequest

	win        *mygo.Window
	model      updatewindow.Model
	modelUI    *ui.Signal[updatewindow.Model]
	user       bool
	checking   bool
	updateDone <-chan struct{}
	confirm    chan struct{}
	savingPref bool
	candidate  *mygo.Update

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
	ctx, cancel := roleContext()
	defer cancel()
	// The manual entry point already resolved ownership in the tray.
	// A service-owned offer can also start while only unicd is running.
	var installOwner string
	probe, done := context.WithTimeout(ctx, 3*time.Second)
	err = desktopprocess.Call(probe, dir, desktopprocess.Helper, "update-owner", nil, &installOwner)
	var identity *api.DesktopUpdateRequest
	if desktopLaunchBackground && (errors.Is(err, desktopprocess.ErrUnavailable) || err == nil && installOwner == "") {
		_, identity = installedDesktopUpdate(probe)
	} else if err == nil {
		identity = desktopUpdateIdentity(installOwner)
	}
	done()
	if identity == nil {
		return errors.ErrUnsupported
	}
	u := &desktopUpdateWindow{
		ctx: ctx, cancel: cancel, dir: dir, socket: socket, settings: settings,
		client: api.NewClient(socket), identity: *identity,
	}
	ready := make(chan struct{})
	owner, err := desktopprocess.Acquire(ctx, dir, desktopprocess.Update, func(ctx context.Context, command string, _ json.RawMessage) (any, error) {
		select {
		case <-ready:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		switch command {
		case "check":
			return desktopprocess.ReplyAfter(nil, func() { mygo.RunOnMain(func() { u.check(true) }) }), nil
		case "offer":
			return desktopprocess.ReplyAfter(nil, func() { mygo.RunOnMain(func() { u.check(false) }) }), nil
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
		if u.updateDone != nil {
			<-u.updateDone
		}
		_ = owner.Close()
	}()
	configureNativeRole(dir, settings.Current().Desktop.ColorMode)
	mygo.App.OnWindowAllClosed(mygo.App.Quit)
	stop := context.AfterFunc(ctx, mygo.App.Quit)
	defer stop()
	mygo.App.WhenReady(func() {
		close(ready)
		if desktopLaunchBackground {
			u.check(false)
		} else {
			// A caller that launched the role must deliver its command.
			timer := time.AfterFunc(30*time.Second, func() {
				mygo.RunOnMain(func() {
					if !u.user && u.win == nil {
						mygo.App.Quit()
					}
				})
			})
			mygo.App.OnWillQuit(func(*mygo.QuitEvent) { timer.Stop() })
		}
	})
	return mygo.App.Run()
}

func (u *desktopUpdateWindow) check(user bool) {
	u.user = u.user || user
	if user {
		u.show(true)
	}
	if u.checking || u.updateDone != nil {
		return
	}
	u.model.Stage = updatewindow.StageChecking
	u.invalidate()
	u.checking = true
	go func() {
		ctx, cancel := context.WithTimeout(u.ctx, 45*time.Second)
		defer cancel()
		status, _ := u.client.DesktopUpdateStatus(ctx)
		up, err := u.checkCandidate(ctx, !user)
		mygo.RunOnMain(func() { u.checked(up, status, err) })
	}()
}

func (u *desktopUpdateWindow) checkCandidate(ctx context.Context, cached bool) (*mygo.Update, error) {
	source := &desktopupdate.DaemonSource{
		Client: u.client, CurrentVersion: u.identity.CurrentVersion, Key: u.identity.PublicKey, Cached: cached,
	}
	if runtime.GOOS != "darwin" {
		source.DirectTarget = runtime.GOOS + "-" + runtime.GOARCH
	}
	mygo.Updater.SetSource(&desktopUpdateSource{UpdateSource: source, prepare: u.confirmInstall})
	return mygo.Updater.Check(ctx)
}

func (u *desktopUpdateWindow) checked(up *mygo.Update, status api.DesktopUpdateStatus, err error) {
	u.checking = false
	if u.user && errors.Is(err, desktopupdate.ErrNoCandidate) {
		u.check(true)
		return
	}
	u.candidate = up
	if !u.user && (err != nil || up == nil) {
		mygo.App.Quit()
		return
	}
	u.model = updatewindow.Model{Stage: updatewindow.StageCurrent, AutomaticDownloads: status.AutoDownloadUpdate}
	switch {
	case errors.Is(err, mygo.ErrUpdatesDisabled):
		u.model.Stage = updatewindow.StageUnavailable
	case err != nil:
		u.model.Stage = updatewindow.StageFailed
	case up != nil:
		u.model.Stage = updatewindow.StageAvailable
		u.model.Version, u.model.Notes = up.Version, up.Notes
		if !u.user && status.AutoDownloadUpdate {
			u.download()
			return
		}
		u.show(false)
	}
	u.invalidate()
}

func (u *desktopUpdateWindow) show(user bool) {
	if u.win == nil {
		language := resolvedDesktopLanguage(u.settings.Current().Desktop.Language)
		u.modelUI = ui.NewSignal(u.model)
		width, height := u.model.ContentSize()
		u.win = windowchrome.NewWindow(mygo.WindowOptions{
			Title: updatewindow.Title(language, desktopAppName), Width: width, Height: height, UseContentSize: true,
			Hidden: true, DisableMaximize: true, DisableFullScreen: true,
			Content: updatewindow.View(language, desktopAppName, u.modelUI.Get, u.action),
		}, true)
		u.win.SetMenu(mygo.NewMenu(nil))
		u.win.Center()
		u.win.OnReadyToShow(u.raise)
		u.win.OnClose(func(e *mygo.CloseEvent) {
			if u.updateDone != nil && u.model.Stage == updatewindow.StageInstalling {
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

func (u *desktopUpdateWindow) invalidate() {
	if u.modelUI != nil {
		oldWidth, oldHeight := u.modelUI.Peek().ContentSize()
		width, height := u.model.ContentSize()
		u.modelUI.Set(u.model)
		if width != oldWidth || height != oldHeight {
			resizeContentCentered(u.win, width, height)
		}
	}
}

func (u *desktopUpdateWindow) action(action updatewindow.Action) {
	switch action {
	case updatewindow.ActionRetry:
		u.check(true)
	case updatewindow.ActionLater, updatewindow.ActionClose:
		u.cancel()
		mygo.App.Quit()
	case updatewindow.ActionDownload:
		u.user = true
		u.download()
	case updatewindow.ActionSkip:
		version := u.model.Version
		nativeAsync(func(ctx context.Context) error {
			_, err := u.client.SetDesktopUpdatePreferences(ctx, api.DesktopUpdatePreferences{SkipVersion: version})
			if err == nil {
				mygo.App.Quit()
			}
			return err
		})
	case updatewindow.ActionToggleAutomaticDownloads:
		if u.savingPref {
			return
		}
		u.savingPref = true
		before := u.model.AutomaticDownloads
		on := !before
		u.model.AutomaticDownloads = on
		u.invalidate()
		nativeAsync(func(ctx context.Context) error {
			status, err := u.client.SetDesktopUpdatePreferences(ctx, api.DesktopUpdatePreferences{AutoDownloadUpdate: &on})
			mygo.RunOnMain(func() {
				u.savingPref = false
				if err == nil {
					u.model.AutomaticDownloads = status.AutoDownloadUpdate
				} else {
					u.model.AutomaticDownloads = before
				}
				u.invalidate()
			})
			return err
		})
	case updatewindow.ActionRestart:
		if u.model.Stage == updatewindow.StageReady && u.ctx.Err() == nil {
			u.user = true
			u.model.Stage = updatewindow.StageInstalling
			u.invalidate()
			close(u.confirm)
		}
	}
}

func (u *desktopUpdateWindow) download() {
	if u.updateDone != nil || u.savingPref || u.candidate == nil {
		return
	}
	done := make(chan struct{})
	u.updateDone = done
	u.confirm = make(chan struct{})
	u.model.Stage = updatewindow.StageDownloading
	u.invalidate()
	up, manual := u.candidate, u.user
	go func() {
		defer close(done)
		u.restoreTray = false
		if manual {
			ctx, cancel := context.WithTimeout(u.ctx, 45*time.Second)
			fresh, err := u.checkCandidate(ctx, false)
			cancel()
			if err == nil {
				up = fresh
			}
		}
		var err error
		if up != nil {
			err = up.Install(u.ctx, nil)
		}
		unlock := u.releaseInstall
		u.releaseInstall = nil
		if unlock != nil && (runtime.GOOS != "darwin" || err != nil) {
			unlock()
			unlock = nil
		}
		if err != nil && u.restoreTray {
			u.resumeTray()
		}
		mygo.RunOnMain(func() {
			if unlock != nil {
				// On macOS the SDK stages the bundle until this process exits.
				mygo.App.OnQuit(unlock)
				unlock = nil
			}
			u.updateDone = nil
			u.confirm = nil
			if u.ctx.Err() != nil {
				return
			}
			switch {
			case !u.user:
				mygo.App.Quit()
				return
			case err != nil:
				u.model.Stage = updatewindow.StageFailed
			case up == nil:
				u.model.Stage = updatewindow.StageCurrent
			default:
				// Start the launcher from the new executable, outside the Update role.
				mygo.App.Relaunch("--mode", u.settings.Current().Desktop.Mode)
				return
			}
			u.invalidate()
		})
		if unlock != nil {
			unlock()
		}
	}()
}

// The source has verified the archive. Keep the installed files and running
// roles in place while the user decides whether to proceed.
func (u *desktopUpdateWindow) confirmInstall(ctx context.Context) error {
	var confirm <-chan struct{}
	mygo.RunOnMain(func() {
		confirm = u.confirm
		if ctx.Err() == nil {
			u.model.Stage = updatewindow.StageReady
			u.show(u.user)
			u.invalidate()
		}
	})
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-confirm:
		if err := ctx.Err(); err != nil {
			return err
		}
		return u.prepareInstall(ctx)
	}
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
		r := trayRuntime{dir: u.dir}
		return r.closeViews(ctx, desktopprocess.QuickPanel, desktopprocess.GUI)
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
	_, err := launchDesktopRole(ctx, u.dir, u.socket, desktopprocess.Helper, "--background")
	if err == nil {
		err = desktopprocess.Call(ctx, u.dir, desktopprocess.Helper, "background", nil, nil)
	}
	if err != nil {
		logHostFailure()
	}
}

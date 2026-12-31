package helper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	cueapp "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/cue"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/stack"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/update"
	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	"github.com/uniclipboard/unic/app/desktop/internal/lifecycle"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/app/desktop/internal/setupflow"
	"github.com/uniclipboard/unic/internal/benchstartup"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	paths "github.com/uniclipboard/unic/internal/localpaths"
	"github.com/uniclipboard/unic/internal/observability"
	"github.com/uniclipboard/unic/internal/preferences"
	"github.com/uniclipboard/unic/internal/servicelaunch"
)

// Cue and Stack have no configuration watcher. Ask only running roles to
// reread their profile when Helper observes an audit change.
func notifyAuditChange(ctx context.Context, dir string) {
	for _, role := range []desktopprocess.Role{desktopprocess.Cue, desktopprocess.Stack} {
		req, cancel := context.WithTimeout(ctx, time.Second)
		_ = desktopprocess.Call(req, dir, role, "audit-refresh", nil, nil)
		cancel()
	}
}

var runTrayClipboardFixture func(context.Context, *api.Client)

// trayRuntime owns the service-lifetime pipe and the adapter on hosts where the service does not provide one.
// runtimeMu serializes service transitions, including migration and shutdown.
type trayRuntime struct {
	feedback                copyFeedback
	nativeReady             chan struct{}
	wanted                  bool
	paused                  bool
	retiring                bool
	closeAllViews           bool
	ctx                     context.Context
	cancel                  context.CancelFunc
	dir, socket, executable string
	settings                *config.Manager
	serviceClient           *api.Client
	cue                     *cueapp.Coordinator
	cueStarted              bool // runtimeMu
	stack                   *stack.Coordinator
	runtimeMu               sync.Mutex
	service                 *lifecycle.Process
	watchEvents             func(context.Context)
	adapters                *lifecycle.Adapters
	mu                      sync.Mutex
	state                   host.RoleStatus
	capture                 func() host.PanelActivation
	shortcut                func(bool) host.ShortcutStatus
	login                   func(bool) (bool, string)
	checkUpdates            func(context.Context) (desktopmodel.UpdateStatus, error)
	updatePrefs             func(desktopmodel.UpdatePrefsRequest) desktopmodel.UpdateStatus
	updateProbe             *desktopUpdateProbe
	updateOwnerChanged      func()
	testNotification        func(context.Context) error
	quit                    func()
	opening                 sync.Mutex
	openingKeys             quickpanel.OpeningKeys
	panelLaunch             sync.Mutex
	panelCopies             chan struct{}
	startupMu               sync.Mutex
	startup                 *desktopStartup
	bgStartMu               sync.Mutex
	bgStart                 *runtimeStartAttempt
	launcherHandled         atomic.Bool
}

type runtimeStartAttempt struct {
	done chan struct{}
	err  error
}

func newTrayRuntime(ctx context.Context, cancel context.CancelFunc, settings *config.Manager) (*trayRuntime, error) {
	dir, err := paths.Dir()
	if err != nil {
		return nil, err
	}
	socket, err := paths.Socket()
	if err != nil {
		return nil, err
	}
	executable, err := lifecycle.Sibling()
	if err != nil {
		return nil, err
	}
	flow, err := setupflow.Open(dir)
	if err != nil {
		return nil, err
	}
	r := &trayRuntime{paused: flow.Required(), ctx: ctx, cancel: cancel, dir: dir, socket: socket, serviceClient: api.NewClient(socket), executable: executable, settings: settings, nativeReady: make(chan struct{}), panelCopies: make(chan struct{}, 1)}
	return r, nil
}

// Keep one HTTP transport across status polling, supervision and IPC.
func (r *trayRuntime) client() *api.Client {
	if r.serviceClient != nil {
		return r.serviceClient
	}
	return api.NewClient(r.socket)
}

func (r *trayRuntime) status() host.RoleStatus {
	r.mu.Lock()
	state := r.state
	state.Paused = r.paused
	r.mu.Unlock()
	if flow, err := setupflow.Open(r.dir); err == nil {
		state.SetupRequired = flow.Required()
	}
	ctx, cancel := context.WithTimeout(r.ctx, time.Second)
	defer cancel()
	if v, err := r.client().Service(ctx); err == nil && v.Directory == r.dir {
		state.ServicePID = v.PID
		if state.Updates.Supported {
			state.Updates = update.RefreshStatus(ctx, r.client(), state.Updates)
		}
	}
	return state
}
func (r *trayRuntime) isReadyFast() bool {
	r.runtimeMu.Lock()
	defer r.runtimeMu.Unlock()
	if r.isRetiring() {
		return false
	}
	r.mu.Lock()
	ready := r.state.Ready && !r.paused
	r.mu.Unlock()
	return ready && r.adapters != nil
}

func (r *trayRuntime) isRetiring() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.retiring || r.ctx.Err() != nil
}

func (r *trayRuntime) supervise() {
	supervisor := lifecycle.Supervisor{
		Client: r.client(),
		Current: func() (*lifecycle.Process, *lifecycle.Adapters, bool) {
			r.runtimeMu.Lock()
			defer r.runtimeMu.Unlock()
			return r.service, r.adapters, r.wanted
		},
		Pause: func() { _ = r.pause(false) },
		Start: func(ctx context.Context) error { return r.start(ctx, host.StartNormally) },
	}
	supervisor.Run(r.ctx)
}

func (r *trayRuntime) start(ctx context.Context, mode host.StartMode) error {
	return r.startMeasured(ctx, mode, nil)
}

func (r *trayRuntime) beginAsyncStartup(mode host.StartMode, startup *desktopStartup) {
	if r.isReadyFast() {
		return
	}
	r.bgStartMu.Lock()
	if r.bgStart != nil {
		r.bgStartMu.Unlock()
		return
	}
	attempt := &runtimeStartAttempt{done: make(chan struct{})}
	r.bgStart = attempt
	r.bgStartMu.Unlock()
	go func() {
		err := r.startMeasured(r.ctx, mode, startup)
		attempt.err = err
		if err == nil {
			r.bgStartMu.Lock()
			if r.bgStart == attempt {
				r.bgStart = nil
			}
			r.bgStartMu.Unlock()
		}
		close(attempt.done)
	}()
}

func (r *trayRuntime) awaitAsyncStartup(ctx context.Context) (bool, error) {
	r.bgStartMu.Lock()
	attempt := r.bgStart
	r.bgStartMu.Unlock()
	if attempt == nil {
		return false, nil
	}
	select {
	case <-attempt.done:
		r.bgStartMu.Lock()
		if r.bgStart == attempt {
			r.bgStart = nil
		}
		r.bgStartMu.Unlock()
		return true, attempt.err
	case <-ctx.Done():
		return true, ctx.Err()
	}
}

func (r *trayRuntime) clearAsyncStartup() {
	r.bgStartMu.Lock()
	r.bgStart = nil
	r.bgStartMu.Unlock()
}

func (r *trayRuntime) startMeasured(ctx context.Context, mode host.StartMode, startup *desktopStartup) (resultErr error) {
	ctx, closeLog := observability.WithStartupLog(ctx, r.dir, observability.StartupTray)
	defer closeLog()
	endStart := observability.StartupPhase(ctx, "runtime_start")
	defer func() { endStart(resultErr) }()
	entering := mode != host.StartNormally
	endNative := observability.StartupPhase(ctx, "native_ready")
	select {
	case <-r.nativeReady:
		endNative(nil)
	case <-ctx.Done():
		endNative(ctx.Err())
		return ctx.Err()
	}
	if startup != nil {
		startup.attempt.Phase("service")
	}
	endTransition := observability.StartupPhase(ctx, "runtime_transition")
	r.runtimeMu.Lock()
	defer r.runtimeMu.Unlock()
	if err := ctx.Err(); err != nil {
		endTransition(err)
		return err
	}
	endTransition(nil)
	if r.isRetiring() {
		return desktopprocess.ErrUnavailable
	}
	flow, err := setupflow.Open(r.dir)
	if err != nil {
		return err
	}
	if flow.Required() && !entering {
		return errors.New("desktop setup is required")
	}
	r.mu.Lock()
	paused := r.paused
	r.mu.Unlock()
	if paused && !entering {
		return errors.New("desktop integration is paused")
	}
	r.wanted = true
	if r.adapters != nil {
		startup.serviceReady(true)
		return nil
	}
	if entering && flow.Required() {
		if err := flow.Complete(ctx, mode == host.SkipMigration); err != nil {
			return err
		}
	}
	benchstartup.Mark(benchstartup.ServiceStart)
	service, err := lifecycle.AcquireService(ctx, r.dir, r.socket, r.executable, setupflow.CheckAdmission, startup.serviceReady)
	if errors.Is(err, servicelaunch.ErrBackgroundApproval) {
		// The user must enable the job before an explicit retry.
		r.wanted = false
	}
	if err != nil {
		return err
	}
	benchstartup.Mark(benchstartup.ServiceReady)
	r.setClipboardUnavailable(false)
	adapters, err := lifecycle.Attach(ctx, r.ctx, r.client(), lifecycle.Integrations{
		DaemonClipboard:      host.UseDaemonClipboard,
		DaemonNotifications:  host.UseDaemonNotifications,
		WatchEvents:          r.watchEvents,
		RunClipboard:         runTrayClipboardFixture,
		ClipboardUnsupported: func() { r.setClipboardUnavailable(true) },
	})
	if err != nil {
		if service != nil {
			_ = service.Stop()
		}
		return err
	}
	r.service, r.adapters = service, adapters
	r.mu.Lock()
	r.state.Ready = true
	r.state.SetupRequired = false
	r.paused = false
	r.mu.Unlock()
	if r.cue != nil {
		if !r.cueStarted {
			r.cueStarted = true
			go r.runCues(r.ctx)
		} else {
			r.cue.Wake()
		}
	}
	if r.checkUpdates != nil {
		go r.registerRuntimeUpdates(adapters.Context)
	}
	if r.shortcut != nil {
		go r.shortcut(false)
	}
	return nil
}

func (r *trayRuntime) setClipboardUnavailable(unavailable bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.state.ClipboardUnavailable = unavailable
}

// Observe clipboard copies on the existing event stream without blocking it.
func (r *trayRuntime) observePanelCopy(ev api.Event) {
	if ev.Kind == api.EventClipboardCopy {
		select {
		case r.panelCopies <- struct{}{}:
		default:
		}
	}
}

func (r *trayRuntime) watchPanelCopies() {
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-r.panelCopies:
			r.prewarmPanel()
		}
	}
}

func (r *trayRuntime) canPrewarmPanel() bool {
	r.mu.Lock()
	ready := r.state.Ready && !r.paused && !r.retiring
	r.mu.Unlock()
	return ready && r.settings.Current().Desktop.Mode == "normal"
}

func (r *trayRuntime) prewarmPanel() {
	ctx, cancel := context.WithTimeout(r.ctx, 5*time.Second)
	defer cancel()
	send := func() error {
		return desktopprocess.Call(ctx, r.dir, desktopprocess.QuickPanel, "prewarm", nil, nil)
	}
	err := host.WithPanelRetirementRetry(ctx, func() error {
		if !r.canPrewarmPanel() {
			return nil
		}
		// A warm panel can renew its idle deadline in one authenticated call.
		if err := send(); !errors.Is(err, desktopprocess.ErrUnavailable) && !errors.Is(err, desktopprocess.ErrStaleBuild) {
			return err
		}
		// Recheck admission inside the shutdown barrier. Never keep the
		// launch lock while waiting for the panel's main thread.
		r.panelLaunch.Lock()
		if !r.canPrewarmPanel() {
			r.panelLaunch.Unlock()
			return nil
		}
		_, err := host.Launch(ctx, r.dir, r.socket, desktopprocess.QuickPanel)
		r.panelLaunch.Unlock()
		if err != nil {
			return err
		}
		return send()
	})
	if err != nil && r.ctx.Err() == nil {
		host.LogFailure()
	}
}

// Close admission after an in-progress startup has finished updating readiness.
func (r *trayRuntime) pauseAdmission() bool {
	r.runtimeMu.Lock()
	defer r.runtimeMu.Unlock()
	r.clearAsyncStartup()
	r.mu.Lock()
	defer r.mu.Unlock()
	wasPaused := r.paused
	r.paused = true
	if r.cue != nil {
		r.cue.Wake()
	}
	return wasPaused
}

func (r *trayRuntime) pause(migration bool) error {
	return r.stopRuntime(migration, (*lifecycle.Process).Stop)
}

func (r *trayRuntime) stopRuntime(migration bool, stopService func(*lifecycle.Process) error) error {
	r.runtimeMu.Lock()
	defer r.runtimeMu.Unlock()
	if migration && r.service == nil {
		ctx, cancel := context.WithTimeout(r.ctx, time.Second)
		defer cancel()
		if _, err := r.client().Service(ctx); err == nil {
			return errors.New("independent service blocks offline migration")
		}
	}
	r.wanted = false
	if r.adapters != nil {
		r.adapters.Stop()
		r.adapters = nil
	}
	var err error
	if r.service != nil {
		err = stopService(r.service)
		r.service = nil
	}
	r.mu.Lock()
	r.state.Ready = false
	r.mu.Unlock()
	if r.cue != nil {
		r.cue.Wake()
	}
	return err
}
func (r *trayRuntime) openGUI(ctx context.Context) error { return r.openGUIAction(ctx, "") }
func (r *trayRuntime) openGUIAction(ctx context.Context, action string) error {
	started := time.Now()
	var startup *desktopStartup
	if action == "" || action == "main" {
		startup = r.beginDesktopStartup(time.Since(started))
	}
	err := r.openGUIForStartup(ctx, action, startup)
	if err != nil && startup != nil {
		r.endDesktopStartup(startup, func() { startup.attempt.Finish(err) })
	}
	return err
}
func (r *trayRuntime) openGUIForStartup(ctx context.Context, action string, startup *desktopStartup) error {
	r.opening.Lock()
	defer r.opening.Unlock()
	return r.openGUILockedForStartup(ctx, action, startup)
}
func (r *trayRuntime) openGUILocked(ctx context.Context, action string) error {
	return r.openGUILockedForStartup(ctx, action, nil)
}
func (r *trayRuntime) openGUILockedForStartup(ctx context.Context, action string, startup *desktopStartup) error {
	if r.isRetiring() {
		return desktopprocess.ErrUnavailable
	}
	var extraEnv []string
	if startup != nil {
		startup.attempt.Phase("window")
		extraEnv = []string{host.StartupEnv + "=" + startup.token}
	}
	info, exited, err := host.LaunchWithExit(ctx, r.dir, r.socket, desktopprocess.GUI, extraEnv)
	if err != nil {
		return err
	}
	quickpanel.AllowForeground(info.PID)
	if startup == nil {
		return desktopprocess.Call(ctx, r.dir, desktopprocess.GUI, "activate", action, nil)
	}
	var reply host.StartupActivationReply
	if err := desktopprocess.Call(ctx, r.dir, desktopprocess.GUI, "activate", host.StartupActivation{Action: action, Token: startup.token}, &reply); err != nil {
		return err
	}
	if !reply.Claimed {
		if reply.Ready {
			startup.serviceReady(true)
			startup.attempt.Kind("resume")
			r.endDesktopStartup(startup, func() { startup.attempt.Finish(nil) })
		} else {
			r.endDesktopStartup(startup, startup.attempt.Discard)
		}
		return nil
	}
	go r.watchDesktopStartup(startup, exited)
	return nil
}
func (r *trayRuntime) openPanel(ctx context.Context) error {
	return r.openPanelActionTrigger(ctx, host.PanelOpen, "tray_menu")
}

func (r *trayRuntime) togglePanel(ctx context.Context) error {
	return r.openPanelActionTrigger(ctx, host.PanelToggle, "hotkey")
}

func (r *trayRuntime) openPanelFiltered(ctx context.Context, favorites bool) error {
	if favorites {
		return r.openPanelActionTrigger(ctx, host.PanelFavorites, "hotkey")
	}
	return r.openPanelActionTrigger(ctx, host.PanelOpen, "tray_menu")
}

func (r *trayRuntime) openPanelActionTrigger(ctx context.Context, action host.PanelAction, trigger string) error {
	return r.openPanelWithOpening(ctx, action, trigger, "")
}

func (r *trayRuntime) openPanelWithOpening(ctx context.Context, action host.PanelAction, trigger, token string) (resultErr error) {
	startedAt := time.Now()
	if runtime.GOOS == "windows" {
		finish := observability.StartupPhase(r.ctx, "panel_request")
		defer func() { finish(resultErr) }()
	}
	select {
	case <-r.nativeReady:
	case <-ctx.Done():
		return ctx.Err()
	}
	// Serialize capture and activation. Never capture a target behind an already
	// visible panel. Its existing session must handle repeated activations.
	r.opening.Lock()
	defer r.opening.Unlock()
	r.mu.Lock()
	paused, retiring := r.paused, r.retiring
	r.mu.Unlock()
	if retiring || r.ctx.Err() != nil {
		return desktopprocess.ErrUnavailable
	}
	if paused {
		return errors.New("desktop integration is paused for migration")
	}
	if flow, err := setupflow.Open(r.dir); err != nil {
		return err
	} else if flow.Required() {
		return r.openGUILocked(ctx, "")
	}
	if action == host.PanelDrop && (!r.settings.Current().Desktop.Drop.Enabled || !preferences.DropSupported(runtime.GOOS, waylandDisplay())) {
		return errors.New("drop unavailable")
	}
	capture := r.capture
	if token != "" {
		capture = func() host.PanelActivation {
			a := r.capture()
			a.Opening = token
			return a
		}
	}
	return host.ActivateQuickPanel(ctx, r.dir, action, trigger, startedAt, capture, func(launchCtx context.Context) (desktopprocess.Info, error) {
		r.panelLaunch.Lock()
		defer r.panelLaunch.Unlock()
		return host.Launch(launchCtx, r.dir, r.socket, desktopprocess.QuickPanel)
	})
}

func (r *trayRuntime) handler(ctx context.Context, command string, raw json.RawMessage) (_ any, resultErr error) {
	switch command {
	case "status":
		return r.status(), nil
	case "startup", "background":
		defer r.launcherHandled.Store(true)
		var startup *desktopStartup
		if command == "startup" {
			var request host.StartupRequest
			if json.Unmarshal(raw, &request) == nil {
				startup = r.beginDesktopStartup(request.Elapsed)
			}
			if startup != nil {
				defer func() {
					if resultErr != nil {
						r.endDesktopStartup(startup, func() { startup.attempt.Finish(resultErr) })
					}
				}()
			}
		}
		flow, err := setupflow.Open(r.dir)
		if err != nil {
			return nil, err
		}
		if flow.Required() {
			if startup != nil {
				startup.attempt.Kind(host.StartupKind(flow))
			}
			return nil, r.openGUIForStartup(ctx, "", startup)
		}
		if command == "background" {
			return nil, r.startMeasured(ctx, host.StartNormally, startup)
		}
		// Start unicd in parallel while opening the GUI window immediately so
		// users see the loading state instead of waiting on service startup.
		r.beginAsyncStartup(host.StartNormally, startup)
		benchstartup.Mark(benchstartup.GUIRequested)
		return nil, r.openGUIForStartup(ctx, "", startup)
	case "startup-update":
		r.desktopStartupUpdate(raw)
		return nil, nil
	case "gui-closed":
		r.opening.Lock()
		defer r.opening.Unlock()
		// Reload imports an immediate save. A malformed or missing file keeps
		// the manager's last valid configuration, including its close policy.
		_ = r.settings.Reload()
		if r.settings.Current().Desktop.Mode != "lightweight" {
			return nil, nil
		}
		if _, err := desktopprocess.Probe(ctx, r.dir, desktopprocess.GUI); err == nil {
			// A later user activation already created another GUI.
			return nil, nil
		} else if !errors.Is(err, desktopprocess.ErrUnavailable) {
			return nil, err
		}
		r.runtimeMu.Lock()
		if host.UseDaemonNotifications {
			// Lightweight GUI close retires the tray and leaves unicd running
			// alone; hand macOS pairing notification delivery back to unicd.
			_, _ = r.client().EnableDesktopNotifications(ctx)
		}
		if r.service != nil {
			if err := r.service.Detach(ctx); err != nil {
				r.runtimeMu.Unlock()
				return nil, err
			}
			r.service = nil
		}
		r.runtimeMu.Unlock()
		r.mu.Lock()
		r.retiring = true
		r.closeAllViews = true
		r.mu.Unlock()
		return desktopprocess.ReplyAfter(nil, func() {
			r.cancel()
			if r.quit != nil {
				r.quit()
			}
		}), nil
	case "open-gui":
		var action string
		_ = json.Unmarshal(raw, &action)
		return nil, r.openGUIAction(ctx, action)
	case "open-quick-panel":
		return nil, r.openPanelActionTrigger(ctx, host.PanelOpen, "main_window")
	case "open-drop":
		return nil, r.openPanelActionTrigger(ctx, host.PanelDrop, "main_window")
	case "start-runtime":
		endRequest := observability.StartupPhase(ctx, "start_runtime_request")
		defer func() { endRequest(resultErr) }()
		var req host.RuntimeStartup
		if len(raw) != 0 {
			if err := json.Unmarshal(raw, &req); err != nil {
				if err := json.Unmarshal(raw, &req.Mode); err != nil {
					return nil, err
				}
			}
		}
		mode := req.Mode
		startup := r.currentDesktopStartup(req.Token)
		if startup != nil && mode != host.StartNormally && req.Kind == "migration" {
			startup.attempt.Kind("migration")
		}
		if mode == host.StartNormally && !r.isRetiring() {
			if joined, err := r.awaitAsyncStartup(ctx); joined {
				if err == nil && r.isReadyFast() {
					startup.reusedService()
				}
				return nil, err
			}
		}
		if r.isReadyFast() {
			startup.reusedService()
			return nil, nil
		}
		r.opening.Lock()
		defer r.opening.Unlock()
		if mode != host.StartNormally && mode != host.FinishSetup && mode != host.SkipMigration {
			return nil, errors.New("invalid Desktop startup mode")
		}
		// CLI may have completed setup while this tray was waiting for it.
		// Opening serializes this request with pause and update preparation.
		if mode == host.StartNormally && !r.isRetiring() && setupflow.CheckAdmission(r.dir) == nil {
			r.mu.Lock()
			r.paused = false
			r.mu.Unlock()
		}
		return nil, r.startMeasured(ctx, mode, startup)
	case "pause-runtime":
		// Block every panel entry before stopping integration and saving pending intent.
		r.opening.Lock()
		defer r.opening.Unlock()
		r.pauseAdmission()
		if r.shortcut != nil {
			r.shortcut(false)
		}
		err := r.closeViews(ctx, desktopprocess.QuickPanel, desktopprocess.Cue, desktopprocess.Stack)
		if err == nil {
			err = r.pause(true)
		}
		if err == nil {
			flow, e := setupflow.Open(r.dir)
			if e == nil {
				e = flow.BeginMigration(ctx)
			}
			err = e
		}
		if err != nil {
			r.mu.Lock()
			r.paused = false
			r.mu.Unlock()
			if r.cue != nil {
				r.cue.Wake()
			}
			if r.shortcut != nil {
				r.shortcut(false)
			}
			_ = r.start(ctx, host.StartNormally)
		}
		return nil, err
	case "retry-shortcut":
		select {
		case <-r.nativeReady:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if r.shortcut != nil {
			return r.shortcut(true), nil
		}
		return host.ShortcutStatus{}, nil
	case "retry-login":
		select {
		case <-r.nativeReady:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if r.login != nil {
			enabled, message := r.login(true)
			r.mu.Lock()
			r.state.LoginEnabled = enabled
			r.state.LoginError = message
			r.mu.Unlock()
		}
		return nil, nil
	case "check-updates", "resolve-update-owner":
		select {
		case <-r.nativeReady:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if r.checkUpdates != nil {
			checkCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			if command == "resolve-update-owner" {
				return r.resolveUpdateOwner(checkCtx)
			}
			return r.checkUpdates(checkCtx)
		}
		return r.currentUpdater(), nil
	case "update-owner":
		return r.currentUpdater().Owner, nil
	case "set-update-prefs":
		select {
		case <-r.nativeReady:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		var in desktopmodel.UpdatePrefsRequest
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
		if r.updatePrefs != nil {
			st := r.updatePrefs(in)
			r.mu.Lock()
			if st.Owner == r.state.Updates.Owner {
				r.state.Updates = st
			}
			r.mu.Unlock()
			return st, nil
		}
		r.mu.Lock()
		st := r.state.Updates
		r.mu.Unlock()
		return st, nil
	case "prepare-update":
		select {
		case <-r.nativeReady:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if !r.currentUpdater().Supported {
			return nil, errors.ErrUnsupported
		}
		prepareCtx, done := context.WithTimeout(ctx, 8*time.Second)
		defer done()
		if err := r.prepareUpdate(prepareCtx); err != nil {
			return nil, err
		}
		return desktopprocess.ReplyWithCompletion(nil, func(written bool) {
			if !written {
				r.recoverUpdatePreparation()
				return
			}
			r.cancel()
			if r.quit != nil {
				r.quit()
			}
		}), nil
	case "test-notification":
		select {
		case <-r.nativeReady:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if r.testNotification == nil {
			return nil, errors.ErrUnsupported
		}
		return nil, r.testNotification(ctx)
	case "restart", "restart-gui":
		var action string
		_ = json.Unmarshal(raw, &action)
		return nil, r.restart(command == "restart", action)
	case "quit":
		r.opening.Lock()
		r.mu.Lock()
		r.retiring = true
		r.closeAllViews = true
		r.mu.Unlock()
		r.opening.Unlock()
		return desktopprocess.ReplyAfter(nil, func() {
			closeCtx, done := context.WithTimeout(r.ctx, 3*time.Second)
			_ = r.closeViews(closeCtx, desktopprocess.Update)
			done()
			r.cancel()
			if r.quit != nil {
				r.quit()
			}
		}), nil

	default:
		return nil, fmt.Errorf("unknown tray command")
	}
}
func (r *trayRuntime) markCloseAllViews() {
	r.mu.Lock()
	r.closeAllViews = true
	r.mu.Unlock()
}
func (r *trayRuntime) close() {
	r.mu.Lock()
	closeAll := r.closeAllViews
	r.mu.Unlock()
	r.runtimeMu.Lock()
	ownsService := r.service != nil
	r.runtimeMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if closeAll || ownsService {
		// A GUI that initiated Quit may disconnect before replying. On final
		// shutdown each role must get its own request within the same deadline.
		var views sync.WaitGroup
		for _, role := range []desktopprocess.Role{desktopprocess.GUI, desktopprocess.QuickPanel, desktopprocess.Cue, desktopprocess.Stack} {
			views.Go(func() { _ = r.closeViews(ctx, role) })
		}
		views.Wait()
	}
	release, done := context.WithTimeout(context.Background(), 30*time.Second)
	defer done()
	if err := r.stopRuntime(false, func(service *lifecycle.Process) error {
		return service.StopOnExit(release)
	}); err != nil {
		host.LogFailure()
	}
}

func (r *trayRuntime) restart(restartService bool, action string) error {
	if !r.opening.TryLock() {
		return errors.New("another desktop operation is in progress")
	}
	defer r.opening.Unlock()
	r.mu.Lock()
	retiring, paused := r.retiring, r.paused
	r.mu.Unlock()
	if retiring || r.ctx.Err() != nil {
		return desktopprocess.ErrUnavailable
	}
	if paused {
		return errors.New("desktop integration is paused for migration")
	}
	// Finish the close phase within the GUI client's request deadline. Close the
	// panel first so a panel failure leaves the requesting GUI available.
	closeCtx, cancelClose := context.WithTimeout(r.ctx, 8*time.Second)
	defer cancelClose()
	if restartService {
		if err := r.closeViews(closeCtx, desktopprocess.QuickPanel, desktopprocess.Cue, desktopprocess.Stack); err != nil {
			return err
		}
	}
	if err := r.closeViews(closeCtx, desktopprocess.GUI); err != nil {
		return err
	}
	if err := closeCtx.Err(); err != nil {
		return err
	}
	if r.isRetiring() {
		return desktopprocess.ErrUnavailable
	}
	// The closing GUI cancels its IPC call. Use the tray lifetime to complete
	// the restart even after the requesting process has exited.
	ctx, cancel := context.WithTimeout(r.ctx, 45*time.Second)
	defer cancel()
	var startErr error
	if restartService {
		if r.settings != nil {
			_ = r.settings.Reload()
		}
		if err := r.pause(false); err != nil {
			host.LogFailure()
		}
		if r.isRetiring() {
			return desktopprocess.ErrUnavailable
		}
		startErr = r.start(ctx, host.StartNormally)
	}
	openErr := r.openGUILocked(ctx, action)
	if startErr != nil || openErr != nil {
		host.LogFailure()
	}
	if startErr != nil {
		return startErr
	}
	return openErr
}

func (r *trayRuntime) closeViews(ctx context.Context, roles ...desktopprocess.Role) error {
	if slices.Contains(roles, desktopprocess.QuickPanel) {
		r.panelLaunch.Lock()
		defer r.panelLaunch.Unlock()
	}

	return host.CloseViews(ctx, r.dir, roles...)
}

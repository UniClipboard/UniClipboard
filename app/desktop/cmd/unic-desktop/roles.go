package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	"github.com/uniclipboard/unic/app/desktop/internal/lifecycle"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/app/desktop/internal/resourcereport"
	"github.com/uniclipboard/unic/app/desktop/internal/setupflow"
	"github.com/uniclipboard/unic/internal/benchstartup"
	"github.com/uniclipboard/unic/internal/clipboardintegration"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	paths "github.com/uniclipboard/unic/internal/localpaths"
	"github.com/uniclipboard/unic/internal/observability"
)

// Each role enters this function in a separate operating-system process.
var runRole = runNativeRole
var resourceReportInterval time.Duration

func startRoleResourceReporter(ctx context.Context, role, socket string, settings *config.Manager, initial string) *resourcereport.Reporter {
	return resourcereport.New(ctx, resourcereport.Options{
		Role:     role,
		Socket:   socket,
		Settings: settings,
		Interval: resourceReportInterval,
		Initial:  initial,
	})
}

// Cue and Stack have no configuration watcher. Ask only running roles to
// reread their profile when Helper observes an audit change.
func notifyAuditChange(ctx context.Context, dir string) {
	for _, role := range []desktopprocess.Role{desktopprocess.Cue, desktopprocess.Stack} {
		req, cancel := context.WithTimeout(ctx, time.Second)
		_ = desktopprocess.Call(req, dir, role, "audit-refresh", nil, nil)
		cancel()
	}
}

// The isolated desktop automation fixture can substitute a directory adapter.
var useDaemonClipboard = true
var runTrayClipboardFixture func(context.Context, *api.Client)
var useDaemonNotifications = runtime.GOOS == "darwin"

type panelAction string

const (
	panelActionOpen      panelAction = "open"
	panelActionToggle    panelAction = "toggle"
	panelActionFavorites panelAction = "favorites"
)

// panelActivation is ephemeral. Never write it to a file or a log.
type panelActivation struct {
	Target          quickpanel.Target `json:"target"`
	Error           string            `json:"error,omitempty"`
	Favorites       bool              `json:"favorites,omitempty"`
	Action          panelAction       `json:"action,omitempty"`
	Trigger         string            `json:"trigger,omitempty"`
	Warmth          string            `json:"warmth,omitempty"`
	PreIPCNs        int64             `json:"pre_ipc_ns,omitempty"`
	TargetCaptureNs int64             `json:"target_capture_ns,omitempty"`
	ProcessLaunchNs int64             `json:"process_launch_ns,omitempty"`
}

var capturePublicTarget = func() panelActivation {
	p := quickpanel.NewNative()
	if closer, ok := p.(interface{ Close() }); ok {
		defer closer.Close()
	}
	target, err := p.Capture()
	a := panelActivation{Target: target}
	if err != nil {
		a.Error = quickpanel.FailureCode(err)
	}
	return a
}

type roleStatus struct {
	PanelPID             int            `json:"panel_pid,omitempty"`
	Ready                bool           `json:"ready"`
	SetupRequired        bool           `json:"setup_required"`
	Paused               bool           `json:"paused,omitempty"`
	Visible              bool           `json:"visible"`
	Focused              bool           `json:"focused,omitempty"`
	ServicePID           int            `json:"service_pid"`
	Shortcut             shortcutStatus `json:"shortcut"`
	LoginEnabled         bool           `json:"login_enabled"`
	LoginError           string         `json:"login_error"`
	Updates              updateStatus   `json:"updates"`
	ClipboardUnavailable bool           `json:"clipboard_unavailable,omitempty"`
}
type updateStatus struct {
	Supported          bool   `json:"supported"`
	Owner              string `json:"owner"`
	AutoCheckUpdate    bool   `json:"auto_check_update"`
	AutoDownloadUpdate bool   `json:"auto_download_update"`
	AvailableVersion   string `json:"available_version,omitempty"`
}
type updatePrefsRequest struct {
	AutoCheckUpdate    *bool `json:"auto_check_update,omitempty"`
	AutoDownloadUpdate *bool `json:"auto_download_update,omitempty"`
}
type shortcutConflict struct {
	ActionID string `json:"action_id"`
	Binding  string `json:"binding"`
}

type shortcutStatus struct {
	Requested string             `json:"requested"`
	Effective string             `json:"effective"`
	Error     string             `json:"error"`
	Conflicts []shortcutConflict `json:"conflicts,omitempty"`
}

// trayRuntime owns the service-lifetime pipe and the adapter on hosts where the service does not provide one.
// runtimeMu serializes service transitions, including migration and shutdown.
type trayRuntime struct {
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
	runtimeMu               sync.Mutex
	service                 *lifecycle.Process
	watchEvents             func(context.Context)
	adapterCancel           context.CancelFunc
	adapterDone             chan struct{}
	mu                      sync.Mutex
	state                   roleStatus
	capture                 func() panelActivation
	shortcut                func(bool) shortcutStatus
	login                   func(bool) (bool, string)
	checkUpdates            func(context.Context) (updateStatus, error)
	updatePrefs             func(updatePrefsRequest) updateStatus
	updateProbe             *desktopUpdateProbe
	updateOwnerChanged      func()
	testNotification        func(context.Context) error
	quit                    func()
	opening                 sync.Mutex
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

func (r *trayRuntime) status() roleStatus {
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
			state.Updates = desktopUpdateStatus(ctx, r.socket, state.Updates)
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
	return ready && r.adapterCancel != nil
}

func (r *trayRuntime) isRetiring() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.retiring || r.ctx.Err() != nil
}

type runtimeStartMode string

const (
	startNormally runtimeStartMode = ""
	finishSetup   runtimeStartMode = "finish-setup"
	skipMigration runtimeStartMode = "skip-migration"
)

func (r *trayRuntime) start(ctx context.Context, mode runtimeStartMode) error {
	return r.startMeasured(ctx, mode, nil)
}

func (r *trayRuntime) beginAsyncStartup(mode runtimeStartMode, startup *desktopStartup) {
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

func (r *trayRuntime) startMeasured(ctx context.Context, mode runtimeStartMode, startup *desktopStartup) (resultErr error) {
	ctx, closeLog := observability.WithStartupLog(ctx, r.dir, observability.StartupTray)
	defer closeLog()
	endStart := observability.StartupPhase(ctx, "runtime_start")
	defer func() { endStart(resultErr) }()
	entering := mode != startNormally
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
	if r.adapterCancel != nil {
		startup.serviceReady(true)
		return nil
	}
	if entering && flow.Required() {
		if err = flow.Complete(ctx, mode == skipMigration); err != nil {
			return err
		}
	}
	benchstartup.Mark(benchstartup.ServiceStart)
	service, err := lifecycle.AcquireService(ctx, r.dir, r.socket, r.executable, setupflow.CheckAdmission, startup.serviceReady)
	if err != nil {
		return err
	}
	benchstartup.Mark(benchstartup.ServiceReady)
	// Attach the existing SSE stream to this service generation. Starting it
	// before acquisition can put the first copy inside the reconnect delay.
	adapterCtx, cancel := context.WithCancel(r.ctx)
	if r.watchEvents != nil {
		go r.watchEvents(adapterCtx)
	}
	var clipboardUnavailable bool
	if useDaemonClipboard {
		endClipboard := observability.StartupPhase(ctx, "clipboard_enable")
		err := r.client().EnableDesktopClipboard(ctx)
		endClipboard(err)
		clipboardUnavailable = api.ReasonOf(err) == api.ReasonClipboardUnsupported
		if err != nil && !clipboardUnavailable {
			cancel()
			if service != nil {
				_ = service.Stop()
			}
			return err
		}
	}
	r.service = service
	r.adapterCancel = cancel
	r.adapterDone = make(chan struct{})
	if useDaemonNotifications {
		// The running tray owns macOS notifications and click-to-navigate.
		_ = r.client().DisableDesktopNotifications(ctx)
	}
	if runTrayClipboardFixture == nil {
		close(r.adapterDone)
	} else {
		done := r.adapterDone
		go func() {
			defer close(done)
			runTrayClipboardFixture(adapterCtx, r.client())
		}()
	}
	r.mu.Lock()
	r.state.Ready = true
	r.state.ClipboardUnavailable = clipboardUnavailable
	r.state.SetupRequired = false
	r.paused = false
	r.mu.Unlock()
	if r.checkUpdates != nil {
		go r.registerRuntimeUpdates(adapterCtx)
	}
	if r.shortcut != nil {
		go r.shortcut(false)
	}
	return nil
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
	err := withPanelRetirementRetry(ctx, func() error {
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
		_, err := launchDesktopRole(ctx, r.dir, r.socket, desktopprocess.QuickPanel)
		r.panelLaunch.Unlock()
		if err != nil {
			return err
		}
		return send()
	})
	if err != nil && r.ctx.Err() == nil {
		logHostFailure()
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
	if r.adapterCancel != nil {
		r.adapterCancel()
		<-r.adapterDone
		r.adapterCancel = nil
	}
	var err error
	if r.service != nil {
		err = stopService(r.service)
		r.service = nil
	}
	r.mu.Lock()
	r.state.Ready = false
	r.mu.Unlock()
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
		extraEnv = []string{desktopStartupEnv + "=" + startup.token}
	}
	info, exited, err := launchDesktopRoleWithExit(ctx, r.dir, r.socket, desktopprocess.GUI, extraEnv)
	if err != nil {
		return err
	}
	quickpanel.AllowForeground(info.PID)
	if startup == nil {
		return desktopprocess.Call(ctx, r.dir, desktopprocess.GUI, "activate", action, nil)
	}
	var reply desktopStartupActivationReply
	if err := desktopprocess.Call(ctx, r.dir, desktopprocess.GUI, "activate", desktopStartupActivation{Action: action, Token: startup.token}, &reply); err != nil {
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
	return r.openPanelActionTrigger(ctx, panelActionOpen, "tray_menu")
}

func (r *trayRuntime) togglePanel(ctx context.Context) error {
	return r.openPanelActionTrigger(ctx, panelActionToggle, "hotkey")
}

func (r *trayRuntime) openPanelFiltered(ctx context.Context, favorites bool) error {
	if favorites {
		return r.openPanelActionTrigger(ctx, panelActionFavorites, "hotkey")
	}
	return r.openPanelActionTrigger(ctx, panelActionOpen, "tray_menu")
}

func (r *trayRuntime) openPanelActionTrigger(ctx context.Context, action panelAction, trigger string) (resultErr error) {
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
	return activateQuickPanelWithLauncher(ctx, r.dir, action, trigger, startedAt, r.capture, func(launchCtx context.Context) (desktopprocess.Info, error) {
		r.panelLaunch.Lock()
		defer r.panelLaunch.Unlock()
		return launchDesktopRole(launchCtx, r.dir, r.socket, desktopprocess.QuickPanel)
	})
}

func activateQuickPanel(ctx context.Context, dir, socket string, action panelAction, capture func() panelActivation) error {
	return activateQuickPanelWithTrigger(ctx, dir, socket, action, "cli", capture)
}

func activateQuickPanelWithTrigger(ctx context.Context, dir, socket string, action panelAction, trigger string, capture func() panelActivation) error {
	return activateQuickPanelWithLauncher(ctx, dir, action, trigger, time.Now(), capture, func(launchCtx context.Context) (desktopprocess.Info, error) {
		return launchDesktopRole(launchCtx, dir, socket, desktopprocess.QuickPanel)
	})
}

func withPanelRetirementRetry(ctx context.Context, attempt func() error) error {
	for {
		err := attempt()
		if !errors.Is(err, desktopprocess.ErrRetiring) && !errors.Is(err, desktopprocess.ErrUnavailable) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}

func activateQuickPanelWithLauncher(ctx context.Context, dir string, action panelAction, trigger string, startedAt time.Time, capture func() panelActivation, launch func(context.Context) (desktopprocess.Info, error)) error {
	return withPanelRetirementRetry(ctx, func() error {
		return activateQuickPanelOnce(ctx, dir, action, trigger, startedAt, capture, launch)
	})
}

func activateQuickPanelOnce(ctx context.Context, dir string, action panelAction, trigger string, startedAt time.Time, capture func() panelActivation, launch func(context.Context) (desktopprocess.Info, error)) error {
	var state roleStatus
	statusErr := desktopprocess.Call(ctx, dir, desktopprocess.QuickPanel, "status", nil, &state)
	if errors.Is(statusErr, desktopprocess.ErrRetiring) {
		return statusErr
	}
	if statusErr == nil && state.Visible {
		switch action {
		case panelActionFavorites:
			return desktopprocess.Call(ctx, dir, desktopprocess.QuickPanel, "favorites", nil, nil)
		case panelActionToggle:
			return desktopprocess.Call(ctx, dir, desktopprocess.QuickPanel, "close", nil, nil)
		default:
			if info, perr := desktopprocess.Probe(ctx, dir, desktopprocess.QuickPanel); perr == nil {
				quickpanel.AllowForeground(info.PID)
			}
			return desktopprocess.Call(ctx, dir, desktopprocess.QuickPanel, "focus", nil, nil)
		}
	}
	captureStart := time.Now()
	activation := capturePanelActivation(ctx, dir, capture)
	activation.Action = action
	activation.Favorites = action == panelActionFavorites
	activation.Trigger = trigger
	activation.TargetCaptureNs = time.Since(captureStart).Nanoseconds()
	launchStart := time.Now()
	info, err := launch(ctx)
	if err != nil {
		return err
	}
	if statusErr == nil && state.Ready && state.PanelPID == info.PID {
		activation.Warmth = "warm"
	} else {
		activation.Warmth = "cold"
		activation.ProcessLaunchNs = time.Since(launchStart).Nanoseconds()
	}
	quickpanel.AllowForeground(info.PID)
	activation.PreIPCNs = time.Since(startedAt).Nanoseconds()
	return desktopprocess.Call(ctx, dir, desktopprocess.QuickPanel, "activate", activation, nil)
}

func capturePanelActivation(ctx context.Context, dir string, capture func() panelActivation) panelActivation {
	unavailable := panelActivation{Error: "target"}
	if capture == nil {
		return unavailable
	}
	activation := capture()
	if pid := activation.Target.PID; pid != 0 {
		if pid == os.Getpid() {
			return unavailable
		}
		for _, role := range []desktopprocess.Role{desktopprocess.Helper, desktopprocess.GUI, desktopprocess.QuickPanel} {
			if info, err := desktopprocess.Probe(ctx, dir, role); err == nil && info.PID == pid {
				return unavailable
			}
		}
		return activation
	}
	if activation.Target.ID != 0 {
		// Wayland targets carry no external PID. Reject auto-paste if our GUI
		// holds focus or if a live GUI's focus state cannot be confirmed.
		var guiState roleStatus
		err := desktopprocess.Call(ctx, dir, desktopprocess.GUI, "status", nil, &guiState)
		if guiState.Focused || (err != nil && !errors.Is(err, desktopprocess.ErrUnavailable)) {
			return unavailable
		}
	}
	return activation
}

// openMainFromPanel activates the main GUI via an online tray, or starts the
// standard Desktop launcher flow (tray + GUI) when Quick Panel runs standalone.
func openMainFromPanel(ctx context.Context, dir, socket, action string) error {
	err := desktopprocess.Call(ctx, dir, desktopprocess.Helper, "open-gui", action, nil)
	if !errors.Is(err, desktopprocess.ErrUnavailable) {
		return err
	}
	for {
		if _, err = launchDesktopRole(ctx, dir, socket, desktopprocess.Helper); err != nil {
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
func (r *trayRuntime) handler(ctx context.Context, command string, raw json.RawMessage) (_ any, resultErr error) {
	switch command {
	case "status":
		return r.status(), nil
	case "startup", "background":
		defer r.launcherHandled.Store(true)
		var startup *desktopStartup
		if command == "startup" {
			var request desktopStartupRequest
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
				startup.attempt.Kind(desktopStartupKind(flow))
			}
			return nil, r.openGUIForStartup(ctx, "", startup)
		}
		if command == "background" {
			if err = r.startMeasured(ctx, startNormally, startup); err != nil {
				return nil, err
			}
			return nil, nil
		}
		// Start unicd in parallel while opening the GUI window immediately so
		// users see the loading state instead of waiting on service startup.
		r.beginAsyncStartup(startNormally, startup)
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
		if useDaemonNotifications {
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
		return nil, r.openPanelActionTrigger(ctx, panelActionOpen, "main_window")
	case "start-runtime":
		endRequest := observability.StartupPhase(ctx, "start_runtime_request")
		defer func() { endRequest(resultErr) }()
		var req desktopRuntimeStartup
		if len(raw) != 0 {
			if err := json.Unmarshal(raw, &req); err != nil {
				if err := json.Unmarshal(raw, &req.Mode); err != nil {
					return nil, err
				}
			}
		}
		mode := req.Mode
		startup := r.currentDesktopStartup(req.Token)
		if startup != nil && mode != startNormally && req.Kind == "migration" {
			startup.attempt.Kind("migration")
		}
		if mode == startNormally && !r.isRetiring() {
			if joined, err := r.awaitAsyncStartup(ctx); joined {
				if err == nil && r.isReadyFast() {
					if startup != nil && !startup.serviceSeen.Load() {
						startup.attempt.Phase("service")
						startup.serviceReady(true)
					}

				}
				return nil, err
			}
		}
		if r.isReadyFast() {
			if startup != nil && !startup.serviceSeen.Load() {
				startup.attempt.Phase("service")
				startup.serviceReady(true)
			}

			return nil, nil
		}
		r.opening.Lock()
		defer r.opening.Unlock()
		if mode != startNormally && mode != finishSetup && mode != skipMigration {
			return nil, errors.New("invalid Desktop startup mode")
		}
		// CLI may have completed setup while this tray was waiting for it.
		// Opening serializes this request with pause and update preparation.
		if mode == startNormally && !r.isRetiring() && setupflow.CheckAdmission(r.dir) == nil {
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
			if r.shortcut != nil {
				r.shortcut(false)
			}
			_ = r.start(ctx, startNormally)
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
		return shortcutStatus{}, nil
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
		var in updatePrefsRequest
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
		_ = r.closeViews(ctx, desktopprocess.GUI, desktopprocess.QuickPanel, desktopprocess.Cue, desktopprocess.Stack)
	}
	release, done := context.WithTimeout(context.Background(), 30*time.Second)
	defer done()
	if err := r.stopRuntime(false, func(service *lifecycle.Process) error {
		return service.StopOnExit(release)
	}); err != nil {
		logHostFailure()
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
			logHostFailure()
		}
		if r.isRetiring() {
			return desktopprocess.ErrUnavailable
		}
		startErr = r.start(ctx, startNormally)
	}
	openErr := r.openGUILocked(ctx, action)
	if startErr != nil || openErr != nil {
		logHostFailure()
	}
	if startErr != nil {
		return startErr
	}
	return openErr
}
func roleContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

// daemonClipboard routes Quick Panel writes through the daemon, with a local
// explicit-copy path when a Linux compositor cannot provide background access.
type daemonClipboard struct {
	daemon   *api.Client
	fallback *clipboardintegration.PanelClipboard
}

func enableDesktopClipboard(ctx context.Context, client *api.Client) error {
	err := client.EnableDesktopClipboard(ctx)
	if api.ReasonOf(err) == api.ReasonClipboardUnsupported {
		return nil
	}
	return err
}

func (r daemonClipboard) Apply(ctx context.Context, client *api.Client, id string, plain bool) (string, error) {
	return r.apply(ctx, client, id, plain, false)
}

func (r daemonClipboard) ApplyLocalOnly(ctx context.Context, client *api.Client, id string, plain bool) (string, error) {
	return r.apply(ctx, client, id, plain, true)
}

func (r daemonClipboard) apply(ctx context.Context, client *api.Client, id string, plain, localOnly bool) (string, error) {
	if err := r.daemon.EnableDesktopClipboard(ctx); err != nil {
		if r.fallback != nil && api.ReasonOf(err) == api.ReasonClipboardUnsupported {
			var mark string
			var ferr error
			if localOnly {
				mark, ferr = r.fallback.ApplyLocalOnly(ctx, client, id, plain)
			} else {
				mark, ferr = r.fallback.Apply(ctx, client, id, plain)
			}
			if ferr != nil {
				return "", ferr
			}
			return "local:" + mark, nil
		}
		return "", quickpanel.ErrClipboard
	}
	var out api.ClipboardApplication
	var err error
	if localOnly {
		out, err = r.daemon.ApplyDesktopClipboardLocalOnly(ctx, id, plain)
	} else {
		out, err = r.daemon.ApplyDesktopClipboard(ctx, id, plain)
	}
	if err == nil {
		err = quickpanel.FailureFromCode(out.Failure)
	}
	return out.Mark, err
}
func (r daemonClipboard) Matches(mark string) bool {
	if local, ok := strings.CutPrefix(mark, "local:"); ok {
		return r.fallback != nil && r.fallback.Matches(local)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	matches, err := r.daemon.MatchDesktopClipboard(ctx, mark)
	return err == nil && matches
}

func (r daemonClipboard) Close() {
	if r.fallback != nil {
		r.fallback.Close()
	}
}

// closeViews is a shutdown barrier. No PID-only kill is permitted.
func (r *trayRuntime) closeViews(ctx context.Context, roles ...desktopprocess.Role) error {
	if slices.Contains(roles, desktopprocess.QuickPanel) {
		r.panelLaunch.Lock()
		defer r.panelLaunch.Unlock()
	}
	for _, role := range roles {
		err := desktopprocess.Call(ctx, r.dir, role, "quit", nil, nil)
		if errors.Is(err, desktopprocess.ErrStaleBuild) {
			if _, rerr := desktopprocess.RetireStale(ctx, r.dir, role); rerr != nil {
				return rerr
			}
			continue
		}
		if err != nil && !errors.Is(err, desktopprocess.ErrUnavailable) {
			return err
		}
	}
	for _, role := range roles {
		for {
			_, err := desktopprocess.Probe(ctx, r.dir, role)
			if errors.Is(err, desktopprocess.ErrUnavailable) {
				break
			}
			if errors.Is(err, desktopprocess.ErrStaleBuild) {
				if _, rerr := desktopprocess.RetireStale(ctx, r.dir, role); rerr != nil {
					return rerr
				}
				continue
			}
			if err != nil {
				return err
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
	return nil
}

var prepareHelperEnvironment = func(env []string) []string { return env }

var roleEnvironment = func(_ desktopprocess.Role, env []string) []string { return env }

func launchDesktopRole(ctx context.Context, dir, socket string, role desktopprocess.Role, args ...string) (desktopprocess.Info, error) {
	return launchDesktopRoleWithEnv(ctx, dir, socket, role, nil, args...)
}

func launchDesktopRoleWithEnv(ctx context.Context, dir, socket string, role desktopprocess.Role, extraEnv []string, args ...string) (desktopprocess.Info, error) {
	info, _, err := launchDesktopRoleWithExit(ctx, dir, socket, role, extraEnv, args...)
	return info, err
}

func launchDesktopRoleWithExit(ctx context.Context, dir, socket string, role desktopprocess.Role, extraEnv []string, args ...string) (desktopprocess.Info, <-chan struct{}, error) {
	env := roleEnvironment(role, append(os.Environ(), extraEnv...))
	if role == desktopprocess.Helper {
		env = prepareHelperEnvironment(env)
	}
	info, exited, err := desktopprocess.LaunchEnvWithExit(ctx, dir, socket, role, env, args...)
	if errors.Is(err, desktopprocess.ErrStaleBuild) && (role == desktopprocess.QuickPanel || role == desktopprocess.GUI || role == desktopprocess.Update) {
		if retired, rerr := desktopprocess.RetireStale(ctx, dir, role); rerr == nil && retired {
			return desktopprocess.LaunchEnvWithExit(ctx, dir, socket, role, env, args...)
		}
	}
	return info, exited, err
}

// A user close reaches this barrier only after GUI resources and role ownership
// have been released. A concurrent reopen is admitted by the tray before it
// decides whether the lightweight session can retire.
func notifyGUIClosed(dir string) {
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	if err := desktopprocess.Call(ctx, dir, desktopprocess.Helper, "gui-closed", nil, nil); err != nil && !errors.Is(err, desktopprocess.ErrUnavailable) {
		logHostFailure()
	}
}

func client() (*api.Client, error) {
	s, e := paths.Socket()
	if e != nil {
		return nil, e
	}
	return api.NewClient(s), nil
}
func startDesktopRole(selectedRole desktopprocess.Role, settings *config.Manager) error {
	setRoleProcessName(selectedRole)
	crashRole := desktopCrashRole(selectedRole)
	if dir, derr := paths.Dir(); derr == nil {
		if closeCrash, cerr := observability.InstallCrashOutput(dir, crashRole); cerr == nil {
			defer closeCrash()
		}
		defer func() {
			if rec := recover(); rec != nil {
				reportDesktopPanic(dir, crashRole, rec)
				panic(rec)
			}
		}()
	}
	return runRole(selectedRole, settings)
}

func desktopCrashRole(role desktopprocess.Role) string {
	switch role {
	case desktopprocess.Helper:
		return "tray"
	case desktopprocess.GUI:
		return "gui"
	case desktopprocess.QuickPanel:
		return "quick_panel"
	case desktopprocess.Stack:
		return "stack"
	case desktopprocess.Update:
		return "update"
	default:
		return "gui"
	}
}

func reportDesktopPanic(dir, role string, recovered any) {
	report := observability.BuildPanicReport("desktop", role, recovered, 2)
	if cli, err := client(); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		err = cli.SendException(ctx, report)
		cancel()
		if err == nil {
			return
		}
	}
	_ = observability.WritePendingException(dir, report)
}

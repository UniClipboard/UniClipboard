// Command unic-desktop launches the resident Helper and owns the on-demand windows.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"github.com/egoist/mygo"

	"github.com/uniclipboard/unic/app/desktop/internal/appupdates"
	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	"github.com/uniclipboard/unic/app/desktop/internal/lifecycle"
	"github.com/uniclipboard/unic/app/desktop/internal/setupflow"
	"github.com/uniclipboard/unic/internal/downloadproxy"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	paths "github.com/uniclipboard/unic/internal/localpaths"
	"github.com/uniclipboard/unic/internal/releaseinfo"
	"github.com/uniclipboard/unic/internal/servicelaunch"
	"github.com/uniclipboard/unic/internal/servicelifecycle"
)

var desktopLaunchBackground bool
var runRole = runNativeRole

const backgroundUpdateCommand = "--register-background-update"

func main() {
	started := time.Now()
	args := os.Args[1:]
	if filepath.Base(os.Args[0]) == "gui-go" {
		// The old macOS updater may pass restart flags to its original executable path.
		args = slices.DeleteFunc(slices.Clone(args), func(arg string) bool {
			return arg == "--resident-restart" || arg == "--background-restart"
		})
	}
	if releaseinfo.Print(os.Stdout, "unic-desktop", "desktop", args, 0) {
		return
	}
	err := runDesktop(args, started)
	if err != nil {
		fmt.Fprintln(os.Stderr, "unic-desktop:", err)
		os.Exit(1)
	}
}

func runDesktop(args []string, started time.Time) error {
	if runtime.GOOS == "linux" {
		if len(args) == 1 && args[0] == downloadproxy.LookupCommand {
			return downloadproxy.ServeLookup()
		}
		if backend, present := os.LookupEnv("GDK_BACKEND"); present && backend == "" {
			if err := os.Unsetenv("GDK_BACKEND"); err != nil {
				return err
			}
		}
	}
	if len(args) == 2 && args[0] == backgroundUpdateCommand {
		registerBackgroundUpdate(args[1])
		return nil
	}
	// Child roles inherit explicit resolved paths. Preserve whether the original
	// launcher used a custom profile; injected child paths are not user overrides.
	if os.Getenv("UNIC_DESKTOP_PROFILE_KIND") == "" {
		kind := "default"
		if os.Getenv("UNIC_HOME") != "" || os.Getenv("UNIC_SOCK") != "" {
			kind = "custom"
		}
		if err := os.Setenv("UNIC_DESKTOP_PROFILE_KIND", kind); err != nil {
			return err
		}
	}
	if len(args) == 2 && args[0] == host.LoginCommand && runtime.GOOS != "darwin" {
		return applyLauncherLogin(args[1])
	}
	flags := flag.NewFlagSet("unic-desktop", flag.ContinueOnError)
	cueFlag := flags.Bool("cue", false, "show the current Action Cue")
	cueTrigger := flags.Bool("cue-trigger", false, "trigger the current Action Cue")
	stackFlag := flags.Bool("stack", false, "toggle or show the Floating Stack overlay")
	quickPanel := flags.Bool("quick-panel", false, "open or focus Quick Panel using an already running unicd")
	quickPanelFavorites := flags.Bool("quick-panel-favorites", false, "open or focus Quick Panel filtered to favorites using an already running unicd")
	mode := flags.String("mode", "", "normal or lightweight background startup policy; defaults to desktop.mode")
	background := flags.Bool("background", false, "start without a GUI after setup; lightweight runs only unicd")
	role := flags.String("role", "", "helper, gui, quick-panel, cue, stack or update")
	command := flags.String("command", "", "send a private desktop role command")
	payload := flags.String("payload", "null", "JSON command payload")
	if err := flags.Parse(args); err != nil {
		return err
	}
	setFlags := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { setFlags[f.Name] = true })
	if *cueFlag || *cueTrigger {
		if flags.NArg() != 0 || setFlags["quick-panel"] || setFlags["quick-panel-favorites"] || setFlags["stack"] || setFlags["role"] || setFlags["command"] || setFlags["payload"] ||
			setFlags["background"] || setFlags["mode"] || (*cueFlag && setFlags["cue-trigger"]) {
			return errors.New("--cue and --cue-trigger must be used alone")
		}
		if *cueFlag {
			return runCueEntry()
		}
		return runCueTriggerEntry()
	}
	if *stackFlag {
		if flags.NArg() != 0 || setFlags["quick-panel-favorites"] || setFlags["role"] || setFlags["command"] || setFlags["payload"] || setFlags["background"] || setFlags["mode"] {
			return errors.New("--stack cannot be combined with --quick-panel-favorites, --role, --command, --payload, --background, --mode, or positional arguments")
		}
		return runStackEntry()
	}
	if *role == "tray" {
		*role = string(desktopprocess.Helper)
	}
	if *quickPanel || *quickPanelFavorites {
		if flags.NArg() != 0 || setFlags["role"] || setFlags["command"] || setFlags["payload"] || setFlags["background"] || setFlags["mode"] {
			return errors.New("--quick-panel and --quick-panel-favorites cannot be combined with --role, --command, --payload, --background, --mode, or positional arguments")
		}
		action := host.PanelOpen
		if *quickPanelFavorites {
			action = host.PanelFavorites
		}
		return runQuickPanelEntry(action)
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected positional argument")
	}
	if *command != "" {
		dir, err := paths.Dir()
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		var result any
		if *command == "probe" {
			result, err = desktopprocess.Probe(ctx, dir, desktopprocess.Role(*role))
		} else {
			if !json.Valid([]byte(*payload)) {
				return fmt.Errorf("invalid JSON payload")
			}
			err = desktopprocess.Call(ctx, dir, desktopprocess.Role(*role), *command, json.RawMessage(*payload), &result)
		}
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(result)
	}

	if *role == string(desktopprocess.Helper) {
		// Resolve tray aliases before handing the role to the installed companion.
		return enterHelper(*background, *mode)
	}
	settings, err := host.OpenSettings()
	if err != nil {
		return err
	}
	selected := settings.Current().Desktop.Mode
	if *mode != "" {
		selected = *mode
	}
	if selected != "normal" && selected != "lightweight" {
		return fmt.Errorf("mode must be normal or lightweight")
	}
	desktopLaunchBackground = *background
	if *role != "" {
		selectedRole := desktopprocess.Role(*role)
		return host.RunRole(selectedRole, func() error { return runRole(selectedRole, settings) })
	}
	dir, err := paths.Dir()
	if err != nil {
		return err
	}
	socket, err := paths.Socket()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	backgroundLaunch := *background
	if !backgroundLaunch {
		login, err := detectLoginLaunch()
		if err != nil {
			return err
		}
		backgroundLaunch = login && (selected == "lightweight" || settings.Current().Desktop.StartInBackground)
	}
	flow, err := setupflow.Open(dir)
	if err != nil {
		return err
	}
	if backgroundLaunch && selected == "lightweight" && !flow.Required() {
		running, err := startLightweightBackground(ctx, dir, socket)
		if running && appupdates.PublicKey != "" {
			launchBackgroundUpdate(ctx, dir, socket)
		}
		return err
	}
	startupCommand := "startup"
	if backgroundLaunch {
		startupCommand = "background"
	}
	trayArgs := []string{"--mode", selected}
	if backgroundLaunch {
		trayArgs = append(trayArgs, "--background")
	}
	measure := !backgroundLaunch && host.StartupEnabled(settings)
	for {
		if _, err = host.LaunchWithEnv(ctx, dir, socket, desktopprocess.Helper, []string{"UNIC_DESKTOP_LAUNCHER_STARTUP=1"}, trayArgs...); err != nil {
			if measure {
				recordTrayLaunchFailure(dir, flow, time.Since(started), err)
			}
			return err
		}
		var startup any
		if measure {
			startup = host.StartupRequest{Elapsed: time.Since(started)}
		}
		err = desktopprocess.Call(ctx, dir, desktopprocess.Helper, startupCommand, startup, nil)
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

func runNativeRole(role desktopprocess.Role, settings *config.Manager) error {
	switch role {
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

func startLightweightBackground(ctx context.Context, dir, socket string) (bool, error) {
	unlock, err := desktopprocess.HoldUpdateInstallation(ctx, dir)
	if err != nil {
		return false, err
	}
	defer unlock()
	// A duplicate login/background request must not close an active UI.
	if _, err := desktopprocess.Probe(ctx, dir, desktopprocess.Helper); err == nil {
		return false, nil
	} else if !errors.Is(err, desktopprocess.ErrUnavailable) {
		return false, err
	}
	if held, err := desktopprocess.BackgroundRoleOwnsLock(dir); held || err != nil {
		return false, err
	}
	executable, err := lifecycle.Sibling()
	if err != nil {
		return false, err
	}
	owned, err := lifecycle.AcquireService(ctx, dir, socket, executable, setupflow.CheckAdmission, nil)
	if err != nil {
		return false, err
	}
	if host.UseDaemonClipboard {
		if err := host.EnableClipboard(ctx, api.NewClient(socket)); err != nil {
			if owned != nil {
				_ = owned.Stop()
			}
			return false, err
		}
	}
	if host.UseDaemonNotifications {
		_, _ = api.NewClient(socket).EnableDesktopNotifications(ctx)
	}
	if err := owned.Detach(ctx); err != nil {
		return false, err
	}
	return true, nil
}

func launchBackgroundUpdate(ctx context.Context, dir, socket string) {
	probe, cancel := context.WithTimeout(ctx, time.Second)
	service, err := api.NewClient(socket).Service(probe)
	cancel()
	if err != nil || service.ID == "" || service.Directory != dir || service.Mode != servicelifecycle.ModeStandalone || service.Retiring {
		return
	}
	program, err := os.Executable()
	if err != nil {
		host.LogFailure()
		return
	}
	// The lightweight launcher exits as soon as unicd is detached. Give
	// update registration its own short-lived process without holding the
	// installation transition lock.
	cmd := exec.Command(program, backgroundUpdateCommand, service.ID)
	cmd.Env = append(os.Environ(), "UNIC_HOME="+dir, "UNIC_SOCK="+socket)
	servicelaunch.ConfigureProcess(cmd)
	if err := cmd.Start(); err != nil {
		host.LogFailure()
		return
	}
	_ = cmd.Process.Release()
}

func registerBackgroundUpdate(generation string) {
	if appupdates.PublicKey == "" {
		return
	}
	dir, err := paths.Dir()
	if err != nil {
		return
	}
	socket, err := paths.Socket()
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client := api.NewClient(socket)
	before, err := client.Service(ctx)
	if err != nil || generation == "" || before.ID != generation || before.Directory != dir || before.Mode != servicelifecycle.ModeStandalone || before.Retiring {
		return
	}
	_, identity := host.InstalledUpdate(ctx)
	if identity == nil {
		return
	}
	// Avoid authorizing a replacement service if the original stopped
	// while installation ownership was being resolved.
	after, err := client.Service(ctx)
	if err == nil && after.ID == before.ID && after.Directory == dir && after.Mode == servicelifecycle.ModeStandalone && !after.Retiring {
		host.RegisterUpdate(ctx, socket, *identity)
	}
}

func runQuickPanelEntry(action host.PanelAction) error {
	rawDir, err := paths.ResolveDir()
	if err != nil {
		return err
	}
	st, err := os.Stat(rawDir)
	if errors.Is(err, os.ErrNotExist) {
		return errors.New("profile is not initialized and unicd is not running; run unic-desktop to complete setup")
	}
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return errors.New("invalid profile directory")
	}
	dir := rawDir
	if canon, err := paths.EvalSymlinks(rawDir); err == nil {
		dir = canon
	}
	dir = filepath.Clean(dir)
	socket := os.Getenv("UNIC_SOCK")
	if socket == "" {
		socket = filepath.Join(dir, "unic.sock")
	}

	probeCtx, cancelProbe := context.WithTimeout(context.Background(), time.Second)
	svc, err := api.NewClient(socket).Service(probeCtx)
	cancelProbe()
	if err != nil {
		return fmt.Errorf("unicd is not running or unavailable: %w", err)
	}
	svcDir := svc.Directory
	if abs, err := filepath.Abs(svcDir); err == nil {
		svcDir = abs
	}
	if canon, err := paths.EvalSymlinks(svcDir); err == nil {
		svcDir = canon
	}
	if filepath.Clean(svcDir) != dir {
		return errors.New("unicd socket belongs to a different profile")
	}
	if svc.Retiring || svc.Mode == servicelifecycle.ModeCLITemporary {
		return errors.New("current unicd service is unavailable for Quick Panel")
	}

	if err := setupflow.CheckAdmission(dir); err != nil {
		return err
	}
	trayProbeCtx, cancelTray := context.WithTimeout(context.Background(), 2*time.Second)
	var trayState host.RoleStatus
	trayErr := desktopprocess.Call(trayProbeCtx, dir, desktopprocess.Helper, "status", nil, &trayState)
	cancelTray()
	if trayErr == nil {
		if trayState.Paused {
			return errors.New("desktop integration is paused for migration")
		}
	} else if !errors.Is(trayErr, desktopprocess.ErrUnavailable) {
		return fmt.Errorf("cannot verify tray pause state: %w", trayErr)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return host.ActivateQuickPanel(ctx, dir, action, "cli", time.Now(), capturePublicTarget, func(launchCtx context.Context) (desktopprocess.Info, error) {
		return host.Launch(launchCtx, dir, socket, desktopprocess.QuickPanel)
	})
}

func trunc(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// Windows and Linux register the current executable for login. Apply the
// saved preference from the public launcher, so future logins still evaluate
// setup, lightweight mode and the background preference.
func applyLauncherLogin(action string) error {
	if (action != "sync" && action != "retry") || os.Getenv("UNIC_DESKTOP_PROFILE_KIND") != "default" {
		return errors.New("invalid login registration request")
	}
	if _, err := desktopprocess.Executable(desktopprocess.GUI); err != nil {
		return err
	}
	dir, err := paths.Dir()
	if err != nil {
		return err
	}
	settings, err := host.OpenSettings()
	if err != nil {
		return err
	}
	mygo.App.SetName(host.AppName)
	enabled, err := host.LoginRegistration(dir, mygo.App.OpenAtLogin, mygo.App.SetOpenAtLogin).Apply(settings.Current().Desktop.LaunchAtLogin, action == "retry")
	if encodeErr := json.NewEncoder(os.Stdout).Encode(enabled); encodeErr != nil {
		return encodeErr
	}
	return err
}

// Command unic-helper owns the private, windowless Desktop helper role
// (session orchestration, events, shortcuts, and optional system tray icon).
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	"github.com/uniclipboard/unic/app/desktop/internal/lifecycle"
	"github.com/uniclipboard/unic/app/desktop/internal/trayapi"
	"github.com/uniclipboard/unic/app/desktop/internal/trayconfig"
	paths "github.com/uniclipboard/unic/internal/localpaths"
	"github.com/uniclipboard/unic/internal/releaseinfo"
)

var runHost = runNativeTray
var validateProfile = func() error { return nil }
var nativeAdapters = true
var startBenchProbe = func(context.Context) {}

func main() {
	if releaseinfo.Print(os.Stdout, "unic-helper", "desktop", os.Args[1:]) {
		return
	}
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "unic-helper:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	flags := flag.NewFlagSet("unic-helper", flag.ContinueOnError)
	mode := flags.String("mode", "", "normal or lightweight background startup policy")
	background := flags.Bool("background", false, "start without opening the main window")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || *mode != "" && *mode != "normal" && *mode != "lightweight" {
		return errors.New("expected --mode normal|lightweight and optional --background")
	}
	if err := desktopprocess.RequireSplitInstallation(); err != nil {
		return err
	}
	if err := validateProfile(); err != nil {
		return err
	}
	setTrayProcessName()
	dir, err := paths.Dir()
	if err != nil {
		return err
	}
	socket, err := paths.Socket()
	if err != nil {
		return err
	}
	executable, err := lifecycle.Sibling()
	if err != nil {
		return err
	}
	settings, err := trayconfig.Open(filepath.Join(dir, "config.toml"))
	if err != nil {
		return err
	}
	selected := *mode
	if selected == "" {
		selected = settings.Current().Desktop.Mode
	}
	launcher := os.Getenv("UNIC_DESKTOP_LAUNCHER_STARTUP") == "1"
	_ = os.Unsetenv("UNIC_DESKTOP_LAUNCHER_STARTUP")

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	desktopprocess.RetireLegacyTray(ctx, dir)
	tray := &trayRuntime{
		ctx: ctx, cancel: cancel, dir: dir, socket: socket, executable: executable,
		client: trayapi.NewClient(socket), settings: settings, launcher: launcher,
		background: *background, mode: selected, hostReady: make(chan struct{}),
	}
	owner, err := desktopprocess.Acquire(ctx, dir, desktopprocess.Helper, tray.handle)
	if errors.Is(err, desktopprocess.ErrRunning) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = owner.Close() }()
	defer tray.close()
	startBenchProbe(ctx)
	return runHost(tray)
}

// Command unicd is the unic daemon: it watches the clipboard and keeps it in
// sync with every paired device. unic (the CLI and GUI) talks to it over a
// local socket.
package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	paths "github.com/uniclipboard/unic/internal/localpaths"
	"github.com/uniclipboard/unic/internal/releaseinfo"
	"github.com/uniclipboard/unic/internal/servicelaunch"
	"github.com/uniclipboard/unic/internal/servicelifecycle"
)

var runDaemonPlatform = runDaemon
var desktopOwner = os.Stdin
var acceptLaunchAgent func() (owner *os.File, closeAgent func(), err error)
var runClipboardReader func() error

func logDaemonStderr(format string, args ...any) {
	ts := time.Now().UTC().Format(time.RFC3339)
	msg := fmt.Sprintf(format, args...)
	fmt.Fprintf(os.Stderr, "%s [pid=%d v=%s] unicd: %s\n", ts, os.Getpid(), releaseinfo.Version, msg)
}

func main() {
	os.Exit(daemonMain())
}

func daemonMain() int {
	if runClipboardReader != nil && len(os.Args) == 3 && os.Args[1] == "--role" && os.Args[2] == "clipboard-reader" {
		if runClipboardReader() != nil {
			return 1
		}
		return 0
	}
	if releaseinfo.Print(os.Stdout, "unicd", "cli", os.Args[1:], engineapi.SyncCompatibilityVersion) {
		return 0
	}
	mode, profile, ok := parseArgs(os.Args[1:])
	if acceptLaunchAgent != nil && len(os.Args) == 2 && os.Args[1] == "--launch-agent" {
		owner, closeAgent, err := acceptLaunchAgent()
		if err != nil {
			logDaemonStderr("cannot accept Desktop activation: %v", err)
			return 1
		}
		defer closeAgent()
		mode, ok = servicelifecycle.ModeStandalone, true
		if owner != nil {
			desktopOwner = owner
			mode = servicelifecycle.ModeDesktop
		}
	}
	login := len(os.Args) == 3 && os.Args[1] == "--login" && filepath.IsAbs(os.Args[2])
	if login {
		mode, ok = servicelifecycle.ModeStandalone, true
		if err := os.Setenv("UNIC_HOME", os.Args[2]); err != nil {
			logDaemonStderr("cannot select the registered data directory")
			return 1
		}
		_ = os.Unsetenv("UNIC_SOCK")
		detachLoginConsole()
	}
	if !ok {
		fmt.Fprintln(os.Stderr, "usage: unicd [--profile NAME] [--desktop-owned|--cli-temporary]")
		return 2
	}
	if profile != "" {
		if err := paths.SetProfile(profile); err != nil {
			logDaemonStderr("%v", err)
			return 2
		}
	}
	if os.Getenv(servicelaunch.DesktopDaemonLogEnv) == "1" {
		closeOutput, err := startDesktopDaemonLog(mode)
		if err != nil {
			logDaemonStderr("cannot open Desktop service output log")
			return servicelaunch.ExitDesktopLogUnavailable
		}
		defer closeOutput()
	}
	if err := runDaemonPlatform(mode, login); err != nil {
		logDaemonStderr("%v", err)
		var engineError *engine.Error
		if errors.As(err, &engineError) && engineError.Code == engineapi.CodeInUse {
			return servicelifecycle.ExitDirectoryInUse
		}
		return 1
	}
	return 0
}

// parseArgs parses the optional --profile flag and lifetime mode. Plain unicd is standalone.
func parseArgs(args []string) (servicelifecycle.Mode, string, bool) {
	mode := servicelifecycle.ModeStandalone
	modeSet := false
	profile := ""
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--desktop-owned":
			if modeSet {
				return "", "", false
			}
			mode, modeSet = servicelifecycle.ModeDesktop, true
		case arg == "--cli-temporary":
			if modeSet {
				return "", "", false
			}
			mode, modeSet = servicelifecycle.ModeCLITemporary, true
		case arg == "--profile" || arg == "-p":
			if profile != "" || i+1 >= len(args) || args[i+1] == "" {
				return "", "", false
			}
			i++
			profile = args[i]
		case strings.HasPrefix(arg, "--profile="):
			v := strings.TrimPrefix(arg, "--profile=")
			if profile != "" || v == "" {
				return "", "", false
			}
			profile = v
		case strings.HasPrefix(arg, "-p="):
			v := strings.TrimPrefix(arg, "-p=")
			if profile != "" || v == "" {
				return "", "", false
			}
			profile = v
		default:
			return "", "", false
		}
	}
	return mode, profile, true
}

//go:build unic_split && unic_helper

// The private unic-helper entry point owns a session without linking the window roles.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/egoist/mygo"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	config "github.com/uniclipboard/unic/internal/localconfig"
	paths "github.com/uniclipboard/unic/internal/localpaths"
	"github.com/uniclipboard/unic/internal/releaseinfo"
)

func main() {
	// The Helper handles short IPC and native events. Leave UI and service
	// scheduling unchanged, and honor explicit runtime settings.
	if os.Getenv("GOMAXPROCS") == "" {
		runtime.GOMAXPROCS(1)
	}
	// The live Helper heap is small. Start collecting short-lived IPC and
	// startup allocations before the default heap goal is reached. Keep
	// the runtime policy local to this process and honor explicit tuning.
	if _, configured := os.LookupEnv("GOGC"); !configured {
		debug.SetGCPercent(25)
	}

	restoreHelperEnvironment()
	if releaseinfo.Print(os.Stdout, "unic-helper", "desktop", os.Args[1:], 0) {
		return
	}
	if err := runHelper(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "unic-helper:", err)
		os.Exit(1)
	}
}

func runHelper(args []string) error {
	flags := flag.NewFlagSet("unic-helper", flag.ContinueOnError)
	role := flags.String("role", "", "private desktop role")
	mode := flags.String("mode", "", "normal or lightweight")
	flags.BoolVar(&desktopLaunchBackground, "background", false, "skip initial window")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || *role != "helper" || (*mode != "" && *mode != "normal" && *mode != "lightweight") {
		return errors.New("invalid Helper invocation")
	}
	if _, err := desktopprocess.Executable(desktopprocess.Helper); err != nil {
		return err
	}
	path, err := paths.Config()
	if err != nil {
		return err
	}
	settings, err := config.Open(path, func(string, ...any) {})
	if err != nil {
		return err
	}
	return startDesktopRole(desktopprocess.Helper, settings)
}

func runNativeRole(role desktopprocess.Role, settings *config.Manager) error {
	if role != desktopprocess.Helper {
		return errors.New("invalid Helper role")
	}
	// An accessory has no window menu bar. The status item owns its own
	// context menu. Window processes keep the standard application menu.
	if runtime.GOOS == "darwin" {
		mygo.App.SetMenu(nil)
	}
	return runTray(settings)
}

func restoreHelperEnvironment() {
	keys := "," + os.Getenv(helperDefaults) + ","
	for _, key := range helperSettings() {
		if strings.Contains(keys, ","+key+",") && os.Getenv(key) == "1" {
			_ = os.Unsetenv(key)
		}
	}
	_ = os.Unsetenv(helperDefaults)
}

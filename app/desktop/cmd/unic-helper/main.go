// Command unic-helper owns the resident Desktop session without linking the window roles.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"runtime"
	"runtime/debug"

	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	"github.com/uniclipboard/unic/app/desktop/internal/helper"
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

	host.RestoreHelperEnvironment()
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
	background := flags.Bool("background", false, "skip initial window")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if !desktopprocess.Paired || flags.NArg() != 0 || *role != string(desktopprocess.Helper) || (*mode != "" && *mode != "normal" && *mode != "lightweight") {
		return errors.New("invalid Helper invocation")
	}
	if _, err := desktopprocess.Executable(desktopprocess.Helper); err != nil {
		return err
	}
	return helper.Run(*background, *mode)
}

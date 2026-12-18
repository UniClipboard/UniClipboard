package desktophost

import (
	"context"
	"log/slog"
	"runtime"
	"time"

	"github.com/egoist/mygo"

	"github.com/uniclipboard/unic/app/desktop/internal/board"
	"github.com/uniclipboard/unic/internal/clipboardintegration"
	"github.com/uniclipboard/unic/internal/releaseinfo"
)

const ProductName = "Unic"

// Packaging sets this to the product display name. The default preserves the
// development login registration and stays distinct from packaged applications.
var AppName = "UniClipboard Development"

var NewBoard = func() clipboardintegration.Board { return board.MyGo{} }

func ConfigureNativeRole(dir, colorMode string) {
	mygo.App.SetName(AppName)
	mygo.App.SetVersion(releaseinfo.Version + "-build." + releaseinfo.BuildNumber)
	mygo.App.SetPath(mygo.PathUserData, dir)
	mygo.Theme.SetSource(mygo.ThemeSource(colorMode))
	if runtime.GOOS == "darwin" {
		mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	}
}

func NativeAsync(work func(context.Context) error) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		if work(ctx) != nil {
			LogFailure()
		}
	}()
}

var daemonLogger *slog.Logger

func LogFailure() {
	if daemonLogger != nil {
		daemonLogger.Error("host.failed", "code", "unavailable")
	}
}

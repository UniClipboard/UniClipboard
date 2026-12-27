package desktophost

import (
	"context"
	"log/slog"
	"time"

	"github.com/uniclipboard/unic/internal/clipboardintegration"
)

const ProductName = "Unic"

// Packaging sets this to the product display name. The default preserves the
// development login registration and stays distinct from packaged applications.
var AppName = "UniClipboard Development"

// FixtureBoard is set only by isolated split-process builds.
var FixtureBoard func() clipboardintegration.Board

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

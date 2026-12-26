package desktophost

import (
	"context"
	"runtime"
	"strings"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/internal/clipboardintegration"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// The isolated desktop automation fixture can substitute a directory adapter.
var UseDaemonClipboard = true

var UseDaemonNotifications = runtime.GOOS == "darwin"

// DaemonClipboard routes Quick Panel writes through the daemon, with a local
// explicit-copy path when a Linux compositor cannot provide background access.
type DaemonClipboard struct {
	Daemon   *api.Client
	Fallback *clipboardintegration.PanelClipboard
}

func EnableClipboard(ctx context.Context, client *api.Client) error {
	err := client.EnableDesktopClipboard(ctx)
	if api.ReasonOf(err) == api.ReasonClipboardUnsupported {
		return nil
	}
	return err
}

func (r DaemonClipboard) Apply(ctx context.Context, client *api.Client, id string, plain bool) (string, error) {
	return r.apply(ctx, client, id, plain, false)
}

func (r DaemonClipboard) ApplyLocalOnly(ctx context.Context, client *api.Client, id string, plain bool) (string, error) {
	return r.apply(ctx, client, id, plain, true)
}

func (r DaemonClipboard) apply(ctx context.Context, client *api.Client, id string, plain, localOnly bool) (string, error) {
	mark, unsupported, err := r.applyDaemon(ctx, id, plain, localOnly)
	if !unsupported || r.Fallback == nil {
		return mark, err
	}
	apply := r.Fallback.Apply
	if localOnly {
		apply = r.Fallback.ApplyLocalOnly
	}
	mark, err = apply(ctx, client, id, plain)
	if err != nil {
		return "", err
	}
	return "local:" + mark, nil
}

// Only a refused background adapter admits an explicit window copy. Never
// retry a failed write through the second owner.
func (r DaemonClipboard) applyDaemon(ctx context.Context, id string, plain, localOnly bool) (mark string, unsupported bool, err error) {
	if err = r.Daemon.EnableDesktopClipboard(ctx); err != nil {
		return "", api.ReasonOf(err) == api.ReasonClipboardUnsupported, quickpanel.ErrClipboard
	}
	var out api.ClipboardApplication
	if localOnly {
		out, err = r.Daemon.ApplyDesktopClipboardLocalOnly(ctx, id, plain)
	} else {
		out, err = r.Daemon.ApplyDesktopClipboard(ctx, id, plain)
	}
	if err == nil {
		err = quickpanel.FailureFromCode(out.Failure)
	}
	return out.Mark, false, err
}

func (r DaemonClipboard) Matches(mark string) bool {
	if local, ok := strings.CutPrefix(mark, "local:"); ok {
		return r.Fallback != nil && r.Fallback.Matches(local)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	matches, err := r.Daemon.MatchDesktopClipboard(ctx, mark)
	return err == nil && matches
}

func (r DaemonClipboard) Close() {
	if r.Fallback != nil {
		r.Fallback.Close()
	}
}

package desktophost

import (
	"context"
	"strings"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// StackClipboard handles Linux sessions without background clipboard access. The active
// Stack window owns the explicit copy in that case. Only the history reference
// and the ownership marker cross authenticated role IPC.
type StackClipboard struct {
	DaemonClipboard
	Dir string
}

func (b StackClipboard) ApplyLocalOnly(ctx context.Context, _ *api.Client, id string, plain bool) (string, error) {
	mark, unsupported, err := b.applyDaemon(ctx, id, plain, true)
	if !unsupported || plain {
		return mark, err
	}
	if err = desktopprocess.Call(ctx, b.Dir, desktopprocess.Stack, "apply-entry", id, &mark); err != nil || mark == "" {
		return "", quickpanel.ErrClipboard
	}
	return "stack:" + mark, nil
}

func (b StackClipboard) Matches(mark string) bool {
	value, local := strings.CutPrefix(mark, "stack:")
	if !local {
		return b.DaemonClipboard.Matches(mark)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var ok bool
	return desktopprocess.Call(ctx, b.Dir, desktopprocess.Stack, "match-entry", value, &ok) == nil && ok
}

package plugins

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/devices"
	api "github.com/uniclipboard/unic/internal/localapi"
)

const PairTimeout = 95 * time.Second

type PairResult uint8

const (
	Paired PairResult = iota
	InvalidCode
	AlreadyPaired
	CannotResume
	PairFailed
)

// PairChannel rechecks the running capability at submission, including a
// resume request. The device session owns channel identity and revisions.
func PairChannel(session *devices.Session, client *api.Client, item api.PluginInfo, backends []api.SyncBackendInfo, code string, resume bool) func(context.Context) func() PairResult {
	if !CanPair(item, backends) || !resume && len(code) != 6 {
		return nil
	}
	run := session.Begin(session.PairChannel(client, item.ID, code, resume))
	if run == nil {
		return nil
	}
	return func(ctx context.Context) func() PairResult {
		finish := run(ctx)
		return func() PairResult {
			err := finish()
			if err == nil {
				return Paired
			}
			switch api.ReasonOf(err) {
			case "invalid_argument":
				return InvalidCode
			case "conflict":
				return AlreadyPaired
			case "invalid_state":
				return CannotResume
			default:
				return PairFailed
			}
		}
	}
}

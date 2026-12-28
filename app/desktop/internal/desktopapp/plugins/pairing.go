package plugins

import (
	"context"

	port "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/plugins"
	api "github.com/uniclipboard/unic/internal/localapi"
)

// PairChannel rechecks the running capability at submission, including a
// resume request. The device session owns channel identity and revisions.
func (s *Session) PairChannel(item api.PluginInfo, backends []api.SyncBackendInfo, code string, resume bool) func(context.Context) func() port.PairResult {
	session := s.Devices
	if !port.CanPair(item, backends) || !resume && len(code) != 6 {
		return nil
	}
	run := session.Begin(session.PairChannel(item.ID, code, resume))
	if run == nil {
		return nil
	}
	return func(ctx context.Context) func() port.PairResult {
		finish := run(ctx)
		return func() port.PairResult {
			err := finish()
			if err == nil {
				return port.Paired
			}
			switch api.ReasonOf(err) {
			case "invalid_argument":
				return port.InvalidCode
			case "conflict":
				return port.AlreadyPaired
			case "invalid_state":
				return port.CannotResume
			default:
				return port.PairFailed
			}
		}
	}
}

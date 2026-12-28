package delivery

import (
	port "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/delivery"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

// A retry progresses in the existing target row. The main action dock
// represents a direct send and aggregates only outstanding transfers.
func (s *Session) Transfer(id string) port.Transfer {
	a := s.send
	if !s.OwnsSend(id) || a.retryItem != "" {
		return port.Transfer{}
	}
	t := port.Transfer{Active: true, Cancelling: a.cancelling, Stage: a.stage}
	var total, sent int64
	for _, op := range s.active {
		if op.RequestID != a.request {
			continue
		}
		for _, target := range op.Targets {
			if (target.State == engineapi.TargetQueued || target.State == engineapi.TargetSending) && target.Progress != nil && target.Progress.TotalBytes > 0 {
				total += target.Progress.TotalBytes
				sent += target.Progress.BytesSent
			}
		}
	}
	if total > 0 {
		pct := float64(sent) * 100 / float64(total)
		t.Percent = &pct
	}
	return t
}

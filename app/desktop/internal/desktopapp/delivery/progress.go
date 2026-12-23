package delivery

import (
	"cmp"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

type Transfer struct {
	Active, Cancelling bool
	Stage              string
	Percent            *float64
}

// A retry progresses in the existing target row. The main action dock
// represents a direct send and aggregates only outstanding transfers.
func (s *Session) Transfer(id string) Transfer {
	a := s.send
	if !s.OwnsSend(id) || a.retryItem != "" {
		return Transfer{}
	}
	t := Transfer{Active: true, Cancelling: a.cancelling, Stage: a.stage}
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

func ItemID(id string, t engine.TargetStatus) string {
	return id + ":" + string(t.BackendID) + ":" + t.TargetID
}

func RetryTarget(t engine.TargetStatus, external bool) string {
	if external || t.TargetKind == engineapi.TargetGroup || t.TargetKind == engineapi.TargetRepository {
		return ""
	}
	switch t.State {
	case engineapi.TargetFailed, engineapi.TargetInterrupted, engineapi.TargetDiscarded:
		return cmp.Or(t.TargetID, string(t.PeerID))
	}
	return ""
}

type Failure uint8

const (
	Explicit Failure = iota
	Unconfirmed
	SyncPaused
	Offline
	Undelivered
)

// A completed local write takes precedence over an inferred offline state.
func FailureFor(t engine.TargetStatus, external, offline bool) Failure {
	if t.ReceiptStage == engineapi.ReceiptStageLocalWritten {
		return Unconfirmed
	}
	if t.TargetKind == engineapi.TargetDevice && t.Error != nil {
		if t.Error.Code == engineapi.CodeSyncDisabled && t.ReceiptStage == "" && (t.Progress == nil || t.Progress.BytesSent == 0) {
			return SyncPaused
		}
		if !external && t.Error.Code == engineapi.CodeUnavailable {
			if offline {
				return Offline
			}
			return Undelivered
		}
	}
	return Explicit
}

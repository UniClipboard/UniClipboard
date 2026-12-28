package delivery

import (
	"cmp"

	engineapi "github.com/uniclipboard/unic/engine/api"
)

type Transfer struct {
	Active, Cancelling bool
	Stage              string
	Percent            *float64
}

func ItemID(id string, t Target) string {
	return id + ":" + string(t.BackendID) + ":" + t.TargetID
}

func RetryTarget(t Target, external bool) string {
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
func FailureFor(t Target, external, offline bool) Failure {
	if t.ReceiptStage == engineapi.ReceiptStageLocalWritten {
		return Unconfirmed
	}
	if t.TargetKind == engineapi.TargetDevice && t.Code != "" {
		if t.Code == engineapi.CodeSyncDisabled && t.ReceiptStage == "" && (t.Progress == nil || t.Progress.BytesSent == 0) {
			return SyncPaused
		}
		if !external && t.Code == engineapi.CodeUnavailable {
			if offline {
				return Offline
			}
			return Undelivered
		}
	}
	return Explicit
}

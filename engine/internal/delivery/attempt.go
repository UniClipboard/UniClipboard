package delivery

import (
	"context"
	"errors"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/peerbackend"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// A Fact records transport evidence for one destination. In particular a
// possible commit is a cleanup constraint, never evidence of successful delivery.
type Fact struct {
	Receipt             api.ReceiptStage
	Route               api.TransportRoute
	Reason              string
	NoFallback          bool
	PossibleCommit      bool
	CanUseCompatibility bool
}

const (
	LocalWritten    = rpc.ReceiptLocalWritten
	RelayStored     = "relay_stored"
	RemoteReceived  = rpc.ReceiptRemoteReceived
	RemoteDiscarded = rpc.ReceiptRemoteDiscarded

	StateSent       = "sent"
	StateDiscarded  = "discarded"
	StateFailed     = "failed"
	StateSuperseded = "superseded"

	// HandoffMaxSwitches and HandoffMaxOfferRetries are Delivery's retry
	// budgets for Relay <-> P2P handoff orchestration.
	HandoffMaxSwitches     = 3
	HandoffMaxOfferRetries = 2
)

// Final reports whether a continuation observed a receipt or an explicit
// rejection. Neither can be retried as a missing receipt.
func (f Fact) Final() bool { return f.NoFallback || f.Receipt != "" }

// Resolve is the only translation from peer transport evidence into a
// terminal target state. A completed receipt wins a concurrent preemption.
func (f Fact) Resolve(ctx context.Context, err error) string {
	switch {
	case err == nil && f.Receipt == RemoteDiscarded:
		return StateDiscarded
	case err == nil && f.Receipt != "":
		return StateSent
	case errors.Is(context.Cause(ctx), ErrSuperseded):
		return StateSuperseded
	default:
		return StateFailed
	}
}

// A legacy peer stream only proves a local write. The LAN protocol completes
// with a receiver result. A size rejection is a discard with a specific cause.
func PeerReceipt(result rpc.SendResult, local bool) string {
	switch result.ReceiptStage {
	case RemoteReceived, RemoteDiscarded:
		return result.ReceiptStage
	}
	if local {
		return RemoteReceived
	}
	return LocalWritten
}

func Recoverable(err error) bool {
	if cause, ok := errors.AsType[*rpc.Error](err); ok {
		switch cause.Code {
		case rpc.CodeUnavailable, rpc.CodeTimeout, rpc.CodeNotFound, rpc.CodeConflict:
			return true
		}
	}
	return errors.Is(err, peerbackend.ErrSessionClosed)
}

const streamRetryLimit = 2

// RecoveryAction is Delivery's single next-step decision after a stream failure.
// Only a surviving session on the same binding can resume an authorized body.
// Before authorization a manual send can reselect Relay after preemption.
// An uncertain post-body write never authorizes a second ordinary body.
type RecoveryAction uint8

const (
	ActionStop RecoveryAction = iota
	ActionResumeSurvivor
	ActionFallbackRelayOrReconnect
	ActionFallbackRelay
	ActionAwaitReconnect
)

func NextAction(ctx context.Context, err error, attempt int, authorized, uncertain, survivor, manual bool) RecoveryAction {
	if err == nil || ctx.Err() != nil || uncertain {
		return ActionStop
	}
	if survivor {
		if attempt < streamRetryLimit && (!authorized || Recoverable(err)) {
			return ActionResumeSurvivor
		}
		return ActionStop
	}
	if authorized || !Recoverable(err) {
		return ActionStop
	}
	canReconnect := attempt == 0 && attempt < streamRetryLimit
	switch {
	case manual && canReconnect:
		return ActionFallbackRelayOrReconnect
	case manual:
		return ActionFallbackRelay
	case canReconnect:
		return ActionAwaitReconnect
	default:
		return ActionStop
	}
}

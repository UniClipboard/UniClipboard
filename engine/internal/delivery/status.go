package delivery

import "github.com/uniclipboard/unic/engine/internal/operations"

type (
	TargetState      = operations.TargetState
	ReceiptStage     = operations.ReceiptStage
	TransportRoute   = operations.TransportRoute
	TransferProgress = operations.TransferProgress
	TargetStatus     = operations.TargetStatus
	Outcome          = operations.Outcome
)

const (
	TargetQueued      = operations.TargetQueued
	TargetSending     = operations.TargetSending
	TargetSent        = operations.TargetSent
	TargetDiscarded   = operations.TargetDiscarded
	TargetFailed      = operations.TargetFailed
	TargetSuperseded  = operations.TargetSuperseded
	TargetInterrupted = operations.TargetInterrupted

	ReceiptStageLocalWritten    = operations.ReceiptStageLocalWritten
	ReceiptStageRelayStored     = operations.ReceiptStageRelayStored
	ReceiptStageRemoteReceived  = operations.ReceiptStageRemoteReceived
	ReceiptStageRemoteDiscarded = operations.ReceiptStageRemoteDiscarded

	RouteP2P       = operations.RouteP2P
	RouteRelay     = operations.RouteRelay
	RouteHybrid    = operations.RouteHybrid
	RouteLANDirect = operations.RouteLANDirect

	OutcomeSuccess    = operations.OutcomeSuccess
	OutcomePartial    = operations.OutcomePartial
	OutcomeFailed     = operations.OutcomeFailed
	OutcomeSuperseded = operations.OutcomeSuperseded
)

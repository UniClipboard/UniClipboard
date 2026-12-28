package delivery

import (
	"iter"

	engineapi "github.com/uniclipboard/unic/engine/api"
)

// Targets is consumed synchronously on the owner.
type Record struct {
	RequestID engineapi.RequestID
	Count     int
	Targets   iter.Seq[Target]
}

type Target struct {
	BackendID      engineapi.PluginID
	TargetKind     engineapi.SyncTargetKind
	TargetID       string
	PeerID         engineapi.DeviceID
	State          engineapi.TargetState
	TransportRoute engineapi.TransportRoute
	ReceiptStage   engineapi.ReceiptStage
	Progress       *engineapi.TransferProgress
	Code           engineapi.Code
	NeedsUpgrade   bool
}

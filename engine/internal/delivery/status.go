package delivery

import (
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
)

// TargetState is how far content got towards one device.
type TargetState string

const (
	TargetQueued      TargetState = "queued"
	TargetSending     TargetState = "sending"
	TargetSent        TargetState = "sent"      // reached delivery stage indicated by ReceiptStage
	TargetDiscarded   TargetState = "discarded" // remote peer cleanly received and discarded under its policy/dedup
	TargetFailed      TargetState = StateFailed
	TargetSuperseded  TargetState = "superseded"  // another submission took priority
	TargetInterrupted TargetState = "interrupted" // in-flight when the instance stopped; never resumed
)

func (t TargetState) Final() bool {
	return t == TargetSent || t == TargetDiscarded || t == TargetFailed || t == TargetSuperseded || t == TargetInterrupted
}

// ReceiptStage records the highest verified delivery stage for one target.
// It never asserts remote OS clipboard writes or user paste.
type ReceiptStage string

const (
	ReceiptStageLocalWritten    ReceiptStage = LocalWritten
	ReceiptStageRelayStored     ReceiptStage = RelayStored
	ReceiptStageRemoteReceived  ReceiptStage = RemoteReceived
	ReceiptStageRemoteDiscarded ReceiptStage = RemoteDiscarded
)

// TransportRoute identifies which transport path carried a target transfer.
type TransportRoute string

const (
	RouteP2P       TransportRoute = "p2p"
	RouteRelay     TransportRoute = "relay"
	RouteHybrid    TransportRoute = "hybrid"
	RouteLANDirect TransportRoute = "lan_direct"
)

// TransferProgress is the in-memory byte/part progress of one target transfer.
// It is never persisted to SQLite and contains no filenames, paths or content.
type TransferProgress struct {
	BytesSent  int64 `json:"bytes_sent"`
	TotalBytes int64 `json:"total_bytes"`
	PartIndex  int   `json:"part_index,omitempty"`
	PartCount  int   `json:"part_count,omitempty"`
}

// TargetStatus is the progress towards one device.
type TargetStatus struct {
	BackendID      ids.Plugin        `json:"backend_id,omitempty"`
	TargetKind     SyncTargetKind    `json:"target_kind,omitempty"`
	TargetID       string            `json:"target_id,omitempty"` // opaque; for a device the DeviceID
	PeerID         ids.Device        `json:"peer_id,omitempty"`   // devices only, kept for older clients
	State          TargetState       `json:"state"`
	TransportRoute TransportRoute    `json:"transport_route,omitempty"`
	ReceiptStage   ReceiptStage      `json:"receipt_stage,omitempty"`
	Progress       *TransferProgress `json:"progress,omitempty"`
	Error          *fault.Error      `json:"error,omitempty"`
}

// Outcome summarizes a finished send.
type Outcome string

const (
	OutcomeSuccess    Outcome = "success"    // every target is sent
	OutcomePartial    Outcome = "partial"    // some sent, some not
	OutcomeFailed     Outcome = "failed"     // none sent
	OutcomeSuperseded Outcome = "superseded" // every target was replaced by newer content
)

package cue

import (
	"math"
	"strings"

	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cue"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

// ReceiveCueMinBytes is the minimum payload size for non-file inbound transfers
// to display the Receive Progress Cue (matches desktopui's 256 KiB threshold).
const ReceiveCueMinBytes = 256 * 1024

// ShouldShowReceiveCue reports whether an active inbound transfer warrants
// displaying the floating Receive Progress Cue.
func ShouldShowReceiveCue(r *engineapi.ReceiveOperation) bool {
	if r == nil || r.State != engineapi.ReceiveReceiving {
		return false
	}
	if r.FileCount > 0 || r.ContentKind == "file" || r.ContentKind == "directory" || r.ContentKind == "mixed" {
		return true
	}
	return r.Progress.TotalBytes >= ReceiveCueMinBytes
}

// ReceiveSnapshotFromOperation converts an engine receive operation and a
// resolved peer display name into a privacy-safe ReceiveSnapshot.
func ReceiveSnapshotFromOperation(op engine.Operation, peerName string) (model.ReceiveSnapshot, bool) {
	if op.Kind != engineapi.OperationReceive || op.Receive == nil {
		return model.ReceiveSnapshot{}, false
	}
	r := op.Receive
	var phase model.ReceivePhase
	switch r.State {
	case engineapi.ReceiveReceiving:
		phase = model.ReceivePhaseReceiving
	case engineapi.ReceiveCommitted:
		phase = model.ReceivePhaseCompleted
	case engineapi.ReceiveFailed:
		phase = model.ReceivePhaseFailed
	default:
		return model.ReceiveSnapshot{}, false
	}
	name := strings.TrimSpace(peerName)
	if name == "" {
		name = string(r.PeerID)
	}
	indet := r.Progress.TotalBytes <= 0
	var frac float32
	if phase == model.ReceivePhaseCompleted {
		frac = 1
	} else if !indet {
		v := float64(r.Progress.BytesReceived) / float64(r.Progress.TotalBytes)
		frac = float32(math.Max(0, math.Min(1, v)))
	}
	return model.ReceiveSnapshot{
		OperationID:     string(op.ID),
		Phase:           phase,
		CancelledByPeer: phase == model.ReceivePhaseFailed && op.Error != nil && op.Error.Code == engineapi.CodeCancelled,
		PeerName:        name,
		ContentKind:     r.ContentKind,
		FileCount:       r.FileCount,
		BytesReceived:   r.Progress.BytesReceived,
		TotalBytes:      r.Progress.TotalBytes,
		Indeterminate:   indet,
		Fraction:        frac,
	}, true
}

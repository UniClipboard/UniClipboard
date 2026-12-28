package cue

import (
	"cmp"
	"math"
	"strings"

	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cue"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

type sendTargetStats struct {
	sentCount      int
	failedCount    int
	cancelledCount int
	bytesSent      int64
	totalBytes     int64
}

func resolveSendTargetLabel(targets []engine.TargetStatus, resolvePeer func(engineapi.DeviceID) string, fallback model.SendNotice) (name string, count int) {
	count = len(targets)
	if count == 0 {
		count = fallback.TargetCount
	}
	name = strings.TrimSpace(fallback.TargetName)
	if count != 1 || len(targets) != 1 {
		return name, max(1, count)
	}
	id := targets[0].PeerID
	if id == "" {
		id = engineapi.DeviceID(targets[0].TargetID)
	}
	if resolvePeer != nil && id != "" {
		if resolved := strings.TrimSpace(resolvePeer(id)); resolved != "" {
			name = resolved
		}
	}
	if name == "" {
		name = string(id)
	}
	return name, 1
}

func aggregateSendTargets(targets []engine.TargetStatus) sendTargetStats {
	var stats sendTargetStats
	var rawSent int64
	for _, t := range targets {
		switch t.State {
		case engineapi.TargetSent:
			stats.sentCount++
		case engineapi.TargetFailed, engineapi.TargetInterrupted, engineapi.TargetDiscarded:
			stats.failedCount++
			if t.Error != nil && t.Error.Code == engineapi.CodeCancelled {
				stats.cancelledCount++
			}
		}
		if t.Progress == nil {
			continue
		}
		if t.Progress.TotalBytes > 0 {
			stats.totalBytes += t.Progress.TotalBytes
			if t.State == engineapi.TargetSent {
				stats.bytesSent += t.Progress.TotalBytes
			} else {
				stats.bytesSent += min(max(0, t.Progress.BytesSent), t.Progress.TotalBytes)
			}
		} else if t.Progress.BytesSent > 0 {
			rawSent += t.Progress.BytesSent
		}
	}
	if stats.totalBytes == 0 && rawSent > 0 {
		stats.bytesSent = rawSent
	}
	return stats
}

func resolveSendPhase(op engine.Operation, stats sendTargetStats) (model.SendPhase, bool) {
	if !op.Done() {
		return model.SendPhaseSending, true
	}
	switch op.Outcome {
	case engineapi.OutcomeSuccess:
		return model.SendPhaseCompleted, true
	case engineapi.OutcomePartial:
		return model.SendPhasePartial, true
	case engineapi.OutcomeSuperseded:
		return model.SendPhaseNone, false
	default:
		if (op.Error != nil && op.Error.Code == engineapi.CodeCancelled) ||
			(stats.failedCount > 0 && stats.failedCount == stats.cancelledCount && stats.sentCount == 0) {
			return model.SendPhaseNone, false
		}
		if stats.sentCount > 0 && stats.failedCount > 0 {
			return model.SendPhasePartial, true
		}
		return model.SendPhaseFailed, true
	}
}

// SendSnapshotFromOperation converts an engine send operation into a
// privacy-safe SendSnapshot. Returns false for non-send, superseded, or
// user-cancelled operations.
func SendSnapshotFromOperation(op engine.Operation, resolvePeer func(engineapi.DeviceID) string, fallback model.SendNotice) (model.SendSnapshot, bool) {
	if op.Kind != engineapi.OperationSend {
		return model.SendSnapshot{}, false
	}

	targetName, targetCount := resolveSendTargetLabel(op.Targets, resolvePeer, fallback)
	stats := aggregateSendTargets(op.Targets)
	phase, ok := resolveSendPhase(op, stats)
	if !ok {
		return model.SendSnapshot{}, false
	}

	indet := stats.totalBytes <= 0
	var frac float32
	if phase == model.SendPhaseCompleted {
		frac = 1
		indet = false
	} else if !indet {
		v := float64(stats.bytesSent) / float64(stats.totalBytes)
		frac = float32(math.Max(0, math.Min(1, v)))
	}

	return model.SendSnapshot{
		OperationID:   cmp.Or(string(op.ID), fallback.OperationID),
		RequestID:     cmp.Or(string(op.RequestID), fallback.RequestID),
		Phase:         phase,
		TargetName:    targetName,
		TargetCount:   targetCount,
		SentCount:     stats.sentCount,
		FailedCount:   stats.failedCount,
		BytesSent:     stats.bytesSent,
		TotalBytes:    stats.totalBytes,
		Indeterminate: indet,
		Fraction:      frac,
	}, true
}

// SendSnapshotFromNotice builds an initial indeterminate sending snapshot when
// the operation record has not yet materialized.
func SendSnapshotFromNotice(notice model.SendNotice) model.SendSnapshot {
	return model.SendSnapshot{
		OperationID:   notice.OperationID,
		RequestID:     notice.RequestID,
		Phase:         model.SendPhaseSending,
		TargetName:    strings.TrimSpace(notice.TargetName),
		TargetCount:   max(1, notice.TargetCount),
		Indeterminate: true,
	}
}

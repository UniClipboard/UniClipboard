package cue

import (
	"cmp"
	"fmt"
	"math"
	"strings"

	"github.com/uniclipboard/unic/app/desktop/internal/cuehelper"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
)

// SendPhase describes the lifecycle phase of a send-progress Cue.
type SendPhase uint8

const (
	SendPhaseNone SendPhase = iota
	SendPhaseSending
	SendPhaseCompleted
	SendPhasePartial
	SendPhaseFailed
)

// SendSnapshot is the immutable, privacy-safe view model of an outbound
// transfer shown in the Floating Pill. It never contains filenames, paths,
// clipboard text, or device addresses.
type SendSnapshot struct {
	OperationID   string
	RequestID     string
	Phase         SendPhase
	TargetName    string
	TargetCount   int
	SentCount     int
	FailedCount   int
	BytesSent     int64
	TotalBytes    int64
	Indeterminate bool
	Fraction      float32
}

type sendTargetStats struct {
	sentCount      int
	failedCount    int
	cancelledCount int
	bytesSent      int64
	totalBytes     int64
}

func resolveSendTargetLabel(targets []engine.TargetStatus, resolvePeer func(engineapi.DeviceID) string, fallback cuehelper.SendNotice) (name string, count int) {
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

func resolveSendPhase(op engine.Operation, stats sendTargetStats) (SendPhase, bool) {
	if !op.Done() {
		return SendPhaseSending, true
	}
	switch op.Outcome {
	case engineapi.OutcomeSuccess:
		return SendPhaseCompleted, true
	case engineapi.OutcomePartial:
		return SendPhasePartial, true
	case engineapi.OutcomeSuperseded:
		return SendPhaseNone, false
	default:
		if (op.Error != nil && op.Error.Code == engineapi.CodeCancelled) ||
			(stats.failedCount > 0 && stats.failedCount == stats.cancelledCount && stats.sentCount == 0) {
			return SendPhaseNone, false
		}
		if stats.sentCount > 0 && stats.failedCount > 0 {
			return SendPhasePartial, true
		}
		return SendPhaseFailed, true
	}
}

// SendSnapshotFromOperation converts an engine send operation into a
// privacy-safe SendSnapshot. Returns false for non-send, superseded, or
// user-cancelled operations.
func SendSnapshotFromOperation(op engine.Operation, resolvePeer func(engineapi.DeviceID) string, fallback cuehelper.SendNotice) (SendSnapshot, bool) {
	if op.Kind != engineapi.OperationSend {
		return SendSnapshot{}, false
	}

	targetName, targetCount := resolveSendTargetLabel(op.Targets, resolvePeer, fallback)
	stats := aggregateSendTargets(op.Targets)
	phase, ok := resolveSendPhase(op, stats)
	if !ok {
		return SendSnapshot{}, false
	}

	indet := stats.totalBytes <= 0
	var frac float32
	if phase == SendPhaseCompleted {
		frac = 1
		indet = false
	} else if !indet {
		v := float64(stats.bytesSent) / float64(stats.totalBytes)
		frac = float32(math.Max(0, math.Min(1, v)))
	}

	return SendSnapshot{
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
func SendSnapshotFromNotice(notice cuehelper.SendNotice) SendSnapshot {
	return SendSnapshot{
		OperationID:   notice.OperationID,
		RequestID:     notice.RequestID,
		Phase:         SendPhaseSending,
		TargetName:    strings.TrimSpace(notice.TargetName),
		TargetCount:   max(1, notice.TargetCount),
		Indeterminate: true,
	}
}

func formatSendTitle(lang string, s *SendSnapshot) string {
	if s == nil {
		return ""
	}
	tr := func(src string) string { return i18n.Translate(lang, src) }
	switch s.Phase {
	case SendPhaseCompleted:
		if s.TargetCount > 1 {
			return fmt.Sprintf(tr("已发送到 %d 台设备"), s.TargetCount)
		}
		if s.TargetName != "" {
			return fmt.Sprintf(tr("已发送到 %s"), s.TargetName)
		}
		return tr("已发送")
	case SendPhasePartial:
		return tr("部分发送")
	case SendPhaseFailed:
		return tr("发送失败")
	default:
		if s.TargetCount > 1 {
			return fmt.Sprintf(tr("正在发送到 %d 台设备"), s.TargetCount)
		}
		if s.TargetName != "" {
			return fmt.Sprintf(tr("正在发送到 %s"), s.TargetName)
		}
		return tr("正在发送…")
	}
}

func formatSendBadgeText(lang string, s *SendSnapshot) string {
	if s == nil {
		return ""
	}
	tr := func(src string) string { return i18n.Translate(lang, src) }
	switch s.Phase {
	case SendPhaseCompleted:
		return tr("已发送")
	case SendPhasePartial:
		if s.TargetCount > 0 {
			return fmt.Sprintf("%d/%d", s.SentCount, s.TargetCount)
		}
		return tr("部分发送")
	case SendPhaseFailed:
		return tr("失败")
	default:
		if s.Indeterminate {
			return tr("传输中…")
		}
		return fmt.Sprintf("%d%%", int(math.Round(float64(s.Fraction)*100)))
	}
}

func formatSendBytesText(lang string, s *SendSnapshot) string {
	if s == nil {
		return ""
	}
	tr := func(src string) string { return i18n.Translate(lang, src) }
	switch s.Phase {
	case SendPhaseCompleted:
		if s.TotalBytes > 0 {
			return humanBytes(s.TotalBytes)
		}
		if s.BytesSent > 0 {
			return humanBytes(s.BytesSent)
		}
		return ""
	case SendPhasePartial, SendPhaseFailed:
		if s.TotalBytes > 0 {
			return fmt.Sprintf("%s / %s", humanBytes(s.BytesSent), humanBytes(s.TotalBytes))
		}
		if s.BytesSent > 0 {
			return fmt.Sprintf(tr("已发送 %s"), humanBytes(s.BytesSent))
		}
		return ""
	default:
		if s.Indeterminate {
			if s.BytesSent > 0 {
				return fmt.Sprintf(tr("已发送 %s"), humanBytes(s.BytesSent))
			}
			return tr("正在发送…")
		}
		return fmt.Sprintf("%s / %s", humanBytes(s.BytesSent), humanBytes(s.TotalBytes))
	}
}

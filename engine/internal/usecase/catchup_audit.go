package usecase

import (
	"time"

	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/internal/audit"
)

func (e *Node) logReconnectCatchup(result string, elapsed time.Duration) {
	result = audit.ReconnectCatchupResult(result)
	if e.log == nil || result == "" {
		return
	}
	e.log.Debug("sync.reconnect_catchup", "result", result, "duration_ms", max(0, elapsed.Milliseconds()))
}

func (e *Node) auditCatchupDecision(peer ids.Device, result string) string {
	return observability.Catchup(e.audit, string(peer), result)
}

func (e *Node) auditCatchupReceiveDedup(traceID string) {
	if traceID == "" {
		return
	}
	e.audit.AppendStep(traceID, audit.StepRecord{
		Stage:      audit.StageCapture,
		Type:       audit.StepReceiveDedup,
		Status:     audit.StepSkipped,
		ReasonCode: audit.ReasonDeduplicated,
		Meta:       &audit.StepMeta{Trigger: audit.TriggerReconnectCatchup},
	})
}

func (e *Node) auditCatchupApplyDeferred(traceID, reason string) {
	observability.DeferCatchup(e.audit, traceID, reason)
}

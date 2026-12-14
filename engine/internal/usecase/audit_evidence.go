package usecase

import "github.com/uniclipboard/unic/internal/audit"

func (e *Node) auditGeneration() int64 { return e.obs.Generation() }

func (e *Node) auditDeviceChange(generation int64, step audit.StepType, deviceID, bindingID, backendID string) {
	e.obs.RecordDeviceChange(generation, step, deviceID, bindingID, backendID)
}

func (e *Node) auditChannelChange(generation int64, step audit.StepType, channelID, backendID string) {
	e.obs.RecordChannelChange(generation, step, channelID, backendID)
}

func (e *Node) auditHistoryRemoval(traceID, reason string) {
	e.obs.RecordHistoryRemoval(traceID, reason)
}

func (e *Node) auditHistoryCleanup(generation int64, removed int, reason string) {
	e.obs.RecordHistoryCleanup(generation, removed, reason)
}

func (e *Node) auditExpiredHistory(generation int64, historyIDs []string) {
	e.obs.RecordExpiredHistory(generation, historyIDs)
}

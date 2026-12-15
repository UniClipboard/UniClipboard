package delivery

import (
	"cmp"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/internal/store"
)

// Registration guarantees a unique key per target. Project only persistent
// fields while the live targets are stable, never their byte progress.
func SyncTargetUpdates(targets []operations.TargetStatus, nowMs int64) []store.TargetSync {
	updates := make([]store.TargetSync, 0, len(targets))
	for _, t := range targets {
		t.TargetID = cmp.Or(t.TargetID, string(t.PeerID))
		if t.TargetKind == "" && t.PeerID != "" {
			t.TargetKind = api.TargetDevice
		}
		if t.BackendID == "" || t.TargetID == "" {
			continue
		}
		rec := store.TargetSync{
			BackendID: string(t.BackendID), TargetKind: string(t.TargetKind), TargetID: t.TargetID,
			State: string(t.State), ReceiptStage: string(t.ReceiptStage), TransportRoute: string(t.TransportRoute),
			UpdatedMs: nowMs,
		}
		if t.Error != nil {
			rec.ErrorCode = string(t.Error.Code)
		}
		updates = append(updates, rec)
	}
	return updates
}

func mergeSyncTargets(previous, updates []store.TargetSync) []store.TargetSync {
	if len(previous) == 0 {
		return updates
	}
	index := make(map[key]int, len(previous))
	for i, t := range previous {
		index[key{api.PluginID(t.BackendID), api.SyncTargetKind(t.TargetKind), t.TargetID}] = i
	}
	for _, t := range updates {
		key := key{api.PluginID(t.BackendID), api.SyncTargetKind(t.TargetKind), t.TargetID}
		if i, ok := index[key]; ok {
			previous[i] = t
		} else {
			previous = append(previous, t)
		}
	}
	return previous
}

var queuedResultStates = [...]struct {
	state                 api.HistorySyncState
	pending, sent, failed bool
}{
	Queued:     {api.HistorySyncPending, true, false, false},
	Sending:    {api.HistorySyncPending, true, false, false},
	Sent:       {api.HistorySyncSent, false, true, false},
	Partial:    {api.HistorySyncPartial, false, true, true},
	Failed:     {api.HistorySyncFailed, false, false, true},
	Superseded: {api.HistorySyncFailed, false, false, true},
}

// summarize groups the merged targets once. History treats a fully
// superseded backend as failed and a skipped backend as a partial success
// only if some other backend actually sent content.
func summarize(backends map[string]store.BackendSync, targets []store.TargetSync) api.HistorySyncState {
	type summary struct {
		counts     Counts
		firstError string
	}
	byBackend := make(map[string]summary, len(backends))
	for _, t := range targets {
		s := byBackend[t.BackendID]
		state := targetResult(api.TargetState(t.State))
		s.counts[state]++
		if s.firstError == "" && (state == Failed || state == Superseded) {
			s.firstError = t.ErrorCode
		}
		byBackend[t.BackendID] = s
	}
	var pending, sent, failed, skipped bool
	for id, b := range backends {
		state := api.HistorySyncNotRequested
		switch api.BackendDisposition(b.Disposition) {
		case api.BackendFailed:
			state, failed = api.HistorySyncFailed, true
		case api.BackendPolicyFiltered, api.BackendAutoFileTooLarge:
			skipped = true
		case api.BackendQueued:
			s, found := byBackend[id]
			b.ErrorCode = s.firstError
			if !found {
				state, failed = api.HistorySyncFailed, true
				break
			}
			r := queuedResultStates[s.counts.Result()]
			state = r.state
			pending, sent, failed = pending || r.pending, sent || r.sent, failed || r.failed
		}
		b.State = string(state)
		backends[id] = b
	}
	switch {
	case pending:
		return api.HistorySyncPending
	case sent && (failed || skipped):
		return api.HistorySyncPartial
	case sent:
		return api.HistorySyncSent
	case failed:
		return api.HistorySyncFailed
	default:
		return api.HistorySyncNotRequested
	}
}

// SummaryForHistory applies the attempted backends to the previous snapshot.
// Retrying one target must preserve results for all the other devices.
func SummaryForHistory(item store.HistoryItem, results []operations.BackendSubmissionResult, updates []store.TargetSync) (api.HistorySyncState, map[string]store.BackendSync) {
	backends := item.BackendStates
	if backends == nil {
		backends = make(map[string]store.BackendSync, len(results))
	}
	for _, r := range results {
		b := store.BackendSync{Disposition: string(r.Disposition)}
		if r.Disposition == api.BackendFailed && r.Error != nil {
			b.ErrorCode = string(r.Error.Code)
		}
		backends[string(r.BackendID)] = b
	}
	return summarize(backends, mergeSyncTargets(item.SyncTargets, updates)), backends
}

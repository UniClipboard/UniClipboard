package history

import (
	"sort"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/sourceapp"
)

// ProjectItem builds the public-ready metadata projection of a stored record,
// including live cache availability for each part.
func (h *Records) ProjectItem(it store.HistoryItem) api.HistoryItem {
	out := api.HistoryItem{
		ID: api.HistoryID(it.ID), Revision: it.Revision, Kind: api.HistoryKind(it.Kind),
		Origin:            api.HistoryOrigin{Kind: api.HistoryOriginKind(it.OriginKind), DeviceID: api.DeviceID(it.DeviceID), PluginID: api.PluginID(it.PluginID)},
		SourceApplication: sourceapp.Decode(it.SourceApplication),
		CreatedAtMs:       it.CreatedMs, LastSeenAtMs: it.LastSeenMs, UpdatedAtMs: it.UpdatedMs, LastUsedAtMs: it.LastUsedMs, ExpiresAtMs: it.ExpiresMs,
		Tags: append([]string{}, it.Tags...), TotalBytes: it.TotalBytes, SyncState: api.HistorySyncState(it.SyncState),
		Parts:             make([]api.HistoryPartSummary, len(it.Parts)),
		BackendSyncStates: make([]api.HistoryBackendSyncState, 0, len(it.BackendStates)),
		SyncTargets:       make([]api.HistoryTargetSyncState, 0, len(it.SyncTargets)),
	}
	for b, st := range it.BackendStates {
		out.BackendSyncStates = append(out.BackendSyncStates, api.HistoryBackendSyncState{
			BackendID: api.PluginID(b), State: api.HistorySyncState(st.State), Disposition: api.BackendDisposition(st.Disposition), ErrorCode: api.Code(st.ErrorCode),
		})
	}
	sort.Slice(out.BackendSyncStates, func(i, j int) bool { return out.BackendSyncStates[i].BackendID < out.BackendSyncStates[j].BackendID })
	for _, t := range it.SyncTargets {
		item := api.HistoryTargetSyncState{
			BackendID: api.PluginID(t.BackendID), TargetKind: api.SyncTargetKind(t.TargetKind), TargetID: t.TargetID,
			State: api.TargetState(t.State), ReceiptStage: api.ReceiptStage(t.ReceiptStage), TransportRoute: api.TransportRoute(t.TransportRoute),
			ErrorCode: api.Code(t.ErrorCode), UpdatedAtMs: t.UpdatedMs,
		}
		if item.TargetKind == api.TargetDevice && item.TargetID != "" {
			item.PeerID = api.DeviceID(item.TargetID)
		}
		out.SyncTargets = append(out.SyncTargets, item)
	}
	for i, p := range it.Parts {
		k := api.PartRepresentation
		if p.Kind == "file" {
			k = api.PartFile
		}
		out.Parts[i] = api.HistoryPartSummary{Available: h.PartAvailable(p.Ref), Kind: k, MIME: p.MIME, Size: p.Size}
	}
	return out
}

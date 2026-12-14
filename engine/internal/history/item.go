package history

import (
	"sort"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/sourceapp"
)

type Origin struct {
	Kind     OriginKind
	DeviceID ids.Device
	PluginID api.PluginID
}

type PartSummary struct {
	Available bool
	Kind      content.PartKind
	MIME      string
	Size      int64
}

type BackendSyncState struct {
	BackendID   api.PluginID
	State       string
	Disposition api.BackendDisposition
	ErrorCode   fault.Code
}

type TargetSyncState struct {
	BackendID      api.PluginID
	TargetKind     api.SyncTargetKind
	TargetID       string
	PeerID         ids.Device
	State          string
	ReceiptStage   string
	TransportRoute string
	ErrorCode      fault.Code
	UpdatedAtMs    int64
}

type Item struct {
	ID                string
	Revision          uint64
	Kind              Kind
	Origin            Origin
	SourceApplication *sourceapp.Application
	CreatedAtMs       int64
	UpdatedAtMs       int64
	LastUsedAtMs      int64
	ExpiresAtMs       int64
	Tags              []string
	Parts             []PartSummary
	TotalBytes        int64
	SyncState         string
	BackendSyncStates []BackendSyncState
	SyncTargets       []TargetSyncState
}

// ProjectItem builds the public-ready metadata projection of a stored record,
// including live cache availability for each part.
func (h *Records) ProjectItem(it store.HistoryItem) Item {
	out := Item{
		ID: it.ID, Revision: it.Revision, Kind: Kind(it.Kind),
		Origin:            Origin{Kind: OriginKind(it.OriginKind), DeviceID: ids.Device(it.DeviceID), PluginID: api.PluginID(it.PluginID)},
		SourceApplication: sourceapp.Decode(it.SourceApplication),
		CreatedAtMs:       it.CreatedMs, UpdatedAtMs: it.UpdatedMs, LastUsedAtMs: it.LastUsedMs, ExpiresAtMs: it.ExpiresMs,
		Tags: append([]string{}, it.Tags...), TotalBytes: it.TotalBytes, SyncState: it.SyncState,
		Parts:             make([]PartSummary, len(it.Parts)),
		BackendSyncStates: make([]BackendSyncState, 0, len(it.BackendStates)),
		SyncTargets:       make([]TargetSyncState, 0, len(it.SyncTargets)),
	}
	for b, st := range it.BackendStates {
		out.BackendSyncStates = append(out.BackendSyncStates, BackendSyncState{
			BackendID: api.PluginID(b), State: st.State, Disposition: api.BackendDisposition(st.Disposition), ErrorCode: fault.Code(st.ErrorCode),
		})
	}
	sort.Slice(out.BackendSyncStates, func(i, j int) bool { return out.BackendSyncStates[i].BackendID < out.BackendSyncStates[j].BackendID })
	for _, t := range it.SyncTargets {
		item := TargetSyncState{
			BackendID: api.PluginID(t.BackendID), TargetKind: api.SyncTargetKind(t.TargetKind), TargetID: t.TargetID,
			State: t.State, ReceiptStage: t.ReceiptStage, TransportRoute: t.TransportRoute,
			ErrorCode: fault.Code(t.ErrorCode), UpdatedAtMs: t.UpdatedMs,
		}
		if item.TargetKind == api.TargetDevice && item.TargetID != "" {
			item.PeerID = ids.Device(item.TargetID)
		}
		out.SyncTargets = append(out.SyncTargets, item)
	}
	for i, p := range it.Parts {
		k := content.PartRepresentation
		if p.Kind == "file" {
			k = content.PartFile
		}
		out.Parts[i] = PartSummary{Available: h.PartAvailable(p.Ref), Kind: k, MIME: p.MIME, Size: p.Size}
	}
	return out
}

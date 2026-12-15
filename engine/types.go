package engine

import (
	"maps"
	"slices"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/operations"
	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
	"github.com/uniclipboard/unic/engine/internal/submission"
)

// Settings retains the SDK Validate method and its public error type.
type Settings api.Settings

// SettingsState is the effective settings and their revision.
type SettingsState struct {
	Revision uint64   `json:"revision,string"`
	Value    Settings `json:"value"`
}

// UpdateSettingsRequest replaces the settings as a whole. ExpectedRevision
// must be the revision the caller based Value on.
type UpdateSettingsRequest struct {
	ExpectedRevision uint64
	Value            Settings
}

const (
	MimeText = content.MimeText
	MimeHTML = content.MimeHTML
	MimePNG  = content.MimePNG
	MimeTIFF = content.MimeTIFF
	MimeJPEG = content.MimeJPEG
	MimeWebP = content.MimeWebP
	MimeGIF  = content.MimeGIF
	MimeHEIC = content.MimeHEIC
	MimeHEIF = content.MimeHEIF
)

// Operation tracks an asynchronous request. It never contains the code or the
// address that started it.
type Operation struct {
	ID          api.OperationID    `json:"id"`
	RequestID   api.RequestID      `json:"request_id"`
	Kind        api.OperationKind  `json:"kind"`
	HistoryID   api.HistoryID      `json:"history_id,omitempty"`
	CreatedAtMs int64              `json:"created_at_ms"`
	UpdatedAtMs int64              `json:"updated_at_ms"`
	Phase       api.Phase          `json:"phase"`
	Pairing     *api.PairingResult `json:"pairing,omitempty"`
	Error       *Error             `json:"error,omitempty"`
	// Send operations only:
	Targets []TargetStatus `json:"targets,omitempty"`
	Outcome api.Outcome    `json:"outcome,omitempty"`
	// Receive operations only:
	Receive *api.ReceiveOperation `json:"receive,omitempty"`
}

// TargetStatus is the progress towards one device.
type TargetStatus struct {
	BackendID      api.PluginID          `json:"backend_id,omitempty"`
	TargetKind     api.SyncTargetKind    `json:"target_kind,omitempty"`
	TargetID       string                `json:"target_id,omitempty"` // opaque; for a device the DeviceID
	PeerID         api.DeviceID          `json:"peer_id,omitempty"`   // devices only, kept for older clients
	State          api.TargetState       `json:"state"`
	TransportRoute api.TransportRoute    `json:"transport_route,omitempty"`
	ReceiptStage   api.ReceiptStage      `json:"receipt_stage,omitempty"`
	Progress       *api.TransferProgress `json:"progress,omitempty"`
	Error          *Error                `json:"error,omitempty"`
}

// State is a consistent, secret-free snapshot.
type State struct {
	InstanceID   api.InstanceID        `json:"instance_id"`
	Revision     uint64                `json:"revision,string"`
	Lifecycle    api.Lifecycle         `json:"lifecycle"`
	Runtime      api.RuntimeState      `json:"runtime"`
	Self         api.Self              `json:"self"`
	Settings     SettingsState         `json:"settings"`
	Capabilities api.Capabilities      `json:"capabilities"`
	Devices      []api.Device          `json:"devices"`
	PairingCode  api.PairingCodeState  `json:"pairing_code"`
	Operations   []Operation           `json:"operations"`
	Received     []api.ReceivedContent `json:"received"`
	// HistoryRevision is the persisted revision of the history collection.
	HistoryRevision uint64 `json:"history_revision,string"`
	// ActiveApply is the application in progress, if any. Only one at a time.
	ActiveApply *api.ActiveApply `json:"active_apply,omitempty"`
}

// SubmissionResult is a snapshot without content. Phase is committed only
// when processing finished and the result was accepted; whether anything was
// sent is SyncDisposition's business, not Error's.
type SubmissionResult struct {
	Stage           string              `json:"stage,omitempty"`
	RequestID       api.RequestID       `json:"request_id"`
	Phase           api.SubmissionPhase `json:"phase"`
	ItemID          api.ItemID          `json:"item_id"`
	HistoryID       api.HistoryID       `json:"history_id,omitempty"`
	SyncDisposition api.SyncDisposition `json:"sync_disposition,omitempty"`
	OperationID     api.OperationID     `json:"operation_id,omitempty"`
	// BackendResults has one entry per backend the commit was offered to,
	// sorted by ID. A queued aggregate does not mean every backend queued.
	BackendResults []BackendSubmissionResult `json:"backend_results,omitempty"`
	SyncError      *Error                    `json:"sync_error,omitempty"`
	Error          *Error                    `json:"error,omitempty"`
}

// DefaultBackendPolicy allows everything.
func DefaultBackendPolicy() api.BackendSyncPolicy {
	return syncpolicy.DefaultBackendPolicy()
}

// Done reports whether the operation reached a final phase.
func (o Operation) Done() bool {
	return operations.Operation{Phase: o.Phase}.Done()
}

func clonePtr[T any](src *T) *T {
	if src == nil {
		return nil
	}
	return new(*src)
}

func cloneState(s State) State {
	s.Settings.Value.BackendPolicies = maps.Clone(s.Settings.Value.BackendPolicies)
	s.Settings.Value.History.ExcludedTags = slices.Clone(s.Settings.Value.History.ExcludedTags)
	s.Capabilities.CoreFormats = slices.Clone(s.Capabilities.CoreFormats)
	s.Capabilities.Restrictions = slices.Clone(s.Capabilities.Restrictions)
	s.Capabilities.Host.ReadFormats = slices.Clone(s.Capabilities.Host.ReadFormats)
	s.Capabilities.Host.WriteFormats = slices.Clone(s.Capabilities.Host.WriteFormats)
	s.Capabilities.Effective.ReadFormats = slices.Clone(s.Capabilities.Effective.ReadFormats)
	s.Capabilities.Effective.WriteFormats = slices.Clone(s.Capabilities.Effective.WriteFormats)
	s.Devices = convertList(s.Devices, func(d api.Device) api.Device {
		d.Bindings = slices.Clone(d.Bindings)
		d.Info = clonePtr(d.Info)
		d.SyncCompatibility = clonePtr(d.SyncCompatibility)
		return d
	})
	s.ActiveApply = clonePtr(s.ActiveApply)
	s.Received = convertList(s.Received, func(r api.ReceivedContent) api.ReceivedContent {
		r.Content = content.CloneDescriptor(r.Content)
		return r
	})
	s.Operations = convertList(s.Operations, func(o Operation) Operation {
		o.Pairing = clonePtr(o.Pairing)
		o.Error = clonePtr(o.Error)
		o.Receive = clonePtr(o.Receive)
		o.Targets = convertList(o.Targets, func(t TargetStatus) TargetStatus {
			t.Progress = clonePtr(t.Progress)
			t.Error = clonePtr(t.Error)
			return t
		})
		return o
	})
	return s
}

func inSubmitRequest(v api.SubmitRequest) submission.SubmitRequest {
	return submission.SubmitRequest{
		RequestID:  v.RequestID,
		LeaseID:    v.LeaseID,
		Origin:     v.Origin,
		BackendIDs: slices.Clone(v.BackendIDs),
		DeviceIDs:  slices.Clone(v.DeviceIDs),
	}
}

func outOperation(v operations.Operation) Operation {
	return Operation{
		ID:          v.ID,
		RequestID:   v.RequestID,
		Kind:        v.Kind,
		HistoryID:   v.HistoryID,
		CreatedAtMs: v.CreatedAtMs,
		UpdatedAtMs: v.UpdatedAtMs,
		Phase:       v.Phase,
		Pairing:     v.Pairing,
		Error:       outError(v.Error),
		Targets:     convertList(v.Targets, outTargetStatus),
		Outcome:     v.Outcome,
		Receive:     v.Receive,
	}
}

func outSubmissionResult(v operations.SubmissionResult) SubmissionResult {
	return SubmissionResult{
		Stage:           v.Stage,
		RequestID:       v.RequestID,
		Phase:           v.Phase,
		ItemID:          v.ItemID,
		HistoryID:       v.HistoryID,
		SyncDisposition: v.SyncDisposition,
		OperationID:     v.OperationID,
		BackendResults:  convertList(v.BackendResults, outBackendSubmissionResult),
		SyncError:       outError(v.SyncError),
		Error:           outError(v.Error),
	}
}

func outTargetStatus(v operations.TargetStatus) TargetStatus {
	return TargetStatus{
		BackendID:      v.BackendID,
		TargetKind:     v.TargetKind,
		TargetID:       v.TargetID,
		PeerID:         v.PeerID,
		State:          v.State,
		TransportRoute: v.TransportRoute,
		ReceiptStage:   v.ReceiptStage,
		Progress:       v.Progress,
		Error:          outError(v.Error),
	}
}

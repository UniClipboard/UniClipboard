package engine

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/operations"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
)

type PairCandidateRequest struct {
	RequestID api.RequestID
	DeviceID  string
	BackendID api.PluginID
}

type RenameChannelRequest struct {
	ID               string
	ExpectedRevision int64
	Name             string
}

type SetChannelEnabledRequest struct {
	ID               string
	ExpectedRevision int64
	Enabled          bool
}

type SetChannelAutoApplyRequest struct {
	ID               string
	ExpectedRevision int64
	AutoApply        bool
}

type RemoveChannelRequest struct {
	ID               string
	ExpectedRevision int64
}

// PairChannelRequest chooses a provider instance and its six-digit code.
// An empty code explicitly resumes the instance's existing provider pairing.
type PairChannelRequest struct {
	BackendID api.PluginID
	Code      string
}

// RenameDeviceRequest sets the user's name for a device; "" clears it.
type RenameDeviceRequest struct {
	ID               string
	ExpectedRevision int64
	Name             string
}

// TrustDeviceRequest approves a pending device. The user must have compared
// the fingerprint on both screens, and the request carries the value they saw:
// if the device changed meanwhile it no longer matches.
type TrustDeviceRequest struct {
	ID                  string
	ExpectedRevision    int64
	ExpectedFingerprint string
}

// SetBindingSyncRequest pauses or resumes content sync on one path.
type SetBindingSyncRequest struct {
	ID               string
	ExpectedRevision int64
	Enabled          bool
}

// SetBindingPolicyRequest updates per-type sync directions on one path.
// It affects only subsequent new automatic sends and receives.
type SetBindingPolicyRequest struct {
	ID               string
	ExpectedRevision int64
	Policy           api.BindingSyncPolicy
}

// UpdateBindingRequest atomically updates sync_enabled and/or policy on one path.
type UpdateBindingRequest struct {
	ID               string
	ExpectedRevision int64
	Enabled          *bool
	Policy           *api.BindingSyncPolicy
}

// UnpairDeviceRequest ends trust in a device and removes every path to it.
type UnpairDeviceRequest struct {
	ID               string
	ExpectedRevision int64
}

// ListCandidates lists the devices vouched for, ignored ones included (marked).
func (e *Engine) ListCandidates(ctx context.Context) ([]api.Candidate, error) {
	return admitVal(ctx, e, lifecycle.AdmitQuery, func() ([]api.Candidate, error) {
		return e.dev.ListCandidates()
	})
}

// IgnoreCandidate hides a candidate for good (until restored). Restoring is
// ignored=false.
func (e *Engine) IgnoreCandidate(ctx context.Context, deviceID string, ignored bool) error {
	return e.admitErr(ctx, lifecycle.AdmitHistoryMutate, func() error {
		return e.dev.IgnoreCandidate(deviceID, ignored)
	})
}

// PairCandidate asks to pair with a candidate: one attempt now, and while the
// device is away more attempts for 24 hours. The device is not trusted by this;
// it shows up as any new device would and both sides still approve it.
func (e *Engine) PairCandidate(ctx context.Context, req PairCandidateRequest) (api.OperationID, error) {
	result, err := e.dev.PairCandidate(ctx, req.RequestID, req.DeviceID, req.BackendID)
	return result, publicError(err)
}

// PairChannel pairs through the selected provider and records its private group
// context. Retrying an existing group preserves the user's channel settings.
func (e *Engine) PairChannel(ctx context.Context, req PairChannelRequest) (api.Channel, error) {
	result, err := e.dev.PairChannel(ctx, req.BackendID, req.Code)
	return result, publicError(err)
}

func (e *Engine) AddChannel(ctx context.Context, req api.AddChannelRequest) (api.Channel, error) {
	return admitVal(ctx, e, lifecycle.AdmitHistoryMutate, func() (api.Channel, error) {
		return e.dev.AddChannel(req, e.obs.Generation(), false)
	})
}

// EnsureDefaultChannel registers a manifest default unless explicitly removed.
// A previously disabled channel is left unchanged.
func (e *Engine) EnsureDefaultChannel(ctx context.Context, req api.AddChannelRequest) error {
	return e.admitErr(ctx, lifecycle.AdmitHistoryMutate, func() error {
		_, err := e.dev.AddChannel(req, e.obs.Generation(), true)
		return err
	})
}

func (e *Engine) ListChannels(ctx context.Context) ([]api.Channel, error) {
	return admitVal(ctx, e, lifecycle.AdmitQuery, func() ([]api.Channel, error) {
		return e.dev.ListChannels()
	})
}

func (e *Engine) GetChannel(ctx context.Context, id string) (api.Channel, error) {
	return admitVal(ctx, e, lifecycle.AdmitQuery, func() (api.Channel, error) {
		return e.dev.GetChannel(id)
	})
}

// ListPeers is the mixed list users see: devices first, then channels, each
// oldest first. Callers that need the difference read Kind.
func (e *Engine) ListPeers(ctx context.Context) ([]api.Peer, error) {
	return admitVal(ctx, e, lifecycle.AdmitQuery, func() ([]api.Peer, error) {
		return e.dev.ListPeers()
	})
}

func (e *Engine) RenameChannel(ctx context.Context, req RenameChannelRequest) (api.Channel, error) {
	return admitVal(ctx, e, lifecycle.AdmitHistoryMutate, func() (api.Channel, error) {
		return e.dev.RenameChannel(req.ID, req.ExpectedRevision, req.Name)
	})
}

// SetChannelEnabled pauses or resumes the channel. Once it returns, the
// channel is no longer offered to the backend.
func (e *Engine) SetChannelEnabled(ctx context.Context, req SetChannelEnabledRequest) (api.Channel, error) {
	return admitVal(ctx, e, lifecycle.AdmitHistoryMutate, func() (api.Channel, error) {
		return e.dev.SetChannelEnabled(req.ID, req.ExpectedRevision, req.Enabled)
	})
}

func (e *Engine) SetChannelAutoApply(ctx context.Context, req SetChannelAutoApplyRequest) (api.Channel, error) {
	return admitVal(ctx, e, lifecycle.AdmitHistoryMutate, func() (api.Channel, error) {
		return e.dev.SetChannelAutoApply(req.ID, req.ExpectedRevision, req.AutoApply)
	})
}

// RemoveChannel removes the channel. The channel is disabled first, so nothing
// more is sent. If the backend can leave the remote group it does so before
// the record is deleted; a failure keeps the record, so a later retry still
// can. Without remote revocation, removal is local only.
func (e *Engine) RemoveChannel(ctx context.Context, req RemoveChannelRequest) error {
	return e.admitErr(ctx, lifecycle.AdmitHistoryMutate, func() error {
		return e.dev.RemoveChannel(ctx, req.ID, req.ExpectedRevision)
	})
}

// DefaultBindingSyncPolicy returns bidirectional policy for all content types.
func DefaultBindingSyncPolicy() api.BindingSyncPolicy {
	return (api.BindingSyncPolicy{}).Normalized()
}

// NormalizeDeviceInfo maps missing or unrecognized values to "unknown".
func NormalizeDeviceInfo(info api.DeviceInfo) api.DeviceInfo {
	return devices.NormalizeDeviceInfo(info)
}

// ListDevices returns every device with its paths, oldest first. Unpaired
// devices are not listed.
func (e *Engine) ListDevices(ctx context.Context) ([]api.Device, error) {
	return admitVal(ctx, e, lifecycle.AdmitQuery, func() ([]api.Device, error) {
		return e.dev.ListDevices()
	})
}

func (e *Engine) GetDevice(ctx context.Context, id string) (api.Device, error) {
	return admitVal(ctx, e, lifecycle.AdmitQuery, func() (api.Device, error) {
		return e.dev.GetDevice(id)
	})
}

// RenameDevice sets the user's own name for a device.
func (e *Engine) RenameDevice(ctx context.Context, req RenameDeviceRequest) (api.Device, error) {
	return admitVal(ctx, e, lifecycle.AdmitHistoryMutate, func() (api.Device, error) {
		return e.dev.RenameDevice(req.ID, req.ExpectedRevision, req.Name)
	})
}

// TrustDevice approves a pending device after the user compared fingerprints.
// It grants no path: each binding needs its own AuthorizeBinding.
func (e *Engine) TrustDevice(ctx context.Context, req TrustDeviceRequest) (api.Device, error) {
	return admitVal(ctx, e, lifecycle.AdmitHistoryMutate, func() (api.Device, error) {
		return e.dev.TrustDevice(req.ID, req.ExpectedRevision, req.ExpectedFingerprint)
	})
}

// ApproveDevice atomically trusts a device and authorizes its reviewed paths.
func (e *Engine) ApproveDevice(ctx context.Context, req api.ApproveDeviceRequest) (api.Device, error) {
	return admitVal(ctx, e, lifecycle.AdmitHistoryMutate, func() (api.Device, error) {
		return e.dev.ApproveDevice(ctx, req)
	})
}

// AuthorizeBinding lets one path of a trusted device carry content.
func (e *Engine) AuthorizeBinding(ctx context.Context, req api.BindingRequest) (api.DeviceBinding, error) {
	return admitVal(ctx, e, lifecycle.AdmitHistoryMutate, func() (api.DeviceBinding, error) {
		return e.dev.AuthorizeBinding(req)
	})
}

// SetBindingSync pauses or resumes content sync on one path only.
func (e *Engine) SetBindingSync(ctx context.Context, req SetBindingSyncRequest) (api.DeviceBinding, error) {
	return e.UpdateBinding(ctx, UpdateBindingRequest{ID: req.ID, ExpectedRevision: req.ExpectedRevision, Enabled: &req.Enabled})
}

// SetBindingPolicy keeps live sessions while changing per-type directions.
func (e *Engine) SetBindingPolicy(ctx context.Context, req SetBindingPolicyRequest) (api.DeviceBinding, error) {
	return e.UpdateBinding(ctx, UpdateBindingRequest{ID: req.ID, ExpectedRevision: req.ExpectedRevision, Policy: &req.Policy})
}

// UpdateBinding atomically updates sync_enabled and/or per-type policy by CAS.
// Live sessions are reconciled only when Enabled is modified.
func (e *Engine) UpdateBinding(ctx context.Context, req UpdateBindingRequest) (api.DeviceBinding, error) {
	return admitVal(ctx, e, lifecycle.AdmitHistoryMutate, func() (api.DeviceBinding, error) {
		return e.dev.UpdateBinding(req.ID, req.ExpectedRevision, req.Enabled, req.Policy)
	})
}

// RemoveBinding revokes one path; the device and its other paths stay.
func (e *Engine) RemoveBinding(ctx context.Context, req api.BindingRequest) error {
	return e.admitErr(ctx, lifecycle.AdmitHistoryMutate, func() error {
		return e.dev.RemoveBinding(req)
	})
}

// UnpairDevice ends trust in the device and removes all its paths. Once the
// database commit returns, no binding of the device authorizes anything.
func (e *Engine) UnpairDevice(ctx context.Context, req UnpairDeviceRequest) error {
	return e.admitErr(ctx, lifecycle.AdmitHistoryMutate, func() error {
		return e.dev.UnpairDevice(req.ID, req.ExpectedRevision)
	})
}

// CreatePairingCode shows a new code (replacing the previous ticket only if
// this succeeds). The code finds this device; it grants nobody any trust.
func (e *Engine) CreatePairingCode(ctx context.Context) (api.PairingCode, error) {
	result, err := e.dev.CreatePairingCode(ctx)
	return result, publicError(err)
}

// CreatePairingCodeVia is CreatePairingCode for a chosen sync backend instance.
func (e *Engine) CreatePairingCodeVia(ctx context.Context, backend api.PluginID) (api.PairingCode, error) {
	result, err := e.dev.CreatePairingCodeVia(ctx, backend)
	return result, publicError(err)
}

// GetPairingCode returns the code being shown, if it is still valid.
func (e *Engine) GetPairingCode(ctx context.Context) (api.PairingCode, bool, error) {
	result, ok, err := e.dev.GetPairingCode(ctx)
	return result, ok, publicError(err)
}

// CancelPairingCode withdraws the code and its ticket. They are invalid
// locally when this returns; telling the code service is best effort.
func (e *Engine) CancelPairingCode(ctx context.Context) error {
	return publicError(e.dev.CancelPairingCode(ctx))
}

// ExportPairingTicket returns the live ticket as text, for pairing without
// the code service (copy, command line, QR). It makes a ticket if none is live.
// The text is a secret equal to a password; show it only when the user asks.
func (e *Engine) ExportPairingTicket(ctx context.Context) (api.SensitiveTicket, error) {
	result, err := e.dev.ExportPairingTicket(ctx)
	return result, publicError(err)
}

// ExportPairingTicketVia is ExportPairingTicket for a chosen sync backend instance.
func (e *Engine) ExportPairingTicketVia(ctx context.Context, backend api.PluginID) (api.SensitiveTicket, error) {
	result, err := e.dev.ExportPairingTicketVia(ctx, backend)
	return result, publicError(err)
}

// JoinByCode pairs with the device showing a code. The result arrives through
// the returned operation. Both users must still approve each other.
func (e *Engine) JoinByCode(ctx context.Context, req JoinRequest) (api.OperationID, error) {
	result, err := e.dev.JoinByCode(ctx, req.RequestID, req.BackendID, req.Code)
	return result, publicError(err)
}

// JoinByTicket pairs with the device that issued a full ticket (the way that
// needs no code service). Both users must still approve each other.
func (e *Engine) JoinByTicket(ctx context.Context, req JoinTicketRequest) (api.OperationID, error) {
	result, err := e.dev.JoinByTicket(ctx, req.RequestID, req.BackendID, req.Ticket)
	return result, publicError(err)
}

// GetOperation returns an operation while it is retained.
func (e *Engine) GetOperation(ctx context.Context, id api.OperationID) (Operation, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return Operation{}, publicError(gerr)
	}
	defer release()
	e.rt.Lock()
	defer e.rt.Unlock()
	result, err := e.ops.Get(id, time.Now())
	if err != nil {
		return Operation{}, publicError(err)
	}
	return outOperation(result), nil
}

// ListOperations returns all operations currently retained by this instance,
// newest first.
func (e *Engine) ListOperations(ctx context.Context) ([]Operation, error) {
	release, gerr := e.rt.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return nil, publicError(gerr)
	}
	defer release()
	e.rt.Lock()
	defer e.rt.Unlock()
	return convertList(operations.ListOperationsNewest(e.ops, time.Now()), outOperation), nil
}

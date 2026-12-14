package usecase

import (
	"context"

	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
)

// Test-only adapters for legacy white-box tests in package usecase.
// Production SDK entry points call engine.Engine -> devices.Service directly.

func (e *Node) ListDevices(ctx context.Context) ([]Device, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return nil, gerr
	}
	defer release()
	out, err := e.dev.ListDevices()
	return out, errOrNil(err)
}

func (e *Node) GetDevice(ctx context.Context, id string) (Device, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return Device{}, gerr
	}
	defer release()
	out, err := e.dev.GetDevice(id)
	return out, errOrNil(err)
}

func (e *Node) RenameDevice(ctx context.Context, req RenameDeviceRequest) (Device, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return Device{}, gerr
	}
	defer release()
	out, err := e.dev.RenameDevice(req)
	return out, errOrNil(err)
}

func (e *Node) TrustDevice(ctx context.Context, req TrustDeviceRequest) (Device, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return Device{}, gerr
	}
	defer release()
	out, err := e.dev.TrustDevice(req)
	return out, errOrNil(err)
}

func (e *Node) ApproveDevice(ctx context.Context, req ApproveDeviceRequest) (Device, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return Device{}, gerr
	}
	defer release()
	out, err := e.dev.ApproveDevice(ctx, req)
	return out, errOrNil(err)
}

func (e *Node) AuthorizeBinding(ctx context.Context, req BindingRequest) (DeviceBinding, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return DeviceBinding{}, gerr
	}
	defer release()
	out, err := e.dev.AuthorizeBinding(req)
	return out, errOrNil(err)
}

func (e *Node) SetBindingSync(ctx context.Context, req SetBindingSyncRequest) (DeviceBinding, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return DeviceBinding{}, gerr
	}
	defer release()
	out, err := e.dev.SetBindingSync(req)
	return out, errOrNil(err)
}

func (e *Node) SetBindingPolicy(ctx context.Context, req SetBindingPolicyRequest) (DeviceBinding, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return DeviceBinding{}, gerr
	}
	defer release()
	out, err := e.dev.SetBindingPolicy(req)
	return out, errOrNil(err)
}

func (e *Node) UpdateBinding(ctx context.Context, req UpdateBindingRequest) (DeviceBinding, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return DeviceBinding{}, gerr
	}
	defer release()
	out, err := e.dev.UpdateBinding(req)
	return out, errOrNil(err)
}

func (e *Node) RemoveBinding(ctx context.Context, req BindingRequest) error {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return gerr
	}
	defer release()
	return errOrNil(e.dev.RemoveBinding(req))
}

func (e *Node) UnpairDevice(ctx context.Context, req UnpairDeviceRequest) error {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return gerr
	}
	defer release()
	return errOrNil(e.dev.UnpairDevice(req))
}

func (e *Node) ListCandidates(ctx context.Context) ([]Candidate, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return nil, gerr
	}
	defer release()
	out, err := e.dev.ListCandidates()
	return out, errOrNil(err)
}

func (e *Node) IgnoreCandidate(ctx context.Context, deviceID string, ignored bool) error {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return gerr
	}
	defer release()
	return errOrNil(e.dev.IgnoreCandidate(deviceID, ignored))
}

func (e *Node) AddChannel(ctx context.Context, req AddChannelRequest) (Channel, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return Channel{}, gerr
	}
	defer release()
	out, err := e.dev.AddChannel(req, e.auditGeneration(), false)
	return out, errOrNil(err)
}

func (e *Node) EnsureDefaultChannel(ctx context.Context, req AddChannelRequest) error {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return gerr
	}
	defer release()
	_, err := e.dev.AddChannel(req, e.auditGeneration(), true)
	return errOrNil(err)
}

func (e *Node) ListChannels(ctx context.Context) ([]Channel, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return nil, gerr
	}
	defer release()
	out, err := e.dev.ListChannels()
	return out, errOrNil(err)
}

func (e *Node) GetChannel(ctx context.Context, id string) (Channel, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return Channel{}, gerr
	}
	defer release()
	out, err := e.dev.GetChannel(id)
	return out, errOrNil(err)
}

func (e *Node) ListPeers(ctx context.Context) ([]Peer, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return nil, gerr
	}
	defer release()
	out, err := e.dev.ListPeers()
	return out, errOrNil(err)
}

func (e *Node) RenameChannel(ctx context.Context, req RenameChannelRequest) (Channel, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return Channel{}, gerr
	}
	defer release()
	out, err := e.dev.RenameChannel(req)
	return out, errOrNil(err)
}

func (e *Node) SetChannelEnabled(ctx context.Context, req SetChannelEnabledRequest) (Channel, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return Channel{}, gerr
	}
	defer release()
	out, err := e.dev.SetChannelEnabled(req)
	return out, errOrNil(err)
}

func (e *Node) SetChannelAutoApply(ctx context.Context, req SetChannelAutoApplyRequest) (Channel, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return Channel{}, gerr
	}
	defer release()
	out, err := e.dev.SetChannelAutoApply(req)
	return out, errOrNil(err)
}

func (e *Node) RemoveChannel(ctx context.Context, req RemoveChannelRequest) error {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return gerr
	}
	defer release()
	return errOrNil(e.dev.RemoveChannel(ctx, req))
}

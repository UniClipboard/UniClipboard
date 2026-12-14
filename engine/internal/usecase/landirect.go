package usecase

import (
	"context"
	"path/filepath"

	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/transport/lan"
	"github.com/uniclipboard/unic/internal/landirect"
)

func (e *Node) lanStateDir() string { return filepath.Join(e.opts.DataDir, "lan-resume") }

func (e *Node) sweepLAN() {
	if e.opts.LANDirectDestination != nil && !e.opts.MigrationMode {
		_ = landirect.Sweep(e.lanStateDir())
	}
}

func wantsLAN(req SubmitRequest, settings SyncSettings) bool {
	return req.Origin == OriginExplicit && !req.restored && req.action == nil && len(req.DeviceIDs) > 0 && settings.LanDirect.Enabled
}

func (e *Node) dispatchLAN(ctx context.Context, h *dispatchHost, backends []syncBackend, view backendView, preparation *submissionDispatch) (OperationID, SyncDisposition, []delivery.BackendSubmissionResult, *fault.Error, *fault.Error) {
	for _, backend := range backends {
		b, ok := backend.(*peerProcBackend)
		if !ok || b.lan == nil {
			continue
		}
		res := delivery.BackendSubmissionResult{BackendID: b.id, Disposition: delivery.BackendFailed}
		catalog, err := e.planLANFiles(ctx, h.c)
		if err != nil {
			res.Error = err
			return "", SyncFailed, []delivery.BackendSubmissionResult{res}, err, nil
		}
		e.cs.Hold(h.c)
		queued, err := preparation.offer(h, func(host *dispatchHost) (bool, *fault.Error) {
			err := b.lan.submit(view.workContext, h.req.DeviceIDs, catalog, host)
			return err == nil, err
		})
		if queued {
			res.Disposition = delivery.BackendQueued
		} else {
			res.Error = err
		}
		if preparation == nil {
			h.endDispatch(nil)
		}
		return e.aggregate(h, []delivery.BackendSubmissionResult{res})
	}
	return "", SyncFailed, nil, fault.New(fault.Unsupported, "no LAN Direct backend is available"), nil
}

func (l *lanCoordinator) submit(lifetime context.Context, devices []ids.Device, catalog *lan.Catalog, h *dispatchHost) *fault.Error {
	if catalog.Empty() || len(devices) == 0 {
		return fault.New(fault.InvalidArgument, "LAN Direct requires files and selected devices")
	}
	selection := make([]delivery.Target, 0, len(devices))
	for _, peer := range devices {
		selection = append(selection, delivery.Target{Backend: l.id, Kind: delivery.TargetDevice, ID: string(peer)})
	}
	if err := h.Register(selection); err != nil {
		return err
	}
	for _, target := range selection {
		h.Report(target, delivery.Update{Route: delivery.RouteLANDirect})
		l.bridge.SendFiles(lifetime, target.ID, catalog, func(p lan.Progress) {
			switch p.Phase {
			case lan.Failed:
				h.Report(target, delivery.Update{State: delivery.TargetFailed, Cause: lanReason(p.Failure)})
			case lan.Sending:
				h.Report(target, delivery.Update{State: delivery.TargetSending})
			case lan.Verified, lan.Received:
				h.Report(target, delivery.Update{Progress: &delivery.TransferProgress{BytesSent: p.Bytes, TotalBytes: catalog.Total, PartCount: catalog.Files}})
				if p.Phase == lan.Received {
					h.Report(target, delivery.Update{State: delivery.TargetSent, Receipt: delivery.ReceiptStageRemoteReceived})
				}
			}
		})
	}
	return nil
}

func lanReason(reason lan.Failure) *fault.Error {
	switch reason {
	case lan.SyncDisabled, lan.FilesDisabled:
		return fault.New(fault.SyncDisabled, "LAN Direct file sync is disabled")
	case lan.Unsupported:
		return fault.New(fault.Unsupported, "the device does not support LAN Direct reception")
	case lan.Busy, lan.DiskFull:
		return fault.Retryable(fault.New(fault.ResourceExhausted, "the device cannot reserve space for the LAN Direct transfer"))
	case lan.Rejected:
		return fault.New(fault.PermissionDenied, "the device rejected the LAN Direct offer")
	case lan.UserCancelled:
		return fault.New(fault.Cancelled, "the receiver cancelled the LAN Direct transfer")
	case lan.Interrupted:
		return fault.Context(context.Canceled)
	case lan.TokenUnavailable:
		return fault.New(fault.Unavailable, "LAN Direct could not create a transfer token")
	case lan.InvalidManifest:
		return fault.New(fault.InvalidArgument, "LAN Direct manifest is invalid")
	case lan.SourceChanged:
		return fault.New(fault.SourceChanged, "the LAN Direct file source changed")
	default:
		return fault.Retryable(fault.New(fault.LANUnreachable, "the device is unreachable over the local network"))
	}
}

package delivery

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/engine/internal/transport/lan"
	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
)

// HasLANRecipient only permits directory preparation. Delivery still pins
// the exact device grant before queuing and rechecks it on the live session.
func (s *Service) HasLANRecipient(selected []api.DeviceID) bool {
	if selected != nil {
		for _, id := range selected {
			if b, _, ok := devices.TrustedBinding(s.st, string(id), api.LANInstance); ok && b.SyncEnabled {
				return true
			}
		}
		return false
	}
	bindings, err := s.st.InstanceBindings(api.LANInstance)
	if err != nil {
		return false
	}
	for _, b := range bindings {
		if b.State == store.BindingAuthorized && b.SyncEnabled {
			return true
		}
	}
	return false
}

// A plugin filter never grants access to the host-owned LAN transport.
func (s *Service) dispatchLAN(ctx context.Context, d *Dispatch) PreparedDispatch {
	if d.req.BackendIDs != nil || len(d.req.DeviceIDs) == 0 {
		return PreparedDispatch{Disposition: api.SyncFailed, SyncError: fault.New(api.CodeUnsupported, "LAN Direct requires an independent device selection")}
	}
	catalog, err := PlanLANFiles(ctx, d.content)
	if err != nil {
		return PreparedDispatch{Disposition: api.SyncFailed, SyncError: err}
	}
	if catalog.Empty() {
		return PreparedDispatch{Disposition: api.SyncFailed, SyncError: fault.New(api.CodeInvalidArgument, "LAN Direct requires a non-empty file selection")}
	}
	seq, dbErr := s.st.NextSendSequence(ctx)
	if dbErr != nil {
		return PreparedDispatch{Disposition: api.SyncFailed, SyncError: history.StoreError(dbErr)}
	}
	d.holdContent()
	view := BackendView{Set: SendSet{Content: d.content, Total: catalog.Total}, Manual: true, SendSeq: seq, TraceCtx: s.obs.InheritTrace(context.Background(), ctx), setup: d.setup}
	if d.staged {
		view.WorkContext = ctx
	}
	s.rt.Lock()
	b := s.nearbyBackendLocked()
	s.rt.Unlock()
	targets := make([]*peerTarget, 0, len(d.req.DeviceIDs))
	for _, device := range d.req.DeviceIDs {
		peer := string(device)
		// Keep a denied target visible without letting a later approval revive it.
		var grant lan.Binding
		if !d.setup[peer].Denied {
			grant, _ = b.Trusted(peer)
		}
		target := &peerTarget{
			b: b.PeerBackend, nearby: grant, key: Target{Backend: api.LANInstance, Kind: api.TargetDevice, ID: peer},
			view: view, files: catalog, fileHistory: &d.req.HistoryID,
			fileRetry: d.req.HistoryID != "" && !d.req.Restored,
		}
		target.view.ID = wire.NewID()
		targets = append(targets, target)
	}
	queued, failure := d.offer(nil, func(h DispatchReporter) (bool, *fault.Error) { return b.queueTargets(view, h, nil, targets) })
	result := operations.BackendSubmissionResult{BackendID: api.LANInstance, Disposition: api.BackendFailed, Error: failure}
	if queued {
		result.Disposition = api.BackendQueued
	}
	return s.finishPrepared(d, []operations.BackendSubmissionResult{result})
}

func (d *peerTarget) sendFiles(ctx context.Context) (Fact, error) {
	fact := Fact{Route: api.RouteLANDirect}
	d.h.Report(d.key, Update{Route: fact.Route})
	d.log.Route(ctx, string(fact.Route), "local")
	d.attempt = time.Now()
	b, peer := d.b.s.lanBackend, d.key.ID
	grant, ok := b.Trusted(peer)
	if !ok || grant != d.nearby {
		return fact, lan.Reason(lan.Rejected)
	}
	if b.s.Nearby.Current(peer, grant) == nil && d.view.setup[peer].Deadline.IsZero() {
		setup := b.s.Nearby.Join(ctx, []api.DeviceID{api.DeviceID(peer)}, "", landirect.DialTimeout)
		if setup[peer].Denied {
			return fact, fault.New(api.CodePermissionDenied, "LAN setup denied")
		}
	}
	if err := d.transferFiles(ctx); err != nil {
		return fact, err
	}
	fact.Receipt = api.ReceiptStageRemoteReceived
	return fact, nil
}

// Only an explicit send from the same retained row may revisit a missing
// receipt. Persist before the offer so a sender crash cannot lose its ID.
func (d *peerTarget) transferFiles(ctx context.Context) *fault.Error {
	st := d.b.s.st
	peer, row := d.key.ID, string(*d.fileHistory)
	remember := row != ""
	id := d.view.ID
	var lookup bool
	if remember {
		var err *fault.Error
		id, lookup, err = d.prepareFileSend(ctx, row)
		if err != nil {
			return err
		}
	}
	reason := d.b.s.lanBackend.Transport.SendFiles(ctx, peer, d.nearby, id, d.files, lookup, func(n int64) {
		d.h.Report(d.key, Update{Progress: &api.TransferProgress{BytesSent: n, TotalBytes: d.files.Total, PartCount: d.files.Files}})
	})
	if remember && (reason == "" || !lookup && reason != lan.Unconfirmed && reason != lan.Interrupted) {
		if err := st.ForgetLANFile(row, peer, id); err != nil && reason != "" {
			return history.StoreError(err)
		}
	}
	if reason != "" {
		return lan.Reason(reason)
	}
	return nil
}

func (d *peerTarget) prepareFileSend(ctx context.Context, row string) (string, bool, *fault.Error) {
	st, peer := d.b.s.st, d.key.ID
	manifest, err := d.files.ManifestKey()
	if err != nil {
		return "", false, lan.Reason(lan.InvalidManifest)
	}
	var pending store.LANFileSend
	if d.fileRetry {
		pending, err = st.PendingLANFile(ctx, row, peer)
		if err != nil {
			return "", false, history.StoreError(err)
		}
	}
	if pending.Transfer != "" {
		if pending.Authority != d.nearby.Scope() {
			return "", false, lan.Reason(lan.Rejected)
		}
		if pending.Manifest != manifest {
			return "", false, lan.Reason(lan.SourceChanged)
		}
		return pending.Transfer, true, nil
	}
	record := store.LANFileSend{Transfer: d.view.ID, Authority: d.nearby.Scope(), Manifest: manifest}
	if err := st.RememberLANFile(ctx, row, peer, record, !d.fileRetry); err != nil {
		return "", false, history.StoreError(err)
	}
	return record.Transfer, false, nil
}

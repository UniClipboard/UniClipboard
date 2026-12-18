package delivery

import (
	"context"
	"errors"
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

// A file target belongs to one authority. A failed proof or an offline
// independent grant cannot make a second provider eligible.
func (s *Service) fileTargets(d *Dispatch, backends []Backend) (direct, assisted []*peerTarget) {
	var legacy *PeerBackend
	for _, backend := range backends {
		if b, ok := backend.(*PeerBackend); ok && b.lan != nil {
			legacy = b
			break
		}
	}
	for _, device := range d.req.DeviceIDs {
		peer := string(device)
		b := legacy
		if d.req.BackendIDs == nil {
			_, err := s.st.InstanceBinding(peer, api.LANInstance)
			if !errors.Is(err, store.ErrBindingNotFound) || legacy == nil || d.setup[peer].Denied {
				s.rt.Lock()
				b = s.nearbyBackendLocked()
				s.rt.Unlock()
			}
		}
		if b == nil {
			continue
		}
		binding, revision, ok := b.TrustedBinding(peer)
		var grant lan.Binding
		if ok && !d.setup[peer].Denied {
			grant = lan.Binding{ID: binding.ID, Revision: revision}
		}
		target := &peerTarget{b: b, nearby: grant, key: Target{Backend: b.id, Kind: api.TargetDevice, ID: peer}}
		if b == legacy {
			assisted = append(assisted, target)
		} else {
			direct = append(direct, target)
		}
	}
	return direct, assisted
}

func (s *Service) dispatchLAN(ctx context.Context, d *Dispatch, backends []Backend) PreparedDispatch {
	direct, assisted := s.fileTargets(d, backends)
	if len(direct)+len(assisted) == 0 {
		return PreparedDispatch{Disposition: api.SyncFailed, SyncError: fault.New(api.CodeUnsupported, "no LAN Direct backend is available")}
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
	var results []operations.BackendSubmissionResult
	// Register the entire selection before the submission can be published.
	for _, group := range [][]*peerTarget{direct, assisted} {
		if len(group) == 0 {
			continue
		}
		b := group[0].b
		for _, target := range group {
			target.view, target.files = view, catalog
			target.view.ID = wire.NewID()
		}
		queued, failure := d.offer(func(h DispatchReporter) (bool, *fault.Error) {
			return b.queueTargets(view, h, nil, group)
		})
		res := operations.BackendSubmissionResult{BackendID: b.id, Disposition: api.BackendFailed, Error: failure}
		if queued {
			res.Disposition = api.BackendQueued
		}
		results = append(results, res)
	}
	return s.finishPrepared(d, results)
}

func (d *peerTarget) sendFiles(ctx context.Context) (Fact, error) {
	fact := Fact{Route: api.RouteLANDirect}
	d.h.Report(d.key, Update{Route: fact.Route})
	d.log.Route(ctx, string(fact.Route), "local")
	d.attempt = time.Now()
	b, peer := d.b, d.key.ID
	grant, ok := b.lan.Trusted(peer)
	if !ok || grant != d.nearby {
		return fact, lan.Reason(lan.Rejected)
	}
	if b.id == api.LANInstance && b.s.Nearby.Current(peer, grant) == nil && d.view.setup[peer].Deadline.IsZero() {
		setup := b.s.Nearby.Join(ctx, []api.DeviceID{api.DeviceID(peer)}, "", landirect.DialTimeout)
		if setup[peer].Denied {
			return fact, fault.New(api.CodePermissionDenied, "LAN setup denied")
		}
	}
	reason := b.lan.Transport.SendFiles(ctx, peer, grant, d.view.ID, d.files, func(n int64) {
		d.h.Report(d.key, Update{Progress: &api.TransferProgress{BytesSent: n, TotalBytes: d.files.Total, PartCount: d.files.Files}})
	})
	if reason != "" {
		return fact, lan.Reason(reason)
	}
	fact.Receipt = api.ReceiptStageRemoteReceived
	return fact, nil
}

package usecase

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/peerbackend"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin/rpc"
)

type PairCandidateRequest struct {
	RequestID RequestID
	DeviceID  string
	BackendID ids.Plugin
}

// peerIntroduce records the devices a connected, still approved peer vouches for.
func (e *Node) peerIntroduce(_ context.Context, b *delivery.PeerBackend, r rpc.Introduce) error {
	s, err := b.Authenticated(r.ConnectionID, r.SessionToken)
	if err != nil {
		return err
	}
	if !s.Active() {
		return rpc.NewError(rpc.CodeInvalidState)
	}
	peer, want := s.Peer, s.Trust
	if rev, ok := b.TrustRevision(peer); !ok || rev != want {
		return rpc.NewError(rpc.CodePermission)
	}
	e.lifetime.Lock()
	on := e.settings.Sync.Introductions
	e.lifetime.Unlock()
	if !on {
		return nil
	}
	self := e.ident.DeviceID()
	var cs []store.Candidate
	for _, c := range r.Candidates {
		if !devices.ValidDeviceID(c.ID) || c.ID == self || c.ID == peer || c.Address == "" {
			continue
		}
		name := c.Name
		if !devices.ValidDeviceName(name) {
			name = ""
		}
		cs = append(cs, store.Candidate{DeviceID: c.ID, Name: name, Address: []byte(c.Address)})
	}
	if err := e.st.ReplaceVouches(peer, string(b.ID()), cs, time.Now().UnixMilli(), devices.VouchTTL.Milliseconds()); err != nil {
		return rpc.NewError(rpc.CodeInternal)
	}
	e.candidatesChanged(peer)
	return nil
}

// PairCandidate asks to pair with a candidate now and retries while away.
func (e *Node) PairCandidate(ctx context.Context, req PairCandidateRequest) (OperationID, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return "", gerr
	}
	defer release()
	if req.RequestID == "" || !devices.ValidDeviceID(req.DeviceID) {
		return "", fault.New(fault.InvalidArgument, "RequestID and a device ID are required")
	}
	rows, err := e.st.Candidates(time.Now().UnixMilli(), devices.VouchTTL.Milliseconds())
	if err != nil {
		return "", fault.New(fault.Internal, "could not read candidates")
	}
	addr := devices.CandidateAddress(rows, req.DeviceID, string(req.BackendID))
	if addr == nil {
		return "", fault.New(fault.NotFound, "no such candidate (it may have expired)")
	}
	pp, pair := e.pairingBackend(req.BackendID)
	if pp == nil {
		return "", fault.New(fault.Unsupported, "that sync backend cannot pair devices")
	}
	now := time.Now().UnixMilli()
	_ = e.st.SetCandidateIgnored(req.DeviceID, false, now)
	if err := e.st.RequestCandidate(req.DeviceID, string(req.BackendID), now); err != nil {
		return "", fault.New(fault.Internal, "could not save the request")
	}
	e.candidatesChanged(req.DeviceID)
	return e.startPairing(req.RequestID, "candidate\x00"+req.DeviceID+"\x00"+string(req.BackendID), PhaseConnecting,
		func(ctx context.Context, _ *pairingOp) (st peerbackend.Standing, awaiting bool, err error) {
			st, awaiting, err = e.dialPeer(ctx, pp, pair, string(addr), req.DeviceID, nil)
			if err == nil {
				_ = e.st.ClearCandidateRequest(req.DeviceID)
				e.candidatesChanged(req.DeviceID)
			}
			return
		})
}

func (e *Node) retryCandidates() {
	now := time.Now()
	reqs, err := e.st.CandidateRequests(now.UnixMilli(), devices.RequestTTL.Milliseconds())
	if err != nil || len(reqs) == 0 {
		return
	}
	rows, err := e.st.Candidates(now.UnixMilli(), devices.VouchTTL.Milliseconds())
	if err != nil {
		return
	}
	for _, r := range reqs {
		if _, derr := e.st.Device(r.DeviceID); derr == nil {
			_ = e.st.ClearCandidateRequest(r.DeviceID)
			continue
		}
		addr := devices.CandidateAddress(rows, r.DeviceID, r.InstanceID)
		pp, pair := e.pairingBackend(ids.Plugin(r.InstanceID))
		if addr == nil || pp == nil {
			continue
		}
		e.lifetime.Lock()
		if !e.lifetime.Active() || !e.candidates.Take(r.DeviceID, now) {
			e.lifetime.Unlock()
			continue
		}
		rctx := e.lifetime.Run()
		e.lifetime.Workers.Add(1)
		e.lifetime.Unlock()
		go func(id string, addr []byte) {
			defer e.lifetime.Workers.Done()
			ctx, cancel := context.WithTimeout(rctx, devices.PairTimeout)
			defer cancel()
			if _, _, err := e.dialPeer(ctx, pp, pair, string(addr), id, nil); err == nil {
				_ = e.st.ClearCandidateRequest(id)
				e.lifetime.Lock()
				delete(e.candidates, id)
				e.lifetime.Unlock()
				e.deliv.SyncPeerStates()
				e.candidatesChanged(id)
			}
		}(r.DeviceID, addr)
	}
}

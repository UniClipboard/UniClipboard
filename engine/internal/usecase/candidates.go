package usecase

import (
	"context"
	"regexp"
	"sort"
	"time"

	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"

	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/internal/peerbackend"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// Candidates (see docs/architecture/identity-and-trust.md): devices an approved peer vouched for. They are
// suggestions. Nothing here grants trust; pairing with one is an explicit
// attempt like any other and the other device must approve it too.

var deviceIDRe = regexp.MustCompile(`^[a-z2-7]{26}$`)

// Candidate is a device that could be paired. Name is what the introducers
// call it and is not verified; the fingerprint is only known after contact.
type Candidate struct {
	DeviceID    string       `json:"device_id"`
	BackendID   ids.Plugin   `json:"backend_id"`
	Name        string       `json:"name"`
	Introducers []Introducer `json:"introducers"`
	LastSeenMs  int64        `json:"last_seen_ms"` // when it was last vouched for
	Ignored     bool         `json:"ignored"`
	// Requested: the user asked to pair and the Engine keeps trying until
	// RequestedUntilMs.
	Requested        bool  `json:"requested"`
	RequestedUntilMs int64 `json:"requested_until_ms,omitempty"`
}

// Introducer is a trusted device that vouched for a candidate.
type Introducer struct {
	DeviceID string `json:"device_id"`
	Name     string `json:"name"`
}

type PairCandidateRequest struct {
	RequestID RequestID
	DeviceID  string
	BackendID ids.Plugin
}

func (e *Node) candidatesChanged(id string) {
	e.lifetime.Lock()
	e.commitObjsLocked([]ObjectRef{{Type: "candidate", ID: id}}, EventDevices)
	e.lifetime.Unlock()
}

// Introduce records the devices a connected, still approved peer vouches for.
// Names are never trusted: an invalid one is dropped, the rest kept.
func (b *peerProcBackend) Introduce(_ context.Context, r rpc.Introduce) error {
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
	e := b.e
	e.lifetime.Lock()
	on := e.settings.Sync.Introductions
	e.lifetime.Unlock()
	if !on {
		return nil
	}
	self := e.ident.DeviceID()
	var cs []store.Candidate
	for _, c := range r.Candidates {
		if !deviceIDRe.MatchString(c.ID) || c.ID == self || c.ID == peer || c.Address == "" {
			continue
		}
		name := c.Name
		if !validDeviceName(name) {
			name = ""
		}
		cs = append(cs, store.Candidate{DeviceID: c.ID, Name: name, Address: []byte(c.Address)})
	}
	if err := e.st.ReplaceVouches(peer, string(b.id), cs, time.Now().UnixMilli(), devices.VouchTTL.Milliseconds()); err != nil {
		return rpc.NewError(rpc.CodeInternal)
	}
	e.candidatesChanged(peer)
	return nil
}

// ListCandidates lists the devices vouched for, ignored ones included (marked).
func (e *Node) ListCandidates(ctx context.Context) ([]Candidate, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return nil, gerr
	}
	defer release()
	out, err := e.candidateList()
	if err != nil {
		return nil, fault.New(fault.Internal, "could not read candidates")
	}
	return out, nil
}

func (e *Node) candidateList() ([]Candidate, error) {
	now := time.Now()
	rows, err := e.st.Candidates(now.UnixMilli(), devices.VouchTTL.Milliseconds())
	if err != nil {
		return nil, err
	}
	ign, err := e.st.IgnoredCandidates()
	if err != nil {
		return nil, err
	}
	reqs, err := e.st.CandidateRequests(now.UnixMilli(), devices.RequestTTL.Milliseconds())
	if err != nil {
		return nil, err
	}
	asked := map[string]store.CandidateRequest{}
	for _, r := range reqs {
		asked[r.DeviceID] = r
	}
	byKey := map[string]*Candidate{}
	var order []string
	for _, r := range rows { // newest vouch first within a device and instance
		key := r.DeviceID + "\x00" + r.InstanceID
		c := byKey[key]
		if c == nil {
			c = &Candidate{DeviceID: r.DeviceID, BackendID: ids.Plugin(r.InstanceID), Name: r.Name, LastSeenMs: r.SeenMs, Ignored: ign[r.DeviceID]}
			if q, ok := asked[r.DeviceID]; ok && q.InstanceID == r.InstanceID {
				c.Requested, c.RequestedUntilMs = true, q.RequestedMs+devices.RequestTTL.Milliseconds()
			}
			byKey[key] = c
			order = append(order, key)
		}
		name := ""
		if d, derr := e.st.Device(r.IntroducerID); derr == nil {
			name = Device{Name: d.Name, ReportedName: d.ReportedName}.DisplayName()
		}
		c.Introducers = append(c.Introducers, Introducer{DeviceID: r.IntroducerID, Name: name})
	}
	out := make([]Candidate, 0, len(order))
	for _, k := range order {
		out = append(out, *byKey[k])
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].LastSeenMs > out[j].LastSeenMs })
	return out, nil
}

// IgnoreCandidate hides a candidate for good (until restored). Restoring is
// ignored=false.
func (e *Node) IgnoreCandidate(ctx context.Context, deviceID string, ignored bool) error {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return gerr
	}
	defer release()
	if !deviceIDRe.MatchString(deviceID) {
		return fault.New(fault.InvalidArgument, "that is not a device ID")
	}
	if err := e.st.SetCandidateIgnored(deviceID, ignored, time.Now().UnixMilli()); err != nil {
		return fault.New(fault.Internal, "could not save the choice")
	}
	if ignored {
		_ = e.st.ClearCandidateRequest(deviceID)
	}
	e.candidatesChanged(deviceID)
	return nil
}

// PairCandidate asks to pair with a candidate: one attempt now, and while the
// device is away more attempts for 24 hours. The device is not trusted by this;
// it shows up as any new device would and both sides still approve it.
func (e *Node) PairCandidate(ctx context.Context, req PairCandidateRequest) (OperationID, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return "", gerr
	}
	defer release()
	if req.RequestID == "" || !deviceIDRe.MatchString(req.DeviceID) {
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

// retryCandidates makes another attempt for each requested candidate that is
// due. Called from the periodic sweep; every dial runs in the background.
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
			_ = e.st.ClearCandidateRequest(r.DeviceID) // it is a device now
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
				e.syncPeerStates()
				e.candidatesChanged(id)
			}
		}(r.DeviceID, addr)
	}
}

package devices

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/events"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/operations"
	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/peerbackend"
	"github.com/uniclipboard/unic/internal/rendezvous"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin/rpc"
)

const refreshConnectionsTimeout = 8 * time.Second

// PeerDialer abstracts one peer-session backend's pairing address and connect attempt.
type PeerDialer interface {
	ID() api.PluginID
	ImplementationID() string
	PairingAddress(ctx context.Context, purpose string) (string, error)
	Dial(ctx context.Context, addr, expect string, token []byte) (peerID string, awaitingRemote bool, err error)
}

// ChannelPairer abstracts one external-channel backend's pairing capability.
type ChannelPairer interface {
	Preparing() bool
	SupportsPairing() bool
	PairChannel(ctx context.Context, code string) (remote []byte, name string, err error)
}

// PairingTransport is the narrow transport port Devices uses for pairing and probing.
type PairingTransport interface {
	HasPeerProcsLocked() bool
	PairingDialer(backend api.PluginID) PeerDialer
	ChannelPairer(backend api.PluginID) ChannelPairer
	PeerConnected(instanceID, peerID string) bool
	SyncPeerStates()
	ProbeAllPeers(ctx context.Context, targetIDs []string) (needNetGen bool)
}

// PairingConfig attaches runtime, operation, policy, and transport wiring to Devices.
type PairingConfig struct {
	Runtime          *lifecycle.Lifetime
	Events           *events.Stream
	Ops              *operations.Index
	Policy           *syncpolicy.Store
	Offers           *Offers
	Transport        PairingTransport
	PluginChangeLock *sync.Mutex
}

// ConfigurePairing attaches live pairing, candidate retry, channel pairing, and
// connection refresh dependencies to Devices.
func (s *Service) ConfigurePairing(cfg PairingConfig) {
	s.rt = cfg.Runtime
	s.ev = cfg.Events
	s.ops = cfg.Ops
	s.pol = cfg.Policy
	s.offers = cfg.Offers
	s.transport = cfg.Transport
	s.pluginChanges = cfg.PluginChangeLock
	s.retries = make(Retries)
}

// pairingOp is Devices' typed operation record for a pairing attempt.
type pairingOp struct {
	op operations.Operation
}

func (p *pairingOp) Retention() (api.RequestID, int64, bool) {
	return p.op.RequestID, p.op.UpdatedAtMs, p.op.Done()
}

func (p *pairingOp) Published() bool                { return true }
func (p *pairingOp) Snapshot() operations.Operation { return p.op.Clone() }

func (p *pairingOp) markConnecting(now time.Time) bool {
	if p.op.Done() {
		return false
	}
	p.op.Phase = api.PhaseConnecting
	p.op.UpdatedAtMs = now.UnixMilli()
	return true
}

func (p *pairingOp) fail(ee *fault.Error, now time.Time) bool {
	if p.op.Done() {
		return false
	}
	p.op.Phase = api.PhaseFailed
	p.op.Error = ee
	p.op.UpdatedAtMs = now.UnixMilli()
	return true
}

func (p *pairingOp) succeed(res api.PairingResult, now time.Time) bool {
	if p.op.Done() {
		return false
	}
	p.op.Phase = api.PhaseSucceeded
	p.op.Pairing = &res
	p.op.UpdatedAtMs = now.UnixMilli()
	return true
}

type rendezvousFaultSpec struct {
	code      api.Code
	msg       string
	retryable bool
	retryMs   int64
}

var rendezvousFaults = map[rendezvous.Reason]rendezvousFaultSpec{
	rendezvous.Incomplete:  {api.CodeIncomplete, "enter all 6 digits of the code", false, 0},
	rendezvous.Invalid:     {api.CodeInvalid, "that is not a unic pairing code", false, 0},
	rendezvous.Expired:     {api.CodeExpired, "this code has expired or was already used; ask for a new one", false, 0},
	rendezvous.RateLimited: {api.CodeRateLimited, "too many tries; wait a minute and try again", true, 60_000},
	rendezvous.Unavailable: {api.CodeUnavailable, "the pairing code service is unavailable; pair with the full address instead", true, 0},
}

func codeFailure(err error) (*fault.Error, bool) {
	spec, ok := rendezvousFaults[rendezvous.ReasonOf(err)]
	if !ok {
		return nil, false
	}
	e := fault.New(spec.code, spec.msg)
	if spec.retryable {
		e = fault.Retryable(e)
		e.RetryAfterMs = spec.retryMs
	}
	return e, true
}

var peerNetErrorSpecs = []struct {
	target error
	code   api.Code
	msg    string
}{
	{peerbackend.ErrSelf, api.CodeInvalidArgument, "that is this device itself"},
	{peerbackend.ErrBadAddress, api.CodeInvalidArgument, "that is not a valid pairing ticket"},
	{peerbackend.ErrProtocol, api.CodeProtocolMismatch, "the other device uses an incompatible protocol version"},
	{peerbackend.ErrIdentity, api.CodeIdentityMismatch, "the other device is not the one the ticket names"},
	{peerbackend.ErrBadProof, api.CodeIdentityMismatch, "the other device is not the one the ticket names"},
	{peerbackend.ErrNotRunning, api.CodeInvalidState, "the engine is not running"},
}

func mapNetErr(err error) *fault.Error {
	if ee, ok := errors.AsType[*fault.Error](err); ok {
		return ee
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return fault.Context(err)
	}
	for _, spec := range peerNetErrorSpecs {
		if errors.Is(err, spec.target) {
			return fault.New(spec.code, spec.msg)
		}
	}
	if ce, ok := codeFailure(err); ok {
		return ce
	}
	return fault.Retryable(fault.New(api.CodeUnavailable, "could not reach the device"))
}

func (s *Service) callCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	s.rt.Lock()
	rc := s.rt.Run()
	s.rt.Unlock()
	c, cancel := context.WithCancel(ctx)
	if rc == nil {
		return c, cancel
	}
	stop := context.AfterFunc(rc, cancel)
	return c, func() { stop(); cancel() }
}

func (s *Service) rv() *rendezvous.Client {
	s.rt.Lock()
	defer s.rt.Unlock()
	return s.offers.ServiceLocked(s.pol.Settings.RendezvousURL)
}

func (s *Service) consumeCode(code string) {
	if code == "" {
		return
	}
	rv := s.rv()
	s.rt.Lock()
	if s.rt.Closing() || s.rt.Stopping() {
		s.rt.Unlock()
		return
	}
	parent := s.rt.Run()
	s.rt.Workers.Add(1)
	s.rt.Unlock()
	go func() {
		defer s.rt.Workers.Done()
		if parent == nil {
			parent = context.Background()
		}
		ctx, cancel := context.WithTimeout(parent, 10*time.Second)
		defer cancel()
		rv.Consume(ctx, code)
	}()
}

// PairUsedBy verifies and redeems a one-time pairing ticket proof.
func (s *Service) PairUsedBy(backend api.PluginID, transcript [32]byte, proof []byte) bool {
	s.rt.Lock()
	code, ok := s.offers.RedeemLocked(string(backend), transcript, proof)
	s.rt.Unlock()
	s.consumeCode(code)
	return ok
}

func (s *Service) needNetworkLocked() *fault.Error {
	if err := s.rt.NeedRunningLocked(); err != nil {
		return err
	}
	if s.transport == nil || !s.transport.HasPeerProcsLocked() {
		return fault.New(api.CodeUnsupported, "no peer-to-peer backend is installed")
	}
	return nil
}

func (s *Service) newTicket(ctx context.Context, backend api.PluginID, purpose string) (rendezvous.Ticket, *fault.Error) {
	backend = cmp.Or(backend, api.BackendTailcat)
	dialer := s.transport.PairingDialer(backend)
	if dialer == nil {
		return rendezvous.Ticket{}, fault.New(api.CodeUnsupported, "that sync backend cannot pair devices")
	}
	s.rt.Lock()
	rerr := s.rt.NeedRunningLocked()
	s.rt.Unlock()
	if rerr != nil {
		return rendezvous.Ticket{}, rerr
	}
	cctx, cancel := s.callCtx(ctx)
	defer cancel()
	addr, err := dialer.PairingAddress(cctx, purpose)
	if err != nil {
		return rendezvous.Ticket{}, fault.Retryable(fault.New(api.CodeUnavailable, "the backend has no address to offer yet"))
	}
	if addr == "" || len(addr) > rendezvous.MaxAccess {
		return rendezvous.Ticket{}, fault.New(api.CodeInternal, "the backend gave an unusable address")
	}
	return rendezvous.Ticket{
		Transport: rendezvous.TransportPeerSessions,
		Backend:   dialer.ImplementationID(),
		Device:    s.ident.Public(),
		Access:    []byte(addr),
		Token:     rendezvous.NewToken(),
	}, nil
}

// CreatePairingCode creates a new 6-digit pairing code on the default backend.
func (s *Service) CreatePairingCode(ctx context.Context) (api.PairingCode, error) {
	return s.CreatePairingCodeVia(ctx, api.BackendTailcat)
}

// CreatePairingCodeVia creates a new 6-digit pairing code on backend.
func (s *Service) CreatePairingCodeVia(ctx context.Context, backend api.PluginID) (api.PairingCode, error) {
	release, gerr := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return api.PairingCode{}, gerr
	}
	defer release()
	backend = cmp.Or(backend, api.BackendTailcat)
	t, nerr := s.newTicket(ctx, backend, rpc.AddressPairingCode)
	if nerr != nil {
		return api.PairingCode{}, nerr
	}
	rv := s.rv()
	cctx, cancel := s.callCtx(ctx)
	defer cancel()
	c, err := rv.Create(cctx, t)
	if err != nil {
		return api.PairingCode{}, mapNetErr(err)
	}
	s.rt.Lock()
	oldCode, expires := s.offers.InstallLocked(string(backend), t, c)
	s.rt.Unlock()
	s.consumeCode(oldCode)
	return api.PairingCode{Code: c.Code, ExpiresAtMs: expires.UnixMilli()}, nil
}

// GetPairingCode returns the active pairing code, if still valid.
func (s *Service) GetPairingCode(ctx context.Context) (api.PairingCode, bool, error) {
	release, gerr := s.rt.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return api.PairingCode{}, false, gerr
	}
	defer release()
	s.rt.Lock()
	c := s.offers.CodeLocked(time.Now())
	s.rt.Unlock()
	if c.Code == "" {
		return api.PairingCode{}, false, nil
	}
	return api.PairingCode{Code: c.Code, ExpiresAtMs: c.Expires.UnixMilli()}, true, nil
}

// CancelPairingCode withdraws the active pairing code and ticket.
func (s *Service) CancelPairingCode(ctx context.Context) error {
	release, gerr := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return gerr
	}
	defer release()
	s.rt.Lock()
	code := s.offers.WithdrawLocked()
	s.rt.Unlock()
	s.consumeCode(code)
	return nil
}

// ExportPairingTicket exports the live ticket on the default backend.
func (s *Service) ExportPairingTicket(ctx context.Context) (api.SensitiveTicket, error) {
	return s.ExportPairingTicketVia(ctx, api.BackendTailcat)
}

// ExportPairingTicketVia exports or creates a standalone pairing ticket on backend.
func (s *Service) ExportPairingTicketVia(ctx context.Context, backend api.PluginID) (api.SensitiveTicket, error) {
	release, gerr := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return api.SensitiveTicket{}, gerr
	}
	defer release()
	backend = cmp.Or(backend, api.BackendTailcat)
	s.rt.Lock()
	if nerr := s.rt.NeedRunningLocked(); nerr != nil {
		s.rt.Unlock()
		return api.SensitiveTicket{}, nerr
	}
	text, expiry := s.offers.TicketLocked(string(backend))
	s.rt.Unlock()
	if text != "" {
		return api.SensitiveTicket{Ticket: text, ExpiresAtMs: expiry}, nil
	}
	t, nerr := s.newTicket(ctx, backend, rpc.AddressExport)
	if nerr != nil {
		return api.SensitiveTicket{}, nerr
	}
	s.rt.Lock()
	old, _ := s.offers.InstallLocked(string(backend), t, rendezvous.Code{})
	text, expiry = s.offers.TicketLocked(string(backend))
	s.rt.Unlock()
	s.consumeCode(old)
	return api.SensitiveTicket{Ticket: text, ExpiresAtMs: expiry}, nil
}

// JoinByCode pairs with the device showing a 6-digit code.
func (s *Service) JoinByCode(ctx context.Context, requestID api.RequestID, backendID api.PluginID, rawCode string) (api.OperationID, error) {
	release, gerr := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return "", gerr
	}
	defer release()
	if requestID == "" {
		return "", fault.New(api.CodeInvalidArgument, "RequestID is required")
	}
	code, ok := rendezvous.NormalizeCode(rawCode)
	if !ok {
		return "", fault.New(api.CodeIncomplete, "enter all 6 digits of the code")
	}
	return s.startPairing(requestID, "join\x00"+string(backendID)+"\x00"+code, api.PhaseResolving, nil, nil, func(ctx context.Context, p *pairingOp) (peerbackend.Standing, bool, error) {
		t, err := s.rv().Resolve(ctx, code)
		if err != nil {
			return peerbackend.Standing{}, false, err
		}
		s.rt.Lock()
		if p.markConnecting(time.Now()) {
			s.operationChangedLocked(p.op.ID)
		}
		s.rt.Unlock()
		return s.joinTicket(ctx, t, backendID)
	})
}

// JoinByTicket pairs with the device that issued a full standalone ticket.
func (s *Service) JoinByTicket(ctx context.Context, requestID api.RequestID, backendID api.PluginID, ticket string) (api.OperationID, error) {
	release, gerr := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return "", gerr
	}
	defer release()
	if requestID == "" {
		return "", fault.New(api.CodeInvalidArgument, "RequestID is required")
	}
	t, ok := rendezvous.ParseText(ticket)
	if !ok {
		return "", fault.New(api.CodeInvalidArgument, "that is not a valid pairing ticket")
	}
	return s.startPairing(requestID, "ticket\x00"+string(backendID)+"\x00"+t.Encode(), api.PhaseConnecting, nil, nil, func(ctx context.Context, _ *pairingOp) (peerbackend.Standing, bool, error) {
		return s.joinTicket(ctx, t, backendID)
	})
}

func (s *Service) joinTicket(ctx context.Context, t rendezvous.Ticket, backend api.PluginID) (peerbackend.Standing, bool, error) {
	if t.Transport != rendezvous.TransportPeerSessions {
		return peerbackend.Standing{}, false, fault.New(api.CodeUnsupported, "no installed sync backend can use this ticket")
	}
	if bytes.Equal(t.Device, s.ident.Public()) {
		return peerbackend.Standing{}, false, peerbackend.ErrSelf
	}
	backend = cmp.Or(backend, api.PluginID(t.Backend))
	dialer := s.transport.PairingDialer(backend)
	if dialer == nil || dialer.ImplementationID() != t.Backend || !utf8.Valid(t.Access) {
		return peerbackend.Standing{}, false, fault.New(api.CodeUnsupported, "no installed sync backend can use this ticket")
	}
	return s.dialPeer(ctx, dialer, string(t.Access), identity.DeviceID(t.Device), t.Token)
}

func (s *Service) dialPeer(ctx context.Context, dialer PeerDialer, addr, expect string, tok []byte) (peerbackend.Standing, bool, error) {
	peerID, awaiting, err := dialer.Dial(ctx, addr, expect, tok)
	if err != nil {
		return peerbackend.Standing{}, false, err
	}
	if peerID != expect {
		return peerbackend.Standing{}, false, peerbackend.ErrIdentity
	}
	d, derr := s.st.Device(peerID)
	if derr != nil {
		return peerbackend.Standing{}, false, peerbackend.ErrIdentity
	}
	b, _ := s.st.InstanceBinding(peerID, string(dialer.ID()))
	return peerbackend.Standing{DeviceID: peerID, Name: d.Name, Allowed: Authorized(d, b)}, awaiting, nil
}

func (s *Service) operationChangedLocked(id api.OperationID) {
	s.ev.Publish([]api.ObjectRef{{Type: "operation", ID: string(id)}}, api.EventOperations)
}

func (s *Service) startPairing(req api.RequestID, param string, phase api.Phase,
	onAcceptLocked func() *fault.Error, afterAccept func(),
	work func(ctx context.Context, p *pairingOp) (peerbackend.Standing, bool, error)) (api.OperationID, error) {
	key := operations.Key{Kind: string(api.OperationPairing), Digest: sha256.Sum256([]byte(param))}
	s.rt.Lock()
	now := time.Now()
	// A completed pairing removes the device from the candidate list. Match
	// before checking any state that may have changed since the first call.
	_, previous, err := s.ops.Match(req, key, now)
	if err != nil {
		s.rt.Unlock()
		return "", err
	}
	if previous != "" {
		s.rt.Unlock()
		return previous, nil
	}
	if nerr := s.needNetworkLocked(); nerr != nil {
		s.rt.Unlock()
		return "", nerr
	}
	if onAcceptLocked != nil {
		// Capacity stays stable under the publication lock. A failed write
		// must not evict a completed operation or claim the request ID.
		if !s.ops.CanReserve() {
			s.rt.Unlock()
			return "", fault.Retryable(fault.New(api.CodeResourceExhausted, "too many operations in progress"))
		}
		if aerr := onAcceptLocked(); aerr != nil {
			s.rt.Unlock()
			return "", aerr
		}
	}
	id := s.ops.NextID()
	ms := now.UnixMilli()
	o := &pairingOp{op: operations.Operation{
		ID: id, RequestID: req, Kind: api.OperationPairing,
		CreatedAtMs: ms, UpdatedAtMs: ms, Phase: phase,
	}}
	if !s.ops.Reserve(id, o) {
		s.rt.Unlock()
		return "", fault.Retryable(fault.New(api.CodeResourceExhausted, "too many operations in progress"))
	}
	s.ops.BindOperation(req, key, id)
	s.operationChangedLocked(id)
	rctx := s.rt.Run()
	s.rt.Workers.Add(1)
	s.rt.Unlock()
	if afterAccept != nil {
		afterAccept()
	}

	go func() {
		defer s.rt.Workers.Done()
		ctx, cancel := context.WithTimeout(rctx, PairTimeout)
		defer cancel()
		st, awaiting, err := work(ctx, o)
		if err != nil {
			ee := mapNetErr(err)
			s.rt.Lock()
			if o.fail(ee, time.Now()) {
				s.operationChangedLocked(id)
			}
			s.rt.Unlock()
			return
		}
		s.transport.SyncPeerStates()
		peer, _ := s.st.Device(st.DeviceID)
		fp := identity.Fingerprint(s.ident.Public(), peer.PublicKey)
		waiting := awaiting || !s.transport.PeerConnected("", st.DeviceID)
		res := api.PairingResult{
			PeerID:                 api.DeviceID(st.DeviceID),
			Fingerprint:            fp,
			AwaitingLocalApproval:  !st.Allowed,
			AwaitingRemoteApproval: waiting,
		}
		s.rt.Lock()
		if o.succeed(res, time.Now()) {
			s.operationChangedLocked(id)
		}
		s.rt.Unlock()
	}()
	return id, nil
}

// RecordIntroductions persists valid candidate vouches from a trusted peer.
func (s *Service) RecordIntroductions(peer string, backendID api.PluginID, candidates []rpc.Candidate) error {
	s.rt.Lock()
	on := s.pol.Settings.Sync.Introductions
	s.rt.Unlock()
	if !on {
		return nil
	}
	self := s.ident.DeviceID()
	var cs []store.Candidate
	for _, c := range candidates {
		if !ValidDeviceID(c.ID) || c.ID == self || c.ID == peer || c.Address == "" {
			continue
		}
		name := c.Name
		if !ValidDeviceName(name) {
			name = ""
		}
		cs = append(cs, store.Candidate{DeviceID: c.ID, Name: name, Address: []byte(c.Address)})
	}
	if err := s.st.ReplaceVouches(peer, string(backendID), cs, time.Now().UnixMilli(), VouchTTL.Milliseconds()); err != nil {
		return rpc.NewError(rpc.CodeInternal)
	}
	s.hooks.OnCandidateChanged(peer)
	return nil
}

// PairCandidate asks to pair with an introduced candidate now and retries while away.
func (s *Service) PairCandidate(ctx context.Context, requestID api.RequestID, deviceID string, backendID api.PluginID) (api.OperationID, error) {
	release, gerr := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return "", gerr
	}
	defer release()
	if requestID == "" || !ValidDeviceID(deviceID) {
		return "", fault.New(api.CodeInvalidArgument, "RequestID and a device ID are required")
	}
	var addr []byte
	var dialer PeerDialer
	return s.startPairing(requestID, "candidate\x00"+deviceID+"\x00"+string(backendID), api.PhaseConnecting,
		func() *fault.Error {
			now := time.Now().UnixMilli()
			rows, err := s.st.Candidates(now, VouchTTL.Milliseconds())
			if err != nil {
				return fault.New(api.CodeInternal, "could not read candidates")
			}
			addr = CandidateAddress(rows, deviceID, string(backendID))
			if addr == nil {
				return fault.New(api.CodeNotFound, "no such candidate (it may have expired)")
			}
			dialer = s.transport.PairingDialer(backendID)
			if dialer == nil {
				return fault.New(api.CodeUnsupported, "that sync backend cannot pair devices")
			}
			if err := s.st.RequestCandidate(deviceID, string(backendID), now); err != nil {
				return fault.New(api.CodeInternal, "could not save the request")
			}
			return nil
		},
		func() { s.hooks.OnCandidateChanged(deviceID) },
		func(ctx context.Context, _ *pairingOp) (st peerbackend.Standing, awaiting bool, err error) {
			st, awaiting, err = s.dialPeer(ctx, dialer, string(addr), deviceID, nil)
			if err == nil {
				_ = s.st.ClearCandidateRequest(deviceID)
				s.hooks.OnCandidateChanged(deviceID)
			}
			return
		})
}

func (s *Service) retryCandidatePeer(rctx context.Context, id string, addr []byte, d PeerDialer) {
	defer s.rt.Workers.Done()
	ctx, cancel := context.WithTimeout(rctx, PairTimeout)
	defer cancel()
	if _, _, err := s.dialPeer(ctx, d, string(addr), id, nil); err == nil {
		_ = s.st.ClearCandidateRequest(id)
		s.rt.Lock()
		delete(s.retries, id)
		s.rt.Unlock()
		s.transport.SyncPeerStates()
		s.hooks.OnCandidateChanged(id)
	}
}

// CandidateRetryEvery controls Devices' independent candidate pairing retry cadence.
var CandidateRetryEvery = 30 * time.Second

// ScheduleCandidateRetryLocked arms Devices' own periodic candidate retry timer under rt.Lock.
func (s *Service) ScheduleCandidateRetryLocked() {
	s.stopCandidateRetryLocked()
	s.candidateRetryTimer = time.AfterFunc(CandidateRetryEvery, s.candidateRetryTick)
}

// StopPairingTimersLocked runs after the last pairing worker exits.
func (s *Service) StopPairingTimersLocked() {
	s.offers.StopTimerLocked()
	s.stopCandidateRetryLocked()
}

func (s *Service) PairingCodeStateLocked(now time.Time) api.PairingCodeState {
	if c := s.offers.CodeLocked(now); c.Code != "" {
		return api.PairingCodeState{Active: true, ExpiresAtMs: c.Expires.UnixMilli()}
	}
	return api.PairingCodeState{}
}

func (s *Service) stopCandidateRetryLocked() {
	if s.candidateRetryTimer != nil {
		s.candidateRetryTimer.Stop()
		s.candidateRetryTimer = nil
	}
}

func (s *Service) candidateRetryTick() {
	s.rt.Lock()
	if s.rt.Phase() != api.LifecycleRunning {
		s.rt.Unlock()
		return
	}
	s.rt.Workers.Add(1)
	s.rt.Unlock()
	defer s.rt.Workers.Done()

	s.RetryCandidates()

	s.rt.Lock()
	if s.rt.Phase() == api.LifecycleRunning {
		s.ScheduleCandidateRetryLocked()
	}
	s.rt.Unlock()
}

// RetryCandidates retries pending candidate pairing requests on Devices' retry schedule.
func (s *Service) RetryCandidates() {
	now := time.Now()
	reqs, err := s.st.CandidateRequests(now.UnixMilli(), RequestTTL.Milliseconds())
	if err != nil || len(reqs) == 0 {
		return
	}
	rows, err := s.st.Candidates(now.UnixMilli(), VouchTTL.Milliseconds())
	if err != nil {
		return
	}
	for _, r := range reqs {
		if _, derr := s.st.Device(r.DeviceID); derr == nil {
			_ = s.st.ClearCandidateRequest(r.DeviceID)
			continue
		}
		addr := CandidateAddress(rows, r.DeviceID, r.InstanceID)
		dialer := s.transport.PairingDialer(api.PluginID(r.InstanceID))
		if addr == nil || dialer == nil {
			continue
		}
		s.rt.Lock()
		if !s.rt.Active() || !s.retries.Take(r.DeviceID, now) {
			s.rt.Unlock()
			continue
		}
		rctx := s.rt.Run()
		s.rt.Workers.Add(1)
		s.rt.Unlock()
		go s.retryCandidatePeer(rctx, r.DeviceID, addr, dialer)
	}
}

var pairChannelRPCErrors = map[string]struct {
	code api.Code
	msg  string
}{
	rpc.CodeUnsupported:     {api.CodeUnsupported, "this backend does not support channel pairing"},
	rpc.CodeInvalidArgument: {api.CodeInvalidArgument, "the provider rejected channel pairing"},
	rpc.CodeConflict:        {api.CodeConflict, "the backend already has a pairing or pairing is in progress"},
	rpc.CodeInvalidState:    {api.CodeInvalidState, "the backend has no pairing to resume"},
}

// Register under the same lock that starts Stop. A provider uses the run
// lifetime even when automatic or global sync is disabled.
func (s *Service) startChannelPairing() (context.Context, *fault.Error) {
	s.rt.Lock()
	defer s.rt.Unlock()
	if s.rt.Closing() {
		return nil, fault.EngineClosed
	}
	if err := s.rt.NeedRunningLocked(); err != nil {
		return nil, err
	}
	if !s.rt.NetworkUp() {
		return nil, fault.New(api.CodeUnavailable, "the network runtime is starting")
	}
	s.rt.Workers.Add(1)
	return s.rt.Run(), nil
}

// PairChannel pairs an external channel provider instance and registers its channel.
func (s *Service) PairChannel(ctx context.Context, backendID api.PluginID, code string) (api.Channel, error) {
	if (rpc.ChannelPair{Code: code}).Validate() != nil {
		return api.Channel{}, fault.New(api.CodeInvalidArgument, "channel pairing requires six ASCII digits")
	}
	release, gerr := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return api.Channel{}, gerr
	}
	defer release()
	run, gerr := s.startChannelPairing()
	if gerr != nil {
		return api.Channel{}, gerr
	}
	defer s.rt.Workers.Done()
	pairer := s.transport.ChannelPairer(backendID)
	if pairer == nil {
		return api.Channel{}, fault.New(api.CodeNotFound, "no such external-channel backend")
	}
	if pairer.Preparing() {
		return api.Channel{}, fault.New(api.CodeUnavailable, "the backend is changing versions")
	}
	if !pairer.SupportsPairing() {
		return api.Channel{}, fault.New(api.CodeUnsupported, "this backend does not support channel pairing")
	}
	generation := s.obs.Generation()
	pairCtx, cancel := lifecycle.DeriveContext(ctx, run)
	defer cancel()
	remote, name, err := pairer.PairChannel(pairCtx, code)
	if pairCtx.Err() != nil {
		return api.Channel{}, fault.Context(pairCtx.Err())
	}
	if err != nil {
		if re, ok := errors.AsType[*rpc.Error](err); ok {
			if spec, found := pairChannelRPCErrors[re.Code]; found {
				return api.Channel{}, fault.New(spec.code, spec.msg)
			}
		}
		return api.Channel{}, fault.New(api.CodeUnavailable, "channel pairing could not complete")
	}
	s.pluginChanges.Lock()
	defer s.pluginChanges.Unlock()
	if pairer.Preparing() {
		return api.Channel{}, fault.New(api.CodeUnavailable, "the backend changed during pairing")
	}
	// Serialize publication with run retirement, never the provider call.
	s.rt.Commits.RLock()
	defer s.rt.Commits.RUnlock()
	s.rt.Lock()
	current := s.rt.Active() && !s.rt.Closing() && s.rt.Run() == run && s.rt.NetworkUp()
	s.rt.Unlock()
	if !current {
		return api.Channel{}, fault.Context(context.Canceled)
	}
	if err := ctx.Err(); err != nil {
		return api.Channel{}, fault.Context(err)
	}
	ch, ferr := s.AddChannel(api.AddChannelRequest{BackendID: backendID, RemoteContext: remote, ReportedName: name}, generation, false)
	if ferr != nil {
		return api.Channel{}, ferr
	}
	return ch, nil
}

// RefreshConnections explicitly probes peer sessions and refreshes link status.
func (s *Service) RefreshConnections(ctx context.Context, deviceID string) ([]api.Device, error) {
	release, gerr := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return nil, gerr
	}
	defer release()
	s.rt.Lock()
	err := s.needNetworkLocked()
	s.rt.Unlock()
	if err != nil {
		return nil, err
	}
	var targetIDs []string
	if deviceID != "" {
		d, derr := s.st.Device(deviceID)
		if derr != nil || d.Trust == store.TrustRevoked {
			return nil, StoreError(cmp.Or(derr, store.ErrDeviceNotFound))
		}
		targetIDs = []string{deviceID}
	}
	pctx, cancel := context.WithTimeout(ctx, refreshConnectionsTimeout)
	defer cancel()
	if s.transport.ProbeAllPeers(pctx, targetIDs) {
		s.rt.Lock()
		s.rt.BumpNetworkGeneration()
		s.rt.Unlock()
		s.transport.SyncPeerStates()
	}
	out, derr := s.ListDevices()
	if derr != nil {
		return nil, derr
	}
	if deviceID != "" {
		s.hooks.OnDeviceChanged(deviceID)
	} else {
		for _, d := range out {
			s.hooks.OnDeviceChanged(d.ID)
		}
	}
	return out, nil
}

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

	"github.com/uniclipboard/unic/engine/internal/events"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/operations"
	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/peerbackend"
	"github.com/uniclipboard/unic/internal/rendezvous"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin/rpc"
)

const defaultPairingBackend = ids.Plugin("builtin.tailcat")

const refreshConnectionsTimeout = 8 * time.Second

// PairingCode is a sensitive 6-digit code shown on this device.
type PairingCode struct {
	Code        string `json:"code"`
	ExpiresAtMs int64  `json:"expires_at_ms"`
}

// PairingCodeState reports whether a pairing code is active without revealing it.
type PairingCodeState struct {
	Active      bool  `json:"active"`
	ExpiresAtMs int64 `json:"expires_at_ms,omitempty"`
}

// SensitiveTicket is a standalone full pairing ticket.
type SensitiveTicket struct {
	Ticket      string `json:"ticket"`
	ExpiresAtMs int64  `json:"expires_at_ms"`
}

// JoinRequest pairs with a device showing a 6-digit code.
type JoinRequest struct {
	BackendID ids.Plugin
	RequestID ids.Request
	Code      string
}

// JoinTicketRequest pairs with a device that issued a standalone ticket.
type JoinTicketRequest struct {
	BackendID ids.Plugin
	RequestID ids.Request
	Ticket    string
}

// PairCandidateRequest requests pairing with an introduced candidate device.
type PairCandidateRequest struct {
	RequestID ids.Request
	DeviceID  string
	BackendID ids.Plugin
}

// PairChannelRequest pairs an external channel provider instance.
type PairChannelRequest struct {
	BackendID ids.Plugin
	Code      string
}

// PeerDialer abstracts one peer-session backend's pairing address and connect attempt.
type PeerDialer interface {
	ID() ids.Plugin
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
	PairingDialer(backend ids.Plugin) PeerDialer
	ChannelPairer(backend ids.Plugin) ChannelPairer
	PeerConnected(instanceID, peerID string) bool
	SyncPeerStates()
	ProbeAllPeers(ctx context.Context, targetIDs []string) (needNetGen bool)
}

// PairingConfig attaches runtime, operation, policy, and transport wiring to Devices.
type PairingConfig struct {
	Runtime          *lifecycle.Lifetime[lifecycle.Lifecycle, lifecycle.RuntimeState]
	Events           *events.Stream[events.Kind, events.ObjectRef]
	Ops              *operations.RequestIndex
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

func (p *pairingOp) Retention() (ids.Request, int64, bool) {
	return p.op.RequestID, p.op.UpdatedAtMs, p.op.Done()
}

func (p *pairingOp) Published() bool                { return true }
func (p *pairingOp) Snapshot() operations.Operation { return p.op.Clone() }

func (p *pairingOp) markConnecting(now time.Time) bool {
	if p.op.Done() {
		return false
	}
	p.op.Phase = operations.PhaseConnecting
	p.op.UpdatedAtMs = now.UnixMilli()
	return true
}

func (p *pairingOp) fail(ee *fault.Error, now time.Time) bool {
	if p.op.Done() {
		return false
	}
	p.op.Phase = operations.PhaseFailed
	p.op.Error = ee
	p.op.UpdatedAtMs = now.UnixMilli()
	return true
}

func (p *pairingOp) succeed(res operations.PairingResult, now time.Time) bool {
	if p.op.Done() {
		return false
	}
	p.op.Phase = operations.PhaseSucceeded
	p.op.Pairing = &res
	p.op.UpdatedAtMs = now.UnixMilli()
	return true
}

type rendezvousFaultSpec struct {
	code      fault.Code
	msg       string
	retryable bool
	retryMs   int64
}

var rendezvousFaults = map[rendezvous.Reason]rendezvousFaultSpec{
	rendezvous.Incomplete:  {fault.Incomplete, "enter all 6 digits of the code", false, 0},
	rendezvous.Invalid:     {fault.Invalid, "that is not a unic pairing code", false, 0},
	rendezvous.Expired:     {fault.Expired, "this code has expired or was already used; ask for a new one", false, 0},
	rendezvous.RateLimited: {fault.RateLimited, "too many tries; wait a minute and try again", true, 60_000},
	rendezvous.Unavailable: {fault.Unavailable, "the pairing code service is unavailable; pair with the full address instead", true, 0},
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
	code   fault.Code
	msg    string
}{
	{peerbackend.ErrSelf, fault.InvalidArgument, "that is this device itself"},
	{peerbackend.ErrBadAddress, fault.InvalidArgument, "that is not a valid pairing ticket"},
	{peerbackend.ErrProtocol, fault.ProtocolMismatch, "the other device uses an incompatible protocol version"},
	{peerbackend.ErrIdentity, fault.IdentityMismatch, "the other device is not the one the ticket names"},
	{peerbackend.ErrBadProof, fault.IdentityMismatch, "the other device is not the one the ticket names"},
	{peerbackend.ErrNotRunning, fault.InvalidState, "the engine is not running"},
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
	return fault.Retryable(fault.New(fault.Unavailable, "could not reach the device"))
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
func (s *Service) PairUsedBy(backend ids.Plugin, transcript [32]byte, proof []byte) bool {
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
		return fault.New(fault.Unsupported, "no peer-to-peer backend is installed")
	}
	return nil
}

func (s *Service) newTicket(ctx context.Context, backend ids.Plugin, purpose string) (rendezvous.Ticket, *fault.Error) {
	backend = cmp.Or(backend, defaultPairingBackend)
	dialer := s.transport.PairingDialer(backend)
	if dialer == nil {
		return rendezvous.Ticket{}, fault.New(fault.Unsupported, "that sync backend cannot pair devices")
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
		return rendezvous.Ticket{}, fault.Retryable(fault.New(fault.Unavailable, "the backend has no address to offer yet"))
	}
	if addr == "" || len(addr) > rendezvous.MaxAccess {
		return rendezvous.Ticket{}, fault.New(fault.Internal, "the backend gave an unusable address")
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
func (s *Service) CreatePairingCode(ctx context.Context) (PairingCode, error) {
	return s.CreatePairingCodeVia(ctx, defaultPairingBackend)
}

// CreatePairingCodeVia creates a new 6-digit pairing code on backend.
func (s *Service) CreatePairingCodeVia(ctx context.Context, backend ids.Plugin) (PairingCode, error) {
	release, gerr := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return PairingCode{}, gerr
	}
	defer release()
	backend = cmp.Or(backend, defaultPairingBackend)
	t, nerr := s.newTicket(ctx, backend, rpc.AddressPairingCode)
	if nerr != nil {
		return PairingCode{}, nerr
	}
	rv := s.rv()
	cctx, cancel := s.callCtx(ctx)
	defer cancel()
	c, err := rv.Create(cctx, t)
	if err != nil {
		return PairingCode{}, mapNetErr(err)
	}
	s.rt.Lock()
	oldCode, expires := s.offers.InstallLocked(string(backend), t, c)
	s.rt.Unlock()
	s.consumeCode(oldCode)
	return PairingCode{Code: c.Code, ExpiresAtMs: expires.UnixMilli()}, nil
}

// GetPairingCode returns the active pairing code, if still valid.
func (s *Service) GetPairingCode(ctx context.Context) (PairingCode, bool, error) {
	release, gerr := s.rt.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return PairingCode{}, false, gerr
	}
	defer release()
	s.rt.Lock()
	c := s.offers.CodeLocked(time.Now())
	s.rt.Unlock()
	if c.Code == "" {
		return PairingCode{}, false, nil
	}
	return PairingCode{Code: c.Code, ExpiresAtMs: c.Expires.UnixMilli()}, true, nil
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
func (s *Service) ExportPairingTicket(ctx context.Context) (SensitiveTicket, error) {
	return s.ExportPairingTicketVia(ctx, defaultPairingBackend)
}

// ExportPairingTicketVia exports or creates a standalone pairing ticket on backend.
func (s *Service) ExportPairingTicketVia(ctx context.Context, backend ids.Plugin) (SensitiveTicket, error) {
	release, gerr := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return SensitiveTicket{}, gerr
	}
	defer release()
	backend = cmp.Or(backend, defaultPairingBackend)
	s.rt.Lock()
	if nerr := s.rt.NeedRunningLocked(); nerr != nil {
		s.rt.Unlock()
		return SensitiveTicket{}, nerr
	}
	text, expiry := s.offers.TicketLocked(string(backend))
	s.rt.Unlock()
	if text != "" {
		return SensitiveTicket{Ticket: text, ExpiresAtMs: expiry}, nil
	}
	t, nerr := s.newTicket(ctx, backend, rpc.AddressExport)
	if nerr != nil {
		return SensitiveTicket{}, nerr
	}
	s.rt.Lock()
	old, _ := s.offers.InstallLocked(string(backend), t, rendezvous.Code{})
	text, expiry = s.offers.TicketLocked(string(backend))
	s.rt.Unlock()
	s.consumeCode(old)
	return SensitiveTicket{Ticket: text, ExpiresAtMs: expiry}, nil
}

// JoinByCode pairs with the device showing a 6-digit code.
func (s *Service) JoinByCode(ctx context.Context, req JoinRequest) (ids.Operation, error) {
	release, gerr := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return "", gerr
	}
	defer release()
	if req.RequestID == "" {
		return "", fault.New(fault.InvalidArgument, "RequestID is required")
	}
	code, ok := rendezvous.NormalizeCode(req.Code)
	if !ok {
		return "", fault.New(fault.Incomplete, "enter all 6 digits of the code")
	}
	return s.startPairing(req.RequestID, "join\x00"+string(req.BackendID)+"\x00"+code, operations.PhaseResolving, func(ctx context.Context, p *pairingOp) (peerbackend.Standing, bool, error) {
		t, err := s.rv().Resolve(ctx, code)
		if err != nil {
			return peerbackend.Standing{}, false, err
		}
		s.rt.Lock()
		if p.markConnecting(time.Now()) {
			s.operationChangedLocked(p.op.ID)
		}
		s.rt.Unlock()
		return s.joinTicket(ctx, t, req.BackendID)
	})
}

// JoinByTicket pairs with the device that issued a full standalone ticket.
func (s *Service) JoinByTicket(ctx context.Context, req JoinTicketRequest) (ids.Operation, error) {
	release, gerr := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return "", gerr
	}
	defer release()
	if req.RequestID == "" {
		return "", fault.New(fault.InvalidArgument, "RequestID is required")
	}
	t, ok := rendezvous.ParseText(req.Ticket)
	if !ok {
		return "", fault.New(fault.InvalidArgument, "that is not a valid pairing ticket")
	}
	return s.startPairing(req.RequestID, "ticket\x00"+string(req.BackendID)+"\x00"+t.Encode(), operations.PhaseConnecting, func(ctx context.Context, _ *pairingOp) (peerbackend.Standing, bool, error) {
		return s.joinTicket(ctx, t, req.BackendID)
	})
}

func (s *Service) joinTicket(ctx context.Context, t rendezvous.Ticket, backend ids.Plugin) (peerbackend.Standing, bool, error) {
	if t.Transport != rendezvous.TransportPeerSessions {
		return peerbackend.Standing{}, false, fault.New(fault.Unsupported, "no installed sync backend can use this ticket")
	}
	if bytes.Equal(t.Device, s.ident.Public()) {
		return peerbackend.Standing{}, false, peerbackend.ErrSelf
	}
	backend = cmp.Or(backend, ids.Plugin(t.Backend))
	dialer := s.transport.PairingDialer(backend)
	if dialer == nil || dialer.ImplementationID() != t.Backend || !utf8.Valid(t.Access) {
		return peerbackend.Standing{}, false, fault.New(fault.Unsupported, "no installed sync backend can use this ticket")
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

func (s *Service) reservePairingLocked(req ids.Request, hash [sha256.Size]byte, phase operations.Phase) (*pairingOp, bool, *fault.Error) {
	now := time.Now()
	key := operations.Key{Kind: string(operations.OperationPairing), Digest: hash}
	entry, id, err := s.ops.Match(req, key, now)
	if err != nil {
		return nil, false, err
	}
	if entry != nil || id != "" {
		existing, _ := s.ops.Lookup(id).(*pairingOp)
		return existing, true, nil
	}
	ms := now.UnixMilli()
	p := &pairingOp{op: operations.Operation{
		ID: s.ops.NextID(), RequestID: req, Kind: operations.OperationPairing,
		CreatedAtMs: ms, UpdatedAtMs: ms, Phase: phase,
	}}
	if !s.ops.Reserve(p.op.ID, p) {
		return nil, false, fault.Retryable(fault.New(fault.ResourceExhausted, "too many operations in progress"))
	}
	s.ops.BindOperation(req, key, p.op.ID)
	s.operationChangedLocked(p.op.ID)
	return p, false, nil
}

func (s *Service) operationChangedLocked(id ids.Operation) {
	s.ev.Publish([]events.ObjectRef{{Type: "operation", ID: string(id)}}, events.Operations)
}

func (s *Service) startPairing(req ids.Request, param string, phase operations.Phase,
	work func(ctx context.Context, p *pairingOp) (peerbackend.Standing, bool, error)) (ids.Operation, error) {
	return s.startPairingWithAccept(req, param, phase, nil, nil, work)
}

func (s *Service) startPairingWithAccept(req ids.Request, param string, phase operations.Phase,
	onAcceptLocked func() *fault.Error, afterAccept func(),
	work func(ctx context.Context, p *pairingOp) (peerbackend.Standing, bool, error)) (ids.Operation, error) {
	hash := sha256.Sum256([]byte(param))
	s.rt.Lock()
	if nerr := s.needNetworkLocked(); nerr != nil {
		key := operations.Key{Kind: string(operations.OperationPairing), Digest: hash}
		if _, id, _ := s.ops.Replay(req, key); id != "" {
			s.rt.Unlock()
			return id, nil
		}
		s.rt.Unlock()
		return "", nerr
	}
	o, existing, oerr := s.reservePairingLocked(req, hash, phase)
	if oerr != nil {
		s.rt.Unlock()
		return "", oerr
	}
	if existing {
		id := o.op.ID
		s.rt.Unlock()
		return id, nil
	}
	id := o.op.ID
	if onAcceptLocked != nil {
		if aerr := onAcceptLocked(); aerr != nil {
			if o.fail(aerr, time.Now()) {
				s.operationChangedLocked(id)
			}
			s.rt.Unlock()
			return "", aerr
		}
	}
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
		res := operations.PairingResult{
			PeerID:                 ids.Device(st.DeviceID),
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
func (s *Service) RecordIntroductions(peer string, backendID ids.Plugin, candidates []rpc.Candidate) error {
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
func (s *Service) PairCandidate(ctx context.Context, req PairCandidateRequest) (ids.Operation, error) {
	release, gerr := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return "", gerr
	}
	defer release()
	if req.RequestID == "" || !ValidDeviceID(req.DeviceID) {
		return "", fault.New(fault.InvalidArgument, "RequestID and a device ID are required")
	}
	rows, err := s.st.Candidates(time.Now().UnixMilli(), VouchTTL.Milliseconds())
	if err != nil {
		return "", fault.New(fault.Internal, "could not read candidates")
	}
	addr := CandidateAddress(rows, req.DeviceID, string(req.BackendID))
	if addr == nil {
		return "", fault.New(fault.NotFound, "no such candidate (it may have expired)")
	}
	dialer := s.transport.PairingDialer(req.BackendID)
	if dialer == nil {
		return "", fault.New(fault.Unsupported, "that sync backend cannot pair devices")
	}
	return s.startPairingWithAccept(req.RequestID, "candidate\x00"+req.DeviceID+"\x00"+string(req.BackendID), operations.PhaseConnecting,
		func() *fault.Error {
			now := time.Now().UnixMilli()
			_ = s.st.SetCandidateIgnored(req.DeviceID, false, now)
			if err := s.st.RequestCandidate(req.DeviceID, string(req.BackendID), now); err != nil {
				return fault.New(fault.Internal, "could not save the request")
			}
			return nil
		},
		func() { s.hooks.OnCandidateChanged(req.DeviceID) },
		func(ctx context.Context, _ *pairingOp) (st peerbackend.Standing, awaiting bool, err error) {
			st, awaiting, err = s.dialPeer(ctx, dialer, string(addr), req.DeviceID, nil)
			if err == nil {
				_ = s.st.ClearCandidateRequest(req.DeviceID)
				s.hooks.OnCandidateChanged(req.DeviceID)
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
	s.StopCandidateRetryLocked()
	s.candidateRetryTimer = time.AfterFunc(CandidateRetryEvery, s.candidateRetryTick)
}

// StopCandidateRetryLocked stops Devices' periodic candidate retry timer under rt.Lock.
func (s *Service) StopCandidateRetryLocked() {
	if s.candidateRetryTimer != nil {
		s.candidateRetryTimer.Stop()
		s.candidateRetryTimer = nil
	}
}

func (s *Service) candidateRetryTick() {
	s.rt.Lock()
	if s.rt.Phase() != lifecycle.LifecycleRunning {
		s.rt.Unlock()
		return
	}
	s.rt.Workers.Add(1)
	s.rt.Unlock()
	defer s.rt.Workers.Done()

	s.RetryCandidates()

	s.rt.Lock()
	if s.rt.Phase() == lifecycle.LifecycleRunning {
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
		dialer := s.transport.PairingDialer(ids.Plugin(r.InstanceID))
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
	code fault.Code
	msg  string
}{
	rpc.CodeUnsupported:     {fault.Unsupported, "this backend does not support channel pairing"},
	rpc.CodeInvalidArgument: {fault.InvalidArgument, "the provider rejected channel pairing"},
	rpc.CodeConflict:        {fault.Conflict, "the backend already has a pairing or pairing is in progress"},
	rpc.CodeInvalidState:    {fault.InvalidState, "the backend has no pairing to resume"},
}

// PairChannel pairs an external channel provider instance and registers its channel.
func (s *Service) PairChannel(ctx context.Context, req PairChannelRequest) (Channel, error) {
	if (rpc.ChannelPair{Code: req.Code}).Validate() != nil {
		return Channel{}, fault.New(fault.InvalidArgument, "channel pairing requires six ASCII digits")
	}
	release, gerr := s.rt.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return Channel{}, gerr
	}
	pairer := s.transport.ChannelPairer(req.BackendID)
	release()
	if pairer == nil {
		return Channel{}, fault.New(fault.NotFound, "no such external-channel backend")
	}
	if pairer.Preparing() {
		return Channel{}, fault.New(fault.Unavailable, "the backend is changing versions")
	}
	if !pairer.SupportsPairing() {
		return Channel{}, fault.New(fault.Unsupported, "this backend does not support channel pairing")
	}
	generation := s.obs.Generation()
	remote, name, err := pairer.PairChannel(ctx, req.Code)
	if ctx.Err() != nil {
		return Channel{}, fault.Context(ctx.Err())
	}
	if err != nil {
		if re, ok := errors.AsType[*rpc.Error](err); ok {
			if spec, found := pairChannelRPCErrors[re.Code]; found {
				return Channel{}, fault.New(spec.code, spec.msg)
			}
		}
		return Channel{}, fault.New(fault.Unavailable, "channel pairing could not complete")
	}
	s.pluginChanges.Lock()
	defer s.pluginChanges.Unlock()
	if pairer.Preparing() {
		return Channel{}, fault.New(fault.Unavailable, "the backend changed during pairing")
	}
	release, gerr = s.rt.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return Channel{}, gerr
	}
	defer release()
	ch, ferr := s.AddChannel(AddChannelRequest{BackendID: req.BackendID, RemoteContext: remote, ReportedName: name}, generation, false)
	if ferr != nil {
		return Channel{}, ferr
	}
	return ch, nil
}

// RefreshConnections explicitly probes peer sessions and refreshes link status.
func (s *Service) RefreshConnections(ctx context.Context, deviceID string) ([]Device, error) {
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

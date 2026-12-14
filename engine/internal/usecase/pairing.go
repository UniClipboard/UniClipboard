package usecase

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"time"
	"unicode/utf8"

	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/operations"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/peerbackend"
	"github.com/uniclipboard/unic/internal/rendezvous"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// callCtx ends when either ctx or the session layer's run ends, so that a
// suspend or stop does not leave a call waiting on the network.
func (e *Node) callCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	e.lifetime.Lock()
	rc := e.lifetime.Run()
	e.lifetime.Unlock()
	c, cancel := context.WithCancel(ctx)
	if rc == nil {
		return c, cancel
	}
	stop := context.AfterFunc(rc, cancel)
	return c, func() { stop(); cancel() }
}

// mapNetErr turns a failure of the session layer into a redacted engine error.
func mapNetErr(err error) *fault.Error {
	var ee *fault.Error
	switch {
	case errors.As(err, &ee):
		return ee
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return fault.Context(err)
	case errors.Is(err, peerbackend.ErrSelf):
		return fault.New(fault.InvalidArgument, "that is this device itself")
	case errors.Is(err, peerbackend.ErrBadAddress):
		return fault.New(fault.InvalidArgument, "that is not a valid pairing ticket")
	case errors.Is(err, peerbackend.ErrProtocol):
		return fault.New(fault.ProtocolMismatch, "the other device uses an incompatible protocol version")
	case errors.Is(err, peerbackend.ErrIdentity), errors.Is(err, peerbackend.ErrBadProof):
		return fault.New(fault.IdentityMismatch, "the other device is not the one the ticket names")
	case errors.Is(err, peerbackend.ErrNotRunning):
		return fault.New(fault.InvalidState, "the engine is not running")
	}
	if ce, ok := codeFailure(err); ok {
		return ce
	}
	return fault.Retryable(fault.New(fault.Unavailable, "could not reach the device"))
}

// ---- tickets ----

// rv is the code service client, following rendezvous_url.
func (e *Node) rv() *rendezvous.Client {
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	return e.offers.ServiceLocked(e.settings.RendezvousURL)
}

// consumeCode tells the code service a code is used up. Best effort, in the
// background; Close waits for it with the other operations.
func (e *Node) consumeCode(code string) {
	if code == "" {
		return
	}
	rv := e.rv()
	e.lifetime.Lock()
	if e.lifetime.Closing() || e.lifetime.Stopping() {
		e.lifetime.Unlock()
		return
	}
	parent := e.lifetime.Run()
	e.lifetime.Workers.Add(1)
	e.lifetime.Unlock()
	go func() {
		defer e.lifetime.Workers.Done()
		if parent == nil {
			parent = context.Background()
		}
		ctx, cancel := context.WithTimeout(parent, 10*time.Second)
		defer cancel()
		rv.Consume(ctx, code)
	}()
}

// pairUsedBy is the session layer's question whether a peer's PairProof
// belongs to the live ticket. A match uses the ticket up: one ticket, one
// device. A ticket is only good on the backend that issued it.
func (e *Node) pairUsedBy(backend ids.Plugin, t [32]byte, proof []byte) bool {
	e.lifetime.Lock()
	code, ok := e.offers.RedeemLocked(string(backend), t, proof)
	e.lifetime.Unlock()
	e.consumeCode(code)
	return ok
}

// newTicket makes a ticket for backend from the address it reports.
func (e *Node) newTicket(ctx context.Context, backend ids.Plugin, purpose string) (rendezvous.Ticket, *fault.Error) {
	if backend == "" {
		backend = BackendTailcat
	}
	pp, pair := e.pairingBackend(backend)
	if pp == nil {
		return rendezvous.Ticket{}, fault.New(fault.Unsupported, "that sync backend cannot pair devices")
	}
	e.lifetime.Lock()
	rerr := e.needRunningLocked()
	e.lifetime.Unlock()
	if rerr != nil {
		return rendezvous.Ticket{}, rerr
	}
	cctx, cancel := e.callCtx(ctx)
	defer cancel()
	addr, err := pair.PairingAddress(cctx, purpose)
	if err != nil {
		return rendezvous.Ticket{}, fault.Retryable(fault.New(fault.Unavailable, "the backend has no address to offer yet"))
	}
	if addr == "" || len(addr) > rendezvous.MaxAccess {
		return rendezvous.Ticket{}, fault.New(fault.Internal, "the backend gave an unusable address")
	}
	return rendezvous.Ticket{Transport: rendezvous.TransportPeerSessions, Backend: pp.implementation, Device: e.ident.Public(),
		Access: []byte(addr), Token: rendezvous.NewToken()}, nil
}

// pairingBackend finds a running out-of-process backend that can pair.
func (e *Node) pairingBackend(id ids.Plugin) (*peerProcBackend, plugin.PeerPairing) {
	e.lifetime.Lock()
	ps := e.peerProcs
	e.lifetime.Unlock()
	for _, p := range ps {
		if p.id == id {
			if pair, ok := p.pb.(plugin.PeerPairing); ok {
				return p, pair
			}
		}
	}
	return nil, nil
}

// CreatePairingCode shows a new code (replacing the previous ticket only if
// this succeeds). The code finds this device; it grants nobody any trust.
func (e *Node) CreatePairingCode(ctx context.Context) (PairingCode, error) {
	return e.CreatePairingCodeVia(ctx, BackendTailcat)
}

// CreatePairingCodeVia is CreatePairingCode for a chosen sync backend instance.
func (e *Node) CreatePairingCodeVia(ctx context.Context, backend ids.Plugin) (PairingCode, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return PairingCode{}, gerr
	}
	defer release()
	if backend == "" {
		backend = BackendTailcat
	}
	t, nerr := e.newTicket(ctx, backend, rpc.AddressPairingCode)
	if nerr != nil {
		return PairingCode{}, nerr
	}
	rv := e.rv()
	cctx, cancel := e.callCtx(ctx)
	defer cancel()
	c, err := rv.Create(cctx, t)
	if err != nil {
		return PairingCode{}, mapNetErr(err)
	}
	e.lifetime.Lock()
	oldCode, expires := e.offers.InstallLocked(string(backend), t, c)
	e.lifetime.Unlock()
	e.consumeCode(oldCode)
	return PairingCode{Code: c.Code, ExpiresAtMs: expires.UnixMilli()}, nil
}

// GetPairingCode returns the code being shown, if it is still valid.
func (e *Node) GetPairingCode(ctx context.Context) (PairingCode, bool, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return PairingCode{}, false, gerr
	}
	defer release()
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	c := e.offers.CodeLocked(time.Now())
	if c.Code == "" {
		return PairingCode{}, false, nil
	}
	return PairingCode{Code: c.Code, ExpiresAtMs: c.Expires.UnixMilli()}, true, nil
}

// CancelPairingCode withdraws the code and its ticket. They are invalid
// locally when this returns; telling the code service is best effort.
func (e *Node) CancelPairingCode(ctx context.Context) error {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return gerr
	}
	defer release()
	e.lifetime.Lock()
	code := e.offers.WithdrawLocked()
	e.lifetime.Unlock()
	e.consumeCode(code)
	return nil
}

// ExportPairingTicket returns the live ticket as text, for pairing without
// the code service (copy, command line, QR). It makes a ticket if none is live.
// The text is a secret equal to a password; show it only when the user asks.
func (e *Node) ExportPairingTicket(ctx context.Context) (SensitiveTicket, error) {
	return e.ExportPairingTicketVia(ctx, BackendTailcat)
}

// ExportPairingTicketVia is ExportPairingTicket for a chosen sync backend instance.
func (e *Node) ExportPairingTicketVia(ctx context.Context, backend ids.Plugin) (SensitiveTicket, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return SensitiveTicket{}, gerr
	}
	defer release()
	if backend == "" {
		backend = BackendTailcat
	}
	e.lifetime.Lock()
	if nerr := e.needRunningLocked(); nerr != nil {
		e.lifetime.Unlock()
		return SensitiveTicket{}, nerr
	}
	text, expiry := e.offers.TicketLocked(string(backend))
	e.lifetime.Unlock()
	if text != "" {
		return SensitiveTicket{Ticket: text, ExpiresAtMs: expiry}, nil
	}
	t, nerr := e.newTicket(ctx, backend, rpc.AddressExport)
	if nerr != nil {
		return SensitiveTicket{}, nerr
	}
	e.lifetime.Lock()
	old, _ := e.offers.InstallLocked(string(backend), t, rendezvous.Code{})
	text, expiry = e.offers.TicketLocked(string(backend))
	e.lifetime.Unlock()
	e.consumeCode(old)
	return SensitiveTicket{Ticket: text, ExpiresAtMs: expiry}, nil
}

// ---- joining ----

// JoinByCode pairs with the device showing a code. The result arrives through
// the returned operation. Both users must still approve each other.
func (e *Node) JoinByCode(ctx context.Context, req JoinRequest) (OperationID, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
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
	return e.startPairing(req.RequestID, "join\x00"+string(req.BackendID)+"\x00"+code, PhaseResolving, func(ctx context.Context, p *pairingOp) (peerbackend.Standing, bool, error) {
		t, err := e.rv().Resolve(ctx, code)
		if err != nil {
			return peerbackend.Standing{}, false, err
		}
		e.lifetime.Lock()
		if p.markConnecting(time.Now()) {
			e.operationIDChangedLocked(p.op.ID)
		}
		e.lifetime.Unlock()
		return e.joinTicket(ctx, t, req.BackendID)
	})
}

// JoinByTicket pairs with the device that issued a full ticket (the way that
// needs no code service). Both users must still approve each other.
func (e *Node) JoinByTicket(ctx context.Context, req JoinTicketRequest) (OperationID, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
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
	return e.startPairing(req.RequestID, "ticket\x00"+string(req.BackendID)+"\x00"+t.Encode(), PhaseConnecting, func(ctx context.Context, _ *pairingOp) (peerbackend.Standing, bool, error) {
		return e.joinTicket(ctx, t, req.BackendID)
	})
}

// joinTicket connects to the issuer of t, which must be the very device the
// ticket names. The caller selects a local instance of its implementation.
// An unsupported transport or implementation never falls back to Tailcat.
func (e *Node) joinTicket(ctx context.Context, t rendezvous.Ticket, backend ids.Plugin) (peerbackend.Standing, bool, error) {
	if t.Transport != rendezvous.TransportPeerSessions {
		return peerbackend.Standing{}, false, fault.New(fault.Unsupported, "no installed sync backend can use this ticket")
	}
	if bytes.Equal(t.Device, e.ident.Public()) {
		return peerbackend.Standing{}, false, peerbackend.ErrSelf
	}
	if backend == "" {
		backend = ids.Plugin(t.Backend)
	}
	pp, pair := e.pairingBackend(backend)
	if pp == nil || pp.implementation != t.Backend || !utf8.Valid(t.Access) {
		return peerbackend.Standing{}, false, fault.New(fault.Unsupported, "no installed sync backend can use this ticket")
	}
	return e.dialPeer(ctx, pp, pair, string(t.Access), identity.DeviceID(t.Device), t.Token)
}

// dialPeer makes one explicit attempt to reach expect at addr. tok is the
// pairing token of a ticket, or nil when the address came from an introduction.
func (e *Node) dialPeer(ctx context.Context, pp *peerProcBackend, pair plugin.PeerPairing, addr, expect string, tok []byte) (peerbackend.Standing, bool, error) {
	aid, err := pp.NewAttempt(addr, expect, tok)
	if err != nil {
		return peerbackend.Standing{}, false, fault.Retryable(fault.New(fault.Unavailable, "too many pairing attempts at once"))
	}
	defer pp.EndAttempt(aid)
	res, err := pair.Connect(ctx, rpc.Connect{AttemptID: aid, Address: addr, ExpectedPeerID: expect})
	if err != nil {
		if re, ok := errors.AsType[*rpc.Error](err); ok {
			switch re.Code {
			case "identity_mismatch", "bad_proof":
				return peerbackend.Standing{}, false, peerbackend.ErrIdentity
			case "protocol_mismatch":
				return peerbackend.Standing{}, false, peerbackend.ErrProtocol
			case rpc.CodeInvalidArgument:
				return peerbackend.Standing{}, false, peerbackend.ErrBadAddress
			}
		}
		return peerbackend.Standing{}, false, err
	}
	if res.PeerID != expect {
		return peerbackend.Standing{}, false, peerbackend.ErrIdentity
	}
	d, derr := e.st.Device(res.PeerID)
	if derr != nil {
		return peerbackend.Standing{}, false, peerbackend.ErrIdentity // the handshake leaves a record; without one nothing was proven
	}
	b, _ := e.st.InstanceBinding(res.PeerID, string(pp.id))
	return peerbackend.Standing{DeviceID: res.PeerID, Name: d.Name,
		Allowed: devices.Authorized(d, b)}, res.AwaitingRemoteApproval, nil
}

// startPairing registers the operation (or finds the one this RequestID made)
// and runs work in the background. The sensitive parameter is only hashed.
func (e *Node) startPairing(req RequestID, param string, phase Phase,
	work func(ctx context.Context, p *pairingOp) (peerbackend.Standing, bool, error)) (OperationID, error) {

	hash := sha256.Sum256([]byte(param))
	e.lifetime.Lock()
	if nerr := e.needNetworkLocked(); nerr != nil {
		// A repeated request still gets its original answer.
		key := operations.Key{Kind: string(OperationPairing), Digest: hash}
		if _, id, _ := e.ops.Replay(req, key); id != "" {
			e.lifetime.Unlock()
			return id, nil
		}
		e.lifetime.Unlock()
		return "", nerr
	}
	o, existing, oerr := e.reservePairingLocked(req, hash, phase)
	if oerr != nil {
		e.lifetime.Unlock()
		return "", oerr
	}
	if existing {
		id := o.op.ID
		e.lifetime.Unlock()
		return id, nil
	}
	id, rctx := o.op.ID, e.lifetime.Run()
	e.lifetime.Workers.Add(1)
	e.lifetime.Unlock()

	go func() {
		defer e.lifetime.Workers.Done()
		ctx, cancel := context.WithTimeout(rctx, devices.PairTimeout)
		defer cancel()
		st, awaiting, err := work(ctx, o)
		if err != nil {
			ee := mapNetErr(err)
			e.lifetime.Lock()
			if o.fail(ee, time.Now()) {
				e.operationIDChangedLocked(id)
			}
			e.lifetime.Unlock()
			return
		}
		e.syncPeerStates() // the new device is known now; a ready one connects
		peer, _ := e.st.Device(st.DeviceID)
		fp := identity.Fingerprint(e.ident.Public(), peer.PublicKey)
		waiting := awaiting || !e.anyConnected(st.DeviceID)
		res := PairingResult{PeerID: ids.Device(st.DeviceID), Fingerprint: fp,
			AwaitingLocalApproval: !st.Allowed, AwaitingRemoteApproval: waiting}
		e.lifetime.Lock()
		if o.succeed(res, time.Now()) {
			e.operationIDChangedLocked(id)
		}
		e.lifetime.Unlock()
	}()
	return id, nil
}

// GetOperation returns an operation while it is retained.
func (e *Node) GetOperation(ctx context.Context, id OperationID) (Operation, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return Operation{}, gerr
	}
	defer release()
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	op, err := e.ops.Get(id, time.Now())
	if err != nil {
		return Operation{}, err
	}
	return op, nil
}

// ListOperations returns all operations currently retained by this instance,
// newest first.
func (e *Node) ListOperations(ctx context.Context) ([]Operation, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return nil, gerr
	}
	defer release()
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	return e.ListOperationsLocked(time.Now()), nil
}

// anyConnected: a live session with the device through any backend.
func (e *Node) anyConnected(id string) bool {
	e.lifetime.Lock()
	ps := e.peerProcs
	e.lifetime.Unlock()
	for _, p := range ps {
		if p.Connected(id) {
			return true
		}
	}
	return false
}

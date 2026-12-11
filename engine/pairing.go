package engine

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/peerbackend"
	"github.com/uniclipboard/unic/internal/rendezvous"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// pairTimeout bounds one pairing attempt (dial plus handshake).
const pairTimeout = 45 * time.Second

// pairingState owns the local ticket offer, its code announcement, and the
// rendezvous clients and retry state used for pairing. Engine.mu guards it.
type pairingState struct {
	offer         *liveTicket
	codeTimer     *time.Timer
	codeExpires   time.Time
	codeActive    bool
	generation    uint64
	defaultClient *rendezvous.Client
	customClient  *rendezvous.Client
	retries       candidateRetries
}

func newPairingState(client *rendezvous.Client) pairingState {
	if client == nil {
		client = rendezvous.NewWithURL("")
	}
	return pairingState{defaultClient: client}
}

func (p *pairingState) client(url string) *rendezvous.Client {
	if url == "" {
		return p.defaultClient
	}
	if p.customClient == nil || p.customClient.URL != url {
		p.customClient = rendezvous.NewWithURL(url)
	}
	return p.customClient
}

func (p *pairingState) replace(offer *liveTicket) (previous *liveTicket) {
	previous, p.offer = p.offer, offer
	return previous
}

func (p *pairingState) publishCode(offer *liveTicket, expire func(uint64)) string {
	old := p.replace(offer)
	p.stopTimer()
	p.codeActive, p.codeExpires = true, offer.expires
	p.generation++
	generation := p.generation
	p.codeTimer = time.AfterFunc(time.Until(offer.expires), func() { expire(generation) })
	if old != nil {
		return old.code
	}
	return ""
}

func (p *pairingState) expireCode(generation uint64) bool {
	if generation != p.generation || !p.codeActive {
		return false
	}
	p.codeActive = false
	return true
}

func (p *pairingState) stopTimer() {
	if p.codeTimer != nil {
		p.codeTimer.Stop()
		p.codeTimer = nil
	}
}

func (p *pairingState) withdraw() (code string, wasActive bool) {
	if old := p.replace(nil); old != nil {
		code = old.code
	}
	if p.codeActive {
		p.stopTimer()
		p.codeActive = false
		p.generation++
		return code, true
	}
	return code, false
}

func (p *pairingState) codeState(now time.Time) PairingCodeState {
	if p.codeActive && now.Before(p.codeExpires) {
		return PairingCodeState{Active: true, ExpiresAtMs: p.codeExpires.UnixMilli()}
	}
	return PairingCodeState{}
}

func (p *pairingState) currentCode(now time.Time) (PairingCode, bool) {
	offer := p.offer
	if offer == nil || offer.code == "" || !now.Before(offer.expires) {
		return PairingCode{}, false
	}
	return PairingCode{Code: offer.code, ExpiresAtMs: offer.expires.UnixMilli()}, true
}

func (p *pairingState) currentTicket(backend PluginID, now time.Time) (SensitiveTicket, bool) {
	offer := p.offer
	if offer == nil || offer.backend != backend || !now.Before(offer.expires) {
		return SensitiveTicket{}, false
	}
	return SensitiveTicket{Ticket: offer.text, ExpiresAtMs: offer.expires.UnixMilli()}, true
}

func (p *pairingState) matchesProof(backend PluginID, transcript [32]byte, proof []byte, now time.Time) bool {
	offer := p.offer
	return offer != nil && offer.backend == backend && now.Before(offer.expires) &&
		identity.VerifyPairProof(offer.tok, transcript, proof) == nil
}

// callCtx ends when either ctx or the session layer's run ends, so that a
// suspend or stop does not leave a call waiting on the network.
func (e *Engine) callCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	e.mu.Lock()
	rc := e.lifecycle.runCtx
	e.mu.Unlock()
	c, cancel := context.WithCancel(ctx)
	if rc == nil {
		return c, cancel
	}
	stop := context.AfterFunc(rc, cancel)
	return c, func() { stop(); cancel() }
}

// mapNetErr turns a failure of the session layer into a redacted engine error.
func mapNetErr(err error) *Error {
	var ee *Error
	switch {
	case errors.As(err, &ee):
		return ee
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return ctxErr(err)
	case errors.Is(err, peerbackend.ErrSelf):
		return newErr(CodeInvalidArgument, "that is this device itself")
	case errors.Is(err, peerbackend.ErrBadAddress):
		return newErr(CodeInvalidArgument, "that is not a valid pairing ticket")
	case errors.Is(err, peerbackend.ErrProtocol):
		return newErr(CodeProtocolMismatch, "the other device uses an incompatible protocol version")
	case errors.Is(err, peerbackend.ErrIdentity), errors.Is(err, peerbackend.ErrBadProof):
		return newErr(CodeIdentityMismatch, "the other device is not the one the ticket names")
	case errors.Is(err, peerbackend.ErrNotRunning):
		return newErr(CodeInvalidState, "the engine is not running")
	}
	if ce, ok := codeFailure(err); ok {
		return ce
	}
	return retryable(newErr(CodeUnavailable, "could not reach the device"))
}

// ---- tickets ----

// liveTicket is the one pairing ticket this device offers. It dies on first
// use, on expiry, or when replaced. code is the rendezvous code standing for
// it, "" if it was only exported as text. Guarded by Engine.mu.
type liveTicket struct {
	backend PluginID // the backend whose connections may redeem it
	tok     []byte
	expires time.Time
	code    string
	text    string
}

// rv is the code service client, following rendezvous_url.
func (e *Engine) rv() *rendezvous.Client {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.pairing.client(strings.TrimRight(e.settings.value.RendezvousURL, "/"))
}

// consumeCode tells the code service a code is used up. Best effort, in the
// background; Close waits for it with the other operations.
func (e *Engine) consumeCode(code string) {
	if code == "" {
		return
	}
	rv := e.rv()
	e.mu.Lock()
	if e.lifecycle.closing {
		e.mu.Unlock()
		return
	}
	parent := e.lifecycle.runCtx
	e.lifecycle.opWG.Add(1)
	e.mu.Unlock()
	go func() {
		defer e.lifecycle.opWG.Done()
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
func (e *Engine) pairUsedBy(backend PluginID, t [32]byte, proof []byte) bool {
	e.mu.Lock()
	if !e.pairing.matchesProof(backend, t, proof, time.Now()) {
		e.mu.Unlock()
		return false
	}
	code := e.withdrawPairingOfferLocked()
	e.mu.Unlock()
	e.consumeCode(code)
	return true
}

// newTicket makes a ticket for backend from the address it reports.
func (e *Engine) newTicket(ctx context.Context, backend PluginID, purpose string) (rendezvous.Ticket, *Error) {
	if backend == "" {
		backend = BackendTailcat
	}
	pp, pair := e.pairingBackend(backend)
	if pp == nil {
		return rendezvous.Ticket{}, newErr(CodeUnsupported, "that sync backend cannot pair devices")
	}
	e.mu.Lock()
	rerr := e.needRunningLocked()
	e.mu.Unlock()
	if rerr != nil {
		return rendezvous.Ticket{}, rerr
	}
	cctx, cancel := e.callCtx(ctx)
	defer cancel()
	addr, err := pair.PairingAddress(cctx, purpose)
	if err != nil {
		return rendezvous.Ticket{}, retryable(newErr(CodeUnavailable, "the backend has no address to offer yet"))
	}
	if len(addr) == 0 || len(addr) > rendezvous.MaxAccess {
		return rendezvous.Ticket{}, newErr(CodeInternal, "the backend gave an unusable address")
	}
	return rendezvous.Ticket{Transport: rendezvous.TransportPeerSessions, Backend: pp.implementation, Device: e.ident.Public(),
		Access: []byte(addr), Token: rendezvous.NewToken()}, nil
}

// pairingBackend finds a running out-of-process backend that can pair.
func (e *Engine) pairingBackend(id PluginID) (*peerProcBackend, plugin.PeerPairing) {
	e.mu.Lock()
	ps := e.pluginRegistry.peerBackends
	e.mu.Unlock()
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
func (e *Engine) CreatePairingCode(ctx context.Context) (PairingCode, error) {
	return e.CreatePairingCodeVia(ctx, BackendTailcat)
}

// CreatePairingCodeVia is CreatePairingCode for a chosen sync backend instance.
func (e *Engine) CreatePairingCodeVia(ctx context.Context, backend PluginID) (PairingCode, error) {
	release, gerr := e.enter(ctx)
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
	e.mu.Lock()
	oldCode := e.pairing.publishCode(
		&liveTicket{backend: backend, tok: t.Token, expires: c.Expires, code: c.Code, text: t.Text()},
		e.expirePairingCode,
	)
	e.commitLocked(EventPairingCode)
	e.mu.Unlock()
	if oldCode != "" {
		e.consumeCode(oldCode)
	}
	return PairingCode{Code: c.Code, ExpiresAtMs: c.Expires.UnixMilli()}, nil
}

func (e *Engine) expirePairingCode(generation uint64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.pairing.expireCode(generation) {
		e.commitLocked(EventPairingCode)
	}
}

// withdrawPairingOfferLocked revokes the local offer before notifying the code
// service outside Engine.mu.
func (e *Engine) withdrawPairingOfferLocked() string {
	code, wasActive := e.pairing.withdraw()
	if wasActive {
		e.commitLocked(EventPairingCode)
	}
	return code
}

// GetPairingCode returns the code being shown, if it is still valid.
func (e *Engine) GetPairingCode(ctx context.Context) (PairingCode, bool, error) {
	release, gerr := e.enter(ctx)
	if gerr != nil {
		return PairingCode{}, false, gerr
	}
	defer release()
	e.mu.Lock()
	defer e.mu.Unlock()
	code, ok := e.pairing.currentCode(time.Now())
	return code, ok, nil
}

// CancelPairingCode withdraws the code and its ticket. They are invalid
// locally when this returns; telling the code service is best effort.
func (e *Engine) CancelPairingCode(ctx context.Context) error {
	release, gerr := e.enter(ctx)
	if gerr != nil {
		return gerr
	}
	defer release()
	e.mu.Lock()
	code := e.withdrawPairingOfferLocked()
	e.mu.Unlock()
	e.consumeCode(code)
	return nil
}

// ExportPairingTicket returns the live ticket as text, for pairing without
// the code service (copy, command line, QR). It makes a ticket if none is live.
// The text is a secret equal to a password; show it only when the user asks.
func (e *Engine) ExportPairingTicket(ctx context.Context) (SensitiveTicket, error) {
	return e.ExportPairingTicketVia(ctx, BackendTailcat)
}

// ExportPairingTicketVia is ExportPairingTicket for a chosen sync backend instance.
func (e *Engine) ExportPairingTicketVia(ctx context.Context, backend PluginID) (SensitiveTicket, error) {
	release, gerr := e.enter(ctx)
	if gerr != nil {
		return SensitiveTicket{}, gerr
	}
	defer release()
	if backend == "" {
		backend = BackendTailcat
	}
	e.mu.Lock()
	if nerr := e.needRunningLocked(); nerr != nil {
		e.mu.Unlock()
		return SensitiveTicket{}, nerr
	}
	if current, ok := e.pairing.currentTicket(backend, time.Now()); ok {
		e.mu.Unlock()
		return current, nil
	}
	e.mu.Unlock()
	t, nerr := e.newTicket(ctx, backend, rpc.AddressExport)
	if nerr != nil {
		return SensitiveTicket{}, nerr
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	exp := time.Now().Add(rendezvous.MaxLifetime)
	text := t.Text()
	e.pairing.replace(&liveTicket{backend: backend, tok: t.Token, expires: exp, text: text})
	return SensitiveTicket{Ticket: text, ExpiresAtMs: exp.UnixMilli()}, nil
}

// ---- joining ----

// JoinByCode pairs with the device showing a code. The result arrives through
// the returned operation. Both users must still approve each other.
func (e *Engine) JoinByCode(ctx context.Context, req JoinRequest) (OperationID, error) {
	release, gerr := e.enter(ctx)
	if gerr != nil {
		return "", gerr
	}
	defer release()
	if req.RequestID == "" {
		return "", newErr(CodeInvalidArgument, "RequestID is required")
	}
	code, ok := rendezvous.NormalizeCode(req.Code)
	if !ok {
		return "", newErr(CodeIncomplete, "enter all 6 digits of the code")
	}
	return e.startPairing(req.RequestID, "join\x00"+string(req.BackendID)+"\x00"+code, PhaseResolving, func(ctx context.Context, op OperationID) (peerbackend.Standing, bool, error) {
		t, err := e.rv().Resolve(ctx, code)
		if err != nil {
			return peerbackend.Standing{}, false, err
		}
		e.updateOp(op, func(o *Operation) { o.Phase = PhaseConnecting })
		return e.joinTicket(ctx, t, req.BackendID)
	})
}

// JoinByTicket pairs with the device that issued a full ticket (the way that
// needs no code service). Both users must still approve each other.
func (e *Engine) JoinByTicket(ctx context.Context, req JoinTicketRequest) (OperationID, error) {
	release, gerr := e.enter(ctx)
	if gerr != nil {
		return "", gerr
	}
	defer release()
	if req.RequestID == "" {
		return "", newErr(CodeInvalidArgument, "RequestID is required")
	}
	t, ok := rendezvous.ParseText(req.Ticket)
	if !ok {
		return "", newErr(CodeInvalidArgument, "that is not a valid pairing ticket")
	}
	return e.startPairing(req.RequestID, "ticket\x00"+string(req.BackendID)+"\x00"+t.Encode(), PhaseConnecting, func(ctx context.Context, _ OperationID) (peerbackend.Standing, bool, error) {
		return e.joinTicket(ctx, t, req.BackendID)
	})
}

// joinTicket connects to the issuer of t, which must be the very device the
// ticket names. The caller selects a local instance of its implementation.
// An unsupported transport or implementation never falls back to Tailcat.
func (e *Engine) joinTicket(ctx context.Context, t rendezvous.Ticket, backend PluginID) (peerbackend.Standing, bool, error) {
	if t.Transport != rendezvous.TransportPeerSessions {
		return peerbackend.Standing{}, false, newErr(CodeUnsupported, "no installed sync backend can use this ticket")
	}
	if string(t.Device) == string(e.ident.Public()) {
		return peerbackend.Standing{}, false, peerbackend.ErrSelf
	}
	return e.joinVia(ctx, t, backend)
}

// joinVia dials a ticket through the out-of-process backend that issued it.
// The Engine owns the attempt: it fixes the address, the peer that must answer
// and the token, so the backend can only carry bytes. Trust is not granted
// here; the handshake leaves the device pending until a person approves it.
func (e *Engine) joinVia(ctx context.Context, t rendezvous.Ticket, backend PluginID) (peerbackend.Standing, bool, error) {
	if backend == "" {
		backend = PluginID(t.Backend)
	}
	pp, pair := e.pairingBackend(backend)
	if pp == nil || pp.implementation != t.Backend || !utf8.Valid(t.Access) {
		return peerbackend.Standing{}, false, newErr(CodeUnsupported, "no installed sync backend can use this ticket")
	}
	return e.dialPeer(ctx, pp, pair, string(t.Access), identity.DeviceID(t.Device), t.Token)
}

// dialPeer makes one explicit attempt to reach expect at addr. tok is the
// pairing token of a ticket, or nil when the address came from an introduction.
func (e *Engine) dialPeer(ctx context.Context, pp *peerProcBackend, pair plugin.PeerPairing, addr, expect string, tok []byte) (peerbackend.Standing, bool, error) {
	aid, err := pp.authority.newAttempt(addr, expect, tok)
	if err != nil {
		return peerbackend.Standing{}, false, retryable(newErr(CodeUnavailable, "too many pairing attempts at once"))
	}
	defer pp.authority.endAttempt(aid)
	res, err := pair.Connect(ctx, rpc.Connect{AttemptID: aid, Address: addr, ExpectedPeerID: expect})
	if err != nil {
		var re *rpc.Error
		if errors.As(err, &re) {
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
		Allowed: d.Trust == store.TrustTrusted && b.State == store.BindingAuthorized}, res.AwaitingRemoteApproval, nil
}

// startPairing registers the operation (or finds the one this RequestID made)
// and runs work in the background. The sensitive parameter is only hashed.
func (e *Engine) startPairing(req RequestID, param string, phase Phase,
	work func(ctx context.Context, op OperationID) (peerbackend.Standing, bool, error)) (OperationID, error) {

	hash := sha256.Sum256([]byte(param))
	e.mu.Lock()
	if nerr := e.needNetworkLocked(); nerr != nil {
		// A repeated request still gets its original answer.
		if old := e.ops.reqs[req]; old != nil && old.hash == hash {
			id := old.op.ID
			e.mu.Unlock()
			return id, nil
		}
		e.mu.Unlock()
		return "", nerr
	}
	o, existing, oerr := e.newOpLocked(OperationPairing, req, hash, phase)
	if oerr != nil {
		e.mu.Unlock()
		return "", oerr
	}
	if existing {
		id := o.op.ID
		e.mu.Unlock()
		return id, nil
	}
	id, rctx := o.op.ID, e.lifecycle.runCtx
	e.lifecycle.opWG.Add(1)
	e.mu.Unlock()

	go func() {
		defer e.lifecycle.opWG.Done()
		ctx, cancel := context.WithTimeout(rctx, pairTimeout)
		defer cancel()
		st, awaiting, err := work(ctx, id)
		if err != nil {
			ee := mapNetErr(err)
			e.updateOp(id, func(o *Operation) { o.Phase, o.Error = PhaseFailed, ee })
			return
		}
		e.reconcile() // the new device is known now; a ready one connects
		peer, _ := e.st.Device(st.DeviceID)
		fp := identity.Fingerprint(e.ident.Public(), peer.PublicKey)
		waiting := awaiting || !e.anyConnected(st.DeviceID) // not under e.mu: updateOp holds it
		e.updateOp(id, func(o *Operation) {
			o.Phase = PhaseSucceeded
			o.Pairing = &PairingResult{PeerID: DeviceID(st.DeviceID), Fingerprint: fp,
				AwaitingLocalApproval: !st.Allowed, AwaitingRemoteApproval: waiting}
		})
	}()
	return id, nil
}

// GetOperation returns an operation while it is retained.
func (e *Engine) GetOperation(ctx context.Context, id OperationID) (Operation, error) {
	release, gerr := e.enter(ctx)
	if gerr != nil {
		return Operation{}, gerr
	}
	defer release()
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ops.prune(time.Now(), e.res.OperationTTL)
	o := e.ops.byID[id]
	if o == nil || o.unpublished {
		if e.foreign(string(id)) {
			return Operation{}, newErr(CodeResourceExpired, "the operation belongs to an earlier instance")
		}
		return Operation{}, newErr(CodeNotFound, "no such operation (it may have expired)")
	}
	return o.op.clone(), nil
}

// ListOperations returns all operations currently retained by this instance,
// newest first.
func (e *Engine) ListOperations(ctx context.Context) ([]Operation, error) {
	release, gerr := e.enter(ctx)
	if gerr != nil {
		return nil, gerr
	}
	defer release()
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ops.prune(time.Now(), e.res.OperationTTL)
	list := e.ops.list()
	for i, j := 0, len(list)-1; i < j; i, j = i+1, j-1 {
		list[i], list[j] = list[j], list[i]
	}
	return list, nil
}

// anyConnected: a live session with the device through any backend.
func (e *Engine) anyConnected(id string) bool {
	e.mu.Lock()
	ps := e.pluginRegistry.peerBackends
	e.mu.Unlock()
	for _, p := range ps {
		if p.connected(id) {
			return true
		}
	}
	return false
}

package devices

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"time"

	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/peerbackend"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// The identity handshake of an out-of-process peer_sessions backend
// (sync-backend-contract §3, identity-protocol §4). The Engine keeps the device
// key, the Hello nonces and the transcript; the backend only carries bytes. No
// state survives a handshake that failed, finished or timed out.
const (
	handshakeTTL   = 60 * time.Second
	MaxHandshakes  = 8
	attemptTTL     = 5 * time.Minute
	maxAttempts    = 16
	maxSessions    = 1024
	nonceMemory    = 10 * time.Minute
	maxNonceMemory = 4096
)

var b64 = base64.RawURLEncoding

// attempt is an explicit outgoing connection the Engine started: it is bound
// to one address, optionally to the peer it must prove to be, and to the
// pairing token it proves possession of. A backend cannot make one up.
type attempt struct {
	id       string
	address  string // secret
	expected string // required peer ID, or ""
	tok      []byte // pairing token, never leaves the Engine
	expires  time.Time
	conn     string // the connection that took it
}

type handshake struct {
	conn    string
	dir     string
	attempt *attempt
	binding []byte
	mine    identity.Hello
	mineEnc []byte
	peer    identity.Hello
	version byte
	t       [32]byte
	proved  bool
	started time.Time

	localRuntimeGeneration uint64
}

// NewAttempt registers an explicit attempt and returns its ID.
func (b *Authority[C]) NewAttempt(address, expected string, tok []byte) (string, error) {
	b.Mu.Lock()
	defer b.Mu.Unlock()
	now := time.Now()
	b.sweepLocked(now)
	if len(b.att) >= maxAttempts {
		return "", rpc.NewError(rpc.CodeExhausted)
	}
	a := &attempt{id: identifier(32), address: address, expected: expected, tok: bytes.Clone(tok), expires: now.Add(attemptTTL)}
	if b.att == nil {
		b.att = map[string]*attempt{}
	}
	b.att[a.id] = a
	return a.id, nil
}

// EndAttempt ends the attempt; it can grant nothing afterwards.
func (b *Authority[C]) EndAttempt(id string) {
	b.Mu.Lock()
	delete(b.att, id)
	b.Mu.Unlock()
}

// IdentityHello starts the handshake of one connection.
func (b *Authority[C]) IdentityHello(_ context.Context, r rpc.IdentityHello) (rpc.IdentityHelloResult, error) {
	return b.Begin(r, 0)
}

func (b *Authority[C]) Begin(r rpc.IdentityHello, generation uint64) (rpc.IdentityHelloResult, error) {
	binding, derr := b64.DecodeString(r.ContextBinding)
	if derr != nil {
		return rpc.IdentityHelloResult{}, rpc.NewError(rpc.CodeInvalidArgument)
	}
	b.Mu.Lock()
	defer b.Mu.Unlock()
	now := time.Now()
	b.sweepLocked(now)
	if b.hs[r.ConnectionID] != nil || b.sess[r.ConnectionID] != nil {
		return rpc.IdentityHelloResult{}, rpc.NewError(rpc.CodeConflict)
	}
	if len(b.hs) >= MaxHandshakes {
		return rpc.IdentityHelloResult{}, rpc.NewError(rpc.CodeExhausted)
	}
	var att *attempt
	if r.AttemptID != nil {
		att = b.att[*r.AttemptID]
		switch {
		case att == nil:
			return rpc.IdentityHelloResult{}, rpc.NewError(rpc.CodeNotFound)
		case r.Direction != "outgoing":
			return rpc.IdentityHelloResult{}, rpc.NewError(rpc.CodeInvalidArgument)
		case att.conn != "":
			return rpc.IdentityHelloResult{}, rpc.NewError(rpc.CodeConflict)
		}
		att.conn = r.ConnectionID
	}
	hello, err := identity.NewRuntimeHello(b.Identity.Public(), generation)
	if err != nil {
		return rpc.IdentityHelloResult{}, rpc.NewError(rpc.CodeInternal)
	}
	enc := hello.Encode()
	if b.hs == nil {
		b.hs = map[string]*handshake{}
	}
	b.hs[r.ConnectionID] = &handshake{
		conn: r.ConnectionID, dir: r.Direction, attempt: att,
		binding: binding, mine: hello, mineEnc: enc, started: now,
		localRuntimeGeneration: generation,
	}
	return rpc.IdentityHelloResult{Hello: b64.EncodeToString(enc)}, nil
}

// fail drops the handshake and frees its attempt.
func (b *Authority[C]) failLocked(h *handshake, code string) error {
	delete(b.hs, h.conn)
	if h.attempt != nil {
		delete(b.att, h.attempt.id) // an attempt serves one connection
	}
	return rpc.NewError(code)
}

func (b *Authority[C]) live(conn string, now time.Time) (*handshake, error) {
	b.sweepLocked(now)
	h := b.hs[conn]
	if h == nil {
		return nil, rpc.NewError(rpc.CodeNotFound)
	}
	return h, nil
}

// IdentityProve takes the peer's Hello and signs this connection's transcript.
func (b *Authority[C]) IdentityProve(_ context.Context, r rpc.IdentityProve) (rpc.IdentityProveResult, error) {
	raw, derr := b64.DecodeString(r.PeerHello)
	if derr != nil {
		return rpc.IdentityProveResult{}, rpc.NewError(rpc.CodeInvalidArgument)
	}
	b.Mu.Lock()
	defer b.Mu.Unlock()
	now := time.Now()
	h, err := b.live(r.ConnectionID, now)
	if err != nil {
		return rpc.IdentityProveResult{}, err
	}
	if h.proved {
		return rpc.IdentityProveResult{}, rpc.NewError(rpc.CodeConflict)
	}
	peer, perr := identity.ParseHello(raw)
	if perr != nil {
		return rpc.IdentityProveResult{}, b.failLocked(h, rpc.CodeInvalidArgument)
	}
	version, verr := identity.SelectVersion(h.mine, peer)
	if verr != nil {
		return rpc.IdentityProveResult{}, b.failLocked(h, "protocol_mismatch")
	}
	if bytes.Equal(peer.PK, b.Identity.Public()) {
		return rpc.IdentityProveResult{}, b.failLocked(h, "identity_mismatch")
	}
	key := string(peer.Nonce)
	if _, seen := b.nonces[key]; seen || bytes.Equal(peer.Nonce, h.mine.Nonce) {
		return rpc.IdentityProveResult{}, b.failLocked(h, rpc.CodeReplay)
	}
	if h.attempt != nil && h.attempt.expected != "" && identity.DeviceID(peer.PK) != h.attempt.expected {
		return rpc.IdentityProveResult{}, b.failLocked(h, "identity_mismatch")
	}
	if len(b.nonces) >= maxNonceMemory {
		return rpc.IdentityProveResult{}, b.failLocked(h, rpc.CodeExhausted)
	}
	helloI, helloR, role := h.mineEnc, raw, identity.RoleInitiator
	if h.dir == "incoming" {
		helloI, helloR, role = raw, h.mineEnc, identity.RoleResponder
	}
	t, terr := identity.Transcript(identity.KindPeerSessions, h.binding, helloI, helloR)
	if terr != nil {
		return rpc.IdentityProveResult{}, b.failLocked(h, rpc.CodeInvalidArgument)
	}
	if b.nonces == nil {
		b.nonces = map[string]time.Time{}
	}
	b.nonces[key] = now
	h.peer, h.version, h.t, h.proved = peer, version, t, true
	out := rpc.IdentityProveResult{Proof: b64.EncodeToString(b.Identity.Prove(role, t))}
	if h.dir == "outgoing" && h.attempt != nil && len(h.attempt.tok) > 0 {
		pp := b64.EncodeToString(identity.PairProof(h.attempt.tok, t))
		out.PairProof = &pp
	}
	return out, nil
}

func sameAttempt(a *attempt, id *string) bool {
	if a == nil || id == nil {
		return a == nil && id == nil
	}
	return subtle.ConstantTimeCompare([]byte(a.id), []byte(*id)) == 1
}

// CheckPeer verifies the peer's proof and decides. The handshake ends here,
// whatever the outcome.
func (b *Authority[C]) CheckPeer(_ context.Context, r rpc.CheckPeer) (rpc.PeerDecision, error) {
	return b.checkPeer(r, nil)
}

// CheckPeerWithRuntime returns a negotiated generation only for an allowed
// session. It is never sent over the external plugin RPC boundary.
func (b *Authority[C]) CheckPeerWithRuntime(_ context.Context, r rpc.CheckPeer) (rpc.PeerDecision, uint64, error) {
	var generation uint64
	decision, err := b.checkPeer(r, &generation)
	return decision, generation, err
}

func (b *Authority[C]) checkPeer(r rpc.CheckPeer, generation *uint64) (rpc.PeerDecision, error) {
	proof, e1 := b64.DecodeString(r.PeerProof)
	var pair []byte
	var e2 error
	if r.PeerPairProof != nil {
		pair, e2 = b64.DecodeString(*r.PeerPairProof)
	}
	if e1 != nil || e2 != nil {
		return rpc.PeerDecision{}, rpc.NewError(rpc.CodeInvalidArgument)
	}
	b.Mu.Lock()
	h, err := b.live(r.ConnectionID, time.Now())
	if err != nil {
		b.Mu.Unlock()
		return rpc.PeerDecision{}, err
	}
	if !h.proved {
		b.Mu.Unlock()
		return rpc.PeerDecision{}, rpc.NewError(rpc.CodeInvalidState)
	}
	delete(b.hs, h.conn) // single use
	if h.attempt != nil {
		delete(b.att, h.attempt.id)
	}
	b.Mu.Unlock()
	if r.Direction != h.dir || !sameAttempt(h.attempt, r.AttemptID) {
		return rpc.PeerDecision{}, rpc.NewError(rpc.CodeBindingMismatch)
	}
	peerRole := identity.RoleResponder
	if h.dir == "incoming" {
		peerRole = identity.RoleInitiator
	}
	if identity.VerifyProof(h.peer.PK, peerRole, h.t, proof) != nil {
		return rpc.PeerDecision{}, rpc.NewError(rpc.CodeBadProof)
	}
	peerGeneration := h.peer.RuntimeGeneration(h.version)
	if h.version == identity.RuntimeGenerationVersion && peerGeneration == 0 {
		return rpc.PeerDecision{}, rpc.NewError(rpc.CodeBadProof)
	}
	id := identity.DeviceID(h.peer.PK)
	b.Mu.Lock()
	current := b.current(id, h.localRuntimeGeneration, peerGeneration)
	b.Mu.Unlock()
	if !current {
		return rpc.PeerDecision{}, rpc.NewError(rpc.CodeInvalidState)
	}
	ticket := false
	if pair != nil {
		// Only the initiator proves a ticket, and only a live local one counts.
		if h.dir != "incoming" || len(pair) != rpc.PairProofBytes || !b.Redeem(h.t, pair) {
			return rpc.PeerDecision{}, rpc.NewError(rpc.CodeBadPairProof)
		}
		ticket = true
	}
	v := peerbackend.Verified{PublicKey: h.peer.PK, Name: r.Hello.Name, Addr: r.Hello.Address, Context: []byte{}, Ticket: ticket}
	d, bd, rerr := b.recordPeer(id, v)
	switch {
	case errors.Is(rerr, errTooManyPending):
		return rpc.PeerDecision{PeerID: id, Decision: "reject"}, nil
	case errors.Is(rerr, store.ErrIdentityConflict):
		return rpc.PeerDecision{}, rpc.NewError("identity_mismatch")
	case rerr != nil:
		return rpc.PeerDecision{}, rpc.NewError(rpc.CodeInternal)
	}
	rev := Revision(d, bd)
	if !Authorized(d, bd) {
		return rpc.PeerDecision{PeerID: id, Decision: "pending", TrustRevision: rpc.U64(rev)}, nil
	}
	tok := identifier(32)
	gen, _ := b.Network()
	b.Mu.Lock()
	defer b.Mu.Unlock()
	if !b.current(id, h.localRuntimeGeneration, peerGeneration) {
		return rpc.PeerDecision{}, rpc.NewError(rpc.CodeInvalidState)
	}
	if len(b.sess) >= maxSessions {
		return rpc.PeerDecision{}, rpc.NewError(rpc.CodeExhausted)
	}
	if b.sess == nil {
		b.sess = map[string]*Session[C]{}
	}
	b.sess[h.conn] = &Session[C]{
		Connection: h.conn, Peer: id, Binding: bd.ID, BindingRevision: bd.AuthRevision, Token: tok, outgoing: h.dir == "outgoing",
		Trust: rev, gen: gen, localRuntimeGeneration: h.localRuntimeGeneration, peerRuntimeGeneration: peerGeneration,
	}
	if generation != nil {
		*generation = peerGeneration
	}
	return rpc.PeerDecision{PeerID: id, Decision: "allow", SessionToken: &tok, TrustRevision: rpc.U64(rev)}, nil
}

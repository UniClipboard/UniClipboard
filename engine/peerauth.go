package engine

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"sync"
	"time"

	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/peerbackend"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// The identity handshake of an out-of-process peer_sessions backend
// (sync-backend-contract §3, identity-protocol §4). The Engine keeps the device
// key, the Hello nonces and the transcript; the backend only carries bytes. No
// state survives a handshake that failed, finished or timed out.
const (
	handshakeTTL   = 60 * time.Second
	maxHandshakes  = 8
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

// session is a connection the Engine allowed. Step 3 validates connection
// events against it.
type session struct {
	conn           string
	peerID         string
	bindingID      string
	bindingAuthRev int64
	token          string
	outgoing       bool
	trustRev       uint64
	gen            uint64
	seq            uint64 // highest event sequence seen
	state          string // state reported at seq
	connected      bool
	ended          time.Time // set once disconnected, replaced or revoked

	localRuntimeGeneration uint64
	peerRuntimeGeneration  uint64
	reconnect              bool
	catchupClipboard       catchupClipboard
	connectedClipboard     catchupClipboard
}

// peerAuthorityState holds this backend's handshake and session authority.
// When both are needed, Engine.mu precedes this lock.
type peerAuthorityState struct {
	mu                     sync.Mutex
	handshakes             map[string]*handshake
	attempts               map[string]*attempt
	nonces                 map[string]time.Time
	sessions               map[string]*session
	confirmedStateRevision uint64 // copied on confirmation for send grants
	peerRuntimeGenerations map[string]uint64
	catchupDisconnected    map[string]catchupClipboard
}

func (auth *peerAuthorityState) confirmState(revision uint64) {
	auth.mu.Lock()
	auth.confirmedStateRevision = revision
	auth.mu.Unlock()
}

const endedMemory = 2 * time.Minute

// newAttempt registers an explicit attempt and returns its ID.
func (auth *peerAuthorityState) newAttempt(address, expected string, tok []byte) (string, error) {
	auth.mu.Lock()
	defer auth.mu.Unlock()
	now := time.Now()
	auth.sweepLocked(now)
	if len(auth.attempts) >= maxAttempts {
		return "", rpc.NewError(rpc.CodeExhausted)
	}
	a := &attempt{id: randHex(32), address: address, expected: expected, tok: bytes.Clone(tok), expires: now.Add(attemptTTL)}
	if auth.attempts == nil {
		auth.attempts = map[string]*attempt{}
	}
	auth.attempts[a.id] = a
	return a.id, nil
}

// endAttempt ends the attempt; it can grant nothing afterwards.
func (auth *peerAuthorityState) endAttempt(id string) {
	auth.mu.Lock()
	delete(auth.attempts, id)
	auth.mu.Unlock()
}

func (auth *peerAuthorityState) sweepLocked(now time.Time) {
	for k, h := range auth.handshakes {
		if now.Sub(h.started) > handshakeTTL {
			delete(auth.handshakes, k)
		}
	}
	for k, a := range auth.attempts {
		if now.After(a.expires) {
			delete(auth.attempts, k)
		}
	}
	for k, s := range auth.sessions {
		if !s.ended.IsZero() && now.Sub(s.ended) > endedMemory {
			delete(auth.sessions, k)
		}
	}
	for k, at := range auth.nonces {
		if now.Sub(at) > nonceMemory {
			delete(auth.nonces, k)
		}
	}
}

func rpcErr(code string) error { return rpc.NewError(code) }

// IdentityHello starts the handshake of one connection.
func (b *peerProcBackend) IdentityHello(_ context.Context, r rpc.IdentityHello) (rpc.IdentityHelloResult, error) {
	return b.authority.identityHello(r, 0, b.e.ident)
}

// IdentityHelloWithRuntime is the in-process handshake extension. The RPC
// entry point above keeps identity v1 and its DTOs.
func (b *peerProcBackend) IdentityHelloWithRuntime(_ context.Context, r rpc.IdentityHello) (rpc.IdentityHelloResult, error) {
	if !b.supportsRuntimeGeneration {
		return b.authority.identityHello(r, 0, b.e.ident)
	}
	b.e.mu.Lock()
	up, generation := b.e.lifecycle.netUp, b.e.lifecycle.runtimeGeneration.Load()
	b.e.mu.Unlock()
	if !up {
		return rpc.IdentityHelloResult{}, rpcErr(rpc.CodeUnavailable)
	}
	return b.authority.identityHello(r, generation, b.e.ident)
}

func (auth *peerAuthorityState) identityHello(r rpc.IdentityHello, generation uint64, ident *identity.Identity) (rpc.IdentityHelloResult, error) {
	binding, derr := b64.DecodeString(r.ContextBinding)
	if derr != nil {
		return rpc.IdentityHelloResult{}, rpcErr(rpc.CodeInvalidArgument)
	}
	auth.mu.Lock()
	defer auth.mu.Unlock()
	now := time.Now()
	auth.sweepLocked(now)
	if auth.handshakes[r.ConnectionID] != nil || auth.sessions[r.ConnectionID] != nil {
		return rpc.IdentityHelloResult{}, rpcErr(rpc.CodeConflict)
	}
	if len(auth.handshakes) >= maxHandshakes {
		return rpc.IdentityHelloResult{}, rpcErr(rpc.CodeExhausted)
	}
	var att *attempt
	if r.AttemptID != nil {
		att = auth.attempts[*r.AttemptID]
		switch {
		case att == nil:
			return rpc.IdentityHelloResult{}, rpcErr(rpc.CodeNotFound)
		case r.Direction != "outgoing":
			return rpc.IdentityHelloResult{}, rpcErr(rpc.CodeInvalidArgument)
		case att.conn != "":
			return rpc.IdentityHelloResult{}, rpcErr(rpc.CodeConflict)
		}
		att.conn = r.ConnectionID
	}
	hello, err := identity.NewRuntimeHello(ident.Public(), generation)
	if err != nil {
		return rpc.IdentityHelloResult{}, rpcErr(rpc.CodeInternal)
	}
	enc := hello.Encode()
	if auth.handshakes == nil {
		auth.handshakes = map[string]*handshake{}
	}
	auth.handshakes[r.ConnectionID] = &handshake{
		conn: r.ConnectionID, dir: r.Direction, attempt: att,
		binding: binding, mine: hello, mineEnc: enc, started: now,
		localRuntimeGeneration: generation,
	}
	return rpc.IdentityHelloResult{Hello: b64.EncodeToString(enc)}, nil
}

// fail drops the handshake and frees its attempt.
func (auth *peerAuthorityState) failLocked(h *handshake, code string) error {
	delete(auth.handshakes, h.conn)
	if h.attempt != nil {
		delete(auth.attempts, h.attempt.id) // an attempt serves one connection
	}
	return rpcErr(code)
}

func (auth *peerAuthorityState) live(conn string, now time.Time) (*handshake, error) {
	auth.sweepLocked(now)
	h := auth.handshakes[conn]
	if h == nil {
		return nil, rpcErr(rpc.CodeNotFound)
	}
	return h, nil
}

// IdentityProve takes the peer's Hello and signs this connection's transcript.
func (b *peerProcBackend) IdentityProve(_ context.Context, r rpc.IdentityProve) (rpc.IdentityProveResult, error) {
	return b.authority.identityProve(r, b.e.ident)
}

func (auth *peerAuthorityState) identityProve(r rpc.IdentityProve, ident *identity.Identity) (rpc.IdentityProveResult, error) {
	raw, derr := b64.DecodeString(r.PeerHello)
	if derr != nil {
		return rpc.IdentityProveResult{}, rpcErr(rpc.CodeInvalidArgument)
	}
	auth.mu.Lock()
	defer auth.mu.Unlock()
	now := time.Now()
	h, err := auth.live(r.ConnectionID, now)
	if err != nil {
		return rpc.IdentityProveResult{}, err
	}
	if h.proved {
		return rpc.IdentityProveResult{}, rpcErr(rpc.CodeConflict)
	}
	peer, perr := identity.ParseHello(raw)
	if perr != nil {
		return rpc.IdentityProveResult{}, auth.failLocked(h, rpc.CodeInvalidArgument)
	}
	version, verr := identity.SelectVersion(h.mine, peer)
	if verr != nil {
		return rpc.IdentityProveResult{}, auth.failLocked(h, "protocol_mismatch")
	}
	if bytes.Equal(peer.PK, ident.Public()) {
		return rpc.IdentityProveResult{}, auth.failLocked(h, "identity_mismatch")
	}
	key := string(peer.Nonce)
	if _, seen := auth.nonces[key]; seen || bytes.Equal(peer.Nonce, h.mine.Nonce) {
		return rpc.IdentityProveResult{}, auth.failLocked(h, rpc.CodeReplay)
	}
	if h.attempt != nil && h.attempt.expected != "" && identity.DeviceID(peer.PK) != h.attempt.expected {
		return rpc.IdentityProveResult{}, auth.failLocked(h, "identity_mismatch")
	}
	if len(auth.nonces) >= maxNonceMemory {
		return rpc.IdentityProveResult{}, auth.failLocked(h, rpc.CodeExhausted)
	}
	helloI, helloR, role := h.mineEnc, raw, identity.RoleInitiator
	if h.dir == "incoming" {
		helloI, helloR, role = raw, h.mineEnc, identity.RoleResponder
	}
	t, terr := identity.Transcript(identity.KindPeerSessions, h.binding, helloI, helloR)
	if terr != nil {
		return rpc.IdentityProveResult{}, auth.failLocked(h, rpc.CodeInvalidArgument)
	}
	if auth.nonces == nil {
		auth.nonces = map[string]time.Time{}
	}
	auth.nonces[key] = now
	h.peer, h.version, h.t, h.proved = peer, version, t, true
	out := rpc.IdentityProveResult{Proof: b64.EncodeToString(ident.Prove(role, t))}
	if h.dir == "outgoing" && h.attempt != nil && len(h.attempt.tok) > 0 {
		pp := b64.EncodeToString(identity.PairProof(h.attempt.tok, t))
		out.PairProof = &pp
	}
	return out, nil
}

func (auth *peerAuthorityState) takeProvedHandshake(conn string) (*handshake, error) {
	auth.mu.Lock()
	defer auth.mu.Unlock()
	h, err := auth.live(conn, time.Now())
	if err != nil {
		return nil, err
	}
	if !h.proved {
		return nil, rpcErr(rpc.CodeInvalidState)
	}
	delete(auth.handshakes, h.conn)
	if h.attempt != nil {
		delete(auth.attempts, h.attempt.id)
	}
	return h, nil
}

func sameAttempt(a *attempt, id *string) bool {
	if a == nil || id == nil {
		return a == nil && id == nil
	}
	return subtle.ConstantTimeCompare([]byte(a.id), []byte(*id)) == 1
}

// CheckPeer verifies the peer's proof and decides. The handshake ends here,
// whatever the outcome.
func (b *peerProcBackend) CheckPeer(_ context.Context, r rpc.CheckPeer) (rpc.PeerDecision, error) {
	return b.checkPeer(r, nil)
}

// CheckPeerWithRuntime returns a negotiated generation only for an allowed
// session. It is never sent over the external plugin RPC boundary.
func (b *peerProcBackend) CheckPeerWithRuntime(_ context.Context, r rpc.CheckPeer) (rpc.PeerDecision, uint64, error) {
	var generation uint64
	decision, err := b.checkPeer(r, &generation)
	return decision, generation, err
}

func (b *peerProcBackend) checkPeer(r rpc.CheckPeer, generation *uint64) (rpc.PeerDecision, error) {
	e := b.e
	proof, e1 := b64.DecodeString(r.PeerProof)
	var pair []byte
	var e2 error
	if r.PeerPairProof != nil {
		pair, e2 = b64.DecodeString(*r.PeerPairProof)
	}
	if e1 != nil || e2 != nil {
		return rpc.PeerDecision{}, rpcErr(rpc.CodeInvalidArgument)
	}
	h, err := b.authority.takeProvedHandshake(r.ConnectionID)
	if err != nil {
		return rpc.PeerDecision{}, err
	}
	if r.Direction != h.dir || !sameAttempt(h.attempt, r.AttemptID) {
		return rpc.PeerDecision{}, rpcErr(rpc.CodeBindingMismatch)
	}
	peerRole := identity.RoleResponder
	if h.dir == "incoming" {
		peerRole = identity.RoleInitiator
	}
	if identity.VerifyProof(h.peer.PK, peerRole, h.t, proof) != nil {
		return rpc.PeerDecision{}, rpcErr(rpc.CodeBadProof)
	}
	peerGeneration := h.peer.RuntimeGeneration(h.version)
	if h.version == identity.RuntimeGenerationVersion && peerGeneration == 0 {
		return rpc.PeerDecision{}, rpcErr(rpc.CodeBadProof)
	}
	id := identity.DeviceID(h.peer.PK)
	b.authority.mu.Lock()
	olderGeneration := identity.CompareRuntimeGeneration(peerGeneration, b.authority.peerRuntimeGenerations[id]) < 0
	b.authority.mu.Unlock()
	if olderGeneration || (h.localRuntimeGeneration != 0 && h.localRuntimeGeneration != e.lifecycle.runtimeGeneration.Load()) {
		return rpc.PeerDecision{}, rpcErr(rpc.CodeInvalidState)
	}
	ticket := false
	if pair != nil {
		// Only the initiator proves a ticket, and only a live local one counts.
		if h.dir != "incoming" || len(pair) != rpc.PairProofBytes || !e.pairUsedBy(b.id, h.t, pair) {
			return rpc.PeerDecision{}, rpcErr(rpc.CodeBadPairProof)
		}
		ticket = true
	}
	prev, perr := e.st.Device(id)
	wasRevoked := perr == nil && prev.Trust == store.TrustRevoked
	v := peerbackend.Verified{PublicKey: h.peer.PK, Name: r.Hello.Name, Addr: r.Hello.Address, Context: []byte{}, Ticket: ticket}
	d, bd, rerr := e.recordPeer(string(b.id), v)
	switch {
	case errors.Is(rerr, errTooManyPending):
		return rpc.PeerDecision{PeerID: id, Decision: "reject"}, nil
	case errors.Is(rerr, store.ErrIdentityConflict):
		return rpc.PeerDecision{}, rpcErr("identity_mismatch")
	case rerr != nil:
		return rpc.PeerDecision{}, rpcErr(rpc.CodeInternal)
	}
	if wasRevoked {
		e.refreshPeerStates() // never wait for ApplyState from its backend callback
	}
	rev := uint64(d.Revision + bd.AuthRevision)
	if d.Trust != store.TrustTrusted || bd.State != store.BindingAuthorized {
		return rpc.PeerDecision{PeerID: id, Decision: "pending", TrustRevision: rpc.U64(rev)}, nil
	}
	tok := randHex(32)
	e.mu.Lock() // never take Engine.mu while holding authority.mu: state queries do the reverse
	gen := e.lifecycle.netGen
	e.mu.Unlock()
	if err := b.authority.grantSession(session{
		conn: h.conn, peerID: id, bindingID: bd.ID, bindingAuthRev: bd.AuthRevision, token: tok, outgoing: h.dir == "outgoing",
		trustRev: rev, gen: gen, localRuntimeGeneration: h.localRuntimeGeneration, peerRuntimeGeneration: peerGeneration,
	}, e.lifecycle.runtimeGeneration.Load); err != nil {
		return rpc.PeerDecision{}, err
	}
	if generation != nil {
		*generation = peerGeneration
	}
	return rpc.PeerDecision{PeerID: id, Decision: "allow", SessionToken: &tok, TrustRevision: rpc.U64(rev)}, nil
}

func (auth *peerAuthorityState) grantSession(s session, localGeneration func() uint64) error {
	auth.mu.Lock()
	defer auth.mu.Unlock()
	if identity.CompareRuntimeGeneration(s.peerRuntimeGeneration, auth.peerRuntimeGenerations[s.peerID]) < 0 ||
		(s.localRuntimeGeneration != 0 && s.localRuntimeGeneration != localGeneration()) {
		return rpcErr(rpc.CodeInvalidState)
	}
	if len(auth.sessions) >= maxSessions {
		return rpcErr(rpc.CodeExhausted)
	}
	if auth.sessions == nil {
		auth.sessions = map[string]*session{}
	}
	auth.sessions[s.conn] = &s
	return nil
}

func (auth *peerAuthorityState) sendAuthorization(conn string) (peer string, trustRevision, stateRevision uint64, live bool) {
	auth.mu.Lock()
	defer auth.mu.Unlock()
	cur := auth.sessions[conn]
	if cur == nil || !cur.connected || !cur.ended.IsZero() {
		return "", 0, auth.confirmedStateRevision, false
	}
	return cur.peerID, cur.trustRev, auth.confirmedStateRevision, true
}

// trustRevision is the revision the snapshot reports for a peer, and ok only
// while the device may still exchange content on this instance.
func (b *peerProcBackend) trustRevision(peerID string) (uint64, bool) {
	_, rev, ok := b.trustedBinding(peerID)
	return rev, ok
}

func (b *peerProcBackend) trustedBinding(peerID string) (store.Binding, uint64, bool) {
	d, err := b.e.st.Device(peerID)
	if err != nil || d.Trust != store.TrustTrusted {
		return store.Binding{}, 0, false
	}
	bd, err := b.e.st.InstanceBinding(peerID, string(b.id))
	if err != nil || bd.State != store.BindingAuthorized {
		return store.Binding{}, 0, false
	}
	return bd, uint64(d.Revision + bd.AuthRevision), true
}

// syncEnabled reports whether the user has not paused sync on this path.
func (b *peerProcBackend) syncEnabled(peerID string) bool {
	bd, err := b.e.st.InstanceBinding(peerID, string(b.id))
	return err == nil && bd.SyncEnabled
}

// bindingPolicy returns the per-type sync policy for this peer on this backend.
func (b *peerProcBackend) bindingPolicy(peerID string) BindingSyncPolicy {
	bd, err := b.e.st.InstanceBinding(peerID, string(b.id))
	if err != nil {
		return DefaultBindingSyncPolicy()
	}
	return fromStoreBindingPolicy(bd.Policy)
}

// dialer is the device that opened the connection. With equal or unknown
// generations, the connection dialed by the smaller device ID survives.
func (b *peerProcBackend) dialer(s *session) string {
	if s.outgoing {
		return b.e.ident.DeviceID()
	}
	return s.peerID
}

// PeerEvent applies a connection report. The token must be the one check_peer
// issued for exactly this connection; a stale sequence is ignored, a repeated
// one is idempotent, and a different report for the same sequence conflicts.
func (b *peerProcBackend) PeerEvent(_ context.Context, r rpc.PeerEvent) error {
	b.e.mu.Lock() // before authority.mu: state queries take the locks in this order
	gen := b.e.lifecycle.netGen
	clipboard := b.e.catchup.checkpoint(b.e.clipboard.version())
	b.e.mu.Unlock()
	b.authority.mu.Lock()
	b.authority.sweepLocked(time.Now())
	s := b.authority.sessions[r.ConnectionID]
	if s == nil {
		b.authority.mu.Unlock()
		return rpcErr(rpc.CodeNotFound)
	}
	if subtle.ConstantTimeCompare([]byte(s.token), []byte(r.SessionToken)) != 1 {
		b.authority.mu.Unlock()
		return rpcErr(rpc.CodePermission)
	}
	seq := uint64(r.Sequence)
	switch {
	case seq < s.seq:
		b.authority.mu.Unlock()
		return nil
	case seq == s.seq:
		b.authority.mu.Unlock()
		if r.State != s.state {
			return rpcErr(rpc.CodeConflict)
		}
		return nil
	}
	changed := false
	if r.State == "disconnected" {
		s.seq, s.state = seq, r.State
		if s.ended.IsZero() {
			s.ended = time.Now()
		}
		changed = s.connected
		s.connected = false
		if changed && b.id == BackendTailcat {
			if b.authority.catchupDisconnected == nil {
				b.authority.catchupDisconnected = make(map[string]catchupClipboard)
			}
			b.authority.catchupDisconnected[s.peerID] = s.connectedClipboard
		}
	} else {
		// A token that ended can never connect again; a new connection must
		// pass check_peer first. Revoked authority or a newer network
		// generation end it too.
		rev, ok := b.trustRevision(s.peerID)
		switch {
		case !s.ended.IsZero():
			b.authority.mu.Unlock()
			return rpcErr(rpc.CodeInvalidState)
		case !ok || rev != s.trustRev:
			s.ended = time.Now()
			b.authority.mu.Unlock()
			return rpcErr(rpc.CodePermission)
		case gen != s.gen, s.localRuntimeGeneration != 0 && s.localRuntimeGeneration != b.e.lifecycle.runtimeGeneration.Load(),
			identity.CompareRuntimeGeneration(s.peerRuntimeGeneration, b.authority.peerRuntimeGenerations[s.peerID]) < 0:
			s.ended = time.Now()
			b.authority.mu.Unlock()
			return rpcErr(rpc.CodeInvalidState)
		}
		for _, o := range b.authority.sessions {
			if o == s || o.peerID != s.peerID || !o.connected {
				continue
			}
			order := identity.CompareRuntimeGeneration(s.peerRuntimeGeneration, o.peerRuntimeGeneration)
			if order < 0 || (order == 0 && b.dialer(o) <= b.dialer(s)) {
				s.ended = time.Now()
				b.authority.mu.Unlock()
				return rpcErr(rpc.CodeConflict) // the other connection wins
			}
			o.connected, o.ended = false, time.Now() // replaced; its reports no longer matter
		}
		s.seq, s.state, changed, s.connected = seq, r.State, !s.connected, true
		if changed && b.id == BackendTailcat {
			if binding, err := b.e.st.InstanceBinding(s.peerID, string(b.id)); err == nil {
				s.reconnect = binding.LastActiveMs != 0
			}
			// A competing connection can replace this session during the
			// lookup. Keep the same pre-disconnect evidence for both.
			s.catchupClipboard = b.authority.catchupDisconnected[s.peerID]
			s.connectedClipboard = clipboard
		}
		b.authority.publishGenerationLocked(s)
	}
	peer := s.peerID
	b.authority.mu.Unlock()
	if changed {
		if r.State == "connected" {
			if bd, err := b.e.st.InstanceBinding(peer, string(b.id)); err == nil {
				_ = b.e.st.ReportBinding(bd.ID, time.Now().UnixMilli(), "")
			}
		}
		b.e.deviceChanged(peer)
	}
	return nil
}

func (auth *peerAuthorityState) publishGenerationLocked(s *session) {
	if s.peerRuntimeGeneration <= auth.peerRuntimeGenerations[s.peerID] {
		return
	}
	if auth.peerRuntimeGenerations == nil {
		auth.peerRuntimeGenerations = make(map[string]uint64)
	}
	auth.peerRuntimeGenerations[s.peerID] = s.peerRuntimeGeneration
	// Older tokens must stop admitting work once the new generation is live.
	now := time.Now()
	for _, old := range auth.sessions {
		if old.peerID == s.peerID && old.ended.IsZero() &&
			identity.CompareRuntimeGeneration(s.peerRuntimeGeneration, old.peerRuntimeGeneration) > 0 {
			old.ended = now
		}
	}
}

// connected reports whether a live connection to the device is up.
func (b *peerProcBackend) connected(peerID string) bool {
	b.authority.mu.Lock()
	defer b.authority.mu.Unlock()
	for _, s := range b.authority.sessions {
		if s.peerID == peerID && s.connected {
			return true
		}
	}
	return false
}

// pruneSessions ends sessions of peers that no longer hold the authority the
// session was granted under. It runs inside the state barrier.
func (b *peerProcBackend) pruneSessions(st rpc.SyncState) {
	for _, id := range b.authority.pruneSessions(st) {
		b.e.deviceChanged(id)
	}
}

func (auth *peerAuthorityState) pruneSessions(st rpc.SyncState) []string {
	live := make(map[string]uint64, len(st.Peers))
	for _, p := range st.Peers {
		live[p.ID] = uint64(p.TrustRevision)
	}
	var gone []string
	auth.mu.Lock()
	for id := range auth.catchupDisconnected {
		if _, ok := live[id]; !ok {
			delete(auth.catchupDisconnected, id)
		}
	}
	for id := range auth.peerRuntimeGenerations {
		if _, ok := live[id]; !ok {
			delete(auth.peerRuntimeGenerations, id)
		}
	}
	for _, s := range auth.sessions {
		if rev, ok := live[s.peerID]; (!ok || rev != s.trustRev) && s.ended.IsZero() {
			s.ended = time.Now()
			if s.connected {
				s.connected = false
				gone = append(gone, s.peerID)
			}
		}
	}
	auth.mu.Unlock()
	return gone
}

// ProcessEnded ends every session and pending handshake: the backend process
// that held the connections is gone and can no longer report them. The
// restarted process starts with none, and must pass check_peer again.
func (b *peerProcBackend) ProcessEnded() {
	for _, id := range b.authority.endProcessSessions() {
		b.e.deviceChanged(id)
	}
}

func (auth *peerAuthorityState) endProcessSessions() []string {
	var gone []string
	auth.mu.Lock()
	now := time.Now()
	for _, s := range auth.sessions {
		if s.ended.IsZero() {
			s.ended = now
		}
		if s.connected {
			s.connected = false
			gone = append(gone, s.peerID)
		}
	}
	clear(auth.handshakes)
	auth.mu.Unlock()
	return gone
}

func (e *Engine) provideLocalDeviceInfo() plugin.DeviceInfo {
	return plugin.DeviceInfo{
		Kind: string(e.localDeviceInfo.Kind),
		OS:   string(e.localDeviceInfo.OS),
	}
}

func (b *peerProcBackend) reportPeerDeviceInfo(connID, sessionToken string, raw plugin.DeviceInfo) {
	e := b.e
	release, gerr := e.historyGate(context.Background(), true, false)
	if gerr != nil {
		return
	}
	defer release()

	normalized := NormalizeDeviceInfo(DeviceInfo{Kind: DeviceKind(raw.Kind), OS: DeviceOS(raw.OS)})
	// Order the grant check and write with network changes and session replacement.
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.lifecycle.netUp {
		return
	}

	b.authority.mu.Lock()
	b.authority.sweepLocked(time.Now())
	s := b.authority.sessions[connID]
	if s == nil || !tokenEqual(s.token, sessionToken) ||
		!s.connected || !s.ended.IsZero() ||
		e.lifecycle.netGen != s.gen ||
		(s.localRuntimeGeneration != 0 && s.localRuntimeGeneration != e.lifecycle.runtimeGeneration.Load()) ||
		identity.CompareRuntimeGeneration(s.peerRuntimeGeneration, b.authority.peerRuntimeGenerations[s.peerID]) < 0 {
		b.authority.mu.Unlock()
		return
	}
	peerID := s.peerID
	changed, err := e.st.SetDeviceInfo(peerID, s.bindingID, s.trustRev, string(normalized.Kind), string(normalized.OS))
	b.authority.mu.Unlock()

	if err == nil && changed {
		e.commitObjsLocked([]ObjectRef{{Type: "device", ID: peerID}}, EventDevices)
	}
}

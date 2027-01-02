// Package session is the peer-session layer of the built-in tailcat backend.
// It keeps a connection to every device the Engine lists in its state
// snapshot, carries the identity handshake (docs/contracts/identity-protocol.md)
// between the two ends and the Engine's authority, and moves clips to and
// from the Engine. It decides nothing about trust: the Engine does, through
// plugin.PeerAuthority. It knows nothing of tailcat or of any clipboard; it
// talks to a Transport, so it is tested with loopback TCP.
//
// Backend implements plugin.PeerBackend, PeerPairing and PeerDispatcher, the
// same interfaces an out-of-process peer_sessions backend serves over RPC.
package session

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/clipstream"
	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/peerbackend"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/syncdiag"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// Transport carries bytes between devices.
type Transport interface {
	// Start brings the network up (once); Close takes it down for good.
	Start() error
	Close() error
	// Listen accepts connections from peers. It may be called again after the
	// previous listener was closed.
	Listen(ctx context.Context) (net.Listener, error)
	// Dial connects to the peer with the given address.
	Dial(ctx context.Context, addr string) (net.Conn, error)
	// Addr is this device's own address, which peers dial (a secret).
	Addr() string
	// Binding is the identity protocol's context_binding for connections to
	// the device at addr (and, with the device's own Addr, for connections it
	// accepts): both ends compute the same bytes.
	Binding(addr string) ([]byte, error)
}

type Config struct {
	Observer             syncdiag.Observer
	Transport            Transport
	Logf                 func(format string, args ...any)
	ProbeTimeout         time.Duration // optional override for ping liveness timeout (defaults to 4s)
	AckTimeout           time.Duration // optional override for clip_ack wait timeout (defaults to 30s)
	DisableClipAck       bool          // test-only: omit "clip_ack" from wire.Hello.Caps to exercise legacy peers
	DisableRelayChunkAck bool          // test-only: omit "relay_chunk_ack" from wire.Hello.Caps to exercise peers without 0040 feedback
}

var (
	// ErrProtocol: the peer speaks another wire version.
	ErrProtocol = clipstream.ErrProtocol
	// ErrBadAddress: a peer address the transport cannot use.
	ErrBadAddress = errors.New("invalid peer address")
	// ErrUnavailable: the transport cannot reach its relay or network endpoint.
	ErrUnavailable = errors.New("transport unavailable")
	b64            = base64.RawURLEncoding
)

const (
	handshakeTimeout = 15 * time.Second
)

// Backend is the session layer. The Engine binds it, then drives it with
// state snapshots: the network is up exactly while the latest state is active.
type Backend struct {
	hedgeHandler func(peer, conn string, msg wire.HedgeControl) // guarded by mu

	closing bool
	cfg     Config
	auth    plugin.PeerAuthority
	recv    plugin.PeerReceiver

	life sync.Mutex // serializes bringing the network up and down
	// A connected callback publishes the send target before it returns.
	// Keep session election/registration atomic with respect to send lookup.
	publication sync.RWMutex

	mu                sync.Mutex
	bound             bool
	self              string
	st                rpc.SyncState
	trTried           bool          // Transport.Start was ever called; Close must release it
	trUsed            bool          // Transport.Start succeeded or is currently in flight
	trReady           bool          // Transport.Start succeeded
	trDone            chan struct{} // closed when the latest Transport.Start call returned
	run               *runState     // non-nil while the network is up
	recoveries        map[string]recoveryObservation
	sessions          map[string]*session
	dialers           map[string]*dialer
	dialing           map[string]dialStatus
	lastChecked       map[string]int64
	onLinkChange      func(string)
	onPeerPong        func(peerID, connID string)
	relayProvide      func(peerID string) (plugin.RelayProfile, bool)
	relayFleetProvide func(peerID string, multiOrigin bool) (plugin.RelayProfile, bool)
	onRelayFleetPeer  func(peerID string, profile plugin.RelayProfile, multiOrigin bool)
	onRelayPeer       func(peerID string, p plugin.RelayProfile)
	relayDisabled     func() bool
	onRelayWithdraw   func(peerID string)
	onHandoffOffer    func(peerID string, offer plugin.RelayHandoffOffer) plugin.RelayHandoffAck
	onHandoffChunk    func(peerID, transferID string, index int, ciphertext []byte, duration time.Duration) plugin.RelayChunkAck
	onHandoffPeerUp   func(peerID string, handoffCap, clipAckCap bool)
	onHandoffPeerDown func(peerID string)
	invite            func(wire.InviteLink)
	deviceInfoProvide func() plugin.DeviceInfo
	onPeerDeviceInfo  func(connID, sessionToken string, info plugin.DeviceInfo)
	peerCatchup       plugin.PeerCatchupCallbacks
	gen               uint64
}

// runState is one up period of the network.
type runState struct {
	reconnectSlots chan struct{}
	idleDial       chan struct{}

	ctx     context.Context
	cancel  context.CancelFunc
	mu      sync.Mutex // guards ln
	ln      net.Listener
	serving bool                  // guarded by Backend.mu
	conns   map[net.Conn]struct{} // connections still handshaking
	wg      sync.WaitGroup
}

func New(cfg Config) *Backend {
	if cfg.Logf == nil {
		cfg.Logf = func(string, ...any) {} // session logs name devices; never default to the global logger
	}
	return &Backend{
		cfg:         cfg,
		recoveries:  map[string]recoveryObservation{},
		sessions:    map[string]*session{},
		dialers:     map[string]*dialer{},
		dialing:     map[string]dialStatus{},
		lastChecked: map[string]int64{},
	}
}

func (b *Backend) logf(f string, a ...any) { b.cfg.Logf(f, a...) }

func (b *Backend) SetPeerAuthority(a plugin.PeerAuthority) { b.mu.Lock(); b.auth = a; b.mu.Unlock() }
func (b *Backend) SetPeerReceiver(r plugin.PeerReceiver)   { b.mu.Lock(); b.recv = r; b.mu.Unlock() }

func (b *Backend) SetDeviceInfoCallbacks(
	provide func() plugin.DeviceInfo,
	onPeerDeviceInfo func(connID, sessionToken string, info plugin.DeviceInfo),
) {
	b.mu.Lock()
	b.deviceInfoProvide = provide
	b.onPeerDeviceInfo = onPeerDeviceInfo
	b.mu.Unlock()
}

func (b *Backend) SetRelayCallbacks(
	provide func(peerID string) (plugin.RelayProfile, bool),
	onPeerProfile func(peerID string, p plugin.RelayProfile),
) {
	b.mu.Lock()
	b.relayProvide = provide
	b.onRelayPeer = onPeerProfile
	b.mu.Unlock()
}

func (b *Backend) SetRelayFleetCallbacks(
	provide func(peerID string, multiOrigin bool) (plugin.RelayProfile, bool),
	onPeerProfile func(peerID string, profile plugin.RelayProfile, multiOrigin bool),
) {
	b.mu.Lock()
	b.relayFleetProvide = provide
	b.onRelayFleetPeer = onPeerProfile
	b.mu.Unlock()
}

func (b *Backend) SetRelayWithdrawalCallbacks(disabled func() bool, withdraw func(string)) {
	b.mu.Lock()
	b.relayDisabled = disabled
	b.onRelayWithdraw = withdraw
	b.mu.Unlock()
}

func (b *Backend) PushRelayProfiles() {
	b.mu.Lock()
	var ss []*session
	for _, s := range b.sessions {
		if s.relayProfileCap && !s.isDone() {
			ss = append(ss, s)
		}
	}
	b.mu.Unlock()
	for _, s := range ss {
		s.wakeRelayProfile()
	}
}

func (b *Backend) WakePeer(peerID string) {
	if peerID != "" {
		b.kick(peerID)
	}
}

func (b *Backend) SetRelayHandoffCallbacks(
	onOffer func(peerID string, offer plugin.RelayHandoffOffer) plugin.RelayHandoffAck,
	onChunk func(peerID, transferID string, index int, ciphertext []byte) plugin.RelayChunkAck,
	onPeerConnected func(peerID string, handoffCap, clipAckCap bool),
	onPeerDisconnected func(peerID string),
) {
	b.mu.Lock()
	b.onHandoffOffer = onOffer
	b.onHandoffChunk = nil
	if onChunk != nil {
		b.onHandoffChunk = func(peerID, transferID string, index int, ciphertext []byte, _ time.Duration) plugin.RelayChunkAck {
			return onChunk(peerID, transferID, index, ciphertext)
		}
	}
	b.onHandoffPeerUp = onPeerConnected
	b.onHandoffPeerDown = onPeerDisconnected
	b.mu.Unlock()
}

func (b *Backend) SetTimedRelayHandoffChunkReceiver(onChunk func(string, string, int, []byte, time.Duration) plugin.RelayChunkAck) {
	b.mu.Lock()
	b.onHandoffChunk = onChunk
	b.mu.Unlock()
}

func (b *Backend) PeerHandoffCaps(peerID string) (connected, handoffCap, clipAckCap, chunkAckCap bool) {
	b.mu.Lock()
	s := b.sessions[peerID]
	b.mu.Unlock()
	if s == nil || s.isDone() {
		return false, false, false, false
	}
	return true, s.relayHandoffCap, s.clipAckCap, s.relayChunkAckCap
}

func (b *Backend) RegisterRelayClipAckWaiter(peerID, transferID string) (<-chan string, <-chan struct{}, func(), bool) {
	b.mu.Lock()
	s := b.sessions[peerID]
	b.mu.Unlock()
	if s == nil || s.isDone() || !s.clipAckCap {
		return nil, nil, func() {}, false
	}
	ch, cleanup := s.registerAckWaiter(transferID)
	statusCh := make(chan string, 1)
	stop := make(chan struct{})
	var stopOnce sync.Once
	go func() {
		select {
		case ack := <-ch:
			statusCh <- ack.Status
		case <-s.done:
		case <-stop:
		}
	}()
	return statusCh, s.done, func() { stopOnce.Do(func() { close(stop); cleanup() }) }, true
}

func (b *Backend) RegisterRelayChunkAckWaiter(peerID, transferID string) (<-chan plugin.RelayChunkAck, <-chan struct{}, func(), bool) {
	b.mu.Lock()
	s := b.sessions[peerID]
	b.mu.Unlock()
	if s == nil || s.isDone() || !s.relayChunkAckCap {
		return nil, nil, func() {}, false
	}
	ch, cleanup := s.registerChunkAckWaiter(transferID)
	return ch, s.done, cleanup, true
}

func (b *Backend) SendRelayHandoffOffer(ctx context.Context, peerID string, offer plugin.RelayHandoffOffer) (plugin.RelayHandoffAck, error) {
	b.mu.Lock()
	s := b.sessions[peerID]
	b.mu.Unlock()
	expected := peerbackend.RelaySessionEnd(ctx)
	if s == nil || s.isDone() || !s.relayHandoffCap || expected != nil && s.done != expected {
		return plugin.RelayHandoffAck{}, rpc.NewError(rpc.CodeUnavailable)
	}
	ch, cleanup := s.registerHandoffWaiter(offer.TransferID)
	defer cleanup()

	// Pre-install an ack slot on the exact session sending the offer before
	// any wire bytes leave so an early clip_ack arriving before
	// RegisterRelayClipAckWaiter is retained rather than dropped.
	var preCleanup func()
	if s.clipAckCap {
		preCleanup = s.ensureAckWaiter(offer.TransferID)
	}
	keepAck := false
	defer func() {
		if !keepAck && preCleanup != nil {
			preCleanup()
		}
	}()

	writeCtx, writeCancel := context.WithTimeout(ctx, clipstream.EventTimeout)
	defer writeCancel()
	if !s.acquireWrite(writeCtx) {
		if ctx.Err() != nil {
			return plugin.RelayHandoffAck{}, rpc.NewError(rpc.CodeCancelled)
		}
		return plugin.RelayHandoffAck{}, rpc.NewError(rpc.CodeUnavailable)
	}
	deadline, _ := writeCtx.Deadline()
	_ = s.conn.SetWriteDeadline(deadline)
	err := s.w.WriteJSON(wire.RelayHandoffOffer{
		T:                   "relay_handoff_offer",
		V:                   1,
		TransferID:          offer.TransferID,
		Envelope:            json.RawMessage(offer.EnvelopeJSON),
		RelayUploadedBitmap: offer.RelayUploadedBitmap,
	})
	_ = s.conn.SetWriteDeadline(time.Time{})
	s.releaseWrite()
	if err != nil {
		s.closeWith(reason(err))
		return plugin.RelayHandoffAck{}, rpc.NewError(rpc.CodeUnavailable)
	}
	s.markTx()

	select {
	case ack := <-ch:
		keepAck = ack.Accept
		return ack, nil
	case <-s.done:
		return plugin.RelayHandoffAck{}, rpc.NewError(rpc.CodeUnavailable)
	case <-writeCtx.Done():
		if errors.Is(ctx.Err(), context.Canceled) {
			return plugin.RelayHandoffAck{}, rpc.NewError(rpc.CodeCancelled)
		}
		return plugin.RelayHandoffAck{}, rpc.NewError(rpc.CodeTimeout)
	}
}

func (b *Backend) SendRelayChunk(ctx context.Context, peerID, transferID string, index int, ciphertext []byte) error {
	b.mu.Lock()
	s := b.sessions[peerID]
	b.mu.Unlock()
	expected := peerbackend.RelaySessionEnd(ctx)
	if s == nil || s.isDone() || !s.relayHandoffCap || expected != nil && s.done != expected {
		return rpc.NewError(rpc.CodeUnavailable)
	}
	if !s.acquireWrite(ctx) {
		if ctx.Err() != nil {
			return rpc.NewError(rpc.CodeCancelled)
		}
		return rpc.NewError(rpc.CodeUnavailable)
	}
	if err := ctx.Err(); err != nil || s.isDone() {
		s.releaseWrite()
		if err != nil {
			return rpc.NewError(rpc.CodeCancelled)
		}
		return rpc.NewError(rpc.CodeUnavailable)
	}
	s.bodyActive.Store(true)
	if s.bodyConn != nil {
		s.bodyConn.WritingBody = true
	}
	stop := context.AfterFunc(ctx, func() { s.closeWith("cancellation") })
	err := s.w.SendRelayChunk(transferID, index, ciphertext)
	stop()
	if s.bodyConn != nil {
		s.bodyConn.WritingBody = false
		_ = s.conn.SetWriteDeadline(time.Time{})
	}
	s.bodyActive.Store(false)
	s.releaseWrite()
	if err != nil {
		if ctx.Err() != nil {
			s.closeWith("cancellation")
			return rpc.NewError(rpc.CodeCancelled)
		}
		s.closeWith(reason(err))
		return rpc.NewError(rpc.CodeUnavailable)
	}
	s.markTx()
	return nil
}

func (b *Backend) SendRelayClipAck(peerID, transferID, status string) bool {
	b.mu.Lock()
	s := b.sessions[peerID]
	b.mu.Unlock()
	if s == nil || s.isDone() || !s.clipAckCap || transferID == "" {
		return false
	}
	s.enqueueAck(wire.ClipAck{T: "clip_ack", ID: transferID, Status: status})
	return true
}

func (b *Backend) authority() plugin.PeerAuthority { b.mu.Lock(); defer b.mu.Unlock(); return b.auth }
func (b *Backend) receiver() plugin.PeerReceiver   { b.mu.Lock(); defer b.mu.Unlock(); return b.recv }

// Bind records the one-time configuration. It never connects.
func (b *Backend) Bind(_ context.Context, bd rpc.Bind) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.bound {
		return rpc.NewError(rpc.CodeConflict)
	}
	b.bound, b.self = true, bd.SelfID
	return nil
}

// ApplyState makes the backend follow the snapshot. It returns only after
// sessions the snapshot no longer allows are closed: it is the revocation
// barrier.
func (b *Backend) ApplyState(ctx context.Context, s rpc.SyncState) error {
	b.mu.Lock()
	if !b.bound {
		b.mu.Unlock()
		return rpc.NewError(rpc.CodeInvalidState)
	}
	b.st = s
	b.mu.Unlock()
	if s.Runtime == "active" {
		if err := b.up(ctx); err != nil {
			return err
		}
	} else {
		b.down()
	}
	b.reconcile()
	b.mu.Lock()
	for _, sess := range b.sessions {
		sess.wakeIntroductions()
	}
	b.mu.Unlock()
	return nil
}

// up activates the run immediately and starts the transport (first time only)
// and listener asynchronously so local startup never blocks on network probes.
func (b *Backend) up(_ context.Context) error {
	b.life.Lock()
	defer b.life.Unlock()
	b.mu.Lock()
	r := b.run
	if r == nil {
		rctx, cancel := context.WithCancel(context.Background())
		r = &runState{ctx: rctx, cancel: cancel, conns: map[net.Conn]struct{}{}}
		if runtime.GOOS == "darwin" {
			r.reconnectSlots = make(chan struct{}, 2)
			r.idleDial = make(chan struct{}, 1)
		}
		b.run = r
	}
	b.ensureTransportLocked()
	needServe := !r.serving
	if needServe {
		r.serving = true
	}
	b.mu.Unlock()
	if needServe {
		if !b.spawn(r, func() { b.serveRun(r) }) {
			b.mu.Lock()
			if b.run == r {
				r.serving = false
			}
			b.mu.Unlock()
		}
	}
	return nil
}

func (b *Backend) ensureTransportLocked() {
	if !b.trReady && !b.trUsed {
		b.trUsed, b.trTried = true, true
		done := make(chan struct{})
		b.trDone = done
		go b.startTransport(done)
	}
}

func (b *Backend) startTransport(done chan struct{}) {
	epoch, start := b.epoch(), time.Now()
	b.logConnection("network_start", "none", "started", "unknown", 0)
	err := b.cfg.Transport.Start()
	b.attempt(epoch, "network_start", "none", start, err, "")
	b.mu.Lock()
	if err == nil {
		b.trReady = true
	} else {
		b.trUsed = false // a later active state tries again
	}
	b.mu.Unlock()
	close(done)
}

func (b *Backend) waitTransport(ctx context.Context) error {
	b.mu.Lock()
	ready, used, done := b.trReady, b.trUsed, b.trDone
	b.mu.Unlock()
	return b.waitTransportDone(ctx, ready, used, done)
}

func (b *Backend) waitTransportDone(ctx context.Context, ready, used bool, done <-chan struct{}) error {
	if ready {
		return nil
	}
	if !used || done == nil {
		return rpc.NewError(rpc.CodeUnavailable)
	}
	select {
	case <-done:
		b.mu.Lock()
		ready = b.trReady
		b.mu.Unlock()
		if !ready {
			return rpc.NewError(rpc.CodeUnavailable)
		}
		return nil
	case <-ctx.Done():
		return rpc.NewError(rpc.CodeCancelled)
	}
}

// ensureTransportAndServe retries transport startup on demand when an active
// run's initial startup attempt failed (for example, before any peers are
// paired) and ensures the incoming listener loop is running for that run.
func (b *Backend) ensureTransportAndServe(ctx context.Context) error {
	b.mu.Lock()
	if r := b.run; r != nil && b.trReady && r.serving {
		b.mu.Unlock()
		return nil
	}
	b.mu.Unlock()

	b.life.Lock()
	b.mu.Lock()
	r := b.run
	if r == nil || r.ctx.Err() != nil {
		b.mu.Unlock()
		b.life.Unlock()
		return rpc.NewError(rpc.CodeUnavailable)
	}
	b.ensureTransportLocked()
	needServe := !r.serving
	if needServe {
		r.serving = true
	}
	ready, used, done := b.trReady, b.trUsed, b.trDone
	b.mu.Unlock()
	if needServe {
		if !b.spawn(r, func() { b.serveRun(r) }) {
			b.mu.Lock()
			if b.run == r {
				r.serving = false
			}
			b.mu.Unlock()
		}
	}
	b.life.Unlock()
	return b.waitTransportDone(ctx, ready, used, done)
}

func (b *Backend) serveRun(r *runState) {
	delay := time.Second
	for {
		if err := b.waitTransport(r.ctx); err != nil {
			b.mu.Lock()
			if b.run != r || r.ctx.Err() != nil {
				b.mu.Unlock()
				return
			}
			if b.trReady || b.trUsed {
				b.mu.Unlock()
				continue
			}
			if len(b.st.Peers) == 0 {
				r.serving = false
				b.mu.Unlock()
				return
			}
			b.mu.Unlock()
			// A paired device can come online without an OS network event.
			if !wait(r.ctx, nil, delay) {
				return
			}
			delay = min(30*time.Second, 2*delay)
			b.mu.Lock()
			if b.run == r && r.ctx.Err() == nil && len(b.st.Peers) > 0 {
				b.ensureTransportLocked()
			}
			b.mu.Unlock()
			continue
		}
		start := time.Now()
		ln, err := b.cfg.Transport.Listen(r.ctx)
		if err != nil {
			b.logConnection("listener_start", "incoming", "failed", reason(err), time.Since(start))
			b.mu.Lock()
			if b.run == r {
				r.serving = false
			}
			b.mu.Unlock()
			return
		}
		r.mu.Lock()
		if r.ctx.Err() != nil {
			r.mu.Unlock()
			_ = ln.Close()
			b.mu.Lock()
			if b.run == r {
				r.serving = false
			}
			b.mu.Unlock()
			return
		}
		r.ln = ln
		r.mu.Unlock()
		b.logConnection("listener_start", "incoming", "succeeded", "unknown", time.Since(start))
		b.acceptLoop(r, ln)
		b.mu.Lock()
		if b.run == r {
			r.serving = false
		}
		b.mu.Unlock()
		return
	}
}

// down closes the listener, every connection and every goroutine of the run.
// The transport stays up: the tunnel is restarted only by a new process.
func (b *Backend) down() {
	epoch := b.epoch()
	b.life.Lock()
	defer b.life.Unlock()
	b.mu.Lock()
	r := b.run
	b.run = nil
	ss := make([]*session, 0, len(b.sessions))
	for _, s := range b.sessions {
		ss = append(ss, s)
	}
	for id, d := range b.dialers {
		d.cancel()
		delete(b.dialers, id)
	}
	clear(b.dialing)
	var conns []net.Conn
	if r != nil {
		for c := range r.conns {
			conns = append(conns, c)
		}
	}
	b.mu.Unlock()
	if r == nil {
		return
	}
	for _, s := range ss {
		why := "suspension"
		b.mu.Lock()
		if b.closing {
			why = "local_stop"
		}
		b.mu.Unlock()
		s.closeWith(why)
	}
	r.cancel()
	r.mu.Lock()
	ln := r.ln
	r.ln = nil
	r.mu.Unlock()
	if ln != nil {
		_ = ln.Close()
	}
	for _, c := range conns {
		_ = c.Close()
	}
	r.wg.Wait()
	b.mu.Lock()
	recoveries := b.recoveries
	b.recoveries = map[string]recoveryObservation{}
	b.mu.Unlock()
	for _, rec := range recoveries {
		if epoch != 0 && rec.epoch == epoch {
			b.emit(syncdiag.Record{Epoch: epoch, Kind: "recovery", Result: "interrupted"})
		}
	}
}

// ExpectStop marks the host's authoritative local shutdown before Engine
// withdraws active state. It changes only diagnostic classification.
func (b *Backend) ExpectStop() { b.mu.Lock(); b.closing = true; b.mu.Unlock() }

// Close takes everything down, including the transport.
func (b *Backend) Close(context.Context) error {
	b.ExpectStop()
	b.down()
	b.mu.Lock()
	used, done := b.trTried, b.trDone
	b.mu.Unlock()
	if !used {
		return nil
	}
	// Close first: a Start still waiting for the network is cut short by it.
	err := b.cfg.Transport.Close()
	<-done
	return err
}

// spawn runs f as a goroutine of run r; it reports false once r is over.
func (b *Backend) spawn(r *runState, f func()) bool {
	b.mu.Lock()
	if b.run != r || r.ctx.Err() != nil {
		b.mu.Unlock()
		return false
	}
	r.wg.Add(1)
	b.mu.Unlock()
	go func() { defer r.wg.Done(); f() }()
	return true
}

// track registers a connection that is still being set up so that down can
// cut it short.
func (b *Backend) track(r *runState, c net.Conn) (untrack func(), ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.run != r || r.ctx.Err() != nil {
		_ = c.Close()
		return func() {}, false
	}
	r.conns[c] = struct{}{}
	return func() { b.mu.Lock(); delete(r.conns, c); b.mu.Unlock() }, true
}

func (b *Backend) running() *runState { b.mu.Lock(); defer b.mu.Unlock(); return b.run }

// ---- pairing ----

// PairingAddress is the address a ticket carries: this device's own.
func (b *Backend) PairingAddress(ctx context.Context, _ string) (string, error) {
	if b.running() == nil {
		return "", rpc.NewError(rpc.CodeUnavailable)
	}
	if err := b.ensureTransportAndServe(ctx); err != nil {
		return "", err
	}
	if b.running() == nil {
		return "", rpc.NewError(rpc.CodeUnavailable)
	}
	addr := b.cfg.Transport.Addr()
	if addr == "" {
		return "", rpc.NewError(rpc.CodeUnavailable)
	}
	return addr, nil
}

// Connect makes one connection to c.Address as the Engine's explicit attempt.
// A session is made only if the device is allowed on both sides.
func (b *Backend) Connect(ctx context.Context, c rpc.Connect) (rpc.ConnectResult, error) {
	r := b.running()
	if r == nil {
		return rpc.ConnectResult{}, rpc.NewError(rpc.CodeUnavailable)
	}
	if err := b.ensureTransportAndServe(ctx); err != nil {
		return rpc.ConnectResult{}, err
	}
	if b.running() != r {
		return rpc.ConnectResult{}, rpc.NewError(rpc.CodeUnavailable)
	}
	if c.Address == b.cfg.Transport.Addr() {
		return rpc.ConnectResult{}, rpc.NewError(rpc.CodeInvalidArgument)
	}
	conn, err := b.dial(ctx, c.Address)
	if err != nil {
		if errors.Is(err, ErrBadAddress) {
			return rpc.ConnectResult{}, rpc.NewError(rpc.CodeInvalidArgument)
		}
		return rpc.ConnectResult{}, rpc.NewError(rpc.CodeUnavailable)
	}
	untrack, ok := b.track(r, conn)
	if !ok {
		return rpc.ConnectResult{}, rpc.NewError(rpc.CodeUnavailable)
	}
	defer untrack()
	res, err := b.handshake(ctx, r, conn, true, c.Address, c.ExpectedPeerID, &c.AttemptID)
	if err != nil {
		_ = conn.Close()
		return rpc.ConnectResult{}, asRPC(err)
	}
	if res.sess != nil {
		if !b.establish(r, res.sess) {
			res.remote = true // a better session to this peer exists already
		}
	} else {
		_ = conn.Close()
	}
	return rpc.ConnectResult{PeerID: res.peerID, AwaitingRemoteApproval: !res.remote}, nil
}

// asRPC maps a handshake failure to an RPC error without forwarding text.
func asRPC(err error) error {
	var re *rpc.Error
	switch {
	case errors.As(err, &re):
		return re
	case errors.Is(err, ErrProtocol):
		return rpc.NewError("protocol_mismatch")
	}
	return rpc.NewError(rpc.CodeUnavailable)
}

// ---- handshake ----

type hsResult struct {
	peerID   string
	decision string
	remote   bool     // the device allows us
	sess     *session // set when both allow
}

// runtimeAuthority is the optional in-process identity extension. The session
// layer uses only generations that the authority verified in the transcript.
type runtimeAuthority interface {
	IdentityHelloWithRuntime(context.Context, rpc.IdentityHello) (rpc.IdentityHelloResult, error)
	CheckPeerWithRuntime(context.Context, rpc.CheckPeer) (rpc.PeerDecision, uint64, error)
}

// handshake exchanges hellos, then identity proofs, then verdicts, with the
// Engine's authority doing every check. expect is the DeviceID the peer must
// prove ("" accepts any); attempt is the Engine's explicit attempt, if any.
func (b *Backend) handshake(parent context.Context, r *runState, conn net.Conn, outgoing bool, dialed, expect string, attempt *string) (result *hsResult, failure error) {
	epoch, start := b.epoch(), time.Now()
	direction := connectionDirection(outgoing)
	b.logConnection("identity_handshake", direction, "started", "unknown", 0)
	defer func() {
		status := ""
		if failure == nil && result != nil && result.sess == nil {
			status = "pending"
			if result.decision == "reject" {
				status = "rejected"
			}
		}
		b.attempt(epoch, "identity_handshake", direction, start, failure, status)
	}()

	auth := b.authority()
	if auth == nil {
		return nil, rpc.NewError(rpc.CodeUnavailable)
	}
	_ = conn.SetDeadline(time.Now().Add(handshakeTimeout))
	defer func() { _ = conn.SetDeadline(time.Time{}) }()
	ctx, cancel := context.WithTimeout(r.ctx, handshakeTimeout)
	defer cancel()
	stop := context.AfterFunc(parent, cancel)
	defer stop()

	own := b.cfg.Transport.Addr()
	bindAddr, dir := own, "incoming"
	if outgoing {
		bindAddr, dir = dialed, "outgoing"
	}
	binding, err := b.cfg.Transport.Binding(bindAddr)
	if err != nil {
		return nil, fmt.Errorf("handshake: %w", err)
	}
	connID := randHex(16)
	hello := auth.IdentityHello
	runAuth, hasRuntime := auth.(runtimeAuthority)
	if hasRuntime {
		hello = runAuth.IdentityHelloWithRuntime
	}
	hr, err := hello(ctx, rpc.IdentityHello{ConnectionID: connID, Direction: dir, AttemptID: attempt, ContextBinding: b64.EncodeToString(binding)})
	if err != nil {
		return nil, err
	}
	mine, err := b64.DecodeString(hr.Hello)
	if err != nil {
		return nil, rpc.NewError(rpc.CodeInternal)
	}
	bodyConn := &clipstream.DeadlineConn{Conn: conn}
	w := wire.NewConn(bodyConn)
	localCaps := []string{wire.CapOriginalImages, wire.CapOriginalImagesV2, wire.CapLargeFiles, wire.CapClipFramed}
	if !b.cfg.DisableClipAck {
		localCaps = append(localCaps, wire.CapClipAck)
	}
	b.mu.Lock()
	hasHedge := b.hedgeHandler != nil && !b.cfg.DisableClipAck
	hasRelay := b.relayProvide != nil || b.onRelayPeer != nil
	hasRelayFleet := b.relayFleetProvide != nil && b.onRelayFleetPeer != nil
	hasRelayWithdraw := b.relayDisabled != nil && b.onRelayWithdraw != nil
	hasHandoff := b.onHandoffOffer != nil || b.onHandoffChunk != nil
	invite := b.invite
	hasDeviceInfo := b.deviceInfoProvide != nil && b.onPeerDeviceInfo != nil
	catchup := b.peerCatchup
	b.mu.Unlock()
	if hasRelay {
		localCaps = append(localCaps, wire.CapRelayProfile, wire.CapRelayShared)
		if hasRelayFleet {
			localCaps = append(localCaps, wire.CapRelayMultiOrigin)
		}
		if hasRelayWithdraw {
			localCaps = append(localCaps, wire.RelayProfileWithdraw)
		}
	}
	if hasHandoff {
		localCaps = append(localCaps, wire.CapRelayHandoff)
		if !b.cfg.DisableRelayChunkAck {
			localCaps = append(localCaps, wire.CapRelayChunkAck, wire.CapRelayChunkProgress)
		}
	}
	if invite != nil {
		localCaps = append(localCaps, wire.InviteCap, wire.RestoreCap, wire.ReapprovalCap)
	}
	if hasDeviceInfo {
		localCaps = append(localCaps, wire.CapDeviceInfo)
	}
	if catchupAvailable(catchup) {
		localCaps = append(localCaps, wire.CapClipboardCatchup)
	}
	if hasHedge {
		localCaps = append(localCaps, wire.CapRelayHedge)
	}
	werr := make(chan error, 1)
	go func() {
		werr <- w.WriteJSON(wire.Hello{T: "hello", Version: wire.Version, H: mine, Name: b.selfName(), Addr: own, Caps: localCaps})
	}()
	var h wire.Hello
	if err := readTyped(w, "hello", &h); err != nil {
		return nil, err
	}
	if err := <-werr; err != nil {
		return nil, fmt.Errorf("handshake: %w", err)
	}
	if h.Version != wire.Version {
		return nil, ErrProtocol
	}
	pr, err := auth.IdentityProve(ctx, rpc.IdentityProve{ConnectionID: connID, PeerHello: b64.EncodeToString(h.H)})
	if err != nil {
		return nil, err
	}
	sig, err := b64.DecodeString(pr.Proof)
	if err != nil {
		return nil, rpc.NewError(rpc.CodeInternal)
	}
	proof := wire.Proof{T: "proof", Sig: sig}
	if pr.PairProof != nil {
		if proof.Pair, err = b64.DecodeString(*pr.PairProof); err != nil {
			return nil, rpc.NewError(rpc.CodeInternal)
		}
	}
	go func() { werr <- w.WriteJSON(proof) }()
	var p wire.Proof
	if err := readTyped(w, "proof", &p); err != nil {
		return nil, err
	}
	if err := <-werr; err != nil {
		return nil, fmt.Errorf("handshake: %w", err)
	}
	peerAddr := h.Addr
	if outgoing {
		peerAddr = dialed // what worked is more reliable than what the peer reports
		if resolved, ok := conn.(interface{ ResolvedPeerAddress() string }); ok && attempt == nil {
			if addr := resolved.ResolvedPeerAddress(); addr != "" {
				peerAddr = addr
			}
		}
	}
	if len(peerAddr) > rpc.MaxPeerAddress {
		peerAddr = ""
	}
	cp := rpc.CheckPeer{ConnectionID: connID, Direction: dir, AttemptID: attempt,
		Hello:     rpc.PeerWire{WireVersion: rpc.WireVersion, Name: h.Name, Address: peerAddr},
		PeerProof: b64.EncodeToString(p.Sig)}
	if len(p.Pair) > 0 {
		pp := b64.EncodeToString(p.Pair)
		cp.PeerPairProof = &pp
	}
	var dec rpc.PeerDecision
	var peerGeneration uint64
	if hasRuntime {
		dec, peerGeneration, err = runAuth.CheckPeerWithRuntime(ctx, cp)
	} else {
		dec, err = auth.CheckPeer(ctx, cp)
	}
	if err != nil {
		return nil, err
	}
	local := dec.Decision == "allow"
	res := &hsResult{peerID: dec.PeerID, decision: dec.Decision}
	go func() { werr <- w.WriteJSON(wire.Verdict{T: "verdict", OK: local}) }()
	var vd wire.Verdict
	rerr := readTyped(w, "verdict", &vd)
	if err := <-werr; err != nil && rerr == nil {
		rerr = fmt.Errorf("handshake: %w", err)
	}
	var s *session
	if local && dec.SessionToken != nil {
		clipAckCap := !b.cfg.DisableClipAck && slices.Contains(h.Caps, wire.CapClipAck)
		relayProfileCap := hasRelay && slices.Contains(h.Caps, wire.CapRelayProfile)
		relayHandoffCap := hasHandoff && slices.Contains(h.Caps, wire.CapRelayHandoff)
		relayChunkAckCap := relayHandoffCap && !b.cfg.DisableRelayChunkAck && slices.Contains(h.Caps, wire.CapRelayChunkAck)
		if !slices.Contains(h.Caps, wire.InviteCap) {
			invite = nil
		}
		deviceInfoCap := hasDeviceInfo && slices.Contains(h.Caps, wire.CapDeviceInfo)
		s = &session{
			b: b, r: r, conn: conn, w: w, bodyConn: bodyConn, connID: connID, token: *dec.SessionToken, peerID: dec.PeerID, outgoing: outgoing,
			peerRuntimeGeneration: peerGeneration,
			trustRev:              uint64(dec.TrustRevision), wlock: make(chan struct{}, 1), pongSem: make(chan struct{}, 1),
			clipAckCap: clipAckCap, ackQueue: make(chan any, 32),
			hedgeCap:        hasHedge && clipAckCap && slices.Contains(h.Caps, wire.CapRelayHedge),
			relayProfileCap: relayProfileCap, relayWake: make(chan struct{}, 1),
			relayMultiOrigin: relayProfileCap && hasRelayFleet && slices.Contains(h.Caps, wire.CapRelayMultiOrigin),
			relayShared:      relayProfileCap && slices.Contains(h.Caps, wire.CapRelayShared),
			relayWithdrawCap: relayProfileCap && hasRelayWithdraw && slices.Contains(h.Caps, wire.RelayProfileWithdraw),
			relayHandoffCap:  relayHandoffCap, handoffAckQueue: make(chan wire.RelayHandoffAck, 32),
			relayChunkAckCap: relayChunkAckCap, chunkAckQueue: make(chan wire.RelayChunkAck, 64),
			chunkProgressCap: relayChunkAckCap && slices.Contains(h.Caps, wire.CapRelayChunkProgress),
			reapproval:       invite != nil && slices.Contains(h.Caps, wire.ReapprovalCap),
			restore:          invite != nil && slices.Contains(h.Caps, wire.RestoreCap), invite: invite, deviceInfoCap: deviceInfoCap, deviceInfoWake: make(chan struct{}, 1),
			catchup:             newCatchupSession(catchup, slices.Contains(h.Caps, wire.CapClipboardCatchup)),
			originalImagesCap:   slices.Contains(h.Caps, wire.CapOriginalImages),
			originalImagesV2Cap: slices.Contains(h.Caps, wire.CapOriginalImages) && slices.Contains(h.Caps, wire.CapOriginalImagesV2),
			largeFilesCap:       slices.Contains(h.Caps, wire.CapLargeFiles),
			clipFramedCap:       slices.Contains(h.Caps, wire.CapClipFramed),

			done: make(chan struct{}), exited: make(chan struct{}),
		}
		bodyConn.LastRxNs = &s.lastRxUnixNs
		bodyConn.LastTxNs = &s.lastTxUnixNs
		s.markRx()
		s.markTx()
	}
	if rerr != nil {
		s.abort()
		return nil, rerr
	}
	res.remote = vd.OK
	if expect != "" && dec.PeerID != expect {
		s.abort()
		return nil, rpc.NewError("identity_mismatch")
	}
	if s != nil && !vd.OK {
		s.abort()
		s = nil
	}
	res.sess = s
	return res, nil
}

func (b *Backend) selfName() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.st.DeviceName
}

// readTyped reads one control message of the given type into v.
func readTyped(w *wire.Conn, want string, v any) error {
	typ, raw, err := w.ReadRaw()
	if err != nil {
		return fmt.Errorf("handshake: %w", err)
	}
	if typ != want {
		return fmt.Errorf("handshake: expected %q, got %q", want, typ)
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("handshake: %w", err)
	}
	return nil
}

func randHex(n int) string {
	buf := make([]byte, n)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}

func (b *Backend) acceptLoop(r *runState, ln net.Listener) {
	start := time.Now()
	for {
		conn, err := ln.Accept()
		if err != nil {
			if r.ctx.Err() == nil {
				b.logConnection("listener_end", "incoming", "failed", reason(err), time.Since(start))
				b.logf("accept: %v", err)
			}
			return
		}
		untrack, ok := b.track(r, conn)
		if !ok {
			return
		}
		if !b.spawn(r, func() {
			defer untrack()
			res, err := b.handshake(r.ctx, r, conn, false, "", "", nil)
			if err != nil || res.sess == nil {
				_ = conn.Close() // failed, pending, rejected or not accepted by the peer
				return
			}
			b.establish(r, res.sess)
		}) {
			untrack()
			_ = conn.Close()
			return
		}
	}
}

// ---- sessions ----

type session struct {
	observation sessionObservation // protected by b.mu
	publishedAt time.Time          // set before the session is published
	endMu       sync.Mutex
	endReason   string
	endEpoch    uint64
	ended       time.Time
	b           *Backend
	r           *runState
	conn        net.Conn
	w           *wire.Conn
	bodyConn    *clipstream.DeadlineConn
	connID      string
	token       string
	peerID      string
	outgoing    bool
	trustRev    uint64
	introWake   chan struct{}

	peerRuntimeGeneration uint64

	wlock               chan struct{} // buffered(1), serializes wire writes with cancellation support
	bodyActive          atomic.Bool   // framed writer owns the outgoing body
	readingBody         atomic.Bool   // receive loop owns the incoming body
	sendInFlight        atomic.Int32  // outbound clips from first body byte until the receipt settles
	lastRxUnixNs        atomic.Int64
	lastTxUnixNs        atomic.Int64
	sendProbeAfter      atomic.Int64
	reconnectProbe      bool // protected by b.publication
	probeMu             sync.Mutex
	probes              map[string]chan struct{}
	pongSem             chan struct{}
	pongWG              sync.WaitGroup
	clipAckCap          bool
	ackMu               sync.Mutex
	ackWaiters          map[string]chan wire.ClipAck
	ackPending          map[string]chan wire.ClipAck
	earlyAcks           map[string]earlyAckEntry
	ackQueue            chan any
	hedgeCap            bool
	lastHedgeQuery      time.Time // read loop only
	relayProfileCap     bool
	relayWithdrawCap    bool
	relayWithdrawn      bool // owned by the control writer
	relayMultiOrigin    bool
	relayShared         bool
	relayWake           chan struct{}
	relayHandoffCap     bool
	handoffMu           sync.Mutex
	handoffWaiters      map[string]chan plugin.RelayHandoffAck
	handoffAckQueue     chan wire.RelayHandoffAck
	handoffWG           sync.WaitGroup
	relayChunkAckCap    bool
	chunkProgressCap    bool
	chunkAckMu          sync.Mutex
	chunkAckWaiters     map[string]chan plugin.RelayChunkAck
	chunkAckQueue       chan wire.RelayChunkAck
	invite              func(wire.InviteLink)
	restore             bool
	reapproval          bool
	reviewSignals       chan wire.Invite
	invites             chan wire.Invite
	deviceInfoCap       bool
	catchup             *catchupSession
	originalImagesCap   bool
	originalImagesV2Cap bool
	largeFilesCap       bool
	clipFramedCap       bool

	deviceInfoWake     chan struct{}
	deviceInfoAccepted bool
	link               peerLinkCache // guarded by b.mu
	done               chan struct{}
	exited             chan struct{} // closed when serving ended and the Engine was told
	once               sync.Once
	seq                uint64 // last event sequence sent
}

func (s *session) isDone() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

func (s *session) close() { s.closeWith("io_failure") }

// event reports a connection state to the Engine.
func (s *session) event(state string) error {
	ctx, cancel := context.WithTimeout(context.Background(), clipstream.EventTimeout)
	defer cancel()
	s.seq++
	return s.b.authority().PeerEvent(ctx, rpc.PeerEvent{ConnectionID: s.connID, SessionToken: s.token, Sequence: rpc.U64(s.seq), State: state, RemoteAccepted: state == "connected"})
}

// abort ends a session that never connected, so the Engine drops its token.
func (s *session) abort() {
	if s == nil {
		return
	}
	s.close()
	_ = s.event("disconnected")
	close(s.exited)
}

// dialerOf is the device that opened the connection. With equal or unknown
// generations, the connection dialed by the smaller device ID survives.
func (b *Backend) dialerOf(s *session) string {
	if s.outgoing {
		return b.self
	}
	return s.peerID
}

// establish makes s the session of its peer, unless a better one exists, and
// reports the connection to the Engine. It reports false when s was dropped.
func (b *Backend) establish(r *runState, s *session) bool {
	start := time.Now()
	direction := connectionDirection(s.outgoing)
	var probed *session
	for {
		b.publication.Lock()
		b.mu.Lock()
		old := b.sessions[s.peerID]
		active := b.run == r && r.ctx.Err() == nil
		b.mu.Unlock()
		if !active {
			b.publication.Unlock()
			b.logConnection("session_publish", direction, "cancelled", "cancellation", time.Since(start))
			s.abort()
			return false
		}
		if old == nil {
			break
		}
		order := identity.CompareRuntimeGeneration(s.peerRuntimeGeneration, old.peerRuntimeGeneration)
		if order > 0 || (order == 0 && b.dialerOf(old) > b.dialerOf(s)) {
			break
		}
		if order < 0 || old.reconnectProbe || (old == probed && !old.isDone()) {
			b.publication.Unlock()
			b.logConnection("session_publish", direction, "superseded", "state_replacement", time.Since(start))
			s.abort()
			return false
		}

		// The old session would win the tie-break. Check it without blocking
		// other peers' publications or sends.
		old.reconnectProbe = true
		b.publication.Unlock()
		if !old.isDone() {
			_, _ = old.ping(r.ctx)
		}
		if old.isDone() {
			// The Engine still prefers the old session until its disconnect
			// event arrives. Wait before attempting to publish the candidate.
			select {
			case <-old.exited:
			case <-r.ctx.Done():
			}
		}
		b.publication.Lock()
		old.reconnectProbe = false
		b.publication.Unlock()
		probed = old
	}
	defer b.publication.Unlock()
	epoch := b.epoch()
	if err := s.event("connected"); err != nil {
		b.logConnection("session_publish", direction, "failed", reason(err), time.Since(start))
		s.close()
		close(s.exited)
		return false
	}
	b.mu.Lock()
	if b.run != r || r.ctx.Err() != nil {
		b.mu.Unlock()
		b.logConnection("session_publish", direction, "cancelled", "cancellation", time.Since(start))
		s.close()
		_ = s.event("disconnected")
		close(s.exited)
		return false
	}
	now := time.Now()
	replaced := b.sessions[s.peerID]
	s.introWake = make(chan struct{}, 1)
	s.publishedAt = now
	// The verified handshake itself provides an inbound liveness sample.
	s.lastRxUnixNs.Store(now.UnixNano())
	b.sessions[s.peerID] = s
	if d := b.dialers[s.peerID]; !s.outgoing && d != nil && d.cancelAttempt != nil {
		d.cancelAttempt()
	}
	delete(b.dialing, s.peerID)
	s.observation = sessionObservation{epoch: epoch, started: now, observed: now}
	recovery, recovered := b.recoveries[s.peerID]
	delete(b.recoveries, s.peerID)
	r.wg.Add(1)
	b.mu.Unlock()
	b.logConnection("session_publish", direction, "succeeded", "unknown", time.Since(start))
	if recovered && epoch != 0 {
		result := "recovered"
		duration := now.Sub(recovery.started)
		if recovery.epoch != epoch {
			result = "interrupted"
			duration = 0
		}
		b.emit(syncdiag.Record{Epoch: epoch, Kind: "recovery", Result: result, Duration: duration})
	}
	b.wakeObservation()
	if replaced != nil {
		replaced.closeWith("state_replacement") // its serve goroutine reports the end
	}
	if s.relayProfileCap {
		s.wakeRelayProfile()
	}
	if s.deviceInfoCap {
		s.wakeDeviceInfo()
	}
	b.mu.Lock()
	peerUp := b.onHandoffPeerUp
	b.mu.Unlock()
	if peerUp != nil {
		go peerUp(s.peerID, s.relayHandoffCap, s.clipAckCap)
	}
	go func() { defer r.wg.Done(); b.serve(s) }()
	return true
}

// serve runs a registered session until it ends.
func (b *Backend) serve(s *session) {
	if s.invite != nil {
		s.invites = make(chan wire.Invite, 4)
		if s.reapproval {
			s.reviewSignals = make(chan wire.Invite, 2)
		}
		s.invite(wire.InviteLink{Reapproval: s.reviewSignals, Restore: s.restore, Peer: s.peerID, Conn: s.connID, Token: s.token, Done: s.done, In: s.invites, Send: s.sendInvite})
	}
	introDone := make(chan struct{})
	go func() {
		defer close(introDone)
		s.introduceLoop()
	}()
	ackDone := make(chan struct{})
	go func() { defer close(ackDone); s.ackLoop() }()
	endCatchup := s.startCatchup()
	err := b.recvLoop(s)
	s.closeWith(reason(err))
	endCatchup()
	<-introDone
	<-ackDone
	s.pongWG.Wait()
	s.handoffWG.Wait()
	b.endObservation(s)
	b.mu.Lock()
	noSession := b.sessions[s.peerID] == nil
	peerDown := b.onHandoffPeerDown
	if b.run == s.r && noSession {
		ds := b.dialing[s.peerID]
		ds.attempts = 0
		ds.activeUntil = time.Now().Add(connectingGraceWindow)
		ds.visibleConnecting = true
		b.dialing[s.peerID] = ds
	}
	b.mu.Unlock()
	if noSession && peerDown != nil {
		go peerDown(s.peerID)
	}
	_ = s.event("disconnected")
	close(s.exited)
	if !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) { // recvLoop always returns an error
		b.logf("session ended: %v", err)
	}
	b.kick(s.peerID)
}

// introduction is a bounded control message on an authenticated session.
// The receiver supplies its own connection ID and token, never the sender's.
type introduction struct {
	T          string          `json:"t"`
	Candidates []rpc.Candidate `json:"candidates"`
}

func (s *session) wakeIntroductions() {
	select {
	case s.introWake <- struct{}{}:
	default:
	}
}

func (s *session) introduceLoop() {
	// Renew long-lived sessions well before the seven-day candidate expiry.
	tick := time.NewTicker(24 * time.Hour)
	defer tick.Stop()
	s.wakeIntroductions()
	for {
		select {
		case <-s.done:
			return
		case <-s.r.ctx.Done():
			return
		case <-s.introWake:
		case <-tick.C:
		}
		if err := s.sendIntroductions(); err != nil {
			s.close()
			return
		}
	}
}

func (s *session) sendIntroductions() error {
	ctx := context.Background()
	if s.r != nil {
		ctx = s.r.ctx
	}
	if !s.acquireWrite(ctx) {
		return nil
	}
	defer s.releaseWrite()
	s.b.mu.Lock()
	enabled := s.b.st.Introduce && s.b.sessions[s.peerID] == s && !s.isDone()
	peers := append([]rpc.StatePeer(nil), s.b.st.Peers...)
	current := false
	for _, p := range peers {
		if p.ID == s.peerID && uint64(p.TrustRevision) == s.trustRev {
			current = true
			break
		}
	}
	enabled = enabled && current
	s.b.mu.Unlock()
	if !enabled {
		return nil
	}
	candidates := make([]rpc.Candidate, 0, len(peers))
	for _, p := range peers {
		if p.ID != s.peerID && p.ID != s.b.self && p.Address != "" {
			candidates = append(candidates, rpc.Candidate{ID: p.ID, Name: p.Name, Address: p.Address})
		}
	}
	// Keep the same writer lock across batches so clipboard bodies cannot interleave.
	for len(candidates) > 0 {
		n := min(len(candidates), rpc.MaxCandidates)
		_ = s.conn.SetWriteDeadline(time.Now().Add(clipstream.EventTimeout))
		err := s.w.WriteJSON(introduction{T: "introduce", Candidates: candidates[:n]})
		_ = s.conn.SetWriteDeadline(time.Time{})
		if err != nil {
			return rpc.NewError(rpc.CodeUnavailable)
		}
		candidates = candidates[n:]
	}
	return nil
}

// ---- sending ----

func (b *Backend) ackBudget() time.Duration {
	if b.cfg.AckTimeout > 0 {
		return b.cfg.AckTimeout
	}
	return clipstream.DefaultAckTimeout
}

type earlyAckEntry struct {
	ack   wire.ClipAck
	owner chan wire.ClipAck
}

func (s *session) ensureAckWaiter(id string) func() {
	s.ackMu.Lock()
	if s.ackWaiters[id] != nil {
		s.ackMu.Unlock()
		return func() {}
	}
	if s.ackWaiters == nil {
		s.ackWaiters = map[string]chan wire.ClipAck{}
	}
	if s.ackPending == nil {
		s.ackPending = map[string]chan wire.ClipAck{}
	}
	delete(s.earlyAcks, id)
	ch := make(chan wire.ClipAck, 1)
	s.ackWaiters[id] = ch
	s.ackPending[id] = ch
	s.ackMu.Unlock()
	return func() {
		s.ackMu.Lock()
		if s.ackPending[id] == ch {
			delete(s.ackPending, id)
		}
		if s.ackWaiters[id] == ch {
			delete(s.ackWaiters, id)
		}
		if e, ok := s.earlyAcks[id]; ok && e.owner == ch {
			delete(s.earlyAcks, id)
		}
		s.ackMu.Unlock()
	}
}

func (s *session) registerAckWaiter(id string) (chan wire.ClipAck, func()) {
	s.ackMu.Lock()
	if ch := s.ackPending[id]; ch != nil {
		// Promote the pre-installed offer waiter to caller ownership.
		delete(s.ackPending, id)
		s.ackMu.Unlock()
		return ch, func() {
			s.ackMu.Lock()
			if s.ackWaiters[id] == ch {
				delete(s.ackWaiters, id)
			}
			s.ackMu.Unlock()
		}
	}
	if e, ok := s.earlyAcks[id]; ok {
		delete(s.earlyAcks, id)
		s.ackMu.Unlock()
		ch := make(chan wire.ClipAck, 1)
		ch <- e.ack
		return ch, func() {}
	}
	ch := make(chan wire.ClipAck, 1)
	if s.ackWaiters == nil {
		s.ackWaiters = map[string]chan wire.ClipAck{}
	}
	s.ackWaiters[id] = ch
	s.ackMu.Unlock()
	return ch, func() {
		s.ackMu.Lock()
		if s.ackWaiters[id] == ch {
			delete(s.ackWaiters, id)
		}
		s.ackMu.Unlock()
	}
}

func (s *session) handleClipAck(raw []byte) {
	msg, ok := clipstream.ParseClipAck(raw)
	if !ok {
		return
	}
	s.ackMu.Lock()
	ch := s.ackWaiters[msg.ID]
	if ch != nil {
		delete(s.ackWaiters, msg.ID)
		if s.ackPending != nil && s.ackPending[msg.ID] == ch {
			delete(s.ackPending, msg.ID)
			if s.earlyAcks == nil {
				s.earlyAcks = map[string]earlyAckEntry{}
			}
			s.earlyAcks[msg.ID] = earlyAckEntry{ack: msg, owner: ch}
		}
	}
	s.ackMu.Unlock()
	if ch != nil {
		select {
		case ch <- msg:
		default:
		}
	}
}

func (s *session) enqueueAck(ack wire.ClipAck) {
	if !s.clipAckCap || s.ackQueue == nil || ack.ID == "" {
		return
	}
	select {
	case s.ackQueue <- ack:
	case <-s.done:
	default:
	}
}

func (s *session) wakeRelayProfile() {
	if !s.relayProfileCap || s.relayWake == nil {
		return
	}
	select {
	case s.relayWake <- struct{}{}:
	default:
	}
}

func (s *session) sendRelayProfile() error {
	s.b.mu.Lock()
	provide := s.b.relayProvide
	provideFleet := s.b.relayFleetProvide
	disabled := s.b.relayDisabled
	s.b.mu.Unlock()
	if !s.relayProfileCap {
		return nil
	}
	if disabled != nil && disabled() {
		if !s.relayWithdrawCap || s.relayWithdrawn {
			return nil
		}
		written, err := s.writeRelayControl(wire.RelayWithdrawal{T: wire.RelayProfileWithdraw, V: 1})
		s.relayWithdrawn = written
		return err
	}
	var prof plugin.RelayProfile
	var ok bool
	switch {
	case provideFleet != nil:
		prof, ok = provideFleet(s.peerID, s.relayMultiOrigin)
	case provide != nil:
		prof, ok = provide(s.peerID)
	}
	if !ok || prof.RelayOrigin == "" || prof.MailboxID == "" || prof.DeliveryToken == "" {
		return nil
	}
	written, err := s.writeRelayControl(wire.RelayProfile{
		T:             "relay_profile",
		V:             1,
		RelayOrigin:   prof.RelayOrigin,
		MailboxID:     prof.MailboxID,
		DeliveryToken: prof.DeliveryToken,
		MaxBytes:      prof.MaxBytes,
		Epoch:         prof.Epoch,
		Signature:     prof.Signature,
	})
	if written {
		s.relayWithdrawn = false
	}
	return err
}

func (s *session) writeRelayControl(message any) (bool, error) {
	ctx, cancel := context.WithTimeout(s.r.ctx, clipstream.EventTimeout)
	defer cancel()
	if !s.acquireWrite(ctx) {
		if !s.isDone() && s.r.ctx.Err() == nil {
			s.wakeRelayProfile()
		}
		return false, nil
	}
	_ = s.conn.SetWriteDeadline(time.Now().Add(clipstream.EventTimeout))
	err := s.w.WriteJSON(message)
	_ = s.conn.SetWriteDeadline(time.Time{})
	s.releaseWrite()
	if err != nil {
		return false, err
	}
	s.markTx()
	return true, nil
}

// Order route changes with publication so a replaced session cannot restore
// a profile or withdraw one published by its successor.
func (s *session) onCurrentRelaySession(fn func()) {
	b := s.b
	b.publication.RLock()
	defer b.publication.RUnlock()
	b.mu.Lock()
	current := b.authorizedSessionLocked(s.peerID) == s
	b.mu.Unlock()
	if current {
		fn()
	}
}

func (s *session) handleRelayProfile(raw []byte) {
	if !s.relayProfileCap {
		return
	}
	var msg wire.RelayProfile
	if err := json.Unmarshal(raw, &msg); err != nil || msg.V != 1 {
		return
	}
	if len(msg.RelayOrigin) == 0 || len(msg.RelayOrigin) > 512 ||
		len(msg.MailboxID) != 32 ||
		len(msg.DeliveryToken) < 16 || len(msg.DeliveryToken) > 256 ||
		msg.MaxBytes < 0 {
		return
	}
	s.b.mu.Lock()
	cb := s.b.onRelayPeer
	fleetCB := s.b.onRelayFleetPeer
	s.b.mu.Unlock()
	profile := plugin.RelayProfile{
		RelayOrigin:      msg.RelayOrigin,
		MailboxID:        msg.MailboxID,
		DeliveryToken:    msg.DeliveryToken,
		MaxBytes:         msg.MaxBytes,
		Epoch:            msg.Epoch,
		Signature:        msg.Signature,
		OriginalImages:   s.originalImagesCap,
		OriginalImagesV2: s.originalImagesV2Cap,
		Shared:           s.relayShared,
	}
	s.onCurrentRelaySession(func() {
		if fleetCB != nil {
			fleetCB(s.peerID, profile, s.relayMultiOrigin)
		} else if cb != nil {
			cb(s.peerID, profile)
		}
	})
}

func (s *session) handleRelayWithdrawal(raw []byte) {
	if !s.relayWithdrawCap || len(raw) > 128 {
		return
	}
	var msg wire.RelayWithdrawal
	if err := json.Unmarshal(raw, &msg); err != nil || msg.V != 1 {
		return
	}
	s.b.mu.Lock()
	withdraw := s.b.onRelayWithdraw
	s.b.mu.Unlock()
	if withdraw != nil {
		s.onCurrentRelaySession(func() { withdraw(s.peerID) })
	}
}

func (s *session) registerHandoffWaiter(id string) (chan plugin.RelayHandoffAck, func()) {
	ch := make(chan plugin.RelayHandoffAck, 1)
	s.handoffMu.Lock()
	if s.handoffWaiters == nil {
		s.handoffWaiters = map[string]chan plugin.RelayHandoffAck{}
	}
	s.handoffWaiters[id] = ch
	s.handoffMu.Unlock()
	return ch, func() {
		s.handoffMu.Lock()
		if s.handoffWaiters[id] == ch {
			delete(s.handoffWaiters, id)
		}
		s.handoffMu.Unlock()
	}
}

func (s *session) enqueueHandoffAck(ack wire.RelayHandoffAck) {
	if !s.relayHandoffCap || s.handoffAckQueue == nil || ack.TransferID == "" {
		return
	}
	select {
	case s.handoffAckQueue <- ack:
	case <-s.done:
	default:
	}
}

func (s *session) handleRelayHandoffOffer(raw []byte) {
	if !s.relayHandoffCap {
		return
	}
	var msg wire.RelayHandoffOffer
	if err := json.Unmarshal(raw, &msg); err != nil || msg.V != 1 || len(msg.TransferID) != 32 || len(msg.Envelope) == 0 {
		return
	}
	s.b.mu.Lock()
	cb := s.b.onHandoffOffer
	s.b.mu.Unlock()
	if cb == nil {
		s.enqueueHandoffAck(wire.RelayHandoffAck{T: "relay_handoff_ack", V: 1, TransferID: msg.TransferID, Accept: false, Reason: "unsupported"})
		return
	}
	s.handoffWG.Add(1)
	go func() {
		defer s.handoffWG.Done()
		ack := cb(s.peerID, plugin.RelayHandoffOffer{
			TransferID:          msg.TransferID,
			EnvelopeJSON:        append([]byte(nil), msg.Envelope...),
			RelayUploadedBitmap: msg.RelayUploadedBitmap,
		})
		s.enqueueHandoffAck(wire.RelayHandoffAck{
			T:             "relay_handoff_ack",
			V:             1,
			TransferID:    msg.TransferID,
			Accept:        ack.Accept,
			Reason:        ack.Reason,
			HaveBitmap:    ack.HaveBitmap,
			WantP2PBitmap: ack.WantP2PBitmap,
		})
	}()
}

func (s *session) handleRelayHandoffAck(raw []byte) {
	if !s.relayHandoffCap {
		return
	}
	var msg wire.RelayHandoffAck
	if err := json.Unmarshal(raw, &msg); err != nil || msg.V != 1 || len(msg.TransferID) != 32 {
		return
	}
	s.handoffMu.Lock()
	ch := s.handoffWaiters[msg.TransferID]
	if ch != nil {
		delete(s.handoffWaiters, msg.TransferID)
	}
	s.handoffMu.Unlock()
	if ch != nil {
		select {
		case ch <- plugin.RelayHandoffAck{
			TransferID:    msg.TransferID,
			Accept:        msg.Accept,
			Reason:        msg.Reason,
			HaveBitmap:    msg.HaveBitmap,
			WantP2PBitmap: msg.WantP2PBitmap,
		}:
		default:
		}
	}
}

func (s *session) handleRelayChunkData(raw []byte) error {
	var msg wire.RelayChunkData
	if err := json.Unmarshal(raw, &msg); err != nil {
		return err
	}
	if msg.V != 1 || len(msg.TransferID) != 32 || msg.Index < 0 || msg.Index >= wire.MaxParts || msg.Size <= 0 || msg.Size > wire.MaxRelayChunkBytes {
		return rpc.NewError(rpc.CodeInvalidArgument)
	}
	s.readingBody.Store(true)
	defer s.readingBody.Store(false)
	if s.bodyConn != nil {
		s.bodyConn.ReadingBody = true
		defer func() { s.bodyConn.ReadingBody = false; _ = s.conn.SetReadDeadline(time.Time{}) }()
	}
	buf := make([]byte, msg.Size)
	started := time.Now()
	body := s.w.Body(msg.Size)
	if s.chunkProgressCap && relaycrypto.ValidTransferID(msg.TransferID) {
		lastProgress := started
		obs := &clipstream.BodyObservation{OnBytes: func(received int64) {
			now := time.Now()
			if received >= msg.Size || now.Sub(lastProgress) < clipstream.ProgressMinInterval {
				return
			}
			lastProgress = now
			s.enqueueChunkAck(wire.RelayChunkAck{
				T: "relay_chunk_ack", V: 1, TransferID: msg.TransferID, Index: msg.Index,
				Status: wire.RelayChunkAckProgress, BytesReceived: received,
			})
		}}
		body = obs.Reader(body)
	}
	if _, err := io.ReadFull(body, buf); err != nil {
		return err
	}
	duration := time.Since(started)
	s.markRx()
	if !s.relayHandoffCap {
		return nil
	}
	s.b.mu.Lock()
	cb := s.b.onHandoffChunk
	s.b.mu.Unlock()
	if cb != nil {
		ack := cb(s.peerID, msg.TransferID, msg.Index, buf, duration)
		if s.relayChunkAckCap && ack.Status != "" {
			s.enqueueChunkAck(wire.RelayChunkAck{
				T:          "relay_chunk_ack",
				V:          1,
				TransferID: msg.TransferID,
				Index:      msg.Index,
				Status:     ack.Status,
				HaveBitmap: ack.HaveBitmap,
			})
		}
	} else if s.relayChunkAckCap {
		s.enqueueChunkAck(wire.RelayChunkAck{
			T:          "relay_chunk_ack",
			V:          1,
			TransferID: msg.TransferID,
			Index:      msg.Index,
			Status:     wire.RelayChunkAckRejected,
		})
	}
	return nil
}

func (s *session) registerChunkAckWaiter(id string) (chan plugin.RelayChunkAck, func()) {
	ch := make(chan plugin.RelayChunkAck, 64)
	s.chunkAckMu.Lock()
	if s.chunkAckWaiters == nil {
		s.chunkAckWaiters = map[string]chan plugin.RelayChunkAck{}
	}
	s.chunkAckWaiters[id] = ch
	s.chunkAckMu.Unlock()
	return ch, func() {
		s.chunkAckMu.Lock()
		if s.chunkAckWaiters[id] == ch {
			delete(s.chunkAckWaiters, id)
		}
		s.chunkAckMu.Unlock()
	}
}

func (s *session) enqueueChunkAck(ack wire.RelayChunkAck) {
	if !s.relayChunkAckCap || s.chunkAckQueue == nil || ack.TransferID == "" {
		return
	}
	// The receive loop is the sole producer. Keep queue space for verified ACKs.
	if ack.Status == wire.RelayChunkAckProgress && len(s.chunkAckQueue) != 0 {
		return
	}
	select {
	case s.chunkAckQueue <- ack:
	case <-s.done:
	default:
	}
}

func (s *session) handleRelayChunkAck(raw []byte) {
	if !s.relayChunkAckCap {
		return
	}
	var msg wire.RelayChunkAck
	if err := json.Unmarshal(raw, &msg); err != nil || msg.V != 1 || len(msg.TransferID) != 32 || msg.Index < 0 || msg.Index >= wire.MaxParts {
		return
	}
	switch msg.Status {
	case wire.RelayChunkAckRecorded, wire.RelayChunkAckDuplicate, wire.RelayChunkAckCompleted, wire.RelayChunkAckDiscarded, wire.RelayChunkAckRejected:
		if msg.BytesReceived != 0 {
			return
		}
	case wire.RelayChunkAckProgress:
		if !s.chunkProgressCap || !relaycrypto.ValidTransferID(msg.TransferID) || msg.HaveBitmap != "" ||
			msg.BytesReceived <= 0 || msg.BytesReceived > wire.MaxRelayChunkBytes {
			return
		}
	default:
		return
	}
	s.chunkAckMu.Lock()
	ch := s.chunkAckWaiters[msg.TransferID]
	s.chunkAckMu.Unlock()
	if ch != nil && (msg.Status != wire.RelayChunkAckProgress || len(ch) == 0) {
		select {
		case ch <- plugin.RelayChunkAck{
			TransferID:    msg.TransferID,
			Index:         msg.Index,
			Status:        msg.Status,
			HaveBitmap:    msg.HaveBitmap,
			BytesReceived: msg.BytesReceived,
		}:
		default:
		}
	}
}

func (s *session) wakeDeviceInfo() {
	if !s.deviceInfoCap || s.deviceInfoWake == nil {
		return
	}
	select {
	case s.deviceInfoWake <- struct{}{}:
	default:
	}
}

func (b *Backend) SetInviteHandler(f func(wire.InviteLink)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.invite = f
}
func (s *session) sendInvite(m wire.Invite) bool {
	if (m.Op == "retry" || m.Op == "withdraw") && !s.reapproval {
		return false
	}
	m.T = "lan_invite"
	m.V = 1
	ctx, cancel := context.WithTimeout(s.r.ctx, clipstream.EventTimeout)
	defer cancel()
	if !s.acquireWrite(ctx) {
		return false
	}
	defer s.releaseWrite()
	s.b.mu.Lock()
	alive := s.b.sessions[s.peerID] == s && !s.isDone()
	s.b.mu.Unlock()
	if !alive || ctx.Err() != nil {
		return false
	}
	_ = s.conn.SetWriteDeadline(time.Now().Add(clipstream.EventTimeout))
	err := s.w.WriteJSON(m)
	_ = s.conn.SetWriteDeadline(time.Time{})
	if err != nil {
		s.closeWith(reason(err))
		return false
	}
	s.markTx()
	return true
}
func (s *session) sendDeviceInfo() error {
	s.b.mu.Lock()
	provide := s.b.deviceInfoProvide
	s.b.mu.Unlock()
	if provide == nil || !s.deviceInfoCap {
		return nil
	}
	info := provide()
	msg := wire.DeviceInfo{T: "device_info", Kind: info.Kind, OS: info.OS, SyncCompatVersion: info.SyncCompatVersion}
	raw, err := json.Marshal(msg)
	if err != nil || len(raw) > wire.MaxDeviceInfoControl {
		return nil
	}
	ctx, cancel := context.WithTimeout(s.r.ctx, clipstream.EventTimeout)
	defer cancel()
	if !s.acquireWrite(ctx) {
		return nil
	}
	defer s.releaseWrite()
	s.b.mu.Lock()
	alive := s.b.sessions[s.peerID] == s && !s.isDone()
	s.b.mu.Unlock()
	if !alive || ctx.Err() != nil {
		return nil
	}
	_ = s.conn.SetWriteDeadline(time.Now().Add(clipstream.EventTimeout))
	err = s.w.WriteJSON(msg)
	_ = s.conn.SetWriteDeadline(time.Time{})
	if err != nil {
		return err
	}
	s.markTx()
	return nil
}

func (s *session) handleDeviceInfo(raw []byte) {
	if !s.deviceInfoCap || s.deviceInfoAccepted || len(raw) > wire.MaxDeviceInfoControl {
		return
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return
	}
	var info plugin.DeviceInfo
	if rawKind, ok := fields["kind"]; ok {
		trimmed := bytes.TrimSpace(rawKind)
		if len(trimmed) == 0 || trimmed[0] != '"' {
			return
		}
		if err := json.Unmarshal(trimmed, &info.Kind); err != nil {
			return
		}
	}
	if rawOS, ok := fields["os"]; ok {
		trimmed := bytes.TrimSpace(rawOS)
		if len(trimmed) == 0 || trimmed[0] != '"' {
			return
		}
		if err := json.Unmarshal(trimmed, &info.OS); err != nil {
			return
		}
	}
	if rawVersion, ok := fields["sync_compat_version"]; ok {
		if err := json.Unmarshal(rawVersion, &info.SyncCompatVersion); err != nil || info.SyncCompatVersion == 0 {
			return
		}
	}
	s.b.mu.Lock()
	cb := s.b.onPeerDeviceInfo
	s.b.mu.Unlock()
	s.deviceInfoAccepted = true
	if cb != nil {
		cb(s.connID, s.token, info)
	}
}

// hasOptionalControlTag recognizes a bounded optional control even if the
// remaining JSON is malformed. The caller has read the full frame.
func hasOptionalControlTag(raw []byte) bool {
	limit := max(wire.MaxDeviceInfoControl, wire.MaxClipboardCatchupControl)
	decoder := json.NewDecoder(bytes.NewReader(raw[:min(len(raw), limit)]))
	if start, err := decoder.Token(); err != nil || start != json.Delim('{') {
		return false
	}
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return false
		}
		if key == "t" {
			var typ string
			return decoder.Decode(&typ) == nil && (typ == wire.CapDeviceInfo || wire.IsClipboardCatchup(typ))
		}
		var field json.RawMessage
		if decoder.Decode(&field) != nil {
			return false
		}
	}
	return false
}

func (s *session) ackLoop() {
	if s.ackQueue == nil && s.relayWake == nil && s.handoffAckQueue == nil && s.chunkAckQueue == nil && s.deviceInfoWake == nil {
		return
	}
	for {
		select {
		case <-s.done:
			return
		case ack := <-s.ackQueue:
			ctx, cancel := context.WithTimeout(s.r.ctx, clipstream.EventTimeout)
			if !s.acquireWrite(ctx) {
				cancel()
				if s.isDone() {
					return
				}
				continue
			}
			_ = s.conn.SetWriteDeadline(time.Now().Add(clipstream.EventTimeout))
			err := s.w.WriteJSON(ack)
			_ = s.conn.SetWriteDeadline(time.Time{})
			s.releaseWrite()
			cancel()
			if err != nil {
				s.closeWith(reason(err))
				return
			}
			s.markTx()
		case hack := <-s.handoffAckQueue:
			ctx, cancel := context.WithTimeout(s.r.ctx, clipstream.EventTimeout)
			if !s.acquireWrite(ctx) {
				cancel()
				if s.isDone() {
					return
				}
				continue
			}
			_ = s.conn.SetWriteDeadline(time.Now().Add(clipstream.EventTimeout))
			err := s.w.WriteJSON(hack)
			_ = s.conn.SetWriteDeadline(time.Time{})
			s.releaseWrite()
			cancel()
			if err != nil {
				s.closeWith(reason(err))
				return
			}
			s.markTx()
		case cack := <-s.chunkAckQueue:
			ctx, cancel := context.WithTimeout(s.r.ctx, clipstream.EventTimeout)
			if !s.acquireWrite(ctx) {
				cancel()
				if s.isDone() {
					return
				}
				continue
			}
			_ = s.conn.SetWriteDeadline(time.Now().Add(clipstream.EventTimeout))
			err := s.w.WriteJSON(cack)
			_ = s.conn.SetWriteDeadline(time.Time{})
			s.releaseWrite()
			cancel()
			if err != nil {
				s.closeWith(reason(err))
				return
			}
			s.markTx()
		case <-s.relayWake:
			if err := s.sendRelayProfile(); err != nil {
				s.closeWith(reason(err))
				return
			}
		case <-s.deviceInfoWake:
			if err := s.sendDeviceInfo(); err != nil {
				s.closeWith(reason(err))
				return
			}
		}
	}
}

// Send writes one clip to the connection s names. The Engine authorizes it
// last, immediately before the first byte, and hands out each part once.
func (b *Backend) Send(ctx context.Context, m rpc.Send, src plugin.SendSource) (result rpc.SendResult, failure error) {
	b.publication.RLock()
	b.mu.Lock()
	sess := b.sessions[m.PeerID]
	b.mu.Unlock()
	b.publication.RUnlock()
	if sess == nil || sess.isDone() {
		return rpc.SendResult{}, rpc.NewError(rpc.CodeNotFound)
	}
	if sess.connID != m.ConnectionID || subtle.ConstantTimeCompare([]byte(sess.token), []byte(m.SessionToken)) != 1 {
		return rpc.SendResult{}, rpc.NewError(rpc.CodeConflict)
	}
	if m.Clip.ReconnectCandidate != "" && (sess.catchup == nil || !sess.catchup.negotiated) {
		return rpc.SendResult{}, rpc.NewError(rpc.CodeUnsupported)
	}
	for _, part := range m.Clip.Parts {
		if part.Kind == "file" && part.Size > wire.LegacyMaxFileBytes && !sess.largeFilesCap {
			return rpc.SendResult{}, rpc.NewError(rpc.CodeLimitExceeded)
		}
		if part.Kind == "representation" && clip.IsOriginalImage(part.MIME) && !sess.originalImagesCap {
			return rpc.SendResult{}, rpc.NewError(rpc.CodeUnsupported)
		}
		if part.Kind == "representation" && clip.IsV2OriginalImage(part.MIME) && !sess.originalImagesV2Cap {
			return rpc.SendResult{}, rpc.NewError(rpc.CodeUnsupported)
		}
	}
	if err := sess.prepareSend(ctx); err != nil {
		return rpc.SendResult{}, err
	}
	sendStart := time.Now()
	g, err := clipstream.Authorize(ctx, m, src)
	if err != nil {
		return rpc.SendResult{}, err
	}
	epoch := b.epoch()
	size, kind := clipstream.Measure(m.Clip.Parts)
	b.emit(syncdiag.Record{Epoch: epoch, Kind: "transfer_size", Direction: "outgoing", Declared: size, ContentKind: kind})
	startPath := sess.startPath(epoch)
	logPath := sess.transferPath(epoch)
	body := wire.BodyObservation{OnProgress: clipstream.SendProgress(ctx, src, g.GrantID, size)}
	var writeSlotWait time.Duration
	var ackWait time.Duration
	defer func() {
		res := "succeeded"
		why := ""
		if failure != nil {
			res = "failed"
			if ctx.Err() != nil {
				res = "cancelled"
			}
			why = reason(failure)
		}
		b.emit(syncdiag.Record{Epoch: epoch, Kind: "transfer", Direction: "outgoing", Result: res, Declared: size, Bytes: body.Bytes, Duration: body.Duration(), Path: startPath})
		syncdiag.LogTransfer(b.cfg.Observer, syncdiag.Record{
			Kind:          "transfer",
			Direction:     "outgoing",
			ContentKind:   kind,
			Result:        res,
			Reason:        why,
			Path:          logPath,
			Declared:      size,
			Bytes:         body.Bytes,
			Duration:      time.Since(sendStart),
			WriteSlotWait: writeSlotWait,
			BodyDuration:  body.Duration(),
			AckWait:       ackWait,
			ReceiptStage:  result.ReceiptStage,
		})
	}()
	out, err := clipstream.OpenParts(ctx, m.Clip, src, g.GrantID)
	if err != nil {
		return rpc.SendResult{}, err
	}
	defer out.Close()
	var ackCh chan wire.ClipAck
	if sess.clipAckCap {
		var cleanupAck func()
		ackCh, cleanupAck = sess.registerAckWaiter(m.Clip.WireID)
		defer cleanupAck()
	}
	writeSlotStart := time.Now()
	if !sess.acquireWrite(ctx) {
		writeSlotWait = time.Since(writeSlotStart)
		if ctx.Err() != nil {
			return rpc.SendResult{}, rpc.NewError(rpc.CodeCancelled)
		}
		return rpc.SendResult{}, rpc.NewError(rpc.CodeUnavailable)
	}
	writeSlotWait = time.Since(writeSlotStart)
	// Stays set while awaiting the receipt: the peer may still be ingesting the
	// body, so a concurrent liveness probe must not mistake that quiet for death.
	sess.sendInFlight.Add(1)
	defer sess.sendInFlight.Add(-1)
	sess.bodyActive.Store(true)
	if sess.bodyConn != nil {
		sess.bodyConn.WritingBody = true
	}
	clipMsg := clipstream.Header(m.Clip)
	clipMsg.Hedged = sess.hedgeCap && peerbackend.HedgeView(ctx) != ""
	earlyAck, writeErr := sess.writeClipBody(ctx, clipMsg, out.Parts, &body, ackCh)
	if sess.bodyConn != nil {
		sess.bodyConn.WritingBody = false
		_ = sess.conn.SetWriteDeadline(time.Time{})
	}
	sess.bodyActive.Store(false)
	// Release the write lock immediately once the body is written so concurrent
	// bidirectional sends and inbound clip_ack writes can never deadlock.
	sess.releaseWrite()
	out.Close()
	if earlyAck.Status == wire.ClipAckDiscarded {
		return rpc.SendResult{State: rpc.SendSent, ReceiptStage: rpc.ReceiptRemoteDiscarded, Reason: earlyAck.Reason}, nil
	}
	if writeErr != nil {
		if errors.Is(writeErr, wire.ErrClipCancelled) {
			return rpc.SendResult{}, rpc.NewError(rpc.CodeCancelled)
		}
		if out.Err != nil {
			if !sess.clipFramedCap {
				sess.closeWith("io_failure") // legacy unframed stream may be out of step
			}
			return rpc.SendResult{}, out.Err
		}
		var ne net.Error
		switch {
		case ctx.Err() != nil:
			sess.closeWith("cancellation")
			return rpc.SendResult{}, rpc.NewError(rpc.CodeCancelled)
		case errors.Is(writeErr, context.DeadlineExceeded), errors.As(writeErr, &ne) && ne.Timeout():
			sess.closeWith("timeout")
			return rpc.SendResult{}, rpc.NewError(rpc.CodeTimeout)
		default:
			sess.closeWith(reason(writeErr))
			return rpc.SendResult{}, rpc.NewError(rpc.CodeUnavailable)
		}
	}
	if !sess.clipAckCap {
		return rpc.SendResult{State: rpc.SendSent, ReceiptStage: rpc.ReceiptLocalWritten}, nil
	}
	if earlyAck.Status != "" {
		switch earlyAck.Status {
		case wire.ClipAckReceived:
			return rpc.SendResult{State: rpc.SendSent, ReceiptStage: rpc.ReceiptRemoteReceived}, nil
		case wire.ClipAckDiscarded:
			return rpc.SendResult{State: rpc.SendSent, ReceiptStage: rpc.ReceiptRemoteDiscarded, Reason: earlyAck.Reason}, nil
		default:
			return rpc.SendResult{}, rpc.NewError(rpc.CodeUnavailable)
		}
	}
	_ = src.ReportProgress(ctx, rpc.SendProgress{
		GrantID:    g.GrantID,
		Stage:      rpc.SendStageAwaitingReceipt,
		BytesSent:  rpc.U64(size),
		TotalBytes: rpc.U64(size),
	})
	ackStart := time.Now()
	ackTimer := time.NewTimer(b.ackBudget())
	defer ackTimer.Stop()
	select {
	case ack := <-ackCh:
		ackWait = time.Since(ackStart)
		switch ack.Status {
		case wire.ClipAckReceived:
			return rpc.SendResult{State: rpc.SendSent, ReceiptStage: rpc.ReceiptRemoteReceived}, nil
		case wire.ClipAckDiscarded:
			return rpc.SendResult{State: rpc.SendSent, ReceiptStage: rpc.ReceiptRemoteDiscarded, Reason: ack.Reason}, nil
		default:
			return rpc.SendResult{}, rpc.NewError(rpc.CodeUnavailable)
		}
	case <-sess.done:
		ackWait = time.Since(ackStart)
		return rpc.SendResult{}, rpc.NewError(rpc.CodeUnavailable)
	case <-ctx.Done():
		ackWait = time.Since(ackStart)
		return rpc.SendResult{}, rpc.NewError(rpc.CodeCancelled)
	case <-ackTimer.C:
		ackWait = time.Since(ackStart)
		return rpc.SendResult{}, rpc.NewError(rpc.CodeTimeout)
	}
}

// ---- receiving ----

func (s *session) watchEarlyClipAck(ackCh <-chan wire.ClipAck, writeDone <-chan struct{}, onDiscard func()) (*atomic.Value, <-chan struct{}) {
	var earlyAck atomic.Value
	if ackCh == nil {
		return &earlyAck, nil
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case ack := <-ackCh:
			earlyAck.Store(ack)
			if ack.Status == wire.ClipAckDiscarded && onDiscard != nil {
				onDiscard()
			}
		case <-writeDone:
		case <-s.done:
		}
	}()
	return &earlyAck, done
}

func (s *session) writeClipBody(ctx context.Context, clipMsg wire.Clip, out []wire.OutPart, body *wire.BodyObservation, ackCh <-chan wire.ClipAck) (wire.ClipAck, error) {
	writeDone := make(chan struct{})
	if s.clipFramedCap {
		sendCtx, cancelSend := context.WithCancel(ctx)
		earlyAck, watchDone := s.watchEarlyClipAck(ackCh, writeDone, cancelSend)
		err := s.w.SendClipFramed(sendCtx, clipMsg, out, body)
		cancelSend()
		close(writeDone)
		if watchDone != nil {
			<-watchDone
		}
		ack, _ := earlyAck.Load().(wire.ClipAck)
		return ack, err
	}
	stop := context.AfterFunc(ctx, func() { s.closeWith("cancellation") }) // a cancelled write leaves the stream out of step
	earlyAck, watchDone := s.watchEarlyClipAck(ackCh, writeDone, func() { s.closeWith("remote_discarded") })
	err := s.w.SendClip(clipMsg, out, body)
	close(writeDone)
	if watchDone != nil {
		<-watchDone
	}
	stop()
	ack, _ := earlyAck.Load().(wire.ClipAck)
	return ack, err
}

func (b *Backend) recvLoop(s *session) error {
	for {
		typ, raw, err := s.w.ReadRaw()
		if err != nil {
			if len(raw) != 0 && hasOptionalControlTag(raw) {
				continue
			}
			return err
		}
		s.markRx()
		if typ == "ping" {
			s.handlePing(raw)
			continue
		}
		if typ == "pong" {
			s.handlePong(raw)
			continue
		}
		if typ == wire.HedgeControlType {
			s.handleHedge(raw)
			continue
		}
		if wire.IsClipboardCatchup(typ) {
			s.handleCatchup(raw)
			continue
		}
		if typ == "clip_ack" {
			s.handleClipAck(raw)
			continue
		}
		if typ == "relay_profile" {
			s.handleRelayProfile(raw)
			continue
		}
		if typ == wire.RelayProfileWithdraw {
			s.handleRelayWithdrawal(raw)
			continue
		}
		if typ == "relay_handoff_offer" {
			s.handleRelayHandoffOffer(raw)
			continue
		}
		if typ == "relay_handoff_ack" {
			s.handleRelayHandoffAck(raw)
			continue
		}
		if typ == "relay_chunk_data" {
			if err := s.handleRelayChunkData(raw); err != nil {
				return err
			}
			continue
		}
		if typ == "relay_chunk_ack" {
			s.handleRelayChunkAck(raw)
			continue
		}
		if typ == "lan_invite" {
			if s.invites != nil {
				if m, ok := wire.ParseInvite(raw); ok {
					// A review owns the LAN stream while its setup loop can still read candidates.
					inbox := s.invites
					if m.Op == "retry" || m.Op == "withdraw" {
						inbox = s.reviewSignals
					}
					select {
					case inbox <- m:
					default:
					}
				}
			}
			continue
		}
		if typ == "device_info" {
			s.handleDeviceInfo(raw)
			continue
		}
		if typ == "introduce" {
			var msg introduction
			if err := json.Unmarshal(raw, &msg); err != nil {
				return rpc.NewError(rpc.CodeInvalidArgument)
			}
			b.mu.Lock()
			enabled := b.st.Introduce
			b.mu.Unlock()
			req := rpc.Introduce{ConnectionID: s.connID, SessionToken: s.token, Candidates: msg.Candidates}
			if req.Validate() != nil {
				return rpc.NewError(rpc.CodeInvalidArgument)
			}
			if enabled {
				ctx, cancel := context.WithTimeout(s.r.ctx, clipstream.EventTimeout)
				_ = b.authority().Introduce(ctx, req)
				cancel()
			}
			continue
		}
		if typ != "clip" {
			continue // unknown control messages are ignored for forward compatibility
		}
		var m wire.Clip
		if err := json.Unmarshal(raw, &m); err != nil {
			return err
		}
		if err := m.Validate(); err != nil {
			return err
		}
		if err := b.receive(s, &m); err != nil {
			return err
		}
	}
}

// receive hands the clip header to the Engine and, if admitted, the bodies.
// A clip nobody wants is read and dropped so the stream stays in sync.
func (b *Backend) receive(s *session, m *wire.Clip) error {
	if m.Hedged && (!s.hedgeCap || !m.HedgeEligible()) {
		return ErrProtocol
	}
	for _, part := range m.Parts {
		if part.Kind == "file" && part.Size > wire.LegacyMaxFileBytes && !s.largeFilesCap {
			return ErrProtocol
		}
		if part.Kind == "image" && !s.originalImagesCap {
			return ErrProtocol
		}
		if part.Kind == "image" && clip.IsV2OriginalImage(part.Name) && !s.originalImagesV2Cap {
			return ErrProtocol
		}
	}
	// Header waits remain unbounded; only a declared body uses the I/O budget.
	s.readingBody.Store(true)
	defer s.readingBody.Store(false)
	if s.bodyConn != nil {
		s.bodyConn.ReadingBody = true
		defer func() { s.bodyConn.ReadingBody = false; _ = s.conn.SetReadDeadline(time.Time{}) }()
	}
	discardAndAck := func(reason string) error {
		if err := s.w.Discard(m); err != nil {
			return err
		}
		s.enqueueAck(wire.ClipAck{T: "clip_ack", ID: m.ID, Status: wire.ClipAckDiscarded, Reason: reason})
		return nil
	}
	if m.ReconnectCandidate != "" && (s.catchup == nil || !s.catchup.negotiated) {
		return discardAndAck("")
	}
	rcv := b.receiver()
	if rcv == nil {
		return discardAndAck("")
	}
	o := rpc.ReceiveOpen{ConnectionID: s.connID, SessionToken: s.token, Clip: clipstream.RPCClip(m)}
	if o.ValidateOriginalImages() != nil {
		return discardAndAck("") // malformed for the Engine: read and drop
	}
	base := context.Background()
	if m.Hedged {
		base = peerbackend.WithHedge(base, m.HedgeView())
	}
	ctx, cancel := context.WithCancel(base)
	defer cancel()
	go func() {
		select {
		case <-s.done:
			cancel()
		case <-ctx.Done():
		}
	}()
	g, err := rcv.OpenReceive(ctx, o)
	if err != nil || g.Decision != rpc.DecisionAccept || g.ReceiveID == nil {
		if err == nil && g.Reason == rpc.CodeLimitExceeded {
			return discardAndAck(g.Reason)
		}
		return discardAndAck("")
	}
	recvStart := time.Now()
	epoch := b.epoch()
	size, kind := clipstream.Measure(o.Clip.Parts)
	path := s.startPath(epoch)
	logPath := s.transferPath(epoch)
	b.emit(syncdiag.Record{Epoch: epoch, Kind: "transfer_size", Direction: "incoming", Declared: size, ContentKind: kind})
	body := &clipstream.BodyObservation{}
	if m.Hedged && m.Parts[0].Name == "image/png" {
		var last int64
		var sent time.Time
		body.OnBytes = func(n int64) {
			now := time.Now()
			if n-last >= 1024 && now.Sub(sent) >= 100*time.Millisecond {
				if s.enqueueHedge(wire.HedgeControl{ID: m.ID, State: "progress", Consumed: n}) {
					last, sent = n, now
				}
			}
		}
	}
	parts := clipstream.NewReceiveParts(s.w, m, body)
	result, recvErr := rcv.Receive(ctx, *g.ReceiveID, parts)
	body.OnBytes = nil // discarding unread bytes is not receive progress
	var drainErr error
	senderCancelledSynced := false
	switch {
	case recvErr != nil:
		if parts.CancelledAndSynced() {
			// Sender cleanly terminated a framed clip with ClipFrameCancel: the
			// stream is still synchronized, so keep the P2P session alive!
			senderCancelledSynced = true
		} else {
			// An aborted batch must not wait for a peer to finish the rejected body.
			// Returning an error closes the session and releases its readers.
			drainErr = recvErr
		}
	case result == rpc.OutcomeCommit:
		drainErr = parts.Drain()
		if drainErr == nil {
			s.enqueueAck(wire.ClipAck{T: "clip_ack", ID: m.ID, Status: wire.ClipAckReceived})
		}
	case result == rpc.OutcomeDiscard:
		// Notify the sender immediately so it can abort streaming remaining bytes
		// without waiting for the entire body to drain first.
		s.enqueueAck(wire.ClipAck{T: "clip_ack", ID: m.ID, Status: wire.ClipAckDiscarded})
		drainErr = parts.Drain()
	default:
		drainErr = rpc.NewError(rpc.CodeUnavailable)
	}
	status := "succeeded"
	why := ""
	if recvErr != nil || result != rpc.OutcomeCommit || drainErr != nil {
		status = "failed"
		if ctx.Err() != nil || senderCancelledSynced {
			status = "cancelled"
		}
		if senderCancelledSynced {
			why = "sender_cancelled"
		} else {
			why = reason(drainErr)
		}
	}
	b.emit(syncdiag.Record{Epoch: epoch, Kind: "transfer", Direction: "incoming", Result: status, Declared: size, Bytes: body.Bytes, Duration: body.Duration(), Path: path})
	syncdiag.LogTransfer(b.cfg.Observer, syncdiag.Record{
		Kind:         "transfer",
		Direction:    "incoming",
		ContentKind:  kind,
		Result:       status,
		Reason:       why,
		Path:         logPath,
		Declared:     size,
		Bytes:        body.Bytes,
		Duration:     time.Since(recvStart),
		BodyDuration: body.Duration(),
	})
	return drainErr
}

// ---- following the state ----

// dialer keeps one outgoing connection to a peer, with backoff.
type dialer struct {
	trustRevision rpc.U64
	cancelAttempt context.CancelFunc // guarded by Backend.mu; only the current automatic transport dial
	addr          string
	cancel        context.CancelFunc
	wake          chan struct{}
}

// connectedLocked: a live session with the peer exists. b.mu must be held.
func (b *Backend) connectedLocked(id string) bool {
	s := b.sessions[id]
	return s != nil && !s.isDone()
}

func (b *Backend) SupportsOriginalImages(peerID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.sessions[peerID]
	return s != nil && !s.isDone() && s.originalImagesCap
}

func (b *Backend) SupportsOriginalImagesV2(peerID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.sessions[peerID]
	return s != nil && !s.isDone() && s.originalImagesV2Cap
}

func (b *Backend) SupportsLargeFiles(peerID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.sessions[peerID]
	return s != nil && !s.isDone() && s.largeFilesCap
}

// kick makes the peer's dialer look again at once.
func (b *Backend) kick(id string) {
	b.mu.Lock()
	d := b.dialers[id]
	b.mu.Unlock()
	if d != nil {
		select {
		case d.wake <- struct{}{}:
		default:
		}
	}
}

// reconcile makes the connections match the latest state: devices it no longer
// lists (or lists under a changed authority) lose their session before this
// returns, and every listed device with an address is dialed.
func (b *Backend) reconcile() {
	epoch := b.epoch()
	var abandoned []recoveryObservation
	b.mu.Lock()
	r, st := b.run, b.st
	if r == nil {
		b.mu.Unlock()
		return
	}
	want := make(map[string]rpc.StatePeer, len(st.Peers))
	for _, p := range st.Peers {
		want[p.ID] = p
	}
	for id, rec := range b.recoveries {
		if p, ok := want[id]; !ok || uint64(p.TrustRevision) != rec.trustRev {
			abandoned = append(abandoned, rec)
			delete(b.recoveries, id)
		}
	}
	genChanged := uint64(st.NetworkGeneration) != b.gen
	b.gen = uint64(st.NetworkGeneration)
	now := time.Now()
	var drop []*session
	var probeLive []*session
	for id, s := range b.sessions {
		if p, ok := want[id]; !ok || uint64(p.TrustRevision) != s.trustRev {
			drop = append(drop, s)
		} else if genChanged && !s.isDone() {
			s.sendProbeAfter.Store(now.UnixNano())
			probeLive = append(probeLive, s)
		}
	}
	for id, d := range b.dialers {
		p, ok := want[id]
		// An offline peer may be sleeping in backoff when a reset advances
		// its revision. Replace only that dialer, even at the same address.
		changed := !ok || p.Address != d.addr || p.TrustRevision != d.trustRevision
		if changed || (genChanged && !b.connectedLocked(id)) {
			d.cancel()
			delete(b.dialers, id)
			if changed {
				delete(b.dialing, id)
			} else if ds, has := b.dialing[id]; has && ds.owner == d {
				ds.owner = nil
				ds.inFlight = false
				b.dialing[id] = ds
			}
		}
	}
	for id := range b.dialing {
		if _, ok := want[id]; !ok {
			delete(b.dialing, id)
			delete(b.lastChecked, id)
		}
	}
	var start []rpc.StatePeer
	var expiredNotify []string
	for _, p := range st.Peers {
		if p.Address != "" && b.dialers[p.ID] == nil {
			start = append(start, p)
			if !b.connectedLocked(p.ID) {
				ds, existed := b.dialing[p.ID]
				if !existed {
					b.dialing[p.ID] = dialStatus{
						attempts:          0,
						activeUntil:       now.Add(connectingGraceWindow),
						visibleConnecting: true,
					}
				} else if ds.visibleConnecting && !now.Before(ds.activeUntil) {
					ds.visibleConnecting = false
					ds.attempts = max(ds.attempts, maxConnectingAttempts)
					ds.activeUntil = time.Time{}
					b.dialing[p.ID] = ds
					expiredNotify = append(expiredNotify, p.ID)
				}
			}
		}
	}
	b.mu.Unlock()
	if genChanged {
		b.logConnection("network_changed", "none", "started", "unknown", 0)
	}
	for _, id := range expiredNotify {
		b.notifyLinkChanged(id)
	}
	for _, rec := range abandoned {
		if epoch != 0 && rec.epoch == epoch {
			b.emit(syncdiag.Record{Epoch: epoch, Kind: "recovery", Result: "abandoned"})
		}
	}
	for _, s := range drop {
		s.closeWith("revocation")
		<-s.exited // the Engine has been told; nothing of it runs on
	}
	for _, s := range probeLive {
		sess := s
		b.spawn(r, func() { b.probeAndHeal(sess) })
	}
	for _, p := range start {
		b.keepDialing(r, p, false)
	}
}

// keepDialing maintains an outgoing connection to p, with backoff.
func (b *Backend) keepDialing(r *runState, p rpc.StatePeer, manual bool) {
	ctx, cancel := context.WithCancel(r.ctx)
	d := &dialer{trustRevision: p.TrustRevision, addr: p.Address, cancel: cancel, wake: make(chan struct{}, 1)}
	b.mu.Lock()
	if b.run != r || b.dialers[p.ID] != nil {
		b.mu.Unlock()
		cancel()
		return
	}
	b.dialers[p.ID] = d
	b.mu.Unlock()
	if !b.spawn(r, func() {
		backoff := time.Second
		for ctx.Err() == nil {
			b.mu.Lock()
			up := b.connectedLocked(p.ID)
			b.mu.Unlock()
			if up {
				manual = false
				if !wait(ctx, d.wake, 5*time.Second) {
					return
				}
				backoff = time.Second
				continue
			}
			connected := b.dialOnce(ctx, r, d, p, manual)
			manual = false
			if connected {
				backoff = time.Second
				continue
			}
			if b.recordDialFailure(p.ID, d) {
				b.notifyLinkChanged(p.ID)
			}
			if !wait(ctx, d.wake, backoff) {
				return
			}
			if backoff < time.Minute {
				backoff *= 2
			}
		}
	}) {
		cancel()
		b.mu.Lock()
		if b.dialers[p.ID] == d {
			delete(b.dialers, p.ID)
		}
		b.mu.Unlock()
	}
}

// recordDialFailure reports whether this attempt cleared the visible connecting state.
func (b *Backend) recordDialFailure(id string, d *dialer) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.dialers[id] != d || b.connectedLocked(id) {
		return false
	}
	ds := b.dialing[id]
	wasVisible := ds.visibleConnecting
	ds.attempts++
	if ds.attempts >= maxConnectingAttempts || !time.Now().Before(ds.activeUntil) {
		ds.attempts = max(ds.attempts, maxConnectingAttempts)
		ds.activeUntil = time.Time{}
		ds.visibleConnecting = false
	}
	b.dialing[id] = ds
	return wasVisible && !ds.visibleConnecting
}

func acquireDial(ctx context.Context, slots chan struct{}) bool {
	select {
	case slots <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

// dialOnce makes one attempt and reports whether a session came up.
func (b *Backend) dialOnce(ctx context.Context, r *runState, d *dialer, p rpc.StatePeer, manual bool) bool {
	if err := b.waitTransport(ctx); err != nil {
		return false
	}
	// Queue before starting the timeout. Pairing and the first attempt
	// of a manual check do not wait behind unreachable peers.
	if !manual && r.reconnectSlots != nil {
		if !acquireDial(ctx, r.reconnectSlots) {
			return false
		}
		defer func() { <-r.reconnectSlots }()

		// Let two peers race to restore connectivity. Once connected,
		// only build one additional background tunnel at a time.
		b.mu.Lock()
		online := len(b.sessions) > 0
		b.mu.Unlock()
		if online {
			if !acquireDial(ctx, r.idleDial) {
				return false
			}
			defer func() { <-r.idleDial }()
		}
	}
	b.mu.Lock()
	if b.connectedLocked(p.ID) {
		b.mu.Unlock()
		return true
	}
	if b.dialers[p.ID] != d {
		b.mu.Unlock()
		return false
	}
	ds := b.dialing[p.ID]
	dctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	if !manual && r.reconnectSlots != nil {
		d.cancelAttempt = cancel
	}
	ds.owner = d
	ds.inFlight = true
	b.dialing[p.ID] = ds
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		if cur, ok := b.dialing[p.ID]; ok && cur.owner == d {
			cur.inFlight = false
			cur.owner = nil
			b.dialing[p.ID] = cur
		}
		b.mu.Unlock()
	}()
	conn, err := b.dial(dctx, p.Address)
	cancel()
	b.mu.Lock()
	d.cancelAttempt = nil
	b.mu.Unlock()
	if err != nil {
		return false
	}
	untrack, ok := b.track(r, conn)
	if !ok {
		return false
	}
	defer untrack()
	res, err := b.handshake(ctx, r, conn, true, p.Address, p.ID, nil)
	if err != nil || res.sess == nil {
		_ = conn.Close()
		return false
	}
	return b.establish(r, res.sess)
}

func wait(ctx context.Context, wake <-chan struct{}, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-wake:
		return true
	case <-t.C:
		return true
	}
}

func (b *Backend) authorizedSessionLocked(peerID string) *session {
	s := b.sessions[peerID]
	if s == nil || s.isDone() || b.run != s.r || b.st.Runtime != "active" {
		return nil
	}
	for _, peer := range b.st.Peers {
		if peer.ID == peerID && uint64(peer.TrustRevision) == s.trustRev {
			return s
		}
	}
	return nil
}

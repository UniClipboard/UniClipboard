package engine

import (
	"context"
	"log/slog"
	"sort"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// peerProcBackend is an out-of-process peer_sessions sync backend as the
// engine drives it (sync-backend-contract §1–2). The Engine owns identity,
// trust and addresses; this type turns them into the state snapshot the
// backend may act on, and pushes a new revision whenever any of it changes.
// A push returns only once the backend confirmed the state or its process was
// reclaimed, so callers that revoke something may rely on it as the barrier.
type peerProcBackend struct {
	implementation string
	id             PluginID
	pb             plugin.PeerBackend
	bindingID      string
	lan            *lanCoordinator
	receiveHost    peerReceiveHost
	sendHost       peerSendHost
	relaySend      peerRelaySender

	supportsRuntimeGeneration bool
	supportsSendSequence      bool
	checkSendSession          func(context.Context, string, string) error

	publisher     peerStatePublisher
	authority     peerAuthorityState
	authorityHost peerAuthorityHost
	catchupHost   *peerCatchupHost
	sends         peerSendQueues
	receives      peerReceiveGrants

	hedgeMu    sync.Mutex
	hedgeSends map[hedgeIdentity]*hedgeSend
	p2pSlowMu  sync.Mutex
	p2pSlow    map[string]p2pSlowEntry
}

// peerStatePublisher serializes publication through the revocation barrier.
type peerStatePublisher struct {
	mu       sync.Mutex
	revision uint64
	last     rpc.SyncState // last confirmed snapshot, with Revision zeroed
	haveLast bool
}

type p2pSlowEntry struct {
	conn  string
	until time.Time
}

func (b *peerProcBackend) ID() PluginID        { return b.id }
func (b *peerProcBackend) Kind() TransportKind { return TransportPeerSessions }

func (b *peerProcBackend) linkSnapshots() map[string]rpc.PeerLinkStatus {
	insp, ok := b.pb.(plugin.PeerLinkInspector)
	if !ok {
		return nil
	}
	return insp.LinkSnapshots()
}

// peerTransportPath returns the finite transport path classification for a peer
// from the backend's non-blocking link snapshot, or "" when the backend does
// not implement PeerLinkInspector.
func (b *peerProcBackend) peerTransportPath(peerID string) string {
	insp, ok := b.pb.(plugin.PeerLinkInspector)
	if !ok {
		return ""
	}
	snaps := insp.LinkSnapshots()
	if st, found := snaps[peerID]; found && rpc.ValidLinkPath(st.Path) {
		return st.Path
	}
	return rpc.LinkPathUnknown
}

func (b *peerProcBackend) sendSessionPath(peerID, connID string) string {
	if paths, ok := b.pb.(interface{ SendSessionPath(string, string) string }); ok {
		return paths.SendSessionPath(peerID, connID)
	}
	return b.peerTransportPath(peerID)
}

func (b *peerProcBackend) probePeers(ctx context.Context, peerIDs []string) ([]rpc.PeerLinkStatus, bool, error) {
	insp, ok := b.pb.(plugin.PeerLinkInspector)
	if !ok {
		return nil, false, nil
	}
	res, err := insp.ProbePeers(ctx, peerIDs)
	return res, true, err
}

const maxStateName = rpc.MaxPeerNameBytes

// clipName cuts s to at most n bytes on a rune boundary.
func clipName(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// bindMsg is the one-time configuration of this backend session.
func (b *peerProcBackend) bindMsg() rpc.Bind {
	return rpc.Bind{BindingID: b.bindingID, SelfID: b.authorityHost.selfID, SelfName: clipName(b.authorityHost.selfName(), maxStateName),
		WireVersion: rpc.WireVersion, BackendID: string(b.id), TransportKind: string(TransportPeerSessions)}
}

// selfName is the name this device announces.
func (e *Engine) selfName() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.selfNameLocked()
}

// snapshot builds the state from the device store and the current settings.
// Revision is left zero.
func (b *peerProcBackend) snapshot() (rpc.SyncState, error) {
	return b.authorityHost.stateSnapshot()
}

func (e *Engine) peerStateSnapshot(backend PluginID, bindingID string) (rpc.SyncState, error) {
	e.mu.Lock()
	set := e.settings.value.clone()
	up := e.lifecycle.netUp
	gen := e.lifecycle.netGen
	name := e.selfNameLocked()
	e.mu.Unlock()

	pol, ok := set.BackendPolicies[backend]
	if !ok {
		pol = DefaultBackendPolicy()
	}
	pol.Files = pol.Files && set.Sync.Files
	st := rpc.SyncState{
		BackendID: string(backend), BindingID: bindingID, Runtime: "active", DeviceName: clipName(name, maxStateName),
		SyncEnabled:       set.Sync.Enabled,
		Introduce:         set.Sync.Introductions,
		Policy:            rpc.BackendPolicy{Text: pol.Text, Images: pol.Images, Files: pol.Files, AutoFileMaxBytes: rpc.U64(max(pol.AutoFileMaxBytes, 0))},
		Limits:            rpc.StateLimits{MaxFileBytes: rpc.U64(max(set.Limits.fileByteLimit(), 0)), MaxTotalBytes: rpc.U64(max(set.Limits.MaxTotalBytes, 0))},
		NetworkGeneration: rpc.U64(gen),
		Peers:             []rpc.StatePeer{}, Rejected: []rpc.StateRejected{},
	}
	if !up {
		st.Runtime = "suspended"
	}
	ds, err := e.st.Devices()
	if err != nil {
		return st, err
	}
	for _, d := range ds {
		switch d.Trust {
		case store.TrustTrusted:
			bd, berr := e.st.InstanceBinding(d.ID, string(backend))
			if berr != nil || bd.State != store.BindingAuthorized || len(bd.Endpoint) == 0 || len(bd.Endpoint) > rpc.MaxPeerAddress {
				continue
			}
			st.Peers = append(st.Peers, rpc.StatePeer{ID: d.ID, Name: clipName(Device{Name: d.Name, ReportedName: d.ReportedName}.DisplayName(), maxStateName),
				Address: string(bd.Endpoint), TrustRevision: rpc.U64(d.Revision + bd.AuthRevision)})
		}
	}
	rs, err := e.st.RevokedDevices()
	if err != nil {
		return st, err
	}
	for _, d := range rs {
		if len(st.Rejected) >= rpc.MaxStateRejected {
			break
		}
		st.Rejected = append(st.Rejected, rpc.StateRejected{ID: d.ID, RequestRevision: rpc.U64(d.Revision)})
	}
	sort.Slice(st.Peers, func(i, j int) bool { return st.Peers[i].ID < st.Peers[j].ID })
	sort.Slice(st.Rejected, func(i, j int) bool { return st.Rejected[i].ID < st.Rejected[j].ID })
	return st, nil
}

// push delivers the current state if it differs from the confirmed one.
func (b *peerProcBackend) push(ctx context.Context) error {
	return b.publisher.publish(ctx, b.snapshot, b.pb.ApplyState, b.confirmState)
}

func (p *peerStatePublisher) publish(
	ctx context.Context,
	snapshot func() (rpc.SyncState, error),
	apply func(context.Context, rpc.SyncState) error,
	confirm func(rpc.SyncState),
) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	st, err := snapshot()
	if err != nil {
		return err
	}
	if p.haveLast && st.Equal(p.last) {
		return nil
	}
	next := st
	next.Revision = rpc.U64(p.revision + 1)
	if err := apply(ctx, next); err != nil {
		return err
	}
	p.revision++
	p.last, p.haveLast = st, true
	confirm(next)
	return nil
}

const pushTimeout = 30 * time.Second

// syncPeerStates brings every out-of-process peer backend to the current
// state before it returns. A backend that fails is logged by code only; the
// next change retries it, and a revocation is still safe because the proxy
// reclaims a process that does not confirm a state that takes authority away.
func (e *Engine) syncPeerStates() {
	for _, b := range e.pluginRegistry.peerBackends {
		ctx, cancel := context.WithTimeout(context.Background(), pushTimeout)
		if err := b.push(ctx); err != nil {
			e.logf(slog.LevelWarn, "peer backend state not applied", "backend", string(b.id), "code", string(asError(err).Code))
		}
		cancel()
	}
}

// peerStateRefresh coalesces refresh requests under Engine.mu. Synchronous
// state publication for explicit revocations bypasses this worker.
type peerStateRefresh struct {
	pending bool
	running bool
}

func (r *peerStateRefresh) request() bool {
	r.pending = true
	if r.running {
		return false
	}
	r.running = true
	return true
}

func (r *peerStateRefresh) next(stopping bool) bool {
	pending := r.pending
	r.pending = false
	if stopping || !pending {
		r.running = false
		return false
	}
	return true
}

// refreshPeerStates coalesces callback-triggered updates. ApplyState may wait for
// the calling backend's handshake to exit, so callbacks cannot push inline.
// Explicit revocations continue to use the synchronous syncPeerStates barrier.
func (e *Engine) refreshPeerStates() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.lifecycle.stopReq || e.lifecycle.closing || !e.peerRefresh.request() {
		return
	}
	e.lifecycle.opWG.Add(1)
	go func() {
		defer e.lifecycle.opWG.Done()
		for {
			e.mu.Lock()
			refresh := e.peerRefresh.next(e.lifecycle.stopReq)
			e.mu.Unlock()
			if !refresh {
				return
			}
			e.syncPeerStates()
		}
	}()
}

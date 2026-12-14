package usecase

import (
	"context"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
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
	controls       delivery.Controls
	e              *Node
	implementation string
	id             ids.Plugin
	pb             plugin.PeerBackend
	bindingID      string
	lan            *lanCoordinator

	supportsRuntimeGeneration bool
	supportsSendSequence      bool
	checkSendSession          func(context.Context, string, string) error

	pm sync.Mutex // serializes ApplyState
	devices.Authority[catchupClipboard]
	rx        rxState
	scheduler *delivery.Scheduler[relaySharedBatch]

	p2pSlow sync.Map // peer ID -> p2pSlowEntry
}

type p2pSlowEntry struct {
	conn  string
	until time.Time
}

func (b *peerProcBackend) ID() ids.Plugin      { return b.id }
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
	return rpc.Bind{BindingID: b.bindingID, SelfID: b.e.ident.DeviceID(), SelfName: clipName(b.e.selfName(), maxStateName),
		WireVersion: rpc.WireVersion, BackendID: string(b.id), TransportKind: string(TransportPeerSessions)}
}

// selfName is the name this device announces.
func (e *Node) selfName() string {
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	if n := strings.TrimSpace(e.settings.DeviceName); n != "" {
		return n
	}
	return e.defName
}

// snapshot builds the state from the device store and the current settings.
// Revision is left zero.
func (b *peerProcBackend) snapshot() (rpc.SyncState, error) {
	e := b.e
	e.lifetime.Lock()
	set := e.settings.clone()
	up := e.lifetime.NetworkUp()
	gen := e.lifetime.NetworkGeneration()
	name := strings.TrimSpace(set.DeviceName)
	if name == "" {
		name = e.defName
	}
	e.lifetime.Unlock()

	pol := set.backendPolicy(b.id)
	st := rpc.SyncState{
		BackendID: string(b.id), BindingID: b.bindingID, Runtime: "active", DeviceName: clipName(name, maxStateName),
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
			bd, berr := e.st.InstanceBinding(d.ID, string(b.id))
			if berr != nil || bd.State != store.BindingAuthorized || len(bd.Endpoint) == 0 || len(bd.Endpoint) > rpc.MaxPeerAddress {
				continue
			}
			st.Peers = append(st.Peers, rpc.StatePeer{ID: d.ID, Name: clipName(Device{Name: d.Name, ReportedName: d.ReportedName}.DisplayName(), maxStateName),
				Address: string(bd.Endpoint), TrustRevision: rpc.U64(devices.Revision(d, bd))})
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
	b.pm.Lock()
	defer b.pm.Unlock()
	st, err := b.snapshot()
	if err != nil {
		return err
	}
	if !b.Next(&st) {
		return nil
	}
	if err := b.pb.ApplyState(ctx, st); err != nil {
		return err
	}
	b.Confirm(st)
	return nil
}

const pushTimeout = 30 * time.Second

// syncPeerStates brings every out-of-process peer backend to the current
// state before it returns. A backend that fails is logged by code only; the
// next change retries it, and a revocation is still safe because the proxy
// reclaims a process that does not confirm a state that takes authority away.
func (e *Node) syncPeerStates() {
	for _, b := range e.peerProcs {
		ctx, cancel := context.WithTimeout(context.Background(), pushTimeout)
		if err := b.push(ctx); err != nil {
			e.logf(slog.LevelWarn, "peer backend state not applied", "backend", string(b.id), "code", string(fault.As(err).Code))
		}
		cancel()
	}
}

// refreshPeerStates coalesces callback-triggered updates. ApplyState may wait for
// the calling backend's handshake to exit, so callbacks cannot push inline.
// Explicit revocations continue to use the synchronous syncPeerStates barrier.
func (e *Node) refreshPeerStates() {
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	if e.lifetime.Stopping() || e.lifetime.Closing() {
		return
	}
	e.peerStateDirty = true
	if e.peerStateRefreshing {
		return
	}
	e.peerStateRefreshing = true
	e.lifetime.Workers.Add(1)
	go func() {
		defer e.lifetime.Workers.Done()
		for {
			e.lifetime.Lock()
			if e.lifetime.Stopping() || !e.peerStateDirty {
				e.peerStateDirty, e.peerStateRefreshing = false, false
				e.lifetime.Unlock()
				return
			}
			e.peerStateDirty = false
			e.lifetime.Unlock()
			e.syncPeerStates()
		}
	}()
}

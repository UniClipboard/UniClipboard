package devices

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// ReceiveSource supplies the live authority and evidence for an incoming stream.
type ReceiveSource interface {
	ID() api.PluginID
	Authenticated(string, string) (Session[operations.CatchupClipboard], error)
	TrustedBinding(string) (store.Binding, uint64, bool)
	SendSessionPath(string, string) string
}

// Session binds one connection to the authority proven in the handshake.
// The last accepted event and the end timestamp determine liveness.
type Session[C any] struct {
	Connection      string
	Peer            string
	Binding         string
	BindingRevision int64
	Token           string
	outgoing        bool
	Trust           uint64
	gen             uint64
	seq             uint64    // highest event sequence seen
	state           string    // state reported at seq
	ended           time.Time // set once disconnected, replaced or revoked
	// The version and time of the one device-info report accepted on this connection.
	peerSyncCompatVersion     uint32
	peerSyncVersionObservedMS int64

	localRuntimeGeneration uint64
	peerRuntimeGeneration  uint64
	Reconnect              bool
	Baseline               C
	connectedClipboard     C
}

const endedMemory = 2 * time.Minute

// Authority is the lifecycle of one backend's pairing attempts, proofs
// and authenticated sessions. C is the receiver's clipboard checkpoint.
// Read the host snapshot before taking the session lock. Publish changes
// after releasing it.
type Authority[C any] struct {
	Instance       string
	Identity       *identity.Identity
	Store          *store.Store
	TrackReconnect bool
	Generation     func() uint64
	Network        func() (uint64, C)
	Redeem         func([32]byte, []byte) bool
	Changed        func(string)
	Refresh        func()

	Mu                     sync.Mutex
	hs                     map[string]*handshake
	att                    map[string]*attempt
	nonces                 map[string]time.Time
	sess                   map[string]*Session[C]
	peerRuntimeGenerations map[string]uint64
	catchupDisconnected    map[string]C
	confirmed              rpc.SyncState
}

func identifier(size int) string {
	data := make([]byte, size)
	_, _ = rand.Read(data)
	return hex.EncodeToString(data)
}

func (b *Authority[C]) sweepLocked(now time.Time) {
	maps.DeleteFunc(b.hs, func(_ string, h *handshake) bool { return now.Sub(h.started) > handshakeTTL })
	maps.DeleteFunc(b.att, func(_ string, a *attempt) bool { return now.After(a.expires) })
	maps.DeleteFunc(b.sess, func(_ string, s *Session[C]) bool { return !s.ended.IsZero() && now.Sub(s.ended) > endedMemory })
	maps.DeleteFunc(b.nonces, func(_ string, at time.Time) bool { return now.Sub(at) > nonceMemory })
}

func (b *Authority[C]) current(peer string, local, remote uint64) bool {
	return (local == 0 || local == b.Generation()) && identity.CompareRuntimeGeneration(remote, b.peerRuntimeGenerations[peer]) >= 0
}

func (b *Authority[C]) authenticated(conn, token string) (*Session[C], error) {
	b.sweepLocked(time.Now())
	s := b.sess[conn]
	if s == nil {
		return nil, rpc.NewError(rpc.CodeNotFound)
	}
	if subtle.ConstantTimeCompare([]byte(s.Token), []byte(token)) != 1 {
		return nil, rpc.NewError(rpc.CodePermission)
	}
	return s, nil
}

func (b *Authority[C]) Authenticated(conn, token string) (Session[C], error) {
	b.Mu.Lock()
	defer b.Mu.Unlock()
	s, err := b.authenticated(conn, token)
	if err != nil {
		return Session[C]{}, err
	}
	return *s, nil
}

func (s Session[C]) Active() bool { return s.state == "connected" && s.ended.IsZero() }
func (s Session[C]) Ended() bool  { return !s.ended.IsZero() }

func (b *Authority[C]) Snapshot(conn string) (Session[C], uint64) {
	b.Mu.Lock()
	defer b.Mu.Unlock()
	revision := uint64(b.confirmed.Revision)
	if s := b.sess[conn]; s != nil {
		return *s, revision
	}
	return Session[C]{}, revision
}

// Next compares the candidate at the last confirmed revision. A failed
// ApplyState does not advance the revision reported to new send grants.
func (b *Authority[C]) Next(s *rpc.SyncState) bool {
	b.Mu.Lock()
	last := b.confirmed
	b.Mu.Unlock()
	s.Revision = last.Revision
	if last.Revision != 0 && s.Equal(last) {
		return false
	}
	s.Revision++
	return true
}

func (s *Session[C]) end(now time.Time) bool {
	changed := s.Active()
	if s.ended.IsZero() {
		s.ended = now
	}
	return changed
}

// Revoke stale sessions before publishing the new snapshot. Retain ended
// tokens briefly so late events can still be checked for idempotence.
func (b *Authority[C]) Confirm(st rpc.SyncState) {
	live := make(map[string]uint64, len(st.Peers))
	for _, p := range st.Peers {
		live[p.ID] = uint64(p.TrustRevision)
	}
	b.Mu.Lock()
	b.confirmed = st
	maps.DeleteFunc(b.peerRuntimeGenerations, func(id string, _ uint64) bool { _, ok := live[id]; return !ok })
	maps.DeleteFunc(b.catchupDisconnected, func(id string, _ C) bool { _, ok := live[id]; return !ok })
	b.endSessions(func(s *Session[C]) bool { rev, ok := live[s.Peer]; return !ok || rev != s.Trust })
}

func (b *Authority[C]) ProcessEnded() {
	b.Mu.Lock()
	clear(b.hs)
	clear(b.att)
	b.endSessions(func(*Session[C]) bool { return true })
}

// Called with Mu held. The host's publication lock always precedes Mu.
func (b *Authority[C]) endSessions(revoke func(*Session[C]) bool) {
	var gone []string
	now := time.Now()
	for _, s := range b.sess {
		if revoke(s) && s.end(now) {
			gone = append(gone, s.Peer)
		}
	}
	b.Mu.Unlock()
	for _, peer := range gone {
		b.Changed(peer)
	}
}

func (b *Authority[C]) LiveTargets() []Session[C] {
	b.Mu.Lock()
	var targets []Session[C]
	for _, s := range b.sess {
		if s.Active() {
			targets = append(targets, *s)
		}
	}
	b.Mu.Unlock()
	// PeerEvent publishes one survivor per peer.
	slices.SortFunc(targets, func(a, b Session[C]) int { return cmp.Compare(a.Connection, b.Connection) })
	return slices.DeleteFunc(targets, func(s Session[C]) bool { rev, ok := b.TrustRevision(s.Peer); return !ok || rev != s.Trust })
}

func (b *Authority[C]) PeerEvent(_ context.Context, event rpc.PeerEvent) error {
	gen, checkpoint := b.Network()
	b.Mu.Lock()
	peer, err := b.report(event, gen, checkpoint)
	b.Mu.Unlock()
	if peer != "" {
		if event.State == "connected" {
			if bd, err := b.Store.InstanceBinding(peer, b.Instance); err == nil {
				_ = b.Store.ReportBinding(bd.ID, time.Now().UnixMilli(), "")
			}
		}
		b.Changed(peer)
	}
	return err
}

// Event ordering is checked while the session is locked, including a
// repeated sequence. A repeated report with different state conflicts.
func (b *Authority[C]) report(r rpc.PeerEvent, gen uint64, checkpoint C) (string, error) {
	s, err := b.authenticated(r.ConnectionID, r.SessionToken)
	if err != nil {
		return "", err
	}
	seq := uint64(r.Sequence)
	switch {
	case seq == s.seq && r.State != s.state:
		return "", rpc.NewError(rpc.CodeConflict)
	case seq <= s.seq:
		return "", nil
	case r.State != "disconnected" && s.Ended():
		return "", rpc.NewError(rpc.CodeInvalidState)
	}
	now := time.Now()
	var changed bool
	if r.State == "disconnected" {
		changed = s.end(now)
		if changed && b.TrackReconnect {
			b.catchupDisconnected[s.Peer] = s.connectedClipboard
		}
	} else {
		if code := b.connect(s, gen, now, checkpoint); code != "" {
			s.ended = now
			return "", rpc.NewError(code)
		}
		changed = !s.Active()

	}
	s.seq, s.state = seq, r.State
	if changed {
		return s.Peer, nil
	}
	return "", nil
}

// A higher runtime generation wins, followed by the smaller dialer ID.
// Prior tokens must also lose authority before this connection is visible.
func (b *Authority[C]) connect(s *Session[C], gen uint64, now time.Time, checkpoint C) string {
	binding, rev, ok := b.TrustedBinding(s.Peer)
	if !ok || rev != s.Trust {
		return rpc.CodePermission
	}
	if gen != s.gen || !b.current(s.Peer, s.localRuntimeGeneration, s.peerRuntimeGeneration) {
		return rpc.CodeInvalidState
	}
	for _, other := range b.sess {
		if other == s || other.Peer != s.Peer || !other.Active() {
			continue
		}
		order := identity.CompareRuntimeGeneration(s.peerRuntimeGeneration, other.peerRuntimeGeneration)
		if order < 0 || order == 0 && b.dialer(other) <= b.dialer(s) {
			return rpc.CodeConflict
		}
		other.end(now)
	}
	if s.peerRuntimeGeneration > b.peerRuntimeGenerations[s.Peer] {
		if b.peerRuntimeGenerations == nil {
			b.peerRuntimeGenerations = make(map[string]uint64)
		}
		b.peerRuntimeGenerations[s.Peer] = s.peerRuntimeGeneration
		for _, old := range b.sess {
			if old.Peer == s.Peer && identity.CompareRuntimeGeneration(s.peerRuntimeGeneration, old.peerRuntimeGeneration) > 0 {
				old.end(now)
			}
		}
	}
	if !s.Active() && b.TrackReconnect {
		if b.catchupDisconnected == nil {
			b.catchupDisconnected = make(map[string]C)
		}
		s.Reconnect = binding.LastActiveMs != 0
		s.Baseline = b.catchupDisconnected[s.Peer]
		s.connectedClipboard = checkpoint
	}
	return ""
}

func (b *Authority[C]) RecordVersion(conn, token string, gen uint64, kind, os string, version uint32) string {
	b.Mu.Lock()
	defer b.Mu.Unlock()
	s, err := b.authenticated(conn, token)
	if err != nil || !s.Active() || s.peerSyncVersionObservedMS != 0 || gen != s.gen || !b.current(s.Peer, s.localRuntimeGeneration, s.peerRuntimeGeneration) {
		return ""
	}
	now := time.Now().UnixMilli()
	accepted, err := b.Store.SetDeviceInfo(s.Peer, s.Binding, s.Trust, kind, os, version, now)
	if err != nil || !accepted {
		return ""
	}
	s.peerSyncCompatVersion, s.peerSyncVersionObservedMS = version, now
	return s.Peer
}

// TrustRevision is the revision the snapshot reports for a peer, and ok only
// while the device may still exchange content on this instance.
func (b *Authority[C]) TrustRevision(peerID string) (uint64, bool) {
	_, rev, ok := b.TrustedBinding(peerID)
	return rev, ok
}

func (b *Authority[C]) TrustedBinding(peerID string) (store.Binding, uint64, bool) {
	return TrustedBinding(b.Store, peerID, b.Instance)
}

// SyncEnabled reports whether the user has not paused sync on this path.
func (b *Authority[C]) SyncEnabled(peerID string) bool {
	bd, err := b.Store.InstanceBinding(peerID, b.Instance)
	return err == nil && bd.SyncEnabled
}

// BindingPolicy returns the per-type sync policy for this peer on this backend.
func (b *Authority[C]) BindingPolicy(peerID string) api.BindingSyncPolicy {
	bd, err := b.Store.InstanceBinding(peerID, b.Instance)
	if err != nil {
		return (api.BindingSyncPolicy{}).Normalized()
	}
	return bd.Policy.Normalized()
}

// dialer is the device that opened the connection. With equal or unknown
// generations, the connection dialed by the smaller device ID survives.
func (b *Authority[C]) dialer(s *Session[C]) string {
	if s.outgoing {
		return b.Identity.DeviceID()
	}
	return s.Peer
}

// Connected reports whether a live connection to the device is up.
func (b *Authority[C]) Connected(peerID string) bool {
	_, ok := b.ActiveSession(peerID)
	return ok
}

// ActiveSession snapshots the one published connection for this peer.
// As with Connected, callers must check authorization separately.
func (b *Authority[C]) ActiveSession(peerID string) (Session[C], bool) {
	b.Mu.Lock()
	defer b.Mu.Unlock()
	for _, s := range b.sess {
		if s.Peer == peerID && s.Active() {
			return *s, true
		}
	}
	return Session[C]{}, false
}

func (b *Authority[C]) HasLivePeerVersion(binding store.Binding, peer store.Device) bool {
	b.Mu.Lock()
	defer b.Mu.Unlock()
	trustRev := Revision(peer, binding)
	for _, s := range b.sess {
		if s.Binding == binding.ID && s.Trust == trustRev && s.Active() &&
			s.peerSyncCompatVersion == peer.PeerSyncCompatVersion && s.peerSyncVersionObservedMS == peer.PeerSyncVersionObservedMS {
			return true
		}
	}
	return false
}

// Survivor finds a replacement on the same authorized binding. Device
// metadata can change the session trust revision without changing the binding.
func (b *Authority[C]) Survivor(old Session[C]) (Session[C], bool) {
	for _, t := range b.LiveTargets() {
		if t.Peer == old.Peer && t.Connection != old.Connection &&
			t.Binding == old.Binding && t.BindingRevision == old.BindingRevision {
			return t, true
		}
	}
	return Session[C]{}, false
}

package devices

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/transport/lan/discovery"
	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// This terminal byte is outside both approval masks. It can only abort review.
const lanReviewExpired byte = 0x80

// A new peer binding requires exchanging private dial hints before commit.
const lanNeedsEndpoint byte = 4

// A request belongs to one proof and expires with the connection. Never
// recover a decision from a pending binding after restart.
type lanRequest struct {
	binding, proposal           store.Binding
	endpoint                    func() string
	id                          string
	device                      store.Device
	until                       time.Time
	echoed                      bool
	cardToken                   string
	restore                     bool
	automatic                   bool
	preferred, voted, cancelled bool
	cancel                      context.CancelFunc
	vote                        chan []store.Binding
}

func (s *Service) DecideLAN(req api.LANDecision) error {
	if req.Action == "restore" || req.Action == "rearm" {
		return s.restoreDecision(req)
	}
	s.lanMu.Lock()
	changed := false
	defer func() {
		s.lanMu.Unlock()
		if changed {
			if req.Action != "allow" {
				s.wakeRestore()
			}
			s.hooks.OnDeviceChanged(req.Approval.ID)
		}
	}()
	a := req.Approval
	if a.PairingScope != "" {
		return fault.New(api.CodeInvalidArgument, "use the reviewed LAN bindings")
	}
	r := s.lanPending[a.ID]
	if r == nil && req.Action == "reject" && strings.HasPrefix(req.RequestID, "waiting:") {
		if s.st.RefuseLAN(a.ID, a.ExpectedRevision, strings.TrimPrefix(req.RequestID, "waiting:")) != nil {
			return fault.New(api.CodeConflict, "LAN card changed")
		}
		changed = true
		return nil
	}
	if r == nil || r.cancelled || r.id != req.RequestID || r.device.Revision != a.ExpectedRevision || !time.Now().Before(r.until) {
		return fault.New(api.CodeConflict, "LAN request changed")
	}
	switch req.Action {
	case "cancel", "reject":
		if r.automatic {
			s.invite.lab.record(req.Action)
		}
		if r.echoed {
			return fault.New(api.CodeConflict, "LAN approval already sent")
		}
		if r.restore {
			if s.st.RefuseLAN(a.ID, a.ExpectedRevision, r.cardToken) != nil {
				return fault.New(api.CodeConflict, "LAN review changed")
			}
			changed = true
		}
		r.cancel()
		r.cancelled = true
		return nil
	case "allow":
	default:
		return fault.New(api.CodeInvalidArgument, "unknown LAN action")
	}
	if r.voted {
		return fault.New(api.CodeConflict, "already approved")
	}
	if r.device.Trust != store.TrustTrusted && NormFingerprint(a.ExpectedFingerprint) != NormFingerprint(identity.Fingerprint(s.ident.Public(), r.device.PublicKey)) {
		return fault.New(api.CodeIdentityMismatch, "compare the device fingerprints")
	}
	if len(a.Bindings) == 0 || len(a.Bindings) > 2 {
		return fault.New(api.CodeInvalidArgument, "select pending paths")
	}
	var mask byte
	var selected []store.Binding
	for _, v := range a.Bindings {
		b := r.binding
		if v.ID != "" && v.ID == r.proposal.ID {
			b = r.proposal
		} else if r.device.Trust != store.TrustRevoked {
			var err error
			b, err = s.st.Binding(v.ID)
			if err != nil {
				return StoreError(err)
			}
		} else if b.ID != v.ID {
			return fault.New(api.CodeConflict, "binding changed")
		}
		bit := store.LANSelectionBit(b.InstanceID)
		if b.DeviceID != a.ID || (b.State != store.BindingPending && b.InstanceID != store.LANInstance) || b.Revision != v.ExpectedRevision || (b.InstanceID == store.LANInstance && (b.ID != r.binding.ID || b.Revision != r.binding.Revision)) || bit == 0 || mask&bit != 0 {
			return fault.New(api.CodeConflict, "binding changed")
		}
		selected = append(selected, b)
		mask |= bit
	}
	if r.automatic && mask != 1 {
		return fault.New(api.CodeInvalidArgument, "LAN only")
	}
	if r.proposal.ID != "" && mask == 2 {
		return fault.New(api.CodeInvalidArgument, "a new peer path requires LAN approval")
	}
	changed = true
	r.voted = true
	if r.automatic {
		s.invite.lab.record("allow")
	}
	r.vote <- selected
	return nil
}

func (s *Service) pairingEndpoint(firstContact bool) func() string {
	if !firstContact || s.transport == nil {
		return nil
	}
	peer, ok := s.transport.PairingDialer(api.BackendTailcat).(interface{ LANPairingAddress() func() string })
	if !ok {
		return nil
	}
	return peer.LANPairingAddress()
}

func (s *Service) beginLAN(ctx context.Context, c *landirect.PeerConn, outgoing, automatic bool, restore string, initiator bool) (*lanRequest, context.Context, error) {
	id := identity.DeviceID(c.Key)
	endpoint := s.pairingEndpoint(c.FirstContact)
	s.lanMu.Lock()
	defer s.lanMu.Unlock()
	preferred := outgoing == (s.ident.DeviceID() < id)
	if old := s.lanPending[id]; old != nil {
		if automatic || old.preferred || !preferred || old.voted {
			return nil, nil, store.ErrDeviceConflict
		}
		old.cancel()
	}
	d, err := s.st.Device(id)
	if err != nil && !errors.Is(err, store.ErrDeviceNotFound) {
		return nil, nil, err
	}
	var binding store.Binding
	var cardToken string
	if automatic && (c.FirstContact || !preferred) {
		return nil, nil, store.ErrDeviceConflict
	}
	switch {
	case automatic && restore != "":
		if !hmac.Equal(c.Key, d.PublicKey) {
			return nil, nil, store.ErrIdentityConflict
		}
		cardToken = identifier(16)
		binding, err = s.st.StageLANRestore(d, restore, initiator, identifier(16), cardToken)
	case automatic:
		binding, err = s.st.StageAutomaticLAN(identifier(16), id, c.Key, d.Revision)
	case d.Trust == store.TrustRevoked:
		// Keep the tombstone durable. Only a fresh pairing window may expose
		// an in-memory proposal, which is inserted on bilateral consent.
		if !c.FirstContact || !hmac.Equal(c.Key, d.PublicKey) || len(s.lanPending) >= maxPendingDevices {
			return nil, nil, store.ErrDeviceConflict
		}
		binding = store.Binding{ID: identifier(16), DeviceID: id, InstanceID: store.LANInstance, State: store.BindingPending, Revision: 1, SyncEnabled: true, Policy: (api.BindingSyncPolicy{}).Normalized()}
	default:
		if !c.FirstContact && d.Trust != store.TrustTrusted {
			return nil, nil, store.ErrDeviceConflict
		}
		binding, err = s.st.StageLANBinding(identifier(16), id, c.Key, d.Revision, maxPendingDevices)
	}
	if err != nil {
		return nil, nil, err
	}
	if d.Revision == 0 {
		d, err = s.st.Device(id)
		if err != nil {
			return nil, nil, err
		}
	}
	until := time.Now().Add(2 * time.Minute)
	if deadline, ok := ctx.Deadline(); ok && deadline.Before(until) {
		until = deadline
	}
	live, cancel := context.WithDeadline(ctx, until)
	r := &lanRequest{cardToken: cardToken, restore: restore != "", automatic: automatic, binding: binding, id: identifier(16), device: d, until: until, preferred: preferred, cancel: cancel, vote: make(chan []store.Binding, 1)}
	// A proposal lives only for this verified socket. A rejected vote
	// cannot leave a pending plugin binding for a later bulk approval.
	r.endpoint = endpoint
	if endpoint != nil {
		if _, err := s.st.InstanceBinding(id, string(api.BackendTailcat)); errors.Is(err, store.ErrBindingNotFound) {
			r.proposal = store.Binding{ID: identifier(16), DeviceID: id, InstanceID: string(api.BackendTailcat), State: store.BindingPending, Revision: 1, SyncEnabled: true, Policy: (api.BindingSyncPolicy{}).Normalized()}
		}
	}
	if s.lanPending == nil {
		s.lanPending = make(map[string]*lanRequest)
	}
	s.lanPending[id] = r
	return r, live, nil
}

// NegotiateLAN runs on an authenticated socket before allowing clip streams.
// Both votes precede either local write. A lost second commit leaves no
// matching readiness and therefore no usable session.
func (s *Service) NegotiateLAN(ctx context.Context, c *landirect.PeerConn, outgoing bool) (session *LANSession, err error) {
	defer func() {
		if err != nil {
			_ = c.Close()
		}
	}()
	r, live, err := s.beginLAN(ctx, c, outgoing, false, "", false)
	if err != nil {
		return nil, err
	}
	id := r.device.ID
	// The exchange owns writes. On expiry it can send a final notice before
	// closing the socket. Explicit cancellation still interrupts all I/O.
	_ = c.SetWriteDeadline(r.until)
	stop := context.AfterFunc(live, func() {
		if errors.Is(live.Err(), context.Canceled) {
			_ = c.Close()
		}
	})
	defer func() {
		stop()
		r.cancel()
		s.lanMu.Lock()
		if s.lanPending[id] == r {
			delete(s.lanPending, id)
			_ = s.st.DiscardPendingLAN(r.binding.ID)
		}
		s.lanMu.Unlock()
		s.hooks.OnDeviceChanged(id)
	}()
	s.hooks.OnDeviceChanged(id)
	selected, common, err := r.exchange(live, c)
	if err != nil {
		if errors.Is(live.Err(), context.DeadlineExceeded) {
			// This best-effort write never extends the decision deadline.
			if c.SetWriteDeadline(time.Now().Add(250*time.Millisecond)) == nil {
				_, _ = c.Write([]byte{lanReviewExpired})
			}
			return nil, context.DeadlineExceeded
		}
		return nil, err
	}
	peer := r.device
	if common&lanNeedsEndpoint != 0 {
		s.rt.Lock()
		name := s.pol.SelfNameLocked()
		s.rt.Unlock()
		if err := r.exchangeEndpoint(c, selected, name, &peer); err != nil {
			return nil, err
		}
		common &^= lanNeedsEndpoint
	}
	s.mu.Lock()
	s.lanMu.Lock()
	if s.lanPending[id] != r || live.Err() != nil || !time.Now().Before(r.until) {
		err = store.ErrDeviceConflict
	} else {
		err = discovery.CommitOnLink(c, func() error {
			if live.Err() != nil || !time.Now().Before(r.until) {
				return store.ErrDeviceConflict
			}
			return s.st.ApproveLANSelection(peer, selected, common, c.Transcript, r.proposal.ID)
		})
		if err == nil {
			if common&1 == 0 {
				_ = s.st.DiscardPendingLAN(r.binding.ID)
			}
			delete(s.lanPending, id)
		}
	}
	s.lanMu.Unlock()
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	s.hooks.SyncPeerStates()
	if common&1 == 0 {
		return nil, landirect.ErrUnreachable
	}
	return s.lanReady(c, outgoing, c.Transcript[:], nil)
}

func (r *lanRequest) exchange(ctx context.Context, c *landirect.PeerConn) ([]store.Binding, byte, error) {
	peer := make(chan byte, 1)
	confirmed := make(chan byte, 1)
	// Keep reading while waiting for local input. A disconnect or expiry
	// after the first vote must invalidate that vote immediately.
	failed := make(chan error, 1)
	go func() {
		var buf [1]byte
		for _, dst := range []chan byte{peer, confirmed} {
			if _, err := io.ReadFull(c, buf[:]); err != nil {
				failed <- landirect.ErrUnreachable
				return
			}
			switch buf[0] {
			case 1, 2, 3, 3 | lanNeedsEndpoint:
				dst <- buf[0]
			case lanReviewExpired:
				failed <- context.DeadlineExceeded
				return
			default:
				failed <- landirect.ErrUnreachable
				return
			}
		}
	}()
	var selected []store.Binding
	select {
	case err := <-failed:
		return nil, 0, err
	case <-ctx.Done():
		return nil, 0, landirect.ErrUnreachable
	case selected = <-r.vote:
	}
	var mask byte
	for _, b := range selected {
		mask |= store.LANSelectionBit(b.InstanceID)
	}
	if mask == 3 && r.proposal.ID != "" {
		mask |= lanNeedsEndpoint
	}
	if _, err := c.Write([]byte{mask}); err != nil {
		return nil, 0, landirect.ErrUnreachable
	}
	select {
	case remote := <-peer:
		common := mask & remote & 3
		if common == 3 && (mask|remote)&lanNeedsEndpoint != 0 {
			common |= lanNeedsEndpoint
		}
		if common == 0 || (common == 2 && (mask|remote)&lanNeedsEndpoint != 0) {
			return nil, 0, landirect.ErrUnreachable
		}
		if _, err := c.Write([]byte{common}); err != nil {
			return nil, 0, landirect.ErrUnreachable
		}
		select {
		case ack := <-confirmed:
			if ack == common {
				return selected, common, nil
			}
		case err := <-failed:
			return nil, 0, err
		case <-ctx.Done():
		}
	case err := <-failed:
		return nil, 0, err
	case <-ctx.Done():
	}
	return nil, 0, landirect.ErrUnreachable
}

// LANSession is issued only after bilateral readiness. Its grant cannot
// follow a later pause, removal or reauthorization on the same device.
type LANSession struct {
	service  *Service
	binding  store.Binding
	revision uint64
	conn     *landirect.PeerConn
	incoming bool
}

func (l *LANSession) Socket() (*landirect.PeerConn, bool) { return l.conn, l.incoming }
func (l *LANSession) Binding() (string, uint64)           { return l.binding.ID, l.revision }
func (l *LANSession) Current() bool {
	return time.Now().Before(l.conn.Expires) && l.service.st.LANGrantCurrent(l.binding, l.revision)
}

func (l *LANSession) ProbeGrant(ctx context.Context) (bool, time.Duration) {
	ok, wait := l.service.st.ProbeLANGrant(ctx, l.binding, l.revision)
	return ok && time.Now().Before(l.conn.Expires), wait
}

// LANReady requires current independent permission on both sides. The stored
// identifier is never transmitted. Bind each confirmation to role and proof.
func (s *Service) LANReady(c *landirect.PeerConn, outgoing bool) (*LANSession, error) {
	return s.lanReady(c, outgoing, nil, nil)
}

func (s *Service) lanReady(c *landirect.PeerConn, outgoing bool, expected, prefix []byte) (*LANSession, error) {
	id := identity.DeviceID(c.Key)
	b, rev, ok := TrustedBinding(s.st, id, store.LANInstance)
	if !ok || !b.SyncEnabled || len(b.RemoteContext) != 32 || !c.MatchesGrant(b.RemoteContext) || (expected != nil && !hmac.Equal(expected, b.RemoteContext)) {
		return nil, landirect.ErrUnreachable
	}
	// Only a port crosses the wire. The authenticated socket fixes the IP.
	tag := func(initiator bool, port []byte) []byte {
		h := hmac.New(sha256.New, b.RemoteContext)
		h.Write([]byte("unic/lan/ready/v2\x00"))
		if initiator {
			h.Write([]byte{'I'})
		} else {
			h.Write([]byte{'R'})
		}
		h.Write(c.Transcript[:])
		h.Write(port)
		return h.Sum(nil)
	}
	_ = c.SetDeadline(time.Now().Add(landirect.DialTimeout))
	var frame [2 + sha256.Size]byte
	binary.BigEndian.PutUint16(frame[:2], c.LocalListener)
	copy(frame[2:], tag(outgoing, frame[:2]))
	if _, err := c.Write(frame[:]); err != nil {
		return nil, landirect.ErrUnreachable
	}
	copy(frame[:], prefix)
	if _, err := io.ReadFull(c, frame[len(prefix):]); err != nil || !hmac.Equal(frame[2:], tag(!outgoing, frame[:2])) {
		return nil, landirect.ErrUnreachable
	}
	port := binary.BigEndian.Uint16(frame[:2])
	if port == 0 || outgoing && int(port) != c.RemoteAddr().(*net.TCPAddr).Port {
		return nil, landirect.ErrUnreachable
	}
	grant := &LANSession{service: s, binding: b, revision: rev, conn: c, incoming: !outgoing}
	if !grant.Current() {
		return nil, landirect.ErrUnreachable
	}
	if err := c.SetDeadline(time.Time{}); err != nil {
		return nil, landirect.ErrUnreachable
	}
	c.RemoteListener = port
	return grant, nil
}

// Show a revoked peer only for the lifetime of a new, authenticated
// first-contact proposal. Never publish the tombstone as a trusted device.
func (s *Service) repairProposal(id string) (store.Device, store.Binding, bool) {
	s.lanMu.Lock()
	defer s.lanMu.Unlock()
	r := s.lanPending[id]
	if r == nil || r.cancelled || r.device.Trust != store.TrustRevoked || !time.Now().Before(r.until) {
		return store.Device{}, store.Binding{}, false
	}
	d := r.device
	d.Trust = store.TrustPending
	return d, r.binding, true
}

func (s *Service) cancelLAN(id string) {
	s.lanMu.Lock()
	defer s.lanMu.Unlock()
	if r := s.lanPending[id]; r != nil {
		r.cancelled = true
		r.cancel()
	}
}

// RecognitionAccess snapshots enabled LAN relationships once per authorization
// generation. An empty recognition set never falls back to first contact.
func (s *Service) RecognitionAccess() landirect.PeerAccess {
	var access landirect.PeerAccess
	access.Recognize = []landirect.Relationship{}
	devices, bindings, err := s.st.DevicesWithBindings()
	if err != nil {
		return access
	}
	for _, d := range devices {
		for _, b := range bindings[d.ID] {
			if b.InstanceID != store.LANInstance || !Authorized(d, b) || !b.SyncEnabled || len(b.RemoteContext) != 32 {
				continue
			}
			if len(access.Recognize) >= landirect.MaxRelationships {
				return landirect.PeerAccess{Recognize: []landirect.Relationship{}}
			}
			access.Recognize = append(access.Recognize, landirect.Relationship{Public: d.PublicKey, Secret: landirect.RecognitionSecret(b.RemoteContext)})
		}
	}
	return access
}

// ReconnectRecent uses only the selected peer's current LAN authorization.
// Reject a replaced binding even if a new grant names the same device.
func (s *Service) ReconnectRecent(ctx context.Context, link *discovery.Link, ep *landirect.PeerEndpoint, peer string) (*LANSession, error) {
	h, ok := link.Recent(peer)
	if !ok || ctx.Err() != nil {
		return nil, landirect.ErrUnreachable
	}
	d, err := s.st.Device(peer)
	if err != nil {
		h.Discard()
		return nil, landirect.ErrUnreachable
	}
	b, err := s.st.InstanceBinding(peer, store.LANInstance)
	if err != nil || !Authorized(d, b) || !b.SyncEnabled || len(b.RemoteContext) != 32 || b.ID != h.Binding || Revision(d, b) != h.Revision || !s.st.LANGrantCurrent(b, h.Revision) {
		h.Discard()
		return nil, landirect.ErrUnreachable
	}
	c, err := h.Dial(ctx, ep, landirect.Relationship{Public: d.PublicKey, Secret: landirect.RecognitionSecret(b.RemoteContext)})
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	session, err := s.LANReady(c, true)
	if stop() && ctx.Err() == nil && err == nil && session.binding.ID == h.Binding && session.revision == h.Revision {
		return session, nil
	}
	_ = c.Close()
	h.Discard()
	return nil, landirect.ErrUnreachable
}

// exchangeEndpoint runs only after both votes and their intersection have
// been confirmed over the proven TLS connection. Never wait for a network
// lookup or expose credentials in the review snapshot.
func (r *lanRequest) exchangeEndpoint(c *landirect.PeerConn, selected []store.Binding, name string, peer *store.Device) error {
	if r.endpoint == nil {
		return landirect.ErrUnreachable
	}
	addr := r.endpoint()
	if addr == "" || len(addr) > rpc.MaxPeerAddress {
		return landirect.ErrUnreachable
	}
	deadline := time.Now().Add(5 * time.Second)
	if r.until.Before(deadline) {
		deadline = r.until
	}
	if err := c.SetDeadline(deadline); err != nil {
		return landirect.ErrUnreachable
	}
	// Store the same reported name as the first peer handshake. Learning
	// it later would bump the device revision during LAN readiness.
	if len(name) > 64 {
		name = ""
	}
	frame := binary.BigEndian.AppendUint16(nil, uint16(len(addr)))
	frame = append(frame, byte(len(name)))
	frame = append(frame, addr...)
	if _, err := c.Write(append(frame, name...)); err != nil {
		return landirect.ErrUnreachable
	}
	if _, err := io.ReadFull(c, frame[:3]); err != nil {
		return landirect.ErrUnreachable
	}
	size := binary.BigEndian.Uint16(frame)
	if size == 0 || size > rpc.MaxPeerAddress || frame[2] > 64 {
		return landirect.ErrUnreachable
	}
	remote := make([]byte, int(size)+int(frame[2]))
	if _, err := io.ReadFull(c, remote); err != nil || !utf8.Valid(remote[:size]) || !utf8.Valid(remote[size:]) {
		return landirect.ErrUnreachable
	}
	for i := range selected {
		if selected[i].ID == r.proposal.ID {
			selected[i].Endpoint = remote[:size]
			peer.ReportedName = string(remote[size:])
		}
	}
	return nil
}

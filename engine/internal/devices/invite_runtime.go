package devices

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"slices"
	"sync/atomic"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
)

// The runtime lock owns the broadcast channel. Only a mutually negotiated
// built-in session registers a watcher. There is no periodic discovery loop.
type inviteRuntime struct {
	lab        inviteLab
	network    context.Context
	cancel     context.CancelFunc
	changed    chan struct{}
	slots      chan struct{}
	retryAfter map[string]time.Time
}

func (e *Service) ResetInvitesLocked() {
	i := &e.invite
	if i.cancel != nil {
		i.cancel()
		i.cancel = nil
		i.network = nil
	}
	e.SignalInvitesLocked()
}

func (e *Service) SignalInvitesLocked() {
	i := &e.invite
	if i.changed != nil {
		close(i.changed)
		i.changed = make(chan struct{})
	}
}

func (e *Service) StartInvites(l wire.InviteLink) {
	e.rt.Lock()
	defer e.rt.Unlock()
	if !e.rt.NetworkUp() || !e.rt.Active() {
		return
	}
	if e.invite.changed == nil {
		e.invite.changed = make(chan struct{})
		e.invite.retryAfter = make(map[string]time.Time)
		e.invite.slots = make(chan struct{}, 4)
	}
	run := e.rt.Run()
	e.rt.Workers.Go(func() { e.watchInvites(run, l) })
}

func (e *Service) wakeRestore() {
	e.rt.Lock()
	defer e.rt.Unlock()
	e.SignalInvitesLocked()
}

func (e *Service) inviteStatus() (context.Context, <-chan struct{}) {
	e.rt.Lock()
	defer e.rt.Unlock()
	var net context.Context
	if e.pol.Host.AutoLANReview && e.rt.NetworkUp() && e.pol.Settings.Sync.Enabled && syncpolicy.OutboundLanDirect(e.pol.Settings.Sync) {
		if e.invite.network == nil || e.invite.network.Err() != nil {
			e.invite.network, e.invite.cancel = context.WithCancel(e.rt.Run())
		}
		net = e.invite.network
	}
	return net, e.invite.changed
}

func (e *Service) restoreDecision(req api.LANDecision) error {
	a := req.Approval
	if a.ID == "" || a.ExpectedRevision <= 0 || a.PairingScope != "" || a.ExpectedFingerprint != "" || len(a.Bindings) != 0 || req.RequestID == "" || req.Action != "rearm" {
		return fault.New(api.CodeInvalidArgument, "invalid LAN restore")
	}
	e.lanMu.Lock()
	busy := e.lanPending[a.ID] != nil
	if !busy {
		busy = e.st.RearmLAN(a.ID, a.ExpectedRevision, req.RequestID) != nil
	}
	e.lanMu.Unlock()
	if busy {
		return fault.New(api.CodeConflict, "LAN review changed")
	}
	e.hooks.OnDeviceChanged(a.ID)
	e.wakeRestore()
	return nil
}

func (e *Service) requestRestore(ctx context.Context, l wire.InviteLink, dial bool) {
	d, err := e.st.Device(l.Peer)
	if err != nil {
		return
	}
	if ctx == nil || ctx.Err() != nil {
		return
	}
	access, _, ok := e.inviteAccess(l, "restore")
	if !ok {
		return
	}
	m := newProbe("restore")
	e.lanMu.Lock()
	ok = e.lanPending[l.Peer] == nil && e.st.RequestLANRestore(l.Peer, d.Revision, m.ID) == nil
	e.lanMu.Unlock()
	if !ok {
		return
	}
	if dial {
		if !l.Send(m) {
			return
		}
		if e.awaitEndpoint(ctx, inviteRound{InviteLink: l}, m, access, "") != retryStream {
			return
		}
	} else {
		e.answerInvite(ctx, inviteRound{InviteLink: l}, m, true)
	}
	// The automatic review already consumed the first stream. Only its own
	// durable seal can wake the second stream. Never repeat user intent.
	if p, id := e.st.AutoLANState(l.Peer); p == "recover" && id == m.ID {
		retryInvite(ctx, l.Done, 2, func() inviteResult {
			if p, id := e.st.AutoLANState(l.Peer); p != "recover" || id != m.ID {
				return inviteFinished
			}
			return e.probeInvite(ctx, l)
		})
	}
}

// Owned by one watcher for the lifetime of its authenticated link.
type inviteWatch struct {
	served                 []string
	since, lastAttempt     time.Time
	retry                  <-chan time.Time
	announce, quietRetried bool
	scans                  int
}

func (e *Service) watchInvites(run context.Context, l wire.InviteLink) {
	outgoing := e.ident.DeviceID() < l.Peer
	if outgoing {
		e.invite.lab.record("initiator")
	} else {
		e.invite.lab.record("responder")
	}
	var previous context.Context
	w := inviteWatch{announce: true}
	for {
		network, changed := e.inviteStatus()
		if network == nil {
			w.retry = nil
			w.scans = 0
			w.quietRetried = false
			previous = nil
		}
		if l.Restore && network != nil && (w.announce || previous != network) {
			w.announce = false
			w.retry = nil
			e.announceRestore(l, &w)
		}
		if network != nil && previous != network {
			previous = network
			if e.startCycle(l, outgoing) {
				e.inviteCycle(network, l)
			}
		}
		select {
		case <-l.Done:
			return
		case <-run.Done():
			return
		case <-w.retry:
			w.retry = nil
			w.announce = true
			continue
		case <-changed:
			w.quietRetried = false
			w.scans = 0
			w.announce = true
			continue
		case m := <-l.In:
			if network == nil || network.Err() != nil {
				continue
			}
			switch m.Op {
			case "scan", "retained", "quiet":
				e.restoreStatus(network, l, outgoing, m.Op, &w)
				continue
			}
			if outgoing && m.Op == "hint" {
				previous = nil
			}
			e.handleOffer(network, l, outgoing, m, &w)
		}
	}
}

func (e *Service) startCycle(l wire.InviteLink, outgoing bool) bool {
	purpose, review := e.st.AutoLANState(l.Peer)
	// An earlier add must not spend the recovery budget of a new seal.
	// Reconnecting the same sealed review still observes its cooldown.
	if (outgoing && purpose == "add") || (purpose == "recover" && (outgoing || l.Restore)) {
		return e.claimCycle(l.Peer, review)
	} else if !outgoing && (purpose == "add" || purpose == "answer") {
		if _, _, ok := e.inviteAccess(l, purpose); ok {
			l.Send(wire.Invite{Op: "hint"})
		}
	}
	return false
}
func (e *Service) announceRestore(l wire.InviteLink, w *inviteWatch) {
	if _, _, ok := e.inviteAccess(l, "restore"); ok {
		switch e.st.RestoreStatus(l.Peer) {
		case "quiet":
			l.Send(wire.Invite{Op: "quiet"})
			// The other watcher may still be retiring its old LAN stream.
			if !w.quietRetried {
				w.retry = time.After(time.Second)
				w.quietRetried = true
			}
		case "retained":
			l.Send(wire.Invite{Op: "retained"})
		case "scan":
			l.Send(wire.Invite{Op: "scan"})
			w.scans++
			switch w.scans {
			case 1, 2:
				w.retry = time.After(time.Second)
			case 3:
				w.retry = time.After(15 * time.Second)
			}
		}
	}
}
func (e *Service) restoreStatus(network context.Context, l wire.InviteLink, outgoing bool, op string, w *inviteWatch) {
	if _, _, ok := e.inviteAccess(l, "restore"); !ok {
		return
	}
	status := e.st.RestoreStatus(l.Peer)
	switch op {
	case "quiet":
		w.retry = nil
		e.lanMu.Lock()
		cleared := e.lanPending[l.Peer] == nil && e.st.RemoteLANRefused(l.Peer)
		e.lanMu.Unlock()
		if cleared {
			e.hooks.OnDeviceChanged(l.Peer)
		}
	case "scan":
		if status == "retained" || status == "quiet" {
			l.Send(wire.Invite{Op: status})
		}
	case "retained":
		if status == "quiet" {
			l.Send(wire.Invite{Op: "quiet"})
		}
		// A legacy deletion may predate the suppression marker.
		if status == "" {
			if purpose, _ := e.st.AutoLANState(l.Peer); purpose == "add" {
				status = "scan"
			}
		}
		if status == "scan" && time.Since(w.lastAttempt) > time.Second {
			w.lastAttempt = time.Now()
			w.retry = nil
			e.requestRestore(network, l, outgoing)
			if e.st.RestoreStatus(l.Peer) == "quiet" {
				w.announce = true
			} else if w.scans < 4 {
				w.retry = time.After(time.Second)
			} else {
				w.retry = time.After(5 * time.Minute)
				w.scans = 0
			}
		} else if status == "scan" {
			w.retry = time.After(time.Second)
		}
	}
}

// A replacement must share the response budget with ordinary offers.
func (e *Service) admitProbe(w *inviteWatch, l wire.InviteLink, m wire.Invite) bool {
	if time.Since(w.since) >= 5*time.Minute {
		w.since = time.Now()
		w.served = nil
	}
	if slices.Contains(w.served, m.ID) {
		return false
	}
	if len(w.served) >= 4 || (m.Purpose == "restore" && (len(w.served) >= 3 || e.st.LANRearmID(l.Peer) != "")) {
		l.Send(wire.Invite{Op: "close", ID: m.ID})
		return false
	}
	w.served = append(w.served, m.ID)
	return true
}

func (e *Service) handleOffer(network context.Context, l wire.InviteLink, outgoing bool, m wire.Invite, w *inviteWatch) {
	if m.Purpose == "restore" && !l.Restore {
		return
	}
	// The larger ID can initiate a review by offering its listener directly.
	// Only the smaller ID ever dials, regardless of who needs the new grant.
	reverse := outgoing && l.Restore && m.Op == "endpoint" && (m.Purpose == "restore" || m.Purpose == "recover")
	if !reverse && (outgoing || m.Op != "probe") {
		return
	}
	if !e.admitProbe(w, l, m) {
		return
	}

	if reverse {
		state := invitePurpose(m.Purpose, false)
		if access, review, ok := e.inviteAccess(l, state); ok {
			e.dialInvite(network, inviteRound{InviteLink: l}, m, access, review, false)
		} else {
			l.Send(wire.Invite{Op: "close", ID: m.ID})
		}
	} else {
		e.answerInvite(network, inviteRound{InviteLink: l, watch: w}, m, false)
	}
	if m.Purpose == "restore" {
		w.announce = true
	}

}

// Keep the budget across rapid replacement of a Tailcat session.
func (e *Service) claimCycle(peer, review string) bool {
	key := peer + ":" + review
	e.rt.Lock()
	defer e.rt.Unlock()
	now := time.Now()
	if now.Before(e.invite.retryAfter[key]) {
		return false
	}
	for id, until := range e.invite.retryAfter {
		if !now.Before(until) {
			delete(e.invite.retryAfter, id)
		}
	}
	e.invite.retryAfter[key] = now.Add(5 * time.Minute)
	return true
}

func (e *Service) inviteAccess(l wire.InviteLink, purpose string) (landirect.PeerAccess, string, bool) {
	return e.roundAccess(inviteRound{InviteLink: l}, purpose)
}

func (e *Service) roundAccess(l inviteRound, purpose string) (landirect.PeerAccess, string, bool) {
	select {
	case <-l.Done:
		return landirect.PeerAccess{}, "", false
	default:
	}
	var no landirect.PeerAccess
	src, rev, ok := TrustedBinding(e.st, l.Peer, string(api.BackendTailcat))
	if !ok || !src.SyncEnabled || l.Current == nil || !l.Current(src.ID, src.AuthRevision, rev) {
		return no, "", false
	}
	peer, err := e.st.Device(l.Peer)
	if err != nil || Revision(peer, src) != rev {
		return no, "", false
	}
	if r := l.previous; r != nil {
		e.lanMu.Lock()
		defer e.lanMu.Unlock()
		if purpose != "add" || peer.Revision != r.device.Revision || !e.canReapprove(r) {
			return no, "", false
		}
		return landirect.PeerAccess{Trusted: [][]byte{peer.PublicKey}}, "", true
	}
	if purpose == "restore" || purpose == "replace" {
		if !l.Restore {
			return no, "", false
		}
		if purpose == "replace" {
			b, _, ok := TrustedBinding(e.st, l.Peer, store.LANInstance)
			if !ok || !b.SyncEnabled || e.st.LANRearmID(l.Peer) != "" {
				return no, "", false
			}
		}
		return landirect.PeerAccess{Trusted: [][]byte{peer.PublicKey}}, "", true
	}
	state, id := e.st.AutoLANState(l.Peer)
	if state != purpose {
		return no, "", false
	}
	return landirect.PeerAccess{Trusted: [][]byte{peer.PublicKey}}, id, true
}

type inviteResult byte

const (
	inviteFinished inviteResult = iota
	retryProbe
	retryStream
)

func (e *Service) inviteCycle(network context.Context, l wire.InviteLink) {
	retryInvite(network, l.Done, 0, func() inviteResult { return e.probeInvite(network, l) })
}

// A timer belongs to this session and network generation. Returning from
// the attempt retires all of its candidate state before a new probe.
func retryInvite(network context.Context, done <-chan struct{}, start int, attempt func() inviteResult) {
	for step := start; step < 4; step++ {
		if step == 2 {
			timer := time.NewTimer(15 * time.Second)
			select {
			case <-timer.C:
			case <-network.Done():
				timer.Stop()
				return
			case <-done:
				timer.Stop()
				return
			}
		}
		select {
		case <-done:
			return
		case <-network.Done():
			return
		default:
		}
		switch attempt() {
		case inviteFinished:
			return
		case retryStream:
			// A proven stream consumed this generation's exchange budget.
			// Never open another one before the single delayed wake.
			if step >= 2 {
				return
			}
			step = 1
		}
	}
}

func (e *Service) probeInvite(network context.Context, l wire.InviteLink) inviteResult {
	if n, _ := e.inviteStatus(); n != network || network.Err() != nil {
		return inviteFinished
	}
	purpose, _ := e.st.AutoLANState(l.Peer)
	if purpose != "add" && purpose != "recover" {
		return inviteFinished
	}
	access, review, ok := e.inviteAccess(l, purpose)
	if !ok {
		return inviteFinished
	}
	if e.invite.lab.enabled() && purpose == "add" {
		if !e.invite.lab.checkpoint(network, "start") || network.Err() != nil {
			return inviteFinished
		}
		if _, current, ok := e.inviteAccess(l, purpose); !ok || current != review {
			return inviteFinished
		}
	}
	e.invite.lab.record(purpose)
	m := newProbe(purpose)
	if e.ident.DeviceID() > l.Peer {
		if purpose == "recover" && l.Restore {
			e.answerInvite(network, inviteRound{InviteLink: l}, m, true)
			if state, _ := e.st.AutoLANState(l.Peer); state == "recover" {
				return retryStream
			}
		}
		return inviteFinished
	}
	if _, _, err := landirect.PairingLink(); err != nil || !l.Send(m) {
		return inviteFinished
	}
	if purpose == "add" && e.invite.lab.duplicate() && l.Send(m) {
		e.invite.lab.record("duplicate")
	}
	return e.awaitEndpoint(network, inviteRound{InviteLink: l}, m, access, review)
}

func newProbe(purpose string) wire.Invite {
	var nonce [16]byte
	_, _ = rand.Read(nonce[:])
	return wire.Invite{Op: "probe", ID: base64.StdEncoding.EncodeToString(nonce[:]), Purpose: purpose}
}
func invitePurpose(purpose string, initiator bool) string {
	if !initiator {
		switch purpose {
		case "recover":
			return "answer"
		case "restore":
			return "replace"
		}
	}
	return purpose
}

func (e *Service) awaitEndpoint(ctx context.Context, l inviteRound, probe wire.Invite, access landirect.PeerAccess, review string) inviteResult {
	timeout, stop := context.WithTimeout(ctx, landirect.DialTimeout)
	defer stop()
	for {
		select {
		case <-timeout.Done():
			return retryProbe
		case <-l.Done:
			return inviteFinished
		case m := <-l.In:
			if m.ID != probe.ID {
				continue
			}
			if m.Op == "close" {
				return inviteFinished
			}
			if m.Op != "endpoint" || m.Purpose != probe.Purpose {
				continue
			}
			return e.dialInvite(ctx, l, m, access, review, true)
		}
	}
}

func (e *Service) dialInvite(ctx context.Context, l inviteRound, m wire.Invite, access landirect.PeerAccess, review string, initiator bool) inviteResult {
	if _, current, ok := e.roundAccess(l, invitePurpose(m.Purpose, initiator)); !ok || current != review {
		return inviteFinished
	}
	select {
	case e.invite.slots <- struct{}{}:
	default:
		return retryProbe
	}
	ep, err := landirect.NewInviteEndpoint(e.ident, m.ID, m.Purpose)
	if err != nil {
		<-e.invite.slots
		return retryProbe
	}
	defer func() { _ = ep.Close() }()
	dial, cancel := context.WithTimeout(ctx, time.Duration(m.TTL)*time.Millisecond)
	c, err := ep.Dial(dial, m.Addrs, access)
	cancel()
	<-e.invite.slots
	if err != nil {
		l.Send(wire.Invite{Op: "close", ID: m.ID})
		return retryProbe
	}
	defer func() { _ = c.Close() }()
	if !e.runInvite(ctx, l, c, true, initiator, m, review) {
		if purpose, _ := e.st.AutoLANState(l.Peer); purpose == "recover" {
			e.invite.lab.record("exhausted")
			return retryStream
		}
	}
	return inviteFinished
}

func (e *Service) answerInvite(ctx context.Context, l inviteRound, m wire.Invite, initiator bool) {
	state := invitePurpose(m.Purpose, initiator)
	access, review, ok := e.roundAccess(l, state)
	if !ok {
		l.Send(wire.Invite{Op: "close", ID: m.ID})
		return
	}
	select {
	case e.invite.slots <- struct{}{}:
	default:
		return
	}
	ep, err := landirect.NewInviteEndpoint(e.ident, m.ID, m.Purpose)
	if err != nil {
		<-e.invite.slots
		return
	}
	defer func() { _ = ep.Close() }()
	var taken atomic.Bool
	done := make(chan struct{})
	ep.Serve(func() landirect.PeerAccess {
		if taken.Load() {
			return landirect.PeerAccess{}
		}
		return access
	}, func(c *landirect.PeerConn) {
		if !taken.CompareAndSwap(false, true) {
			return
		}
		defer close(done)
		e.runInvite(ctx, l, c, false, initiator, m, review)
	})
	a := ep.Addrs()
	if len(a) > 4 {
		a = a[:4]
	}
	timer := time.NewTimer(landirect.DialTimeout)
	defer timer.Stop()
	if l.Send(wire.Invite{Op: "endpoint", Purpose: m.Purpose, ID: m.ID, TTL: int(landirect.DialTimeout.Milliseconds()), Addrs: a}) {
	wait:
		for {
			select {
			case <-ctx.Done():
				break wait
			case <-l.Done:
				break wait
			case <-timer.C:
				break wait
			case <-done:
				break wait
			case reply := <-l.In:
				if reply.Op == "close" && reply.ID == m.ID {
					break wait
				}
			}
		}
	}
	<-e.invite.slots
	if !taken.CompareAndSwap(false, true) {
		<-done
	}
}

func (e *Service) runInvite(ctx context.Context, l inviteRound, c *landirect.PeerConn, dial, out bool, m wire.Invite, review string) bool {
	network, _ := e.inviteStatus()
	if network == nil || ctx.Err() != nil || (l.previous == nil && network != ctx) {
		return true
	}
	state := invitePurpose(m.Purpose, out)
	if _, current, ok := e.roundAccess(l, state); !ok || current != review {
		return true
	}
	// Retry setup is bounded by the old request. Its replacement owns a
	// separate deadline, and the approved data session belongs to the network.
	ctx = network
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	session, err := e.automaticLAN(ctx, c, dial, out, m.ID, review, m.Purpose == "restore", l)
	if err != nil {
		return false
	}
	if stop() && ctx.Err() == nil {
		e.invite.lab.record("ready")
		e.hooks.ServeInvite(session)
	}
	return true
}

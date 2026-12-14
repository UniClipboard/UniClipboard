package engine

import (
	"bytes"
	"context"
	"io"
	"testing"

	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/internal/peerbackend"

	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// Send/Receive make fakePeer a loopback transport: Send authorizes, reads the
// parts and feeds them to the other fake's receiver.
func (f *fakePeer) SetPeerReceiver(r plugin.PeerReceiver) { f.recv = r }

type bodies struct {
	d [][]byte
	i int
}

func (b *bodies) Next(context.Context) (int, io.ReadCloser, error) {
	if b.i >= len(b.d) {
		return 0, nil, io.EOF
	}
	b.i++
	return b.i - 1, io.NopCloser(bytes.NewReader(b.d[b.i-1])), nil
}

func (f *fakePeer) Send(ctx context.Context, s rpc.Send, src plugin.SendSource) (rpc.SendResult, error) {
	f.sends.Add(1)
	if f.hold != nil {
		<-f.hold
	}
	g, err := src.Authorize(ctx, rpc.Authorize{DispatchID: s.DispatchID, ContentHandle: s.ContentHandle, ConnectionID: s.ConnectionID, SessionToken: s.SessionToken})
	if err != nil {
		return rpc.SendResult{}, err
	}
	if h := f.afterAuthorize; h != nil {
		f.afterAuthorize = nil
		h()
		return rpc.SendResult{}, rpc.NewError(rpc.CodeUnavailable)
	}
	var data [][]byte
	for i := range s.Clip.Parts {
		r, err := src.OpenPart(ctx, g.GrantID, i)
		if err != nil {
			return rpc.SendResult{}, err
		}
		b, _ := io.ReadAll(r)
		_ = r.Close()
		data = append(data, b)
	}
	if _, err := src.OpenPart(ctx, g.GrantID, 0); err == nil {
		return rpc.SendResult{}, rpc.NewError(rpc.CodeInternal) // a part opens once
	}
	peer := f.peer
	gr, err := peer.recv.OpenReceive(ctx, rpc.ReceiveOpen{ConnectionID: f.peerConn, SessionToken: f.peerTok, Clip: s.Clip})
	if err != nil || gr.Decision != rpc.DecisionAccept {
		f.lastErr, f.lastDec = err, gr.Decision
		if err != nil {
			return rpc.SendResult{}, err
		}
		return rpc.SendResult{State: rpc.SendSent, ReceiptStage: rpc.ReceiptLocalWritten}, nil
	}
	_, err = peer.recv.Receive(ctx, *gr.ReceiveID, &bodies{d: data})
	if err != nil {
		return rpc.SendResult{}, err
	}
	if h := f.afterBody; h != nil {
		f.afterBody = nil
		var total uint64
		for _, part := range data {
			total += uint64(len(part))
		}
		if err := src.ReportProgress(ctx, rpc.SendProgress{
			GrantID: g.GrantID, BytesSent: rpc.U64(total), TotalBytes: rpc.U64(total),
			Stage: rpc.SendStageAwaitingReceipt,
		}); err != nil {
			return rpc.SendResult{}, err
		}
		h()
		return rpc.SendResult{}, rpc.NewError(rpc.CodeUnavailable)
	}
	return rpc.SendResult{State: rpc.SendSent, ReceiptStage: rpc.ReceiptRemoteReceived}, nil
}

func TestPeerSendReceiveLoopback(t *testing.T) {
	na, nb, fa, fb := allowedPair(t)
	idA, idB := na.e.ident.DeviceID(), nb.e.ident.DeviceID()
	// b trusts a as well
	da, _ := nb.e.st.Device(idA)
	if _, err := nb.e.st.TrustDevice(idA, da.Revision); err != nil {
		t.Fatal(err)
	}
	bd, err := nb.e.st.InstanceBinding(idA, "test.peer")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := nb.e.st.AuthorizeBinding(bd.ID, bd.Revision); err != nil {
		t.Fatal(err)
	}
	nb.e.deliv.SyncPeerStates()
	start(t, na)
	start(t, nb)

	bind := []byte("loop")
	dA, eA, dB, eB := runHandshake(t, fa, fb, "loop", nil, bind, bind)
	if eA != nil || eB != nil || dA.Decision != "allow" || dB.Decision != "allow" {
		t.Fatalf("%+v %v / %+v %v", dA, eA, dB, eB)
	}
	fa.peer, fa.peerConn, fa.peerTok = fb, "loop", *dB.SessionToken
	for _, c := range []struct {
		f   *fakePeer
		tok string
	}{{fa, *dA.SessionToken}, {fb, *dB.SessionToken}} {
		if err := c.f.auth.PeerEvent(bg, rpc.PeerEvent{ConnectionID: "loop", SessionToken: c.tok, Sequence: 1, State: "connected", RemoteAccepted: true}); err != nil {
			t.Fatal(err)
		}
	}
	_ = idB
	id, err := submit(na.e, importText(t, na.e, "hello over peer_sessions"))
	if err != nil {
		t.Fatal(err)
	}
	op := waitSend(t, na.e, id)
	t.Logf("op %+v sends=%d", op, fa.sends.Load())
	if len(op.Targets) != 1 || op.Targets[0].State != TargetSent {
		t.Fatalf("operation: %+v", op)
	}
	eventually(t, "recv", func() bool { return len(received(nb.e)) == 1 || fa.lastDec != "" })
	if fa.lastDec != "" {
		t.Fatalf("decision %q err %v", fa.lastDec, fa.lastErr)
	}
	rs := waitReceived(t, nb.e, 1)
	if string(rs[0].PeerID) != idA {
		t.Fatalf("source: %q", rs[0].PeerID)
	}
	// the same view is not delivered twice
	if fa.sends.Load() != 1 {
		t.Fatalf("sends: %d", fa.sends.Load())
	}
}

func TestPeerReceiveGuards(t *testing.T) {
	na, nb, fa, fb := allowedPair(t)
	idA := na.e.ident.DeviceID()
	da, _ := nb.e.st.Device(idA)
	_, _ = nb.e.st.TrustDevice(idA, da.Revision)
	bd, _ := nb.e.st.InstanceBinding(idA, "test.peer")
	_, _ = nb.e.st.AuthorizeBinding(bd.ID, bd.Revision)
	nb.e.deliv.SyncPeerStates()
	start(t, nb)
	bind := []byte("g")
	_, _, dB, eB := runHandshake(t, fa, fb, "g", nil, bind, bind)
	if eB != nil || dB.Decision != "allow" {
		t.Fatal(eB, dB)
	}
	hash := "00000000000000000000000000000000000000000000000000000000000000aa"
	clip := func(origin string) rpc.Clip {
		return rpc.Clip{WireID: "w1", Origin: origin, Hash: hash, Parts: []rpc.ClipPart{{Index: 0, Kind: "representation", MIME: "text/plain", Size: 2}}}
	}
	open := func(tok, origin string) (rpc.ReceiveGrant, error) {
		return fb.recv.OpenReceive(bg, rpc.ReceiveOpen{ConnectionID: "g", SessionToken: tok, Clip: clip(origin)})
	}
	if _, err := open(*dB.SessionToken, idA); err != nil {
		t.Fatal(err)
	}
	if _, err := open(string(make([]byte, 0))+"0000000000000000000000000000000000000000000000000000000000000000", idA); errCode(err) != "permission_denied" {
		t.Fatalf("token: %q", errCode(err))
	}
	if g, err := open(*dB.SessionToken, nb.e.ident.DeviceID()); err != nil || g.Decision != rpc.DecisionDiscard {
		t.Fatalf("an origin that is not the proven peer: %+v %v", g, err)
	}
	// unknown receive id
	if _, err := fb.recv.Receive(bg, hash, &bodies{}); errCode(err) != "not_found" {
		t.Fatalf("unknown id: %q", errCode(err))
	}
	// a truncated body gives the reservation back and commits nothing
	g, err := open(*dB.SessionToken, idA)
	if err == nil && g.Decision == rpc.DecisionAccept {
		if _, err := fb.recv.Receive(bg, *g.ReceiveID, &bodies{d: [][]byte{[]byte("x")}}); err == nil {
			t.Fatal("short body accepted")
		}
	}
	if len(received(nb.e)) != 0 {
		t.Fatal("nothing may be listed")
	}
	// revoked authority: discard
	dd, _ := nb.e.st.Device(idA)
	_ = nb.e.st.RevokeDevice(idA, dd.Revision)
	nb.e.deliv.SyncPeerStates()
	if g, err := open(*dB.SessionToken, idA); err == nil && g.Decision == rpc.DecisionAccept {
		t.Fatal("revoked peer admitted")
	}
}

func TestPeerSendQueueSupersedes(t *testing.T) {
	na, _, fa, fb := allowedPair(t)
	start(t, na)
	bind := []byte("q")
	dA, eA, _, _ := runHandshake(t, fa, fb, "q", nil, bind, bind)
	if eA != nil || dA.Decision != "allow" {
		t.Fatal(eA, dA)
	}
	if err := fa.auth.PeerEvent(bg, rpc.PeerEvent{ConnectionID: "q", SessionToken: *dA.SessionToken, Sequence: 1, State: "connected", RemoteAccepted: true}); err != nil {
		t.Fatal(err)
	}
	fa.hold = make(chan struct{})
	fa.peer, fa.peerConn, fa.peerTok = fb, "q", "x"
	var ids []OperationID
	for _, s := range []string{"one", "two", "three"} {
		id, err := submit(na.e, importText(t, na.e, s))
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
		if s == "one" {
			eventually(t, "first send in flight", func() bool { return fa.sends.Load() == 1 })
		}
	}
	// the middle one is replaced by the newest while the first is in flight
	eventually(t, "superseded", func() bool {
		o, _ := na.e.GetOperation(bg, ids[1])
		return len(o.Targets) == 1 && o.Targets[0].State == TargetSuperseded
	})
	close(fa.hold)
	eventually(t, "third dispatched", func() bool { return fa.sends.Load() == 2 })
}

// A duplicate connection that loses the election is closed even under an
// in-flight body. The sender must resume over the surviving session instead of
// reporting a failure; the receiver deduplicates by wire ID.
func TestPeerSendResumesOverSurvivorAfterAuthorizedSessionLost(t *testing.T) {
	na, nb, fa, fb := allowedPair(t)
	idA, idB := na.e.ident.DeviceID(), nb.e.ident.DeviceID()
	da, _ := nb.e.st.Device(idA)
	if _, err := nb.e.st.TrustDevice(idA, da.Revision); err != nil {
		t.Fatal(err)
	}
	bd, err := nb.e.st.InstanceBinding(idA, "test.peer")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := nb.e.st.AuthorizeBinding(bd.ID, bd.Revision); err != nil {
		t.Fatal(err)
	}
	nb.e.deliv.SyncPeerStates()
	start(t, na)
	start(t, nb)

	// The session whose dialer has the smaller device ID wins the election, so
	// conn-1 is dialed by the larger ID and the later conn-2 by the smaller.
	low, high := fa, fb
	if idB < idA {
		low, high = fb, fa
	}
	connect := func(conn string, dialer, listener *fakePeer) (tokA, tokB string) {
		bind := []byte(conn)
		dd, ed, dl, el := runHandshake(t, dialer, listener, conn, nil, bind, bind)
		if ed != nil || el != nil || dd.Decision != "allow" || dl.Decision != "allow" {
			t.Fatalf("%s: %+v %v / %+v %v", conn, dd, ed, dl, el)
		}
		tok := map[*fakePeer]string{dialer: *dd.SessionToken, listener: *dl.SessionToken}
		for _, f := range []*fakePeer{fa, fb} {
			if err := f.auth.PeerEvent(bg, rpc.PeerEvent{ConnectionID: conn, SessionToken: tok[f], Sequence: 1, State: "connected", RemoteAccepted: true}); err != nil {
				t.Fatalf("%s connected: %v", conn, err)
			}
		}
		return tok[fa], tok[fb]
	}
	_, tokB1 := connect("conn-1", high, low)
	fa.peer, fa.peerConn, fa.peerTok = fb, "conn-1", tokB1
	fa.afterAuthorize = func() {
		// The peer's own dial wins mid-send and replaces conn-1.
		_, tokB2 := connect("conn-2", low, high)
		fa.peer, fa.peerConn, fa.peerTok = fb, "conn-2", tokB2
	}

	id, err := submit(na.e, importText(t, na.e, "resume over survivor"))
	if err != nil {
		t.Fatal(err)
	}
	op := waitSend(t, na.e, id)
	if len(op.Targets) != 1 || op.Targets[0].State != TargetSent {
		t.Fatalf("operation: %+v", op)
	}
	if got := fa.sends.Load(); got != 2 {
		t.Fatalf("sends = %d, want 2 (lost attempt + resume)", got)
	}
	waitReceived(t, nb.e, 1)
}

func TestPeerSendDoesNotAutoRetryAfterAwaitingReceipt(t *testing.T) {
	na, nb, fa, fb := allowedPair(t)
	idA, idB := na.e.ident.DeviceID(), nb.e.ident.DeviceID()
	da, _ := nb.e.st.Device(idA)
	if _, err := nb.e.st.TrustDevice(idA, da.Revision); err != nil {
		t.Fatal(err)
	}
	bd, err := nb.e.st.InstanceBinding(idA, "test.peer")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := nb.e.st.AuthorizeBinding(bd.ID, bd.Revision); err != nil {
		t.Fatal(err)
	}
	nb.e.deliv.SyncPeerStates()
	start(t, na)
	start(t, nb)

	low, high := fa, fb
	if idB < idA {
		low, high = fb, fa
	}
	connect := func(conn string, dialer, listener *fakePeer) (tokA, tokB string) {
		bind := []byte(conn)
		dd, ed, dl, el := runHandshake(t, dialer, listener, conn, nil, bind, bind)
		if ed != nil || el != nil || dd.Decision != "allow" || dl.Decision != "allow" {
			t.Fatalf("%s: %+v %v / %+v %v", conn, dd, ed, dl, el)
		}
		tok := map[*fakePeer]string{dialer: *dd.SessionToken, listener: *dl.SessionToken}
		for _, f := range []*fakePeer{fa, fb} {
			if err := f.auth.PeerEvent(bg, rpc.PeerEvent{ConnectionID: conn, SessionToken: tok[f], Sequence: 1, State: "connected", RemoteAccepted: true}); err != nil {
				t.Fatalf("%s connected: %v", conn, err)
			}
		}
		return tok[fa], tok[fb]
	}
	_, tokB1 := connect("conn-1", high, low)
	fa.peer, fa.peerConn, fa.peerTok = fb, "conn-1", tokB1
	fa.afterBody = func() {
		// Even with a surviving replacement session, an uncertain post-body
		// write (awaiting_receipt / local_written) must not auto-retry.
		_, tokB2 := connect("conn-2", low, high)
		fa.peer, fa.peerConn, fa.peerTok = fb, "conn-2", tokB2
	}

	id, err := submit(na.e, importText(t, na.e, "uncertain receipt body"))
	if err != nil {
		t.Fatal(err)
	}
	op := waitSend(t, na.e, id)
	if got := fa.sends.Load(); got != 1 {
		t.Fatalf("sends = %d, want 1 (uncertain post-body write must not retry)", got)
	}
	if op.Outcome != OutcomeFailed || len(op.Targets) != 1 || op.Targets[0].State != TargetFailed {
		t.Fatalf("operation = %+v, want failed target", op)
	}
	if op.Targets[0].ReceiptStage != ReceiptStageLocalWritten {
		t.Fatalf("target.ReceiptStage = %q, want %q", op.Targets[0].ReceiptStage, ReceiptStageLocalWritten)
	}
	waitReceived(t, nb.e, 1)
}

// TestDeliveryRecoveryBudgetDrill exercises two consecutive safe survivor
// replacements (shipped streamRetryLimit=2 succeeds in 3 sends; reducing
// streamRetryLimit to 1 stops after 2 sends) while proving uncertain writes
// still send no second body.
func TestDeliveryRecoveryBudgetDrill(t *testing.T) {
	na, nb, fa, fb := allowedPair(t)
	idA, idB := na.e.ident.DeviceID(), nb.e.ident.DeviceID()
	da, _ := nb.e.st.Device(idA)
	if _, err := nb.e.st.TrustDevice(idA, da.Revision); err != nil {
		t.Fatal(err)
	}
	bd, err := nb.e.st.InstanceBinding(idA, "test.peer")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := nb.e.st.AuthorizeBinding(bd.ID, bd.Revision); err != nil {
		t.Fatal(err)
	}
	nb.e.deliv.SyncPeerStates()
	start(t, na)
	start(t, nb)

	low, high := fa, fb
	if idB < idA {
		low, high = fb, fa
	}
	connect := func(conn string, dialer, listener *fakePeer) (tokA, tokB string) {
		bind := []byte(conn)
		dd, ed, dl, el := runHandshake(t, dialer, listener, conn, nil, bind, bind)
		if ed != nil || el != nil || dd.Decision != "allow" || dl.Decision != "allow" {
			t.Fatalf("%s: %+v %v / %+v %v", conn, dd, ed, dl, el)
		}
		tok := map[*fakePeer]string{dialer: *dd.SessionToken, listener: *dl.SessionToken}
		for _, f := range []*fakePeer{fa, fb} {
			if err := f.auth.PeerEvent(bg, rpc.PeerEvent{ConnectionID: conn, SessionToken: tok[f], Sequence: 1, State: "connected", RemoteAccepted: true}); err != nil {
				t.Fatalf("%s connected: %v", conn, err)
			}
		}
		return tok[fa], tok[fb]
	}
	var tokA2, tokB2 string
	_, tokB1 := connect("conn-1", high, low)
	fa.peer, fa.peerConn, fa.peerTok = fb, "conn-1", tokB1
	fa.afterAuthorize = func() {
		tokA2, tokB2 = connect("conn-2", low, high)
		fa.peer, fa.peerConn, fa.peerTok = fb, "conn-2", tokB2
		fa.afterAuthorize = func() {
			_ = fa.auth.PeerEvent(bg, rpc.PeerEvent{ConnectionID: "conn-2", SessionToken: tokA2, Sequence: 2, State: "disconnected"})
			_ = fb.auth.PeerEvent(bg, rpc.PeerEvent{ConnectionID: "conn-2", SessionToken: tokB2, Sequence: 2, State: "disconnected"})
			_, tokB3 := connect("conn-3", low, high)
			fa.peer, fa.peerConn, fa.peerTok = fb, "conn-3", tokB3
		}
	}

	id, err := submit(na.e, importText(t, na.e, "recovery budget drill"))
	if err != nil {
		t.Fatal(err)
	}
	op := waitSend(t, na.e, id)

	wantState := TargetSent
	wantSends := int64(3)
	if len(op.Targets) != 1 || op.Targets[0].State != wantState {
		t.Fatalf("operation: %+v, want target state %s", op, wantState)
	}
	if got := fa.sends.Load(); got != wantSends {
		t.Fatalf("sends = %d, want %d", got, wantSends)
	}
	// Uncertain write control: NEVER authorizes a second body under any budget.
	if act := delivery.NextAction(bg, peerbackend.ErrSessionClosed, 0, true, true, true, true); act != delivery.ActionStop {
		t.Fatalf("uncertain write got %v, want ActionStop", act)
	}
}

package devices

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/peerbackend"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin/rpc"
)

func TestRecordPeerEmitsChangedAndRefreshesOnRevokedRediscovery(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	id, err := identity.FromSeed([]byte(strings.Repeat("a", ed25519.SeedSize)))
	if err != nil {
		t.Fatal(err)
	}
	deviceID := identity.DeviceID(id.Public())

	var changed []string
	var refreshes int
	auth := &Authority[struct{}]{
		Instance: "builtin.tailcat",
		Store:    st,
		Changed:  func(got string) { changed = append(changed, got) },
		Refresh:  func() { refreshes++ },
	}

	verified := peerbackend.Verified{
		PublicKey: id.Public(),
		Name:      "Bob's phone",
		Context:   []byte("peer-1"),
	}
	d, b, err := auth.recordPeer(deviceID, verified)
	if err != nil {
		t.Fatalf("recordPeer: %v", err)
	}
	if d.ID != deviceID || d.Trust != store.TrustPending || b.State != store.BindingPending {
		t.Fatalf("recorded = (%+v, %+v), want pending device and binding", d, b)
	}
	if len(changed) != 1 || changed[0] != deviceID {
		t.Fatalf("changed callbacks = %v, want [%s]", changed, deviceID)
	}
	if refreshes != 0 {
		t.Fatalf("refreshes = %d, want 0", refreshes)
	}

	// Re-observing the same device and binding context with no changes emits no spurious change.
	if _, _, err := auth.recordPeer(deviceID, verified); err != nil {
		t.Fatalf("duplicate recordPeer: %v", err)
	}
	if len(changed) != 1 {
		t.Fatalf("changed callbacks after no-op re-observation = %v, want 1", changed)
	}

	// Rediscovering a revoked device notifies both Changed and Refresh.
	if err := st.RevokeDevice(deviceID, d.Revision); err != nil {
		t.Fatalf("RevokeDevice: %v", err)
	}
	if _, _, err := auth.recordPeer(deviceID, verified); err != nil {
		t.Fatalf("revoked rediscovery recordPeer: %v", err)
	}
	if len(changed) != 2 || changed[1] != deviceID {
		t.Fatalf("changed callbacks after revoked rediscovery = %v, want 2", changed)
	}
	if refreshes != 1 {
		t.Fatalf("refreshes after revoked rediscovery = %d, want 1", refreshes)
	}
}

func TestProcessEndedDropsSessions(t *testing.T) {
	ctx := context.Background()
	openAuth := func(seed byte) *Authority[struct{}] {
		st, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		id, err := identity.FromSeed([]byte(strings.Repeat(string([]byte{seed}), ed25519.SeedSize)))
		if err != nil {
			t.Fatal(err)
		}
		return &Authority[struct{}]{
			Instance:   "test.peer",
			Identity:   id,
			Store:      st,
			Generation: func() uint64 { return 1 },
			Network:    func() (uint64, struct{}) { return 1, struct{}{} },
			Redeem:     func([32]byte, []byte) bool { return false },
			Changed:    func(string) {},
			Refresh:    func() {},
		}
	}

	a := openAuth('a')
	b := openAuth('b')
	idB := b.Identity.DeviceID()
	d, err := a.Store.AddDevice(idB, b.Identity.Public(), "B")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Store.TrustDevice(d.ID, d.Revision); err != nil {
		t.Fatal(err)
	}
	bind, err := a.Store.AddBinding("bind-b", idB, "test.peer", []byte{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Store.AuthorizeBinding(bind.ID, bind.Revision); err != nil {
		t.Fatal(err)
	}

	b64 := base64.RawURLEncoding.EncodeToString([]byte("conn-binding"))
	ha, err := a.IdentityHello(ctx, rpc.IdentityHello{ConnectionID: "c1", Direction: "outgoing", ContextBinding: b64})
	if err != nil {
		t.Fatal(err)
	}
	hb, err := b.IdentityHello(ctx, rpc.IdentityHello{ConnectionID: "c1", Direction: "incoming", ContextBinding: b64})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.IdentityProve(ctx, rpc.IdentityProve{ConnectionID: "c1", PeerHello: hb.Hello}); err != nil {
		t.Fatal(err)
	}
	pb, err := b.IdentityProve(ctx, rpc.IdentityProve{ConnectionID: "c1", PeerHello: ha.Hello})
	if err != nil {
		t.Fatal(err)
	}
	dec, err := a.CheckPeer(ctx, rpc.CheckPeer{
		ConnectionID: "c1", Direction: "outgoing",
		Hello: rpc.PeerWire{WireVersion: 1, Name: "B", Address: "addr-b"}, PeerProof: pb.Proof,
	})
	if err != nil || dec.Decision != "allow" || dec.SessionToken == nil {
		t.Fatalf("CheckPeer = (%+v, %v), want allow", dec, err)
	}
	tok := *dec.SessionToken
	if err := a.PeerEvent(ctx, rpc.PeerEvent{ConnectionID: "c1", SessionToken: tok, Sequence: 1, State: "connected", RemoteAccepted: true}); err != nil {
		t.Fatal(err)
	}
	if !a.Connected(idB) {
		t.Fatal("setup: not connected")
	}

	a.ProcessEnded()
	if a.Connected(idB) {
		t.Fatal("session survived ProcessEnded")
	}
	err = a.PeerEvent(ctx, rpc.PeerEvent{ConnectionID: "c1", SessionToken: tok, Sequence: 3, State: "connected", RemoteAccepted: true})
	var re *rpc.Error
	if !errors.As(err, &re) || re.Code != "invalid_state" {
		t.Fatalf("revived after ProcessEnded: err=%v, want invalid_state", err)
	}
	if a.Connected(idB) {
		t.Fatal("session revived after ProcessEnded")
	}
}

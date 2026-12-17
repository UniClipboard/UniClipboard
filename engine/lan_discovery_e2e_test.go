//go:build unic_e2e

package engine_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine"
	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/transport/lan"
	"github.com/uniclipboard/unic/engine/internal/transport/lan/discovery"
	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/plugins/tailcat"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

func approveDiscovery(t *testing.T, host *engine.Engine, id string) {
	t.Helper()
	waitUntil(t, 5*time.Second, "scoped LAN consent", func() bool {
		peers, err := host.ListDevices(t.Context())
		if err != nil {
			return false
		}
		for _, d := range peers {
			if d.ID != id || d.LANRequestID == "" {
				continue
			}
			for _, b := range d.Bindings {
				if b.InstanceID != api.LANInstance {
					continue
				}
				req := api.LANDecision{Action: "allow", RequestID: d.LANRequestID, Approval: api.ApproveDeviceRequest{ID: id, ExpectedRevision: d.Revision, Bindings: []api.BindingRequest{{ID: b.ID, ExpectedRevision: b.Revision}}}}
				if err := host.DecideLAN(t.Context(), req); err != nil {
					t.Fatal(err)
				}
				return true
			}
		}
		return false
	})
}

func TestLANSessionDiscoveryEndToEnd(t *testing.T) {
	if os.Getenv("UNIC_LAN_E2E") != "1" {
		t.Skip("needs private LAN")
	}
	for _, mode := range []string{"withdraw", "expire", "during-approval"} {
		t.Run(mode, func(t *testing.T) { runDisconnectedLAN(t, mode) })
	}
}

func runDisconnectedLAN(t *testing.T, mode string) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	trA, trB := newToggleTransport(), newToggleTransport()
	pa, pb := tailcat.NewOn(trA), tailcat.NewOn(trB)
	start := func(name string, p *tailcat.Plugin) *engine.Engine {
		e := startRelayTestEngineWithPlugin(t, name, "", false, 0, p, engine.Options{})
		if err := updateRelayEngineSettings(t, e, func(s *engine.Settings) { s.Sync.LanDirect.Enabled = true }); err != nil {
			t.Fatal(err)
		}
		return e
	}
	a, b := start("a", pa), start("b", pb)
	aid, bid := pairAndConnect(t, a, b)
	waitUntil(t, 8*time.Second, "negotiated endpoint support", func() bool { return a.LANDirectCandidatesForE2E() == 1 && b.LANDirectCandidatesForE2E() == 1 })
	left, la, err := a.LANInviteForE2E(bid)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = left.Close() }()
	right, ra, err := b.LANInviteForE2E(aid)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = right.Close() }()
	local := netip.MustParseAddrPort(left.Addrs()[0]).Addr()
	network, revoke := context.WithCancel(ctx)
	defer revoke()
	link := discovery.New(network, netip.PrefixFrom(local, local.BitLen()))
	frames := make(chan wire.LANEndpoint, 1)
	source, withdraw := context.WithCancel(ctx)
	defer withdraw()
	done := make(chan error, 1)
	go func() { done <- link.Run(source, discovery.Tailcat{Peer: bid, Frames: frames}) }()
	// Only this isolated fixture replaces the old listener advertisement.
	// Backend admission still checks negotiated capability and trust revision.
	pa.SetLANEndpointHandler(func(peer, session string, _ uint64, frame wire.LANEndpoint) {
		current, ok := pa.LANDirectSession(peer)
		if ok && peer == bid && session == current && frame.CertFP == right.Fingerprint() {
			select {
			case frames <- frame:
			case <-ctx.Done():
			}
		}
	}, nil)
	session, ok := pb.LANDirectSession(aid)
	if !ok {
		t.Fatal("session absent")
	}
	lifetime := time.Minute
	if mode == "expire" {
		lifetime = 4 * time.Second
	}
	frame := wire.LANEndpoint{Addrs: right.Addrs(), CertFP: right.Fingerprint(), ExpiresAtMS: time.Now().Add(lifetime).UnixMilli()}
	if err := pb.SendLANEndpoint(ctx, aid, session, frame); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 3*time.Second, "authorized source", func() bool { return len(link.Hints()) == 1 })
	type negotiated struct {
		session *devices.LANSession
		err     error
	}
	incoming, outgoing := make(chan negotiated, 1), make(chan negotiated, 1)
	right.Serve(func() landirect.PeerAccess { return ra }, func(c *landirect.PeerConn) {
		session, err := b.AcceptLANForE2E(ctx, c, false)
		incoming <- negotiated{session, err}
		<-ctx.Done()
	})
	x, err := link.Hints()[0].Dial(ctx, left, la)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = x.Close() }()
	go func() {
		session, err := a.AcceptLANForE2E(ctx, x, true)
		outgoing <- negotiated{session, err}
	}()
	retire := func() {
		withdraw()
		select {
		case <-done:
		case <-ctx.Done():
			t.Fatal("source did not stop")
		}
		if len(link.Hints()) != 0 {
			t.Fatal("disabled source retained addresses")
		}
	}
	approveDiscovery(t, a, bid)
	if mode == "during-approval" {
		retire()
	}
	approveDiscovery(t, b, aid)
	ready := func(ch <-chan negotiated) *devices.LANSession {
		select {
		case r := <-ch:
			if r.err != nil {
				t.Fatal(r.err)
			}
			return r.session
		case <-ctx.Done():
			t.Fatal("readiness timeout")
			return nil
		}
	}
	leftSession, rightSession := ready(outgoing), ready(incoming)
	trA.SetBlocked(true)
	trB.SetBlocked(true)
	waitUntil(t, 3*time.Second, "disconnect", func() bool {
		_, leftUp := pa.LANDirectSession(bid)
		_, rightUp := pb.LANDirectSession(aid)
		return !leftUp && !rightUp
	})
	if mode != "during-approval" && len(link.Hints()) != 1 {
		t.Fatal("source expired before disconnect")
	}
	if mode == "expire" {
		waitUntil(t, 5*time.Second, "source expiry", func() bool { return len(link.Hints()) == 0 })
		if time.Now().UnixMilli() < frame.ExpiresAtMS {
			t.Fatal("source disappeared before expiry")
		}
	}
	if mode != "during-approval" {
		retire()
	}
	leftClip, rightClip := newDisconnectedClip(t, bid, "left"), newDisconnectedClip(t, aid, "right")
	out, err := lan.StartApprovedForE2E(ctx, leftSession, leftClip)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Stop()
	in, err := lan.StartApprovedForE2E(ctx, rightSession, rightClip)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Stop()
	for _, pair := range []struct {
		src, dst *disconnectedClip
		session  lan.ApprovedE2E
	}{{leftClip, rightClip, out}, {rightClip, leftClip, in}} {
		id := pair.src.id
		msg := rpc.Send{DispatchID: id, Clip: rpc.Clip{WireID: id, Origin: "fixture", Hash: fmt.Sprintf("%x", sha256.Sum256(pair.src.payload)), Parts: []rpc.ClipPart{{Kind: "representation", MIME: "text/plain", Size: rpc.U64(len(pair.src.payload))}}}}
		result, err := pair.session.Send(ctx, msg, pair.src)
		if err != nil || result.ReceiptStage != rpc.ReceiptRemoteReceived {
			t.Fatal("missing disconnected LAN receipt")
		}
		row, err := pair.dst.db.GetHistory(id, 0, true)
		if err != nil || len(row.Parts) != 1 || !bytes.Equal(row.Parts[0].Inline, pair.src.payload) || pair.dst.commits.Load() != 1 {
			t.Fatal("disconnected LAN history mismatch")
		}
	}
	revoke()
	for _, end := range []lan.ApprovedE2E{out, in} {
		select {
		case <-end.Closed:
		case <-time.After(2 * time.Second):
			t.Fatal("network revocation left multiplexed session open")
		}
	}
	t.Log("network_revoked=true session_closed=true")
	t.Log("tailcat_session=disconnected multicast=off source_hints=0 directions=2 commits=2 receipts=2")
}

// The two stores contain only synthetic clips. Neither touches the OS clipboard.
type disconnectedClip struct {
	peer, id string
	payload  []byte
	db       *store.Store
	commits  atomic.Int32
}

func newDisconnectedClip(t *testing.T, peer, label string) *disconnectedClip {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	id := fmt.Sprintf("%x", sha256.Sum256([]byte(label)))
	return &disconnectedClip{peer: peer, id: id, payload: bytes.Repeat([]byte(id), 16), db: db}
}

func (d *disconnectedClip) Authorize(context.Context, rpc.Authorize) (rpc.SendGrant, error) {
	return rpc.SendGrant{GrantID: d.id, StateRevision: 1}, nil
}
func (d *disconnectedClip) OpenPart(context.Context, string, int) (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(d.payload)), nil
}
func (*disconnectedClip) ReportProgress(context.Context, rpc.SendProgress) error { return nil }
func (d *disconnectedClip) OpenClip(_ context.Context, c *lan.Conn, m rpc.Clip) (rpc.ReceiveGrant, error) {
	if !c.Authorized() || c.Peer() != d.peer {
		return rpc.ReceiveGrant{Decision: rpc.DecisionDiscard}, nil
	}
	return rpc.ReceiveGrant{Decision: rpc.DecisionAccept, ReceiveID: &m.WireID}, nil
}
func (d *disconnectedClip) Receive(ctx context.Context, id string, parts plugin.ReceiveParts) (string, error) {
	_, r, err := parts.Next(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = r.Close() }()
	b, err := io.ReadAll(io.LimitReader(r, 1025))
	if err != nil {
		return "", err
	}
	if _, _, err = parts.Next(ctx); !errors.Is(err, io.EOF) || len(b) != 1024 {
		return "", io.ErrUnexpectedEOF
	}
	_, _, _, err = d.db.CommitHistory(ctx, store.HistoryItem{ID: id, Kind: "text", OriginKind: "remote", CreatedMs: time.Now().UnixMilli(), TotalBytes: int64(len(b)), Parts: []store.HistoryPart{{Kind: "rep", MIME: "text/plain", Size: int64(len(b)), Inline: b}}}, nil, nil)
	if err != nil {
		return "", err
	}
	d.commits.Add(1)
	return rpc.OutcomeCommit, nil
}

package engine

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/plugins/tailcat"
	"github.com/uniclipboard/unic/internal/relayserver"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// Either engine can dial. Hold the dialer's writes during the healthy
// control so a loopback pong cannot beat LAN by scheduler luck.
type gatedPeerNet struct {
	*deviceInfoTestTransport
	hold    *atomic.Bool
	release <-chan struct{}
	race    *pathRace
}

// Each side has to see the other check start before the selected winner
// can reply. A serial implementation cannot satisfy this barrier.
type pathRace struct {
	mode                      string
	armed, recovered, overlap atomic.Bool
	probes                    atomic.Int32
	left                      atomic.Int64
	lan, peer                 chan struct{}
	resumeLAN                 chan struct{}
	replied                   atomic.Bool
	once                      sync.Once
}

func (n gatedPeerNet) SendPathEvidence(net.Conn, bool) string {
	if r := n.race; r != nil && r.armed.Load() && !r.recovered.Load() {
		return "stale"
	}
	return rpc.LinkPathDirect
}

func (n gatedPeerNet) ProbePath(ctx context.Context, _ net.Conn, _ bool) string {
	r := n.race
	if r == nil || !r.armed.Load() {
		return rpc.LinkPathDirect
	}
	if r.probes.Add(1) != 1 {
		return rpc.LinkPathUnknown
	}
	deadline, _ := ctx.Deadline()
	r.left.Store(int64(time.Until(deadline)))
	close(r.peer)
	select {
	case <-r.lan:
		r.overlap.Store(ctx.Err() == nil)
	case <-ctx.Done():
		return rpc.LinkPathUnknown
	}
	switch r.mode {
	case "relay-stale-direct":
		r.recovered.Store(true)
		return rpc.LinkPathDirect
	case "relay-stale-derp":
		return rpc.LinkPathDERP
	default:
		<-ctx.Done()
		return rpc.LinkPathDirect
	}
}

func (n gatedPeerNet) Dial(ctx context.Context, addr string) (net.Conn, error) {
	c, err := n.deviceInfoTestTransport.Dial(ctx, addr)
	if err != nil {
		return nil, err
	}
	return gatedPeerConn{c, n}, nil
}

type gatedPeerConn struct {
	net.Conn
	gate gatedPeerNet
}

func (c gatedPeerConn) Write(p []byte) (int, error) {
	if c.gate.hold.Load() {
		<-c.gate.release
	}
	return c.Conn.Write(p)
}

// Simulate a silent path loss without sending a TCP close to the sender.
type silentLANConn struct {
	net.Conn
	silent *atomic.Bool
	race   *pathRace
}

func (c silentLANConn) Write(p []byte) (int, error) {
	if c.silent.Load() {
		if r := c.race; r != nil {
			r.once.Do(func() { close(r.lan) })
			if r.mode == "relay-stale-direct" {
				// The socket stays healthy. Deliver the delayed reply only after P2P wins.
				select {
				case <-r.resumeLAN:
					n, err := c.Conn.Write(p)
					r.replied.Store(err == nil)
					return n, err
				case <-time.After(2 * time.Second):
					return 0, net.ErrClosed
				}
			}
			if r.mode == "relay-stale-lost" {
				// A local writer error alone can leave the sender waiting until
				// its deadline. Close the socket so the sender observes loss.
				_ = c.Close()
				return 0, net.ErrClosed
			}
			if r.mode == "relay-stale-lan" {
				select {
				case <-r.peer:
					return c.Conn.Write(p)
				case <-time.After(time.Second):
				}
			}
		}
		return len(p), nil
	}
	return c.Conn.Write(p)
}

// lossLab uses the same approved LAN socket, authenticated peer sessions
// and HTTP relay for the healthy control and the single targeted send.
type lossLab struct {
	logPath  string
	race     *pathRace
	hold     atomic.Bool
	resume   func()
	networks [2]*deviceInfoTestTransport
	creates  atomic.Int32
	first    chan time.Time
}

func (l *lossLab) start(t *testing.T, withRelay bool) (a, b node) {
	t.Helper()
	release := make(chan struct{})
	if l.race != nil && l.race.mode == "relay-stale-direct" {
		l.race.resumeLAN = make(chan struct{})
	}
	l.resume = sync.OnceFunc(func() { l.hold.Store(false); close(release) })
	t.Cleanup(l.resume)
	var url string
	if withRelay {
		l.first = make(chan time.Time, 1)
		relay := relayserver.New(relayserver.Config{MaxTransferBytes: 10 << 20})
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/transfers") && l.creates.Add(1) == 1 {
				l.first <- time.Now()
			}
			relay.ServeHTTP(w, r)
		}))
		t.Cleanup(func() { relay.Close(); ts.Close() })
		url = ts.URL
	}
	logFile, err := os.CreateTemp(t.TempDir(), "route-*.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = logFile.Close() })
	l.logPath = logFile.Name()
	for i, target := range []*node{&a, &b} {
		l.networks[i] = newDeviceInfoTestTransport(t)
		*target = newContentNode(t, func(o *Options) {
			if i == 0 {
				if withRelay {
					o.Audit = &api.AuditOptions{Enabled: true}
				}
				o.Logger = slog.New(slog.NewJSONHandler(logFile, nil))
			}
			if withRelay {
				o.Settings = DefaultSettings()
				o.Settings.Sync.Relay = api.RelaySyncSettings{Enabled: true, URL: url, MaxBytes: 10 << 20}
			}
			tr := gatedPeerNet{l.networks[i], &l.hold, release, l.race}
			o.Plugins = []api.PluginInstance{{Builtin: true, Plugin: tailcat.NewOn(tr)}}
		})
		start(t, *target)
	}
	return
}

func (l *lossLab) exercise(ctx context.Context, t *testing.T, a, b node, mode string, silent *atomic.Bool) {
	t.Helper()
	peer := selfID(b.e)
	lanUp := func() bool { return a.e.deliv.Nearby.Connected(string(peer)) }
	eventually(t, "LAN primary", lanUp)
	if l.first != nil {
		eventually(t, "authenticated Relay route", func() bool {
			ds, err := a.e.ListDevices(ctx)
			if err != nil || len(ds) != 1 {
				return false
			}
			for _, binding := range ds[0].Bindings {
				if binding.RelayRouteReady {
					return true
				}
			}
			return false
		})
	}
	l.hold.Store(true)
	healthy := sendText(t, a, b, "healthy LAN")
	if len(healthy.Targets) != 1 || healthy.Targets[0].TransportRoute != api.RouteLANDirect || healthy.Outcome != api.OutcomeSuccess || l.creates.Load() != 0 {
		t.Fatal("healthy LAN did not deliver exclusively")
	}
	waitReceived(t, b.e, 1)
	if mode != "relay-stalled" {
		l.resume()
	}
	switch mode {
	case "relay-offline":
		for _, tr := range l.networks {
			tr.SetBlocked(true)
		}
		eventually(t, "P2P unavailable on both peers", func() bool { return !linked(a, b) && !linked(b, a) })
	case "relay-only":
		updateSettings(t, a.e, func(s *Settings) { s.Sync.TransportPolicy = api.TransportPolicy{Enabled: true, Cloud: true} })
	default:
		if !connected(a, b) {
			t.Fatal("missing live P2P session before loss")
		}
	}
	if mode != "relay-only" && !lanUp() {
		t.Fatal("LAN already disconnected before silent loss")
	}
	if l.race != nil {
		l.race.armed.Store(true)
	}
	silent.Store(true)
	const body = "first send after loss"
	h := importText(t, a.e, body)
	defer func() { _ = a.e.ReleaseContent(bg, h.LeaseID) }()
	if mode == "relay-stalled" {
		// Keep P2P live but slower than the entire LAN budget. A late
		// response must not cause a second delivery after Relay takes over.
		resume := time.AfterFunc(800*time.Millisecond, l.resume)
		defer resume.Stop()
	}
	begin := time.Now()
	r, err := a.e.CommitContent(ctx, api.CommitRequest{RequestID: "silent-send", LeaseID: h.LeaseID, DeviceIDs: []api.DeviceID{peer}})
	requireDisposition(t, r, err, api.SyncQueued)
	evidence := map[string]any{"first_route": api.RouteLANDirect}
	defer func() {
		evidence["creates"] = l.creates.Load()
		evidence["received"] = len(received(b.e))
		evidence["passed"] = !t.Failed()
		writeReceiveE2EReceipt(t, "lan-"+mode+".json", evidence)
	}()
	op := waitSend(t, a.e, r.OperationID)
	elapsed := time.Since(begin)
	if mode == "relay-stale-direct" {
		close(l.race.resumeLAN)
		eventually(t, "delayed LAN reply", l.race.replied.Load)
		if !lanUp() {
			t.Fatal("faster P2P retired a healthy LAN connection")
		}
		evidence["lan_still_connected"] = true
	}
	l.resume()
	var first time.Duration
	select {
	case at := <-l.first:
		first = at.Sub(begin)
	default:
	}
	if op.HistoryID != r.HistoryID || len(op.Targets) != 1 || op.Targets[0].TargetID != string(peer) {
		t.Fatal("fallback changed the target or history")
	}
	dst := op.Targets[0]
	l.checkLANLog(t, mode, dst.TransportRoute, evidence)
	if mode == "relay-stalled" {
		if err := a.e.FlushAudit(ctx); err != nil {
			t.Fatal(err)
		}
		traces, err := a.e.ListAuditTraces(ctx, api.AuditListQuery{HistoryID: string(r.HistoryID)})
		if err != nil || len(traces.Traces) != 1 {
			t.Fatal("missing fallback trace")
		}
		detail, ok, err := a.e.GetAuditTrace(ctx, traces.Traces[0].TraceID)
		if err != nil || !ok || len(detail.Attempts) != 1 || len(detail.Attempts[0].Targets) != 1 {
			t.Fatal("missing fallback target")
		}
		target := detail.Attempts[0].Targets[0]
		if target.BackendID != api.LANInstance || target.ReasonCode != "relay_unconfirmed" || target.RelayOutcome != "relay_stored" {
			t.Fatal("fallback changed receipt evidence")
		}
		for _, step := range detail.Steps {
			if step.Type == "sync.target_route" && step.Meta != nil && step.Meta.Route == "relay" && step.Meta.BackendID == target.BackendID && step.Meta.TargetID == target.TargetID && step.AttemptID == detail.Attempts[0].AttemptID {
				evidence["fallback_reason"] = step.ReasonCode
			}
		}
		if evidence["fallback_reason"] != "timeout" {
			t.Fatal("missing LAN timeout on Relay route")
		}
	}
	evidence["next_route"], evidence["receipt"], evidence["state"] = dst.TransportRoute, dst.ReceiptStage, dst.State
	evidence["elapsed_ms"], evidence["first_upload_ms"] = elapsed.Milliseconds(), first.Milliseconds()
	t.Logf("route=%s receipt=%s first_upload=%s elapsed=%s", dst.TransportRoute, dst.ReceiptStage, first, elapsed)
	wantRoute, wantReceipt, wantCreates := api.RouteRelay, api.ReceiptStageRelayStored, int32(1)
	if mode == "silent" || mode == "relay-direct" || mode == "relay-stale-direct" {
		wantRoute, wantReceipt, wantCreates = api.RouteP2P, api.ReceiptStageRemoteReceived, 0
	}
	if mode == "relay-stale-lan" {
		wantRoute, wantReceipt, wantCreates = api.RouteLANDirect, api.ReceiptStageRemoteReceived, 0
	}
	if race := l.race; race != nil {
		left := time.Duration(race.left.Load())
		evidence["path_probes"], evidence["concurrent"], evidence["remaining_us"] = race.probes.Load(), race.overlap.Load(), left.Microseconds()
		t.Logf("path_probes=%d concurrent=%t remaining=%s", race.probes.Load(), race.overlap.Load(), left)
		if race.probes.Load() != 1 || !race.overlap.Load() || left <= 0 || left > 100*time.Millisecond {
			t.Error("expected one active P2P path check concurrent with LAN within 100 ms")
		}
		// Allow local queue and HTTP overhead, but never two serial windows.
		if wantRoute == api.RouteRelay && (first < 90*time.Millisecond || first >= 190*time.Millisecond) {
			t.Errorf("Relay create outside shared preference window and local setup allowance: %s", first)
		}
	}
	if dst.TransportRoute != wantRoute || dst.State != api.TargetSent || dst.ReceiptStage != wantReceipt {
		t.Errorf("expected %s with %s, got %s with %s", wantRoute, wantReceipt, dst.TransportRoute, dst.ReceiptStage)
	}
	rows := waitReceived(t, b.e, 2)
	found := 0
	for _, row := range rows {
		if row.PeerID != selfID(a.e) || row.HistoryID == "" {
			t.Fatal("unexpected receiver origin or missing history")
		}
		ret, err := b.e.RetainHistoryContent(ctx, row.HistoryID)
		if err != nil || len(ret.Content.Parts) != 1 {
			t.Fatal("missing received text")
		}
		t.Cleanup(func() { _ = b.e.ReleaseContent(bg, ret.LeaseID) })
		reader, err := b.e.ReadContent(ctx, ret.LeaseID, ret.Content.Parts[0].ID)
		if err != nil {
			t.Fatal("open received text")
		}
		data, err := io.ReadAll(reader)
		_ = reader.Close()
		if err != nil {
			t.Fatal("read received text")
		}
		if string(data) == body {
			found++
		}
	}
	if found != 1 {
		t.Fatal("expected exactly one matching received body")
	}
	// Let a late P2P reply and the LAN deadline pass before counting effects.
	if l.first != nil {
		time.Sleep(600 * time.Millisecond)
	}
	if len(received(b.e)) != 2 {
		t.Fatal("unexpected extra delivery")
	}
	if got := l.creates.Load(); got != wantCreates {
		t.Errorf("expected %d Relay creates, got %d", wantCreates, got)
	}
	if wantRoute == api.RouteRelay {
		if first >= 350*time.Millisecond {
			t.Fatal("ready Relay exceeded the direct preference and local setup budget")
		}
	} else if elapsed >= 500*time.Millisecond {
		t.Fatal("ready loopback peer waited for the LAN timeout")
	}
}

// Compare the diagnostic with the controlled probe order and the actual
// route. The first send on this same session always selects healthy LAN.
func (l *lossLab) checkLANLog(t *testing.T, mode string, route api.TransportRoute, evidence map[string]any) {
	t.Helper()
	data, err := os.ReadFile(l.logPath)
	if err != nil {
		t.Fatal(err)
	}
	type decision struct {
		Msg, Stage string
		Route      api.TransportRoute
		Result     string `json:"lan_result"`
		MS         string `json:"lan_ms"`
		Network    string `json:"lan_network_ms"`
		DBWait     string `json:"lan_db_wait_ms"`
		Auth       string `json:"lan_auth_ms"`
		Fallback   string `json:"fallback_ms"`
	}
	var routes []decision
	for line := range strings.SplitSeq(strings.TrimSpace(string(data)), "\n") {
		var rec decision
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatal("invalid log record")
		}
		if rec.Msg == "sync.peer_send" && rec.Stage == "route" {
			routes = append(routes, rec)
		}
	}
	if len(routes) != 2 {
		t.Fatalf("expected two route records, got %d", len(routes))
	}
	first, second := routes[0], routes[1]
	t.Logf("control=%s result=%s lan_ms=%s", first.Result, second.Result, second.MS)
	evidence["lan_result"], evidence["lan_ms"] = second.Result, second.MS
	evidence["control_network_ms"], evidence["control_db_wait_ms"], evidence["control_auth_ms"] = first.Network, first.DBWait, first.Auth
	if second.Fallback != "" {
		evidence["fallback_ms"] = second.Fallback
	}
	phases := []string{first.Network, first.DBWait, first.Auth}
	if mode == "relay-stalled" {
		phases = append(phases, second.Network, second.Fallback)
	}
	for _, value := range phases {
		if _, err := strconv.ParseUint(value, 10, 64); err != nil {
			t.Errorf("missing or invalid LAN timing in %s", mode)
		}
	}
	if first.Fallback != "" || mode == "relay-stalled" && (second.Auth != "" || second.DBWait != "") {
		t.Error("unexpected timing for a skipped phase")
	}
	if first.Route != api.RouteLANDirect || first.Result != "connected" {
		t.Error("missing successful LAN probe")
	}
	if _, err := strconv.ParseUint(first.MS, 10, 64); err != nil {
		t.Error("invalid successful probe duration")
	}
	ms, err := strconv.ParseUint(second.MS, 10, 64)
	if err != nil || second.Route != route {
		t.Fatal("missing duration or wrong selected route")
	}
	want := "probe_timeout"
	switch mode {
	case "relay-only":
		want = "disabled"
	case "silent", "relay-direct", "relay-stale-direct":
		want = "peer_faster"
	case "relay-stale-lan":
		want = "connected"
	case "relay-stale-lost":
		want = "connection_lost"
	}
	if second.Result != want || want == "probe_timeout" && ms < 90 {
		t.Fatalf("expected %s with a measured LAN duration", want)
	}
}

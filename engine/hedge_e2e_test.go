package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tailscale/tailcat"
	"tailscale.com/derp/derpserver"
	"tailscale.com/tailcfg"
	"tailscale.com/types/key"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/delivery"

	tcplugin "github.com/uniclipboard/unic/internal/plugins/tailcat"
	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/relayserver"
	"github.com/uniclipboard/unic/internal/tcnet"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

var labDialBlocked atomic.Bool

type labNet struct {
	*tcnet.Transport
	dial       bool
	prestarted bool
}

func (t labNet) Start() error {
	if t.prestarted {
		return nil
	}
	return t.Transport.Start()
}

func (t labNet) Dial(ctx context.Context, addr string) (net.Conn, error) {
	if !t.dial || labDialBlocked.Load() {
		return nil, errors.New("fixture dial gate closed")
	}
	bounded, stop := context.WithTimeout(ctx, 850*time.Millisecond)
	defer stop()
	c, err := t.Transport.Dial(bounded, addr)
	if err != nil {
		return nil, err
	}
	return newLabConn(c), nil
}

func (t labNet) Listen(ctx context.Context) (net.Listener, error) {
	l, err := t.Transport.Listen(ctx)
	if err != nil {
		return nil, err
	}
	return labListener{l}, nil
}

// Path selects the direct-P2P branch for the sessions under fault injection.
// The underlying Tailcat transport still uses the fixture's local DERP server.
func (labNet) Path(net.Conn, bool) string { return "direct" }

// Dispatch reads passive evidence directly. The embedded transport cannot
// classify a labConn wrapper, so use the same controlled path as Path.
func (t labNet) SendPathEvidence(conn net.Conn, outgoing bool) string {
	return t.Path(conn, outgoing)
}

func (t labNet) ProbePath(ctx context.Context, conn net.Conn, outgoing bool) string {
	if p := phaseActive.Load(); p != nil && p.scenario == "phase2_high_rtt" {
		p.mu.Lock()
		p.continuation.PathProbes++
		p.mu.Unlock()
		return "derp"
	}
	return t.Transport.ProbePath(ctx, conn, outgoing)
}

type labListener struct{ net.Listener }

func (l labListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return newLabConn(c), nil
}

type labConn struct {
	net.Conn
	closed        chan struct{}
	once          sync.Once
	body          int64
	framed        bool
	nextBodyWrite time.Time
	continuation  phase2Body
}

func newLabConn(c net.Conn) *labConn {
	return &labConn{Conn: c, closed: make(chan struct{})}
}
func (c *labConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return c.Conn.Close()
}

func labFixture(mime string) []byte {
	if mime == MimeText {
		return []byte("0042 fixed short text fixture. The two routes must reconstruct these bytes exactly.")
	}
	im := image.NewNRGBA(image.Rect(0, 0, 72, 72))
	gen := rand.New(rand.NewPCG(42, 7))
	for i := 0; i < len(im.Pix); i += 4 {
		v := gen.Uint32()
		im.Pix[i], im.Pix[i+1], im.Pix[i+2], im.Pix[i+3] = byte(v), byte(v>>8), byte(v>>16), 255
	}
	var out bytes.Buffer
	if err := png.Encode(&out, im); err != nil {
		panic(err)
	}
	return out.Bytes()
}

type labProcess struct {
	pid  int
	stop func()
	ID   string
	enc  *json.Encoder
	dec  *json.Decoder
}

func (p labProcess) ask(t *testing.T, c labCommand) labReply {
	t.Helper()
	labMust(t, p.enc.Encode(c))
	var result labReply
	if err := p.dec.Decode(&result); err != nil {
		t.Fatalf("decode node response for %s: %v", c.Action, err)
	}
	return result
}

func labStart(t *testing.T, dir, relayURL string, region *tailcfg.DERPRegion, relayEnv ...string) (labProcess, key.NodePublic) {
	t.Helper()
	transportDir := filepath.Join(dir, "transport")
	labMust(t, os.MkdirAll(transportDir, 0o700))
	credentialsPath := filepath.Join(transportDir, "tailcat.json")
	sk := key.NewNode()
	var restart bool
	if previous, err := os.ReadFile(credentialsPath); err == nil {
		restart = true
		var saved struct {
			Server string `json:"server_key"`
			Client string `json:"client_key"`
			PSK    string `json:"psk"`
		}
		labMust(t, json.Unmarshal(previous, &saved))
		labMust(t, sk.UnmarshalText([]byte(saved.Server)))
		var psk tailcat.PresharedKey
		labMust(t, psk.UnmarshalText([]byte(saved.PSK)))
		ci := tailcat.ConnInfo{ServerPublic: tailcat.NodePublic{NodePublic: sk.Public()}, PresharedKey: psk, Region: []*tailcfg.DERPRegion{region}}
		data, err := json.Marshal(map[string]any{"version": 1, "server_key": saved.Server, "client_key": saved.Client, "psk": saved.PSK, "addr": string(ci.Addr())})
		labMust(t, err)
		labMust(t, os.WriteFile(credentialsPath, data, 0o600))
	} else {
		if !errors.Is(err, os.ErrNotExist) {
			labMust(t, err)
		}
		ck, psk := key.NewNode(), tailcat.NewPresharedKey()
		st, _ := sk.MarshalText()
		ct, _ := ck.MarshalText()
		pt, _ := psk.MarshalText()
		ci := tailcat.ConnInfo{ServerPublic: tailcat.NodePublic{NodePublic: sk.Public()}, PresharedKey: psk, Region: []*tailcfg.DERPRegion{region}}
		credentials, err := json.Marshal(map[string]any{"version": 1, "server_key": string(st), "client_key": string(ct), "psk": string(pt), "addr": string(ci.Addr())})
		labMust(t, err)
		labMust(t, os.WriteFile(credentialsPath, credentials, 0o600))
	}
	executable, err := os.Executable()
	labMust(t, err)
	cmd := exec.Command(executable, "-test.run=^TestPhase1EngineNode$")
	cmd.Env = []string{"IN_TS_TEST=true", "TS_DEBUG_NEVER_DIRECT_UDP=true", "HOME=" + dir, "UNIC_0042_NODE=" + dir, "UNIC_0042_RELAY=" + relayURL, "UNIC_0042_LEGACY=" + os.Getenv("UNIC_0042_LEGACY"), "UNIC_0042_NO_RELAY=" + os.Getenv("UNIC_0042_NO_RELAY")}
	cmd.Env = append(cmd.Env, relayEnv...)
	if restart {
		cmd.Env = append(cmd.Env, "UNIC_0042_RESTART_NODE=1")
	}
	stdin, err := cmd.StdinPipe()
	labMust(t, err)
	stdout, err := cmd.StdoutPipe()
	labMust(t, err)
	cmd.Stderr = io.Discard
	if os.Getenv("UNIC_0042_PHASE2_RESULTS") != "" || os.Getenv("UNIC_0042_LATENCY_RESULTS") != "" {
		cmd.Stderr = os.Stderr
	}
	labMust(t, cmd.Start())
	dec := json.NewDecoder(stdout)
	stop := sync.OnceFunc(func() {
		_ = stdin.Close()
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("node process exit: %v", err)
			}
		case <-time.After(4 * time.Second):
			_ = cmd.Process.Kill()
			t.Errorf("node did not stop on EOF, process wait returned %v", <-done)
		}
	})
	t.Cleanup(stop)
	var start labReply
	labMust(t, dec.Decode(&start))
	return labProcess{ID: start.ID, enc: json.NewEncoder(stdin), dec: dec, pid: cmd.Process.Pid, stop: stop}, sk.Public()
}

func labMust(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type phaseProbe struct {
	scenario                      string
	release                       chan struct{}
	mu                            sync.Mutex
	conn                          *labConn
	sendDone                      <-chan struct{}
	ackDropped, queries, progress int
	worker                        workerWire
	lateCreate                    func()
	continuation                  phase2Wire
}

var phaseActive atomic.Pointer[phaseProbe]

type phaseSender struct{ *tcplugin.Plugin }

func (s phaseSender) Send(ctx context.Context, msg rpc.Send, src plugin.SendSource) (rpc.SendResult, error) {
	if probe := phaseActive.Load(); probe != nil {
		probe.mu.Lock()
		probe.sendDone = ctx.Done()
		probe.mu.Unlock()
	}
	return s.Plugin.Send(ctx, msg, src)
}

// Let the receiver admit the real header. Pause before the first body frame
// so a cancelled sender can still write ClipFrameCancel on the same session.
func (c *labConn) writeClipHeader(probe *phaseProbe, m wire.Clip, p []byte) (int, error) {
	probe.mu.Lock()
	probe.conn = c
	done := probe.sendDone
	probe.mu.Unlock()
	c.framed = m.Framed
	c.nextBodyWrite = time.Time{}
	for _, part := range m.Parts {
		c.body += part.BodySize()
	}
	if probe.scenario == "conflicting_view" {
		m.TS++
		if err := wire.NewConn(c.Conn).WriteJSON(m); err != nil {
			return 0, err
		}
	} else if n, err := c.Conn.Write(p); err != nil || n != len(p) {
		return n, err
	}
	switch probe.scenario {
	case "healthy", "replace_receipt", "restart_receipt":
	default:
		if !workerProgressCase(probe.scenario) {
			select {
			case <-probe.release:
			case <-done:
			case <-c.closed:
				return len(p), net.ErrClosed
			}
		}
	}
	return len(p), nil
}

func (c *labConn) Write(p []byte) (int, error) {
	probe := phaseActive.Load()
	if probe == nil {
		return c.Conn.Write(p)
	}
	if strings.HasPrefix(probe.scenario, "phase2_") {
		return c.writePhase2(probe, p)
	}
	if c.body > 0 {
		if c.framed && len(p) == 4 && binary.BigEndian.Uint32(p) == wire.ClipFrameCancel {
			c.body = 0
			return c.Conn.Write(p)
		}
		write := c.Conn.Write
		if workerProgressCase(probe.scenario) {
			write = c.writePacedPNG
		}
		n, err := write(p)
		payload := n
		if c.framed {
			payload = max(0, n-4)
		}
		c.body -= int64(payload)
		probe.mu.Lock()
		probe.worker.P2PBodyBytes += int64(payload)
		probe.mu.Unlock()
		return n, err
	}
	if len(p) >= 4 && int(binary.BigEndian.Uint32(p)) == len(p)-4 {
		var frame struct {
			wire.Clip
			State    string
			Status   string
			Consumed int64
		}
		if json.Unmarshal(p[4:], &frame) == nil {
			if frame.T == "clip" {
				return c.writeClipHeader(probe, frame.Clip, p)
			}
			probe.mu.Lock()
			switch frame.T {
			case "clip_ack":
				if (probe.scenario == "replace_receipt" || probe.scenario == "restart_receipt" || probe.scenario == "duplicate_replay") && frame.Status == "received" {
					probe.ackDropped++
					probe.mu.Unlock()
					return len(p), nil
				}
			case wire.HedgeControlType:
				if frame.State == "query" {
					probe.queries++
				}
				if frame.State == "progress" {
					probe.progress++
					if workerProgressCase(probe.scenario) {
						probe.worker.PNGProgress = append(probe.worker.PNGProgress,
							workerProgressSample{At: time.Now().UnixNano(), Consumed: frame.Consumed})
						if probe.scenario == "png_progress_missing" {
							probe.mu.Unlock()
							return len(p), nil
						}
					}
				}
			}
			probe.mu.Unlock()
		}
	}
	return c.Conn.Write(p)
}

// Pace the body before the real socket. Every receiver offset still comes
// from bytes consumed by the production read path.
func (c *labConn) writePacedPNG(p []byte) (int, error) {
	const stride = 1024
	const interval = 120 * time.Millisecond
	written := 0
	for len(p) > 0 {
		if delay := time.Until(c.nextBodyWrite); delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-timer.C:
			case <-c.closed:
				timer.Stop()
				return written, net.ErrClosed
			}
		}
		size := min(stride, len(p))
		n, err := c.Conn.Write(p[:size])
		written += n
		if err != nil {
			return written, err
		}
		if n != size {
			return written, io.ErrShortWrite
		}
		p = p[n:]
		c.nextBodyWrite = time.Now().Add(interval)
	}
	return written, nil
}

type labCommand struct {
	Action   string
	Peer     string
	Scenario string
	MIME     string
	FileSize int
}

type labReply struct {
	ID, Ticket, Connection                         string
	Operation                                      api.OperationID
	Worker                                         workerWire
	Ready, RelayReady                              bool
	Target                                         api.TargetState
	Receipt                                        api.ReceiptStage
	Route                                          api.TransportRoute
	Code                                           api.Code
	Start, End                                     int64
	LatencyMs                                      int64
	History                                        int
	Hash                                           string
	Claims, Assemblies, Pending, SendWorkers, Temp int
	AckDropped, Queries, Progress                  int
	Continuation                                   *phase2Wire               `json:",omitempty"`
	ReceiveAudit                                   *api.AuditReceiveTransfer `json:",omitempty"`
}

type legacyTailcat struct{ *tcplugin.Plugin }

func (*legacyTailcat) SetHedgeHandler(func(string, string, wire.HedgeControl)) {}

func TestPhase1EngineNode(t *testing.T) {
	dir := os.Getenv("UNIC_0042_NODE")
	if dir == "" {
		t.Skip("run via TestPhase1EngineE2E")
	}
	ctx := context.Background()
	tr, err := tcnet.New(filepath.Join(dir, "transport"), func(string, ...any) {})
	labMust(t, err)
	sender := filepath.Base(dir) == "node-a"
	prestarted := os.Getenv("UNIC_0042_RESTART_NODE") != ""
	if prestarted {
		labMust(t, tr.Start())
	}
	builtin := tcplugin.NewOn(labNet{Transport: tr, dial: sender, prestarted: prestarted})
	instance := api.PluginInstance{Plugin: builtin, Builtin: true}
	if sender && os.Getenv("UNIC_0042_PHASE2_NODE") == "" {
		instance.Plugin = phaseSender{builtin}
	}
	if !sender && os.Getenv("UNIC_0042_LEGACY") != "" {
		instance.Plugin = &legacyTailcat{builtin}
	}
	settings := DefaultSettings()
	settings.Sync.LanDirect.Enabled = false
	var cli *relayclient.Client
	if !sender || os.Getenv("UNIC_0042_NO_RELAY") == "" {
		base := http.DefaultTransport.(*http.Transport).Clone()
		base.Proxy = nil
		defer base.CloseIdleConnections()
		client := &http.Client{Transport: base}
		control := client
		if os.Getenv("UNIC_0042_PHASE2_TIMEOUT") != "" {
			control = &http.Client{Transport: base, Timeout: 250 * time.Millisecond}
		}
		cfg := relayclient.Config{BaseURL: os.Getenv("UNIC_0042_RELAY"), HTTPClient: control, SSEClient: client, StorageClient: client}
		if ready := os.Getenv("UNIC_0042_WORKER_NODE"); ready != "" {
			cfg, err = workerRelayConfig(base, ready, os.Getenv("UNIC_0042_WORKER_KEY_FILE"))
			labMust(t, err)
			phaseActive.Store(&phaseProbe{release: make(chan struct{})})
		}
		cli, err = relayclient.New(cfg)
		labMust(t, err)
		settings.Sync.Relay = api.RelaySyncSettings{Enabled: true, URL: cli.Origin(), MaxBytes: 1 << 20}
		if os.Getenv("UNIC_0042_PHASE2_NODE") != "" {
			settings.Sync.Relay.MaxBytes = phase2RelayLimit
		}
	}
	e, err := New(ctx, Options{Audit: &api.AuditOptions{Enabled: true}, DataDir: dir, Settings: settings, HostCapabilities: api.HostCapabilities{Observe: api.AbilityAvailable}, relayClient: cli, Plugins: []api.PluginInstance{instance}})
	labMust(t, err)
	defer func() { labMust(t, e.Close(ctx)) }()
	labMust(t, e.Start(ctx))
	state, err := e.GetState(ctx)
	labMust(t, err)
	enc, dec := json.NewEncoder(os.Stdout), json.NewDecoder(os.Stdin)
	labMust(t, enc.Encode(labReply{ID: string(state.Self.ID)}))
	var send chan labReply
	for {
		var cmd labCommand
		err := dec.Decode(&cmd)
		if errors.Is(err, io.EOF) {
			return
		}
		labMust(t, err)
		var answer labReply
		switch cmd.Action {
		case "ticket":
			if ticket, err := e.ExportPairingTicket(ctx); err == nil {
				answer.Ticket = ticket.Ticket
			}
		case "join":
			_, err := e.JoinByTicket(ctx, api.JoinTicketRequest{RequestID: "0042-phase1-pair", Ticket: cmd.Peer})
			labMust(t, err)
		case "ready":
			devices, err := e.ListDevices(ctx)
			labMust(t, err)
			for _, d := range devices {
				if d.ID != cmd.Peer || len(d.Bindings) != 1 {
					continue
				}
				bd := d.Bindings[0]
				if bd.State == "pending" {
					_, _ = e.ApproveDevice(ctx, api.ApproveDeviceRequest{ID: d.ID, ExpectedRevision: d.Revision, ExpectedFingerprint: d.Fingerprint,
						Bindings: []api.BindingRequest{{ID: bd.ID, ExpectedRevision: bd.Revision}}})
				}
				answer.Ready = bd.State == "authorized" && bd.Connection == api.Connected
				answer.RelayReady = bd.RelayRouteReady
			}
			for _, b := range e.deliv.PeerProcs() {
				for _, s := range b.LiveTargets() {
					if s.Peer == cmd.Peer {
						answer.Connection = s.Connection
					}
				}
			}
			if p := phaseActive.Load(); p != nil {
				p.mu.Lock()
				answer.Worker = p.worker
				p.mu.Unlock()
			}
		case "arm":
			phaseActive.Store(&phaseProbe{scenario: cmd.Scenario, release: make(chan struct{})})
		case "send":
			send = make(chan labReply, 1)
			go func() { defer close(send); send <- phaseSend(t, e, cmd) }()
		case "end":
			answer = <-send
		case "poll_end":
			select {
			case result, ok := <-send:
				answer = result
				answer.Ready = ok
			default:
			}
		case "send_status":
			answer.Ready = phaseSendStatus(ctx, e, api.OperationID(cmd.Peer), &answer)
		case "snapshot":
			answer = phaseSnapshot(t, e)
		case "audit_receive":
			answer.ReceiveAudit = phaseReceiveAudit(ctx, t, e)
		case "unblock":
			close(phaseActive.Load().release)
		case "forward_held_create":
			p := phaseActive.Load()
			p.mu.Lock()
			forward := p.lateCreate
			p.lateCreate = nil
			p.mu.Unlock()
			if forward != nil {
				forward()
				answer.Ready = true
			}
		case "close_clip":
			probe := phaseActive.Load()
			probe.mu.Lock()
			c := probe.conn
			probe.mu.Unlock()
			if c != nil {
				_ = c.Close()
				answer.Ready = true
			}
		case "hold_dial", "resume_dial":
			labDialBlocked.Store(cmd.Action == "hold_dial")
		case "pause_binding", "resume_binding":
			devices, err := e.ListDevices(ctx)
			labMust(t, err)
			for _, device := range devices {
				if device.ID == cmd.Peer && len(device.Bindings) == 1 {
					bd := device.Bindings[0]
					_, err = e.SetBindingSync(ctx, api.SetBindingSyncRequest{ID: bd.ID, ExpectedRevision: bd.Revision, Enabled: cmd.Action == "resume_binding"})
					labMust(t, err)
					answer.Ready = true
				}
			}
		case "wake":
			for _, b := range e.deliv.PeerProcs() {
				b.WakePeer(cmd.Peer)
			}
		case "probe_peer":
			for _, b := range e.deliv.PeerProcs() {
				statuses, _, err := b.ProbePeers(ctx, []string{cmd.Peer})
				labMust(t, err)
				if len(statuses) == 1 {
					answer.LatencyMs = statuses[0].LatencyMs
				}
			}
		case "discard":
			e.rt.Lock()
			id := e.recv.ActiveDiscardableReceiveLocked()
			e.rt.Unlock()
			if id != "" {
				answer.Ready = e.DiscardReceive(ctx, id) == nil
			}
		default:
			t.Fatal("unknown phase 1 fixture command")
		}
		labMust(t, enc.Encode(answer))
	}
}

func phaseReceiveAudit(ctx context.Context, t *testing.T, e *Engine) *api.AuditReceiveTransfer {
	t.Helper()
	labMust(t, e.FlushAudit(ctx))
	query := api.AuditListQuery{Origin: "remote"}
	page, err := e.ListAuditTraces(ctx, query)
	labMust(t, err)
	expected := 1
	if probe := phaseActive.Load(); probe != nil && (probe.scenario == "phase2_sustained" || probe.scenario == "phase2_slow_relay") {
		expected++
	}
	if len(page.Traces) != expected {
		t.Fatalf("expected %d remote audit traces, got %d", expected, len(page.Traces))
	}
	query.TraceID = page.Traces[0].TraceID
	detail, found, err := e.GetAuditTrace(ctx, query.TraceID)
	labMust(t, err)
	if !found {
		t.Fatal("missing receive trace detail")
	}
	find := func(detail api.AuditTraceDetail) *api.AuditReceiveTransfer {
		for _, step := range detail.Steps {
			if step.Type == "receive.admitted" && step.Meta != nil {
				return step.Meta.ReceiveTransfer
			}
		}
		return nil
	}
	transfer := find(detail)
	for _, format := range []string{"jsonl", "csv"} {
		var output bytes.Buffer
		labMust(t, e.ExportAudit(ctx, format, query, &output))
		raw := output.Bytes()
		if format == "csv" {
			rows, err := csv.NewReader(&output).ReadAll()
			labMust(t, err)
			if len(rows) != 2 || len(rows[1]) < 7 || rows[0][6] != "detail_json" {
				t.Fatal("missing receive trace in CSV export")
			}
			raw = []byte(rows[1][6])
		}
		var exported api.AuditTraceDetail
		labMust(t, json.Unmarshal(raw, &exported))
		want, err := json.Marshal(transfer)
		labMust(t, err)
		got, err := json.Marshal(find(exported))
		labMust(t, err)
		if !bytes.Equal(want, got) {
			t.Fatalf("%s receive transfer evidence differs from the trace detail", format)
		}
	}
	return transfer
}

func phaseSend(t *testing.T, e *Engine, cmd labCommand) labReply {
	ctx := context.Background()
	var input api.ContentInput
	terminalBudget := delivery.HedgeDeadline + 5*time.Second
	switch {
	case phase2LatencyScenario(cmd.Scenario):
		data := phase2LatencyPNG()
		input = api.ContentInput{Representations: []api.RepresentationInput{{MIME: MimePNG, Size: int64(len(data)), Reader: bytes.NewReader(data)}}}
		terminalBudget = 45 * time.Second
	case cmd.FileSize > 0:
		data := phase2File(cmd.FileSize, cmd.Scenario)
		input = api.ContentInput{Files: []api.FileInput{{Name: "phase2.bin", Size: int64(len(data)), Reader: bytes.NewReader(data)}}}
	default:
		data := labFixture(cmd.MIME)
		input = api.ContentInput{Representations: []api.RepresentationInput{{MIME: cmd.MIME, Size: int64(len(data)), Reader: bytes.NewReader(data)}}}
	}
	lease, err := e.ImportContent(ctx, input)
	labMust(t, err)
	defer func() { _ = e.ReleaseContent(ctx, lease.LeaseID) }()
	out := labReply{Start: time.Now().UnixNano()}
	if cmd.Scenario == "phase2_warm_upload" {
		prior := state(t, e).Settings.Value.Sync.TransportPolicy
		updateSettings(t, e, func(s *Settings) { s.Sync.TransportPolicy = api.TransportPolicy{Enabled: true, Cloud: true} })
		defer updateSettings(t, e, func(s *Settings) { s.Sync.TransportPolicy = prior })
	}
	if cmd.Scenario == "automatic_relay_first" {
		_, err = e.ObserveClipboard(ctx, api.Observation{Epoch: "automatic", Mode: api.ObserveBaseline, Sequence: 1})
		labMust(t, err)
		obs, err := e.ObserveClipboard(ctx, api.Observation{Epoch: "automatic", Mode: api.ObserveChange, Sequence: 2, LeaseID: lease.LeaseID})
		labMust(t, err)
		if obs.Disposition != api.DispSubmitted {
			t.Fatal("expected a submitted observation")
		}
		out.Operation = obs.OperationID
	} else {
		res, err := e.CommitContent(ctx, api.CommitRequest{RequestID: api.RequestID(e.instanceID.Next()), LeaseID: lease.LeaseID})
		labMust(t, err)
		if res.SyncDisposition != api.SyncQueued {
			t.Fatal("fixture expected a queued target")
		}
		out.Operation = res.OperationID
	}
	labUntil(t, terminalBudget, "terminal send", func() bool {
		return phaseSendStatus(ctx, e, out.Operation, &out)
	})
	return out
}

func phaseSendStatus(ctx context.Context, e *Engine, id api.OperationID, out *labReply) bool {
	op, err := e.GetOperation(ctx, id)
	if err != nil || !op.Done() || len(op.Targets) != 1 {
		return false
	}
	target := op.Targets[0]
	out.Target, out.Receipt, out.Route = target.State, target.ReceiptStage, target.TransportRoute
	out.End = time.Now().UnixNano()
	if target.Error != nil {
		out.Code = target.Error.Code
	}
	return true
}

func phaseSnapshot(t *testing.T, e *Engine) labReply {
	ctx := context.Background()
	var out labReply
	e.rt.Lock()
	out.Claims, out.SendWorkers = e.recv.HedgeReceiveCountLocked(), e.deliv.OnlineRelaySendsLocked()
	e.rt.Unlock()
	if e.recv.HasActiveAssembly() {
		out.Assemblies = 1
	}
	out.Pending += e.recv.PendingCount()
	nodes, _ := os.ReadDir(e.recv.RecvDir())
	out.Temp = len(nodes)
	probe := phaseActive.Load()
	if probe != nil {
		probe.mu.Lock()
		out.AckDropped, out.Queries, out.Progress = probe.ackDropped, probe.queries, probe.progress
		out.Worker = probe.worker
		if strings.HasPrefix(probe.scenario, "phase2_") {
			snapshot := probe.continuation.snapshot()
			out.Continuation = &snapshot
		}
		probe.mu.Unlock()
		if probe.scenario == "phase2_resume" {
			ops, err := e.ListOperations(ctx)
			labMust(t, err)
			for _, op := range ops {
				if op.Receive != nil && op.Receive.State == api.ReceiveReceiving {
					out.Continuation.Receiving = &op.Receive.Progress
				}
			}
		}
	}
	list, err := e.ListHistory(ctx, api.ListHistoryRequest{Limit: 200})
	labMust(t, err)
	out.History = len(list.Items)
	if out.History > 0 {
		lease, err := e.RetainHistoryContent(ctx, list.Items[0].ID)
		labMust(t, err)
		defer func() { _ = e.ReleaseContent(ctx, lease.LeaseID) }()
		reader, err := e.ReadContent(ctx, lease.LeaseID, lease.Content.Parts[0].ID)
		labMust(t, err)
		defer func() { labMust(t, reader.Close()) }()
		h := sha256.New()
		_, err = io.Copy(h, reader)
		labMust(t, err)
		out.Hash = fmt.Sprintf("%x", h.Sum(nil))
	}
	return out
}

type phaseLedger struct {
	mu                                                                   sync.Mutex
	server                                                               *relayserver.Server
	scenario                                                             string
	nReserved, nLegacy, reserved, settled, released, putSeen, deleteSeen int64
	charges                                                              map[string]int64
	createExpired                                                        bool
	abortHTTP                                                            chan struct{}
	releasePUT                                                           chan struct{}
}

type phaseAccounting struct {
	ReservedCreates, LegacyCreates, Reserved, Settled, Released, PUTSeen, Deletes int64
	CreateExpired                                                                 bool
}

func (s *phaseLedger) accounting() phaseAccounting {
	s.mu.Lock()
	defer s.mu.Unlock()
	return phaseAccounting{s.nReserved, s.nLegacy, s.reserved, s.settled, s.released, s.putSeen, s.deleteSeen, s.createExpired}
}

func (s *phaseLedger) reset(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.scenario = name
	s.nReserved, s.nLegacy, s.reserved, s.settled, s.released, s.putSeen, s.deleteSeen = 0, 0, 0, 0, 0, 0, 0
	s.charges = map[string]int64{}
	s.createExpired = false
	s.releasePUT = make(chan struct{})
	s.abortHTTP = make(chan struct{})
}

func (s *phaseLedger) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	path := req.URL.Path
	s.mu.Lock()
	scenario, gate, abort := s.scenario, s.releasePUT, s.abortHTTP
	s.mu.Unlock()
	if req.Method == http.MethodPost && strings.HasSuffix(path, "/reserved-transfers") {
		s.mu.Lock()
		s.nReserved++
		s.mu.Unlock()
		status := map[string]int{"reject_403": 403, "reject_429": 429, "unsupported": 404}[scenario]
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		if scenario == "hedge_timeout" {
			_, _ = io.Copy(io.Discard, io.LimitReader(req.Body, 8192))
			select {
			case <-req.Context().Done():
				s.mu.Lock()
				s.createExpired = true
				s.mu.Unlock()
			case <-abort:
			}
			return
		}
		data, err := io.ReadAll(io.LimitReader(req.Body, 8192))
		var env relaycrypto.Envelope
		if err != nil || json.Unmarshal(data, &env) != nil || env.TotalChunks != 1 {
			w.WriteHeader(400)
			return
		}
		req = req.Clone(req.Context())
		req.URL.Path = strings.TrimSuffix(path, "reserved-transfers") + "transfers"
		req.Body = io.NopCloser(bytes.NewReader(data))
		capture := httptest.NewRecorder()
		s.server.ServeHTTP(capture, req)
		s.mu.Lock()
		if capture.Code == 200 || capture.Code == 201 {
			s.reserved += env.TotalCiphertextBytes
			s.charges[env.TransferID] = env.TotalCiphertextBytes
		}
		s.mu.Unlock()
		if scenario == "lost_create" && (capture.Code == 200 || capture.Code == 201) {
			select {
			case <-req.Context().Done():
			case <-abort:
			}
			return
		}
		phaseCopyHTTP(w, capture)
		return
	}
	if req.Method == http.MethodPost && strings.HasSuffix(path, "/transfers") {
		s.mu.Lock()
		s.nLegacy++
		s.mu.Unlock()
	}
	if req.Method == http.MethodPut && strings.HasPrefix(path, "/_s3/") {
		s.mu.Lock()
		s.putSeen++
		s.mu.Unlock()
		if scenario == "cancel_reservation" || scenario == "simultaneous" || scenario == "discard" || scenario == "duplicate_replay" || scenario == "pause_binding" {
			data, err := io.ReadAll(io.LimitReader(req.Body, 64<<10))
			if err != nil {
				return
			}
			req.Body = io.NopCloser(bytes.NewReader(data))
			select {
			case <-gate:
			case <-req.Context().Done():
				return
			case <-abort:
				return
			}
		}
	}
	_, transferPath, isTransfer := strings.Cut(path, "/transfers/")
	if isTransfer && (req.Method == http.MethodDelete || strings.HasSuffix(path, "/commit") || strings.HasSuffix(path, "/ack")) {
		capture := httptest.NewRecorder()
		s.server.ServeHTTP(capture, req)
		if capture.Code >= 200 && capture.Code < 300 {
			id, _, _ := strings.Cut(transferPath, "/")
			s.mu.Lock()
			if req.Method == http.MethodDelete {
				s.deleteSeen++
				if req.Header.Get(workerCancelHeader) == "1" {
					capture.Header().Set(workerCancelHeader, "1")
				}
			}
			if charge := s.charges[id]; charge > 0 {
				if strings.HasSuffix(path, "/commit") {
					s.settled += charge
				} else {
					s.released += charge
				}
				delete(s.charges, id)
			}
			s.mu.Unlock()
		}
		phaseCopyHTTP(w, capture)
		return
	}
	s.server.ServeHTTP(w, req)
}

func phaseCopyHTTP(w http.ResponseWriter, r *httptest.ResponseRecorder) {
	for key, value := range r.Header() {
		w.Header()[key] = value
	}
	w.WriteHeader(r.Code)
	_, _ = w.Write(r.Body.Bytes())
}

type phaseRow struct {
	Scenario, MIME                                                 string
	Sender, Receiver                                               labReply
	Ledger                                                         phaseAccounting
	HistoryDelta                                                   int
	OldSessionClosed, NewSessionAuthorized, Restarted, HadP2PClaim bool
	SessionContinued                                               bool
	ConflictRejected, BindingPaused                                bool
	Unexpected                                                     string
}

func phaseAwait(timeout time.Duration, check func() bool) bool {
	for end := time.Now().Add(timeout); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if check() {
			return true
		}
	}
	return false
}

func labUntil(t *testing.T, timeout time.Duration, label string, check func() bool) {
	t.Helper()
	if !phaseAwait(timeout, check) {
		t.Fatalf("timed out waiting for %s", label)
	}
}

// TestPhase1EngineE2E uses the real built-in backend in two independent
// processes. Only the HTTP accounting model and faults are in the fixture.
func TestPhase1EngineE2E(t *testing.T) {
	dest := os.Getenv("UNIC_0042_E2E_RESULTS")
	if dest == "" {
		t.Skip("set UNIC_0042_E2E_RESULTS")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	labMust(t, err)
	derp := derpserver.New(key.NewNode(), func(string, ...any) {})
	derpHTTP := httptest.NewUnstartedServer(derpserver.Handler(derp))
	derpHTTP.Config.ErrorLog = log.New(io.Discard, "", 0)
	derpHTTP.StartTLS()
	t.Cleanup(derpHTTP.Close)
	t.Cleanup(func() { _ = derp.Close() })
	region := &tailcfg.DERPRegion{RegionID: 1, RegionCode: "fixture", Nodes: []*tailcfg.DERPNode{{
		Name: "fixture", RegionID: 1, HostName: "127.0.0.1", IPv4: "127.0.0.1", IPv6: "none",
		DERPPort: derpHTTP.Listener.Addr().(*net.TCPAddr).Port, STUNPort: -1, InsecureForTests: true,
	}}}
	ref := relayserver.New(relayserver.Config{InlineMaxBytes: 64 << 10})
	ledger := &phaseLedger{server: ref}
	srv := httptest.NewServer(ledger)
	t.Cleanup(srv.Close)
	t.Cleanup(ref.Close)
	a, aKey := labStart(t, filepath.Join(root, "node-a"), srv.URL, region)
	b, bKey := labStart(t, filepath.Join(root, "node-b"), srv.URL, region)
	labUntil(t, 12*time.Second, "local DERP registrations", func() bool {
		return derp.IsClientConnectedForTest(aKey) && derp.IsClientConnectedForTest(bKey)
	})
	var ticket string
	labUntil(t, 8*time.Second, "receiver pairing ticket", func() bool {
		ticket = b.ask(t, labCommand{Action: "ticket"}).Ticket
		return ticket != ""
	})
	a.ask(t, labCommand{Action: "join", Peer: ticket})
	ready := func() bool {
		x, y := a.ask(t, labCommand{Action: "ready", Peer: b.ID}), b.ask(t, labCommand{Action: "ready", Peer: a.ID})
		return x.Ready && y.Ready && (os.Getenv("UNIC_0042_NO_RELAY") != "" || x.RelayReady && y.RelayReady)
	}
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	labMust(t, err)
	defer func() { labMust(t, f.Close()) }()
	enc := json.NewEncoder(f)
	scenarios := []string{"healthy", "png_progress", "png_progress_missing", "hedge_timeout", "automatic_relay_first", "relay_first", "cancel_reservation", "lost_create", "simultaneous", "duplicate_replay", "conflicting_view", "pause_binding", "reject_403", "reject_429", "unsupported", "discard", "replace_receipt", "restart_receipt"}
	if only := os.Getenv("UNIC_0042_SCENARIO"); only != "" {
		scenarios = strings.Split(only, ",")
	}
	if os.Getenv("UNIC_0042_LEGACY") != "" || os.Getenv("UNIC_0042_NO_RELAY") != "" {
		scenarios = []string{"healthy"}
	}
	for _, scenario := range scenarios {
		formats := []string{MimeText, MimePNG}
		if scenario == "automatic_relay_first" {
			formats = []string{MimeText}
		} else if workerProgressCase(scenario) {
			formats = []string{MimePNG}
		}
		for _, mime := range formats {
			labUntil(t, 12*time.Second, "authorized session and route", ready)
			row := phaseRun(t, a, &b, ledger, scenario, mime, func() labProcess {
				node, _ := labStart(t, filepath.Join(root, "node-b"), srv.URL, region)
				return node
			})
			labMust(t, enc.Encode(row))
			labMust(t, f.Sync())
			if row.Unexpected != "" {
				t.Fatalf("%s/%s: %s (first failure synced)", scenario, mime, row.Unexpected)
			}
		}
	}
}

func phaseRun(t *testing.T, a labProcess, receiver *labProcess, ledger *phaseLedger, scenario, mime string, restart func() labProcess) phaseRow {
	b := *receiver
	a.ask(t, labCommand{Action: "arm", Scenario: scenario})
	b.ask(t, labCommand{Action: "arm", Scenario: scenario})
	initialHistory := b.ask(t, labCommand{Action: "snapshot"}).History
	oldA, oldB := a.ask(t, labCommand{Action: "ready", Peer: b.ID}).Connection, b.ask(t, labCommand{Action: "ready", Peer: a.ID}).Connection
	ledger.reset(scenario)
	defer close(ledger.abortHTTP)
	out := phaseRow{Scenario: scenario, MIME: mime}
	a.ask(t, labCommand{Action: "send", Scenario: scenario, MIME: mime})
	await := func(label string, timeout time.Duration, fn func() bool) bool {
		if out.Unexpected != "" {
			return false
		}
		if !phaseAwait(timeout, fn) {
			out.Unexpected = "fixture did not observe " + label
			return false
		}
		return true
	}
	unblock := func() { a.ask(t, labCommand{Action: "unblock"}) }
	switch scenario {
	case "hedge_timeout":
		if await("Relay create deadline", delivery.HedgeDeadline, func() bool { return ledger.accounting().CreateExpired }) {
			s := a.ask(t, labCommand{Action: "ready", Peer: b.ID})
			out.SessionContinued = s.Ready && s.Connection == oldA
		}
		unblock()
	case "automatic_relay_first", "relay_first", "cancel_reservation", "lost_create", "simultaneous", "duplicate_replay", "conflicting_view", "pause_binding", "discard", "reject_403", "reject_429", "unsupported":
		out.HadP2PClaim = await("P2P receive claim", 2*time.Second, func() bool { return b.ask(t, labCommand{Action: "snapshot"}).Claims == 1 })
		switch scenario {
		case "cancel_reservation", "simultaneous", "discard", "duplicate_replay", "pause_binding":
			if await("presigned PUT blocked after reservation", 3*time.Second, func() bool { return ledger.accounting().PUTSeen == 1 }) {
				if scenario == "discard" {
					if !b.ask(t, labCommand{Action: "discard"}).Ready {
						out.Unexpected = "receiver could not discard hedged delivery"
					}
				}
				if scenario == "simultaneous" {
					close(ledger.releasePUT)
				}
				if scenario == "pause_binding" {
					out.BindingPaused = a.ask(t, labCommand{Action: "pause_binding", Peer: b.ID}).Ready
				}
			}
			if scenario != "discard" && scenario != "pause_binding" {
				unblock()
			}
			if scenario == "duplicate_replay" {
				await("P2P commit and lost ACK before Relay replay", 3*time.Second, func() bool {
					s := b.ask(t, labCommand{Action: "snapshot"})
					return s.History == initialHistory+1 && s.AckDropped == 1
				})
				close(ledger.releasePUT)
			}
		case "conflicting_view":
			out.ConflictRejected = await("conflicting Relay view discarded while P2P holds the identity", 3*time.Second, func() bool {
				s := b.ask(t, labCommand{Action: "snapshot"})
				return ledger.accounting().Settled > 0 && ledger.server.ActiveTransferCount() == 0 &&
					s.Assemblies == 0 && s.History == initialHistory && s.Claims == 1
			})
			unblock()
		case "lost_create":
			await("accepted reservation without create reply", 3*time.Second, func() bool { return ledger.accounting().Reserved > 0 })
			unblock()
		case "reject_403", "reject_429", "unsupported":
			await("reserved endpoint attempt", 3*time.Second, func() bool { return ledger.accounting().ReservedCreates == 1 })
			unblock()
		}
	case "replace_receipt", "restart_receipt":
		if await("lost post-commit P2P ACK", 3*time.Second, func() bool { return b.ask(t, labCommand{Action: "snapshot"}).AckDropped == 1 }) {
			if scenario == "restart_receipt" {
				a.ask(t, labCommand{Action: "hold_dial"})
			}
			out.OldSessionClosed = a.ask(t, labCommand{Action: "close_clip"}).Ready
			if scenario == "restart_receipt" {
				oldID, oldPID := b.ID, b.pid
				b.stop()
				b = restart()
				*receiver = b
				b.ask(t, labCommand{Action: "arm", Scenario: scenario})
				out.Restarted = b.ID == oldID && b.pid != oldPID
				a.ask(t, labCommand{Action: "resume_dial"})
			}
			out.NewSessionAuthorized = await("successor authenticated session", 8*time.Second, func() bool {
				a.ask(t, labCommand{Action: "wake", Peer: b.ID})
				x, y := a.ask(t, labCommand{Action: "ready", Peer: b.ID}), b.ask(t, labCommand{Action: "ready", Peer: a.ID})
				return x.Ready && y.Ready && x.Connection != "" && y.Connection != "" && x.Connection != oldA && y.Connection != oldB
			})
		}
	}
	out.Sender = a.ask(t, labCommand{Action: "end"})
	if scenario == "pause_binding" {
		a.ask(t, labCommand{Action: "resume_binding", Peer: b.ID})
	}
	await("bounded route cleanup", 4*time.Second, func() bool {
		l := ledger.accounting()
		s := b.ask(t, labCommand{Action: "snapshot"})
		return l.Reserved == l.Settled+l.Released && ledger.server.ActiveTransferCount() == 0 && ledger.server.StoredObjectCount() == 0 &&
			a.ask(t, labCommand{Action: "snapshot"}).SendWorkers == 0 && s.Claims == 0 && s.Assemblies == 0 && s.Pending == 0 && s.Temp == 0
	})
	out.Ledger = ledger.accounting()
	out.Receiver = b.ask(t, labCommand{Action: "snapshot"})
	sender := a.ask(t, labCommand{Action: "snapshot"})
	out.Sender.Queries, out.Sender.Worker = sender.Queries, sender.Worker
	out.HistoryDelta = out.Receiver.History - initialHistory
	if out.Unexpected == "" {
		out.Unexpected = phaseCheck(out)
	}
	return out
}

func phaseCheck(r phaseRow) string {
	if r.Scenario == "discard" {
		if r.Sender.Target != api.TargetDiscarded || r.HistoryDelta != 0 {
			return "discard did not stop both routes before commit"
		}
	} else if r.Scenario == "pause_binding" {
		if !r.BindingPaused || r.Sender.Target != api.TargetFailed || r.Sender.Receipt == api.ReceiptStageRemoteReceived || r.HistoryDelta != 0 {
			return "no authorization-loss cancellation barrier"
		}
	} else if r.Sender.Target != api.TargetSent || r.Sender.Receipt != api.ReceiptStageRemoteReceived || r.HistoryDelta != 1 ||
		r.Receiver.Hash != fmt.Sprintf("%x", sha256.Sum256(labFixture(r.MIME))) {
		return fmt.Sprintf("expected one verified delivery, state=%s stage=%s history delta=%d", r.Sender.Target, r.Sender.Receipt, r.HistoryDelta)
	}
	if r.Ledger.LegacyCreates != 0 || r.Ledger.Reserved != r.Ledger.Released+r.Ledger.Settled ||
		r.Receiver.Claims != 0 || r.Receiver.Assemblies != 0 || r.Receiver.Pending != 0 || r.Receiver.Temp != 0 {
		return "legacy accounting used or receive resources leaked"
	}
	switch r.Scenario {
	case "healthy":
		if r.Ledger.ReservedCreates != 0 || r.Sender.Queries != 0 {
			return "ordinary P2P created a Relay reservation or queried"
		}
	case "hedge_timeout":
		if !r.Ledger.CreateExpired || !r.SessionContinued || r.Ledger.ReservedCreates != 1 || r.Sender.Route != api.RouteP2P {
			return "Relay deadline interrupted the original P2P send"
		}
	case "png_progress":
		if r.Receiver.Progress < 3 || time.Duration(r.Sender.End-r.Sender.Start) <= delivery.HedgeSilence || r.Ledger.ReservedCreates != 0 || r.Sender.Route != api.RouteP2P {
			return "advancing PNG receive progress did not defer Relay"
		}
	case "png_progress_missing":
		if r.Ledger.ReservedCreates != 1 || r.Sender.Route != api.RouteRelay {
			return "missing PNG receive progress did not start Relay"
		}
	case "relay_first", "automatic_relay_first":
		if !r.HadP2PClaim || r.Sender.Route != api.RouteRelay || r.Ledger.Settled <= 0 {
			return "Relay failed to commit while P2P held an admission"
		}
	case "cancel_reservation", "lost_create", "discard", "pause_binding":
		if r.Ledger.Reserved <= 0 || r.Ledger.Settled != 0 || r.Ledger.Released != r.Ledger.Reserved || r.Ledger.Deletes < 1 {
			return "unused reservation was not released by sender DELETE"
		}
	case "reject_403", "reject_429", "unsupported":
		if r.Ledger.ReservedCreates != 1 || r.Ledger.Reserved != 0 || r.Sender.Route != api.RouteP2P {
			return "Relay rejection blocked or charged P2P"
		}
	case "duplicate_replay":
		if r.Receiver.AckDropped != 1 || r.Sender.Route != api.RouteRelay || r.Ledger.Settled <= 0 {
			return "full Relay replay did not recover the existing P2P commit"
		}
	case "conflicting_view":
		if !r.ConflictRejected || r.Sender.Route != api.RouteP2P || r.Ledger.Settled <= 0 {
			return "conflicting authenticated view was not rejected"
		}
	case "replace_receipt", "restart_receipt":
		if !r.OldSessionClosed || !r.NewSessionAuthorized || r.Sender.Queries < 1 || r.Scenario == "restart_receipt" && !r.Restarted {
			return "receipt did not recover on the replacement session"
		}
	}
	return ""
}

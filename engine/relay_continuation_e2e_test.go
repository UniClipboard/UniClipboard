package engine

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"tailscale.com/derp/derpserver"
	"tailscale.com/tailcfg"
	"tailscale.com/types/key"

	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/relayserver"
	"github.com/uniclipboard/unic/internal/wire"
)

const (
	phase2MediumFile = 1 << 20
	phase2FourChunks = phase2MediumFile - (1 << 10)
	phase2LargeFile  = 3<<20 - (1 << 10)
	phase2RelayLimit = 5 << 20
)

func phase2File(size int, variant string) []byte {
	seed := sha256.Sum256([]byte(variant))
	rng := rand.New(rand.NewPCG(42, binary.LittleEndian.Uint64(seed[:8])))
	data := make([]byte, size)
	for i := range data {
		data[i] = byte(rng.Uint32())
	}
	return data
}

type phase2Envelope struct {
	SHA256     string
	ChunkSize  int
	Chunks     int
	Ciphertext int64
}

func observePhase2Envelope(raw []byte) phase2Envelope {
	var env relaycrypto.Envelope
	if json.Unmarshal(raw, &env) != nil {
		return phase2Envelope{}
	}
	canonical, _ := json.Marshal(env)
	return phase2Envelope{fmt.Sprintf("%x", sha256.Sum256(canonical)), env.ChunkSize, env.TotalChunks, env.TotalCiphertextBytes}
}

type phase2Wire struct {
	Offers                              []phase2Envelope
	ChunkFrames, Recorded, DroppedACK   []int
	ControlBytes, ChunkBytes, FileBytes int64
	PacedRecoveryWrite                  time.Duration
	ClipFrames, ClipACKs, LostClipACKs  int
	Disconnects                         int
}

func (w phase2Wire) snapshot() phase2Wire {
	w.Offers = slices.Clone(w.Offers)
	w.ChunkFrames = slices.Clone(w.ChunkFrames)
	w.Recorded = slices.Clone(w.Recorded)
	w.DroppedACK = slices.Clone(w.DroppedACK)
	return w
}

type phase2Body struct {
	left  int64
	index int
	chunk bool
	next  time.Time
}

// Intercept whole wire writes after the production protocol has framed them.
// The other node reads the real stream through Tailcat and a loopback DERP.
func (c *labConn) writePhase2(probe *phaseProbe, p []byte) (int, error) {
	if c.continuation.left > 0 {
		var interval time.Duration
		if c.continuation.chunk && (probe.scenario == "phase2_slow" || probe.scenario == "phase2_reject_429_slow") {
			switch {
			case c.continuation.index == 0:
				interval = 175 * time.Millisecond
			case c.continuation.index == 1 && probe.scenario == "phase2_reject_429_slow":
				interval = 500 * time.Millisecond
			}
		}
		started := time.Now()
		var n int
		var err error
		if interval == 0 {
			n, err = c.Conn.Write(p)
		} else {
			n, err = c.writePacedPhase2(p, interval)
		}
		c.continuation.left -= int64(n)
		probe.mu.Lock()
		if c.continuation.chunk {
			probe.continuation.ChunkBytes += int64(n)
			if probe.scenario == "phase2_reject_429_slow" && c.continuation.index == 1 {
				probe.continuation.PacedRecoveryWrite += time.Since(started)
			}
		} else {
			probe.continuation.FileBytes += int64(n)
		}
		probe.mu.Unlock()
		return n, err
	}
	if len(p) < 4 || int(binary.BigEndian.Uint32(p)) != len(p)-4 {
		return c.Conn.Write(p)
	}
	raw := p[4:]
	var frame struct {
		T      string
		Index  int
		Status string
	}
	if json.Unmarshal(raw, &frame) != nil {
		return c.Conn.Write(p)
	}
	var drop, disconnect bool
	var delay time.Duration
	probe.mu.Lock()
	stats := &probe.continuation
	stats.ControlBytes += int64(len(p))
	switch frame.T {
	case "clip":
		var msg wire.Clip
		_ = json.Unmarshal(raw, &msg)
		stats.ClipFrames++
		var length int64
		for _, part := range msg.Parts {
			length += part.Size
		}
		c.continuation = phase2Body{left: length}
	case "relay_handoff_offer":
		var msg wire.RelayHandoffOffer
		_ = json.Unmarshal(raw, &msg)
		stats.Offers = append(stats.Offers, observePhase2Envelope(msg.Envelope))
		probe.conn = c
	case "relay_chunk_data":
		var msg wire.RelayChunkData
		_ = json.Unmarshal(raw, &msg)
		stats.ChunkFrames = append(stats.ChunkFrames, msg.Index)
		c.continuation = phase2Body{left: msg.Size, index: msg.Index, chunk: true}
		disconnect = stats.Disconnects == 0 && (probe.scenario == "phase2_disconnect" && msg.Index == 1 ||
			probe.scenario == "phase2_before_chunk0" && msg.Index == 0)
		if disconnect {
			stats.Disconnects++
		}
	case "relay_chunk_ack":
		if frame.Status == wire.RelayChunkAckRecorded {
			stats.Recorded = append(stats.Recorded, frame.Index)
			switch probe.scenario {
			case "phase2_stall", "phase2_ws", "phase2_reject_429", "phase2_reject_503", "phase2_reject_413":
				drop = frame.Index == 1 && len(stats.DroppedACK) == 0
			case "phase2_healthy_medium":
				// Cross one assembly poll tick while keeping verified throughput
				// above the continuation threshold.
				if frame.Index == 0 {
					delay = 600 * time.Millisecond
				}
			}
			if drop {
				stats.DroppedACK = append(stats.DroppedACK, frame.Index)
			}
		}
	case "clip_ack":
		if frame.Status == wire.ClipAckReceived {
			stats.ClipACKs++
			drop = (probe.scenario == "phase2_receipt" || probe.scenario == "phase2_receipt_reconnect" ||
				probe.scenario == "phase2_receipt_restart") && stats.LostClipACKs == 0
			if drop {
				stats.LostClipACKs++
			}
		}
	}
	probe.mu.Unlock()
	if disconnect {
		_ = c.Close()
		return 0, net.ErrClosed
	}
	if drop {
		return len(p), nil
	}
	if delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-c.closed:
			return 0, net.ErrClosed
		}
	}
	return c.Conn.Write(p)
}

// Pace real ciphertext bytes. The first chunk must beat the stall deadline.
// The recovery chunk must continue to advance past that deadline.
func (c *labConn) writePacedPhase2(p []byte, interval time.Duration) (int, error) {
	const stride = 32 << 10
	var written int
	for len(p) > 0 {
		if wait := time.Until(c.continuation.next); wait > 0 {
			timer := time.NewTimer(wait)
			select {
			case <-timer.C:
			case <-c.closed:
				timer.Stop()
				return written, net.ErrClosed
			}
		}
		size := min(len(p), stride)
		n, err := c.Conn.Write(p[:size])
		written += n
		if err != nil {
			return written, err
		}
		if n != size {
			return written, io.ErrShortWrite
		}
		p = p[n:]
		c.continuation.next = time.Now().Add(interval)
	}
	return written, nil
}

type phase2RelayTrace struct {
	Requests, Lists, PartialLists, WebSocketDrops, WebSocketSuppressed int
	ACKs, Deletes, ReservedCreates, MailboxRequests                    int
	Creates                                                            []phase2Envelope
	CreateStatuses, PUTIndices, GETIndices, CommitIndices              []int
	PUTBytes                                                           int64
}

type phase2RelayFixture struct {
	ref         *relayserver.Server
	scenario    string
	armed       atomic.Bool
	mu          sync.Mutex
	startupPoll map[string]int
	trace       phase2RelayTrace
}

func (f *phase2RelayFixture) snapshot() phase2RelayTrace {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.trace
	out.Creates = slices.Clone(out.Creates)
	out.CreateStatuses = slices.Clone(out.CreateStatuses)
	out.PUTIndices = slices.Clone(out.PUTIndices)
	out.GETIndices = slices.Clone(out.GETIndices)
	out.CommitIndices = slices.Clone(out.CommitIndices)
	return out
}

func (f *phase2RelayFixture) ready(mailboxes int) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.startupPoll) != mailboxes {
		return false
	}
	for _, count := range f.startupPoll {
		// Both the startup scan and the scan triggered by WebSocket readiness
		// must finish before HTTP accounting starts.
		if count < 2 {
			return false
		}
	}
	return true
}

func (f *phase2RelayFixture) event(_ *http.Request, ev relayserver.SSEEvent, raw []byte, _ func([]byte) bool) ([]byte, bool) {
	if !f.armed.Load() || f.scenario != "phase2_ws" || (ev.Event != "chunk_ready" && ev.Event != "transfer_announced") {
		return raw, false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if ev.Event == "chunk_ready" && f.trace.WebSocketDrops == 0 {
		f.trace.WebSocketDrops++
		return nil, true
	}
	f.trace.WebSocketSuppressed++
	return nil, false
}

func (f *phase2RelayFixture) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	path, method := req.URL.Path, req.Method
	if !f.armed.Load() {
		f.ref.ServeHTTP(w, req)
		if method == http.MethodGet && strings.HasSuffix(path, "/transfers") {
			f.mu.Lock()
			f.startupPoll[path]++
			f.mu.Unlock()
		}
		return
	}
	f.mu.Lock()
	f.trace.Requests++
	if strings.HasSuffix(path, "/events") || strings.Contains(path, "/events/") || strings.Contains(path, "/senders/") {
		f.trace.MailboxRequests++
	}
	if strings.HasSuffix(path, "/reserved-transfers") && method == http.MethodPost {
		f.trace.ReservedCreates++
	}
	if strings.HasPrefix(path, "/_s3/") {
		last := path[strings.LastIndexByte(path, '/')+1:]
		if index, err := strconv.Atoi(last); err == nil {
			switch method {
			case http.MethodPut:
				f.trace.PUTIndices = append(f.trace.PUTIndices, index)
				f.trace.PUTBytes += req.ContentLength
			case http.MethodGet:
				f.trace.GETIndices = append(f.trace.GETIndices, index)
			}
		}
	}
	f.mu.Unlock()
	if strings.HasSuffix(path, "/transfers") {
		switch method {
		case http.MethodPost:
			f.create(w, req)
			return
		case http.MethodGet:
			f.list(w, req)
			return
		}
	}
	if strings.Contains(path, "/transfers/") && (method == http.MethodDelete || strings.HasSuffix(path, "/ack") || strings.HasSuffix(path, "/commit")) {
		capture := httptest.NewRecorder()
		f.ref.ServeHTTP(capture, req)
		if capture.Code >= 200 && capture.Code < 300 {
			f.mu.Lock()
			switch {
			case method == http.MethodDelete:
				f.trace.Deletes++
			case strings.HasSuffix(path, "/ack"):
				f.trace.ACKs++
			case strings.HasSuffix(path, "/commit"):
				withoutCommit := strings.TrimSuffix(path, "/commit")
				rawIndex := withoutCommit[strings.LastIndexByte(withoutCommit, '/')+1:]
				if index, err := strconv.Atoi(rawIndex); err == nil {
					f.trace.CommitIndices = append(f.trace.CommitIndices, index)
				}
			}
			f.mu.Unlock()
		}
		phaseCopyHTTP(w, capture)
		return
	}
	f.ref.ServeHTTP(w, req)
}

func (f *phase2RelayFixture) create(w http.ResponseWriter, req *http.Request) {
	raw, err := io.ReadAll(io.LimitReader(req.Body, wire.MaxControl))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	env := observePhase2Envelope(raw)
	if status := phase2RejectStatus(f.scenario); status != 0 {
		f.mu.Lock()
		f.trace.Creates = append(f.trace.Creates, env)
		f.trace.CreateStatuses = append(f.trace.CreateStatuses, status)
		f.mu.Unlock()
		w.WriteHeader(status)
		return
	}
	req.Body = io.NopCloser(bytes.NewReader(raw))
	capture := httptest.NewRecorder()
	f.ref.ServeHTTP(capture, req)
	f.mu.Lock()
	f.trace.Creates = append(f.trace.Creates, env)
	f.trace.CreateStatuses = append(f.trace.CreateStatuses, capture.Code)
	f.mu.Unlock()
	phaseCopyHTTP(w, capture)
}

func phase2RejectStatus(scenario string) int {
	switch scenario {
	case "phase2_reject_429", "phase2_reject_429_slow":
		return http.StatusTooManyRequests
	case "phase2_reject_503":
		return http.StatusServiceUnavailable
	case "phase2_reject_413":
		return http.StatusRequestEntityTooLarge
	default:
		return 0
	}
}

func (f *phase2RelayFixture) list(w http.ResponseWriter, req *http.Request) {
	capture := httptest.NewRecorder()
	f.ref.ServeHTTP(capture, req)
	var result struct {
		Transfers []relayserver.TransferSummary
	}
	var partial int
	if json.Unmarshal(capture.Body.Bytes(), &result) == nil {
		for _, item := range result.Transfers {
			bitmap, err := relaycrypto.DecodeBitmap(item.AvailableBitmap, item.Envelope.TotalChunks)
			if err != nil {
				continue
			}
			var n int
			for i := range item.Envelope.TotalChunks {
				if relaycrypto.HasBit(bitmap, i) {
					n++
				}
			}
			if n > 0 && n < item.Envelope.TotalChunks {
				partial++
			}
		}
	}
	f.mu.Lock()
	f.trace.Lists++
	f.trace.PartialLists += partial
	f.mu.Unlock()
	phaseCopyHTTP(w, capture)
}

type phase2Case struct {
	name                    string
	size, chunkSize, chunks int
	route                   TransportRoute
	uploads                 []int
}

type phase2Receipt struct {
	Scenario                  string
	SenderPID, ReceiverPID    int
	RestartedReceiverPID      int `json:",omitempty"`
	FileBytes                 int
	ExpectedSHA256            string
	CommitObservedAt          int64
	HistoryDelta              int
	HistoryAfterRestart       int `json:",omitempty"`
	Sender, Receiver          labReply
	SenderWire, ReceiverWire  *phase2Wire
	ReceiverBeforeRestart     *phase2Wire `json:",omitempty"`
	Relay                     phase2RelayTrace
	ActiveTransfers, Objects  int
	SenderTemp, SenderWorkers int
	SessionReplaced           bool
	Failure                   string
}

// TestPhase2ProcessE2E runs one two-node transfer per fault scenario. The
// optional NDJSON destination must be a fresh path so failures remain available
// for comparison with later runs.
func TestPhase2ProcessE2E(t *testing.T) {
	dest := os.Getenv("UNIC_0042_PHASE2_RESULTS")
	if dest == "" {
		t.Skip("set UNIC_0042_PHASE2_RESULTS")
	}
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	labMust(t, err)
	defer func() { labMust(t, f.Close()) }()
	receipt := json.NewEncoder(f)
	cases := []phase2Case{
		{"healthy_medium", phase2MediumFile, 256 << 10, 5, RouteP2P, nil},
		{"healthy_large", phase2LargeFile, 1 << 20, 3, RouteP2P, nil},
		{"healthy_small", 128 << 10, 0, 1, RouteP2P, nil},
		{"stall", phase2LargeFile, 1 << 20, 3, RouteHybrid, []int{1, 2}},
		{"disconnect", phase2LargeFile, 1 << 20, 3, RouteHybrid, []int{1, 2}},
		{"slow", phase2FourChunks, 256 << 10, 4, RouteHybrid, []int{1, 2, 3}},
		{"before_chunk0", phase2FourChunks, 256 << 10, 4, RouteRelay, []int{0, 1, 2, 3}},
		{"receipt", phase2FourChunks, 256 << 10, 4, RouteP2P, nil},
		{"receipt_reconnect", phase2FourChunks, 256 << 10, 4, RouteP2P, nil},
		{"receipt_restart", phase2FourChunks, 256 << 10, 4, RouteP2P, nil},
		{"reject_429", phase2FourChunks, 256 << 10, 4, RouteP2P, nil},
		{"reject_503", phase2FourChunks, 256 << 10, 4, RouteP2P, nil},
		{"reject_413", phase2FourChunks, 256 << 10, 4, RouteP2P, nil},
		{"reject_429_slow", phase2FourChunks, 256 << 10, 4, RouteP2P, nil},
		{"overflow", phase2RelayLimit + 1, 0, 0, RouteP2P, nil},
		{"overflow_encrypted", phase2RelayLimit - 1, 0, 0, RouteP2P, nil},
		{"relay_disabled", phase2MediumFile, 0, 0, RouteP2P, nil},
		{"ws", phase2FourChunks, 256 << 10, 4, RouteHybrid, []int{1, 2, 3}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runPhase2Case(t, receipt, tc)
		})
	}
}

func runPhase2Case(t *testing.T, receipt *json.Encoder, tc phase2Case) {
	scenario := "phase2_" + tc.name
	row := phase2Receipt{Scenario: tc.name, FileBytes: tc.size, ExpectedSHA256: fmt.Sprintf("%x", sha256.Sum256(phase2File(tc.size, scenario)))}
	fixture := &phase2RelayFixture{scenario: scenario, startupPoll: make(map[string]int)}
	t.Cleanup(func() {
		if row.Failure == "" && t.Failed() {
			row.Failure = "fixture failure; see test log"
		}
		labMust(t, receipt.Encode(row))
	})
	root, err := filepath.EvalSymlinks(t.TempDir())
	labMust(t, err)
	derp := derpserver.New(key.NewNode(), func(string, ...any) {})
	derpHTTP := httptest.NewUnstartedServer(derpserver.Handler(derp))
	derpHTTP.Config.ErrorLog = log.New(io.Discard, "", 0)
	derpHTTP.StartTLS()
	t.Cleanup(derpHTTP.Close)
	t.Cleanup(func() { _ = derp.Close() })
	region := &tailcfg.DERPRegion{RegionID: 1, RegionCode: "continuation", Nodes: []*tailcfg.DERPNode{{
		Name: "continuation", RegionID: 1, HostName: "127.0.0.1", IPv4: "127.0.0.1", IPv6: "none",
		DERPPort: derpHTTP.Listener.Addr().(*net.TCPAddr).Port, STUNPort: -1, InsecureForTests: true,
	}}}
	fixture.ref = relayserver.New(relayserver.Config{EventFrameHook: fixture.event})
	srv := httptest.NewServer(fixture)
	t.Cleanup(srv.Close)
	t.Cleanup(fixture.ref.Close)
	senderEnv := []string{"UNIC_0042_PHASE2_NODE=1"}
	relayDisabled := tc.name == "relay_disabled"
	if relayDisabled {
		senderEnv = append(senderEnv, "UNIC_0042_NO_RELAY=1")
	}
	a, aKey := labStart(t, filepath.Join(root, "node-a"), srv.URL, region, senderEnv...)
	b, bKey := labStart(t, filepath.Join(root, "node-b"), srv.URL, region, "UNIC_0042_PHASE2_NODE=1")
	row.SenderPID, row.ReceiverPID = a.pid, b.pid
	defer func() {
		fixture.armed.Store(false)
		row.Relay = fixture.snapshot()
		row.ActiveTransfers, row.Objects = fixture.ref.ActiveTransferCount(), fixture.ref.StoredObjectCount()
	}()
	labUntil(t, 12*time.Second, "local DERP registrations", func() bool {
		return derp.IsClientConnectedForTest(aKey) && derp.IsClientConnectedForTest(bKey)
	})
	var ticket string
	labUntil(t, 8*time.Second, "receiver pairing ticket", func() bool {
		ticket = b.ask(t, labCommand{Action: "ticket"}).Ticket
		return ticket != ""
	})
	a.ask(t, labCommand{Action: "join", Peer: ticket})
	var oldA string
	labUntil(t, 12*time.Second, "authorized session and Relay profiles", func() bool {
		x, y := a.ask(t, labCommand{Action: "ready", Peer: b.ID}), b.ask(t, labCommand{Action: "ready", Peer: a.ID})
		oldA = x.Connection
		if relayDisabled {
			return x.Ready && y.Ready && !x.RelayReady && !y.RelayReady && oldA != "" && fixture.ready(1)
		}
		return x.Ready && y.Ready && x.RelayReady && y.RelayReady && oldA != "" && fixture.ready(2)
	})
	initial := b.ask(t, labCommand{Action: "snapshot"}).History
	a.ask(t, labCommand{Action: "arm", Scenario: scenario})
	b.ask(t, labCommand{Action: "arm", Scenario: scenario})
	fixture.armed.Store(true)
	a.ask(t, labCommand{Action: "send", Scenario: scenario, FileSize: tc.size})
	labUntil(t, 24*time.Second, "receiver history commit", func() bool {
		row.Receiver = b.ask(t, labCommand{Action: "snapshot"})
		row.ReceiverWire = row.Receiver.Continuation
		row.HistoryDelta = row.Receiver.History - initial
		if !row.Sender.Ready {
			row.Sender = a.ask(t, labCommand{Action: "poll_end"})
		}
		if row.Sender.Ready && row.Sender.Target != TargetSent {
			row.SenderWire = a.ask(t, labCommand{Action: "snapshot"}).Continuation
			row.Failure = fmt.Sprintf("sender failed before receipt, state=%s code=%s", row.Sender.Target, row.Sender.Code)
			t.Fatal(row.Failure)
		}
		return row.HistoryDelta > 0
	})
	row.CommitObservedAt = time.Now().UnixNano()
	if tc.name == "receipt_reconnect" || tc.name == "receipt_restart" {
		labUntil(t, 2*time.Second, "first commit acknowledgment lost", func() bool {
			row.Receiver = b.ask(t, labCommand{Action: "snapshot"})
			return row.Receiver.Continuation.LostClipACKs == 1
		})
		if tc.name == "receipt_restart" {
			row.ReceiverBeforeRestart = row.Receiver.Continuation
			a.ask(t, labCommand{Action: "hold_dial"})
		}
		if !a.ask(t, labCommand{Action: "close_clip"}).Ready {
			t.Fatal("fixture could not close the original transfer session")
		}
		if tc.name == "receipt_restart" {
			oldID := b.ID
			b.stop()
			b, bKey = labStart(t, filepath.Join(root, "node-b"), srv.URL, region, "UNIC_0042_PHASE2_NODE=1")
			row.RestartedReceiverPID = b.pid
			if b.ID != oldID || row.ReceiverPID == b.pid {
				t.Fatal("receiver restart did not preserve the device identity in a new process")
			}
			b.ask(t, labCommand{Action: "arm", Scenario: "phase2_after_restart"})
			row.HistoryAfterRestart = b.ask(t, labCommand{Action: "snapshot"}).History
			labUntil(t, 5*time.Second, "restarted receiver DERP registration", func() bool {
				return derp.IsClientConnectedForTest(bKey)
			})
			a.ask(t, labCommand{Action: "resume_dial"})
			a.ask(t, labCommand{Action: "wake", Peer: b.ID})
		}
	}
	if !row.Sender.Ready {
		row.Sender = a.ask(t, labCommand{Action: "end"})
	}
	labUntil(t, 4*time.Second, "bounded transfer cleanup", func() bool {
		row.Receiver = b.ask(t, labCommand{Action: "snapshot"})
		sender := a.ask(t, labCommand{Action: "snapshot"})
		row.SenderWire = sender.Continuation
		row.SenderTemp, row.SenderWorkers = sender.Temp, sender.SendWorkers
		row.ReceiverWire = row.Receiver.Continuation
		s := row.Receiver
		return fixture.ref.ActiveTransferCount() == 0 && fixture.ref.StoredObjectCount() == 0 &&
			s.Assemblies == 0 && s.Claims == 0 && s.Slots == 0 && s.Pending == 0 && s.Temp == 0 &&
			sender.Temp == 0 && sender.SendWorkers == 0
	})
	row.HistoryDelta = row.Receiver.History - initial
	row.Receiver.Continuation = nil
	successor := a.ask(t, labCommand{Action: "ready", Peer: b.ID})
	row.SessionReplaced = successor.Ready && successor.Connection != "" && successor.Connection != oldA
	row.Relay = fixture.snapshot()
	if row.Failure = checkPhase2Case(tc, row); row.Failure != "" {
		t.Fatal(row.Failure)
	}
	row.Receiver.ReceiveAudit = b.ask(t, labCommand{Action: "audit_receive"}).ReceiveAudit
	if row.Failure = checkPhase2ReceiveAudit(tc, row); row.Failure != "" {
		t.Fatal(row.Failure)
	}
}

func checkPhase2ReceiveAudit(tc phase2Case, row phase2Receipt) string {
	audit := row.Receiver.ReceiveAudit
	if audit == nil || audit.Route != string(tc.route) || audit.DeliveryMode != string(DeliveryLive) {
		return fmt.Sprintf("missing receive audit evidence for %s live delivery: %+v", tc.route, audit)
	}
	if tc.chunks == 0 {
		if audit.Relay != nil || audit.P2P == nil || audit.P2P.Chunks != nil ||
			audit.P2P.Bytes != int64(tc.size) || audit.P2P.DurationMs == nil || *audit.P2P.DurationMs < 0 {
			return "ordinary P2P stream audit must report its body bytes and duration without a chunk count"
		}
		return ""
	}
	envelope := row.SenderWire.Offers[0]
	p2p := row.ReceiverWire.Recorded
	if row.ReceiverBeforeRestart != nil {
		p2p = row.ReceiverBeforeRestart.Recorded
	}
	stride := int64(envelope.ChunkSize + relaycrypto.GCMTagSize)
	for _, path := range []struct {
		name    string
		got     *AuditReceivePath
		indices []int
	}{
		{"P2P", audit.P2P, p2p},
		{"Relay", audit.Relay, row.Relay.GETIndices},
	} {
		if len(path.indices) == 0 {
			if path.got != nil {
				return path.name + " reported evidence without contributing any chunks"
			}
			continue
		}
		var size int64
		for _, i := range path.indices {
			size += min(stride, envelope.Ciphertext-int64(i)*stride)
		}
		if path.got == nil || path.got.Chunks == nil || *path.got.Chunks != len(path.indices) ||
			path.got.Bytes != size || path.got.DurationMs == nil || *path.got.DurationMs < 0 {
			return fmt.Sprintf("%s receive audit differs from observed %d chunks and %d body bytes: %+v", path.name, len(path.indices), size, path.got)
		}
	}
	if tc.name == "slow" && *audit.P2P.DurationMs < 100 {
		return "P2P receive audit omitted the paced read time"
	}
	return ""
}

func checkPhase2Case(tc phase2Case, row phase2Receipt) string {
	if row.Sender.Target != TargetSent || row.HistoryDelta != 1 || row.Receiver.Hash != row.ExpectedSHA256 || row.Sender.Route != tc.route {
		return fmt.Sprintf("expected one history entry and route %s, got state=%s stage=%s route=%s code=%s history=%d hash=%s",
			tc.route, row.Sender.Target, row.Sender.Receipt, row.Sender.Route, row.Sender.Code, row.HistoryDelta, row.Receiver.Hash)
	}
	if (tc.route == RouteP2P || tc.name == "stall" || tc.name == "slow" || tc.name == "ws") && row.Sender.Receipt != ReceiptStageRemoteReceived {
		return "missing authenticated remote commit receipt"
	}
	if tc.route != RouteP2P && row.Sender.Receipt != ReceiptStageRemoteReceived && row.Sender.Receipt != ReceiptStageRelayStored {
		return "missing Relay storage or remote commit receipt"
	}
	sw, rw, relay := row.SenderWire, row.ReceiverWire, row.Relay
	if sw == nil || rw == nil || relay.ReservedCreates != 0 {
		return "missing wire evidence or unexpected Phase 1 create"
	}
	if tc.chunks == 0 {
		if len(sw.Offers) != 0 || len(sw.ChunkFrames) != 0 || sw.ClipFrames != 1 || sw.FileBytes != int64(tc.size) {
			return "file outside continuation eligibility did not use ordinary streaming P2P"
		}
	} else {
		if len(sw.Offers) == 0 || sw.Offers[0].Chunks != tc.chunks || sw.ClipFrames != 0 {
			return fmt.Sprintf("expected a %d-chunk P2P offer, got %+v", tc.chunks, sw)
		}
		first := sw.Offers[0]
		if tc.chunkSize != 0 && first.ChunkSize != tc.chunkSize || tc.chunkSize == 0 && int64(first.ChunkSize)+relaycrypto.GCMTagSize != first.Ciphertext {
			return fmt.Sprintf("unexpected chunk sizing: %+v", first)
		}
		for _, offer := range sw.Offers[1:] {
			if offer != first {
				return "retry changed the signed envelope"
			}
		}
		for _, env := range relay.Creates {
			if env != first {
				return "Relay create changed the signed envelope"
			}
		}
	}
	switch {
	case len(tc.uploads) > 0:
		sortIndices := func(src []int) []int {
			out := slices.Clone(src)
			slices.Sort(out)
			return out
		}
		if len(relay.Creates) != 1 || relay.ACKs != 1 || relay.Deletes != 0 || !slices.Equal(sortIndices(relay.PUTIndices), tc.uploads) ||
			!slices.Equal(sortIndices(relay.CommitIndices), tc.uploads) {
			return fmt.Sprintf("Relay did not commit just the missing chunks and consume the transfer: %+v", relay)
		}
		downloads := tc.uploads
		if tc.name == "stall" || tc.name == "ws" {
			downloads = downloads[1:]
		}
		if !slices.Equal(sortIndices(relay.GETIndices), downloads) {
			return fmt.Sprintf("receiver downloaded a recorded or unexpected chunk: %+v, expected %v", relay.GETIndices, downloads)
		}
	case strings.HasPrefix(tc.name, "reject_"):
		status := phase2RejectStatus("phase2_" + tc.name)
		if !slices.Equal(relay.CreateStatuses, []int{status}) || len(relay.PUTIndices) != 0 || len(sw.Offers) != 2 ||
			!slices.Equal(sw.ChunkFrames, []int{0, 1, 2, 3}) || !slices.Equal(rw.Recorded, []int{0, 1, 2, 3}) {
			return "Relay rejection did not resume the original P2P transfer"
		}
		if tc.name == "reject_429_slow" && (sw.PacedRecoveryWrite <= 3*time.Second || sw.ChunkBytes != sw.Offers[0].Ciphertext || len(rw.DroppedACK) != 0) {
			return "P2P recovery did not complete a progressing chunk beyond the initial stall deadline"
		}
	case tc.name == "receipt_restart":
		if relay.Requests != relay.Lists+relay.MailboxRequests {
			return "receipt recovery after restart made a Relay transfer request"
		}
		before := row.ReceiverBeforeRestart
		if before == nil || row.HistoryAfterRestart != 1 || len(sw.Offers) < 2 || !row.SessionReplaced ||
			len(sw.ChunkFrames) != tc.chunks || !slices.Equal(sw.ChunkFrames, before.Recorded) || before.LostClipACKs != 1 ||
			rw.ClipACKs == 0 || len(rw.Recorded) != 0 {
			return "receipt lookup did not recover a durable commit from the restarted receiver"
		}
	default:
		if relay.Requests != 0 {
			return fmt.Sprintf("P2P delivery made Relay HTTP requests: %+v", relay)
		}
		if tc.chunks > 0 && (len(sw.ChunkFrames) != tc.chunks || !slices.Equal(sw.ChunkFrames, rw.Recorded)) {
			return "P2P did not record every encrypted chunk exactly once"
		}
	}
	switch tc.name {
	case "stall", "ws":
		if !slices.Equal(sw.ChunkFrames, []int{0, 1}) || !slices.Equal(rw.Recorded, []int{0, 1}) || !slices.Equal(rw.DroppedACK, []int{1}) {
			return "stall did not permit exactly one overlapping unacknowledged chunk"
		}
	case "slow":
		if !slices.Equal(sw.ChunkFrames, []int{0}) || !slices.Equal(rw.Recorded, []int{0}) || len(rw.DroppedACK) != 0 {
			return "slow transfer did not switch after its first verified chunk"
		}
	case "disconnect", "before_chunk0":
		if sw.Disconnects != 1 {
			return "fixture did not close the data session"
		}
	case "receipt", "receipt_reconnect":
		if len(sw.Offers) < 2 || len(sw.ChunkFrames) != tc.chunks || rw.LostClipACKs != 1 || rw.ClipACKs < 2 ||
			tc.name == "receipt_reconnect" && !row.SessionReplaced {
			return "missing bounded receipt lookup after the final acknowledgment was lost"
		}
	}
	if tc.name == "ws" && (relay.WebSocketDrops != 1 || relay.WebSocketSuppressed == 0 || relay.PartialLists == 0) {
		return "missing evidence that a partial mailbox scan recovered the interrupted event stream"
	}
	return ""
}

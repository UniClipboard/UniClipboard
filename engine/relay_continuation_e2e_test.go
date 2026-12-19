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

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/relaycrypto"
	"github.com/uniclipboard/unic/internal/relayserver"
	"github.com/uniclipboard/unic/internal/wire"
)

const (
	phase2MediumFile = 1 << 20
	phase2FourChunks = phase2MediumFile - (1 << 10)
	phase2LargeFile  = 3<<20 - (1 << 10)
	phase2StallFile  = 4<<20 - (1 << 10)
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
	Receiving                           *api.ReceiveProgress `json:",omitempty"`
	Offers                              []phase2Envelope
	ChunkFrames, Recorded, DroppedACK   []int
	ChunkFrameTimes                     []int64
	FirstACKForwardedAt                 int64
	LastWriteReturnedAt, ClipACKSentAt  int64
	ControlBytes, ChunkBytes, FileBytes int64
	PacedRecoveryWrite                  time.Duration
	ClipFrames, ClipACKs, LostClipACKs  int
	Pings, Pongs, DroppedPongs          int
	PathProbes                          int
	Disconnects                         int
	LatencyRead                         []phase2LatencyRead   `json:",omitempty"`
	ChunkProgress                       []phase2ChunkProgress `json:",omitempty"`
	BodyGapStartedAt, BodyGapEndedAt    int64                 `json:",omitempty"`
}

func (w phase2Wire) snapshot() phase2Wire {
	w.Offers = slices.Clone(w.Offers)
	w.ChunkFrames = slices.Clone(w.ChunkFrames)
	w.ChunkFrameTimes = slices.Clone(w.ChunkFrameTimes)
	w.Recorded = slices.Clone(w.Recorded)
	w.DroppedACK = slices.Clone(w.DroppedACK)
	w.LatencyRead = slices.Clone(w.LatencyRead)
	w.ChunkProgress = slices.Clone(w.ChunkProgress)
	return w
}

type phase2Body struct {
	left        int64
	framedParts int
	index       int
	chunk       bool
	drop        bool
	next        time.Time
}

func phase2PauseBody(c *labConn, probe *phaseProbe, duration time.Duration) bool {
	probe.mu.Lock()
	first := probe.continuation.BodyGapStartedAt == 0
	if first {
		probe.continuation.BodyGapStartedAt = time.Now().UnixNano()
	}
	probe.mu.Unlock()
	if !first {
		return true
	}
	if duration == 0 {
		select {
		case <-probe.release:
		case <-c.closed:
			return false
		}
	} else if !latencyWait(c.closed, duration) {
		return false
	}
	probe.mu.Lock()
	probe.continuation.BodyGapEndedAt = time.Now().UnixNano()
	probe.mu.Unlock()
	return true
}

// Intercept whole wire writes after the production protocol has framed them.
// The other node reads the real stream through Tailcat and a loopback DERP.
func (c *labConn) writePhase2(probe *phaseProbe, p []byte) (int, error) {
	if c.continuation.left > 0 || c.continuation.framedParts > 0 {
		if phase2LatencyScenario(probe.scenario) && !phase2LatencyBodyReady(c, probe) {
			return 0, net.ErrClosed
		}
		if c.continuation.drop {
			c.continuation.left -= int64(len(p))
			return len(p), nil
		}
		if c.continuation.chunk && c.continuation.index == 1 {
			switch probe.scenario {
			case "phase2_stall", "phase2_resume", "phase2_cooldown", "phase2_ws", "phase2_worker_stall", "phase2_reject_429", "phase2_reject_503", "phase2_reject_413", "phase2_reject_429_slow", "phase2_relay_timeout":
				if !phase2PauseBody(c, probe, 0) {
					return 0, net.ErrClosed
				}
			}
		}
		var interval time.Duration
		if c.continuation.chunk && c.continuation.index == 1 && phase2PacedChunk(probe.scenario) {
			interval = 110 * time.Millisecond
		}
		if strings.HasPrefix(probe.scenario, "phase2_latency_paced_") {
			interval = phase2LatencyPace
		}
		if c.continuation.chunk && (probe.scenario == "phase2_slow" || probe.scenario == "phase2_reject_429_slow" || probe.scenario == "phase2_relay_timeout") {
			switch {
			case c.continuation.index == 0:
				interval = 175 * time.Millisecond
			case c.continuation.index == 1 && probe.scenario != "phase2_slow":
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
		bodyBytes := n
		if c.continuation.framedParts > 0 {
			bodyBytes = max(0, n-4)
			if len(p) == 4 && n == 4 {
				switch binary.BigEndian.Uint32(p) {
				case wire.ClipFrameEnd:
					c.continuation.framedParts--
				case wire.ClipFrameCancel:
					c.continuation.framedParts = 0
					c.continuation.left = 0
				}
			}
		}
		c.continuation.left -= int64(bodyBytes)
		if err == nil && c.continuation.left == 0 && probe.scenario == "phase2_healthy_final_write" {
			// Hold the completed write until the other process has sent the ACK.
			select {
			case <-probe.release:
			case <-c.closed:
				return n, net.ErrClosed
			}
			probe.mu.Lock()
			probe.continuation.LastWriteReturnedAt = time.Now().UnixNano()
			probe.mu.Unlock()
		}
		probe.mu.Lock()
		if c.continuation.chunk {
			probe.continuation.ChunkBytes += int64(n)
			if c.continuation.index == 1 && interval > 0 {
				probe.continuation.PacedRecoveryWrite += time.Since(started)
			}
		} else {
			probe.continuation.FileBytes += int64(bodyBytes)
		}
		probe.mu.Unlock()
		return n, err
	}
	if len(p) < 4 || int(binary.BigEndian.Uint32(p)) != len(p)-4 {
		return c.Conn.Write(p)
	}
	raw := p[4:]
	var frame struct {
		T             string
		Index         int
		Status        string
		BytesReceived int64 `json:"bytes_received"`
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
	case "ping":
		stats.Pings++
	case "pong":
		stats.Pongs++
		drop = probe.scenario == "phase2_idle_half_open"
		if drop {
			stats.DroppedPongs++
		}
		if probe.scenario == "phase2_high_rtt" {
			delay = 250 * time.Millisecond
		}
	case "clip":
		var msg wire.Clip
		_ = json.Unmarshal(raw, &msg)
		stats.ClipFrames++
		var length int64
		for _, part := range msg.Parts {
			length += part.BodySize()
		}
		c.continuation = phase2Body{left: length}
		if msg.Framed {
			c.continuation.framedParts = len(msg.Parts)
		}
	case "relay_handoff_offer":
		var msg wire.RelayHandoffOffer
		_ = json.Unmarshal(raw, &msg)
		stats.Offers = append(stats.Offers, observePhase2Envelope(msg.Envelope))
		probe.conn = c
	case "relay_chunk_data":
		var msg wire.RelayChunkData
		_ = json.Unmarshal(raw, &msg)
		stats.ChunkFrames = append(stats.ChunkFrames, msg.Index)
		stats.ChunkFrameTimes = append(stats.ChunkFrameTimes, time.Now().UnixNano())
		// The transport accepts chunk 1 locally, then loses it when the
		// connection closes. Chunk 0's ACK opens the slot for chunk 2.
		drop = probe.scenario == "phase2_disconnect" && msg.Index == 1
		c.continuation = phase2Body{left: msg.Size, index: msg.Index, chunk: true, drop: drop}
		disconnect = stats.Disconnects == 0 && (probe.scenario == "phase2_disconnect" && msg.Index == 2 ||
			probe.scenario == "phase2_before_chunk0" && msg.Index == 0)
		if disconnect {
			stats.Disconnects++
		}
	case "relay_chunk_ack":
		if frame.Status == wire.RelayChunkAckProgress && (phase2LatencyScenario(probe.scenario) || phase2PacedChunk(probe.scenario)) {
			stats.ChunkProgress = append(stats.ChunkProgress, phase2ChunkProgress{At: time.Now().UnixNano(), Index: frame.Index, BytesReceived: frame.BytesReceived})
		}
		if frame.Status == wire.RelayChunkAckRecorded {
			stats.Recorded = append(stats.Recorded, frame.Index)
			switch probe.scenario {
			case "phase2_cooldown":
				// Keep receiver-confirmed progress quiet while Relay completes
				// the final chunk. The next matched pong clears the cooldown.
				drop = (frame.Index == 1 || frame.Index == 2) && !slices.Contains(stats.DroppedACK, frame.Index)
			case "phase2_cumulative_ack":
				drop = frame.Index == 0 && len(stats.DroppedACK) == 0
			case "phase2_healthy_medium":
				// Keep the first ACK pending while another chunk arrives.
				if frame.Index == 0 {
					delay = 600 * time.Millisecond
				}
			}
			if drop {
				stats.DroppedACK = append(stats.DroppedACK, frame.Index)
			}
		}
		if probe.scenario == "phase2_cooldown" && frame.Status == wire.RelayChunkAckProgress && frame.Index > 0 {
			drop = true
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
	if frame.T == "relay_chunk_ack" && frame.Status != wire.RelayChunkAckProgress && !drop {
		probe.mu.Lock()
		if probe.continuation.FirstACKForwardedAt == 0 {
			probe.continuation.FirstACKForwardedAt = time.Now().UnixNano()
		}
		probe.mu.Unlock()
	}
	n, err := c.Conn.Write(p)
	if err == nil && n == len(p) && frame.T == "clip_ack" && frame.Status == wire.ClipAckReceived {
		probe.mu.Lock()
		probe.continuation.ClipACKSentAt = time.Now().UnixNano()
		probe.mu.Unlock()
	}
	return n, err
}

func phase2PacedChunk(scenario string) bool {
	return scenario == "phase2_sustained" || scenario == "phase2_slow_relay" || scenario == "phase2_unmeasured"
}

// Pace actual ciphertext writes without blocking the ACK reader.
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
	CreatedAt                                                          int64 `json:",omitempty"`
	Requests, Lists, PartialLists, WebSocketDrops, WebSocketSuppressed int
	ACKs, Deletes, ReservedCreates, MailboxRequests                    int
	Creates                                                            []phase2Envelope
	CreateStatuses, PUTIndices, GETIndices, CommitIndices              []int
	PUTBytes                                                           int64
}

type phase2RelayFixture struct {
	ref         *relayserver.Server
	scenario    string
	commitGate  chan struct{}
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
		// Limit only the prior upload. The tested transfer has exactly
		// the same P2P impairment as the fast and unknown Relay controls.
		if f.scenario == "phase2_slow_relay" && method == http.MethodPut && strings.HasPrefix(path, "/_s3/") {
			select {
			case <-time.After(4 * time.Second):
			case <-req.Context().Done():
				return
			}
		}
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
		// Let Relay deliver chunk 3 during the P2P stall. Keep the other
		// in-flight commit pending until receipt cleanup cancels the request.
		if f.scenario == "phase2_resume" && strings.HasSuffix(path, "/chunks/2/commit") {
			select {
			case <-req.Context().Done():
			case <-time.After(12 * time.Second):
				w.WriteHeader(http.StatusGatewayTimeout)
			}
			return
		}
		if f.commitGate != nil && strings.HasSuffix(path, "/commit") {
			select {
			case <-f.commitGate:
			case <-req.Context().Done():
				return
			}
		}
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
	if f.scenario == "phase2_relay_timeout" {
		<-req.Context().Done()
		f.mu.Lock()
		f.trace.Creates = append(f.trace.Creates, env)
		f.trace.CreateStatuses = append(f.trace.CreateStatuses, 0)
		f.mu.Unlock()
		return
	}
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
	f.trace.CreatedAt = time.Now().UnixNano()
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
	route                   api.TransportRoute
	uploads                 []int
}

type phase2Receipt struct {
	BeforeResume              *api.ReceiveProgress `json:",omitempty"`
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
	SessionRetained           bool
	ProbeLatencyMs            int64      `json:",omitempty"`
	CooldownSends             []labReply `json:",omitempty"`
	CooldownRelayCreates      int        `json:",omitempty"`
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
		{"healthy_medium", phase2MediumFile, 256 << 10, 5, api.RouteP2P, nil},
		{"healthy_large", phase2LargeFile, 1 << 20, 3, api.RouteP2P, nil},
		{"healthy_small", 128 << 10, 0, 1, api.RouteP2P, nil},
		{"healthy_final_write", 128 << 10, 0, 1, api.RouteP2P, nil},
		{"high_rtt", 128 << 10, 0, 1, api.RouteP2P, nil},
		{"stall", phase2StallFile, 1 << 20, 4, api.RouteHybrid, []int{1, 2, 3}},
		{"resume", phase2StallFile, 1 << 20, 4, api.RouteHybrid, []int{3}},
		{"cooldown", phase2StallFile, 1 << 20, 4, api.RouteHybrid, []int{2, 3}},
		{"disconnect", phase2LargeFile, 1 << 20, 3, api.RouteHybrid, []int{1, 2}},
		{"sustained", phase2StallFile, 1 << 20, 4, api.RouteHybrid, []int{2, 3}},
		{"slow_relay", phase2StallFile, 1 << 20, 4, api.RouteP2P, nil},
		{"unmeasured", phase2StallFile, 1 << 20, 4, api.RouteP2P, nil},
		{"slow", phase2FourChunks, 256 << 10, 4, api.RouteP2P, nil},
		{"cumulative_ack", phase2FourChunks, 256 << 10, 4, api.RouteP2P, nil},
		{"idle_healthy", phase2FourChunks, 256 << 10, 4, api.RouteP2P, nil},
		{"idle_half_open", phase2FourChunks, 0, 0, api.RouteRelay, nil},
		{"before_chunk0", phase2FourChunks, 256 << 10, 4, api.RouteRelay, []int{0, 1, 2, 3}},
		{"receipt", phase2FourChunks, 256 << 10, 4, api.RouteP2P, nil},
		{"receipt_reconnect", phase2FourChunks, 256 << 10, 4, api.RouteP2P, nil},
		{"receipt_restart", phase2FourChunks, 256 << 10, 4, api.RouteP2P, nil},
		{"reject_429", phase2FourChunks, 256 << 10, 4, api.RouteP2P, nil},
		{"reject_503", phase2FourChunks, 256 << 10, 4, api.RouteP2P, nil},
		{"reject_413", phase2FourChunks, 256 << 10, 4, api.RouteP2P, nil},
		{"reject_429_slow", phase2FourChunks, 256 << 10, 4, api.RouteP2P, nil},
		{"relay_timeout", phase2FourChunks, 256 << 10, 4, api.RouteP2P, nil},
		{"overflow", phase2RelayLimit + 1, 0, 0, api.RouteP2P, nil},
		{"overflow_encrypted", phase2RelayLimit - 1, 0, 0, api.RouteP2P, nil},
		{"relay_disabled", phase2MediumFile, 0, 0, api.RouteP2P, nil},
		{"ws", phase2FourChunks, 256 << 10, 4, api.RouteHybrid, []int{1, 2, 3}},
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
	if tc.name == "cooldown" {
		fixture.commitGate = make(chan struct{})
	}
	t.Cleanup(func() {
		if row.Failure == "" && t.Failed() {
			row.Failure = "fixture failure; see test log"
		}
		labMust(t, receipt.Encode(row))
	})
	root, err := filepath.EvalSymlinks(t.TempDir())
	labMust(t, err)
	derp, region := startPhase2DERP(t)
	fixture.ref = relayserver.New(relayserver.Config{EventFrameHook: fixture.event})
	srv := httptest.NewServer(fixture)
	t.Cleanup(srv.Close)
	t.Cleanup(fixture.ref.Close)
	senderEnv := []string{"UNIC_0042_PHASE2_NODE=1"}
	relayDisabled := tc.name == "relay_disabled"
	if relayDisabled {
		senderEnv = append(senderEnv, "UNIC_0042_NO_RELAY=1")
	}
	if tc.name == "relay_timeout" {
		senderEnv = append(senderEnv, "UNIC_0042_PHASE2_TIMEOUT=1")
	}
	a, aKey := labStart(t, filepath.Join(root, "node-a"), srv.URL, region, senderEnv...)
	b, bKey := labStart(t, filepath.Join(root, "node-b"), srv.URL, region, "UNIC_0042_PHASE2_NODE=1")
	row.SenderPID, row.ReceiverPID = a.pid, b.pid
	var primaryMeasured bool
	defer func() {
		fixture.armed.Store(false)
		if !primaryMeasured {
			row.Relay = fixture.snapshot()
		}
		row.ActiveTransfers, row.Objects = fixture.ref.ActiveTransferCount(), fixture.ref.StoredObjectCount()
	}()
	pairPhase2Nodes(t, derp, a, b, aKey, bKey)
	var oldA string
	labUntil(t, 12*time.Second, "authorized session and Relay profiles", func() bool {
		x, y := a.ask(t, labCommand{Action: "ready", Peer: b.ID}), b.ask(t, labCommand{Action: "ready", Peer: a.ID})
		oldA = x.Connection
		if relayDisabled {
			return x.Ready && y.Ready && !x.RelayReady && !y.RelayReady && oldA != "" && fixture.ready(1)
		}
		return x.Ready && y.Ready && x.RelayReady && y.RelayReady && oldA != "" && fixture.ready(2)
	})
	if tc.name == "sustained" || tc.name == "slow_relay" {
		// Learn the upload speed through the same client, before arming the fault.
		a.ask(t, labCommand{Action: "arm", Scenario: "phase2_warm_upload"})
		a.ask(t, labCommand{Action: "send", Scenario: "phase2_warm_upload", FileSize: phase2LargeFile})
		sent := a.ask(t, labCommand{Action: "end"})
		warm := a.ask(t, labCommand{Action: "snapshot"}).Continuation
		if sent.Route != api.RouteRelay || sent.Target != api.TargetSent || len(warm.Offers) != 0 || len(warm.ChunkFrames) != 0 {
			t.Fatalf("cloud-only upload: route=%s target=%s code=%s offers=%d peer chunks=%d", sent.Route, sent.Target, sent.Code, len(warm.Offers), len(warm.ChunkFrames))
		}
		labUntil(t, 6*time.Second, "prior Relay delivery and direct session", func() bool {
			return b.ask(t, labCommand{Action: "snapshot"}).History == 1 && fixture.ref.ActiveTransferCount() == 0 && a.ask(t, labCommand{Action: "ready", Peer: b.ID}).Ready
		})
	}
	initial := b.ask(t, labCommand{Action: "snapshot"}).History
	a.ask(t, labCommand{Action: "arm", Scenario: scenario})
	b.ask(t, labCommand{Action: "arm", Scenario: scenario})
	fixture.armed.Store(true)
	if tc.name == "high_rtt" {
		row.ProbeLatencyMs = a.ask(t, labCommand{Action: "probe_peer", Peer: b.ID}).LatencyMs
	}
	if strings.HasPrefix(tc.name, "idle_") {
		time.Sleep(5200 * time.Millisecond)
		if s := a.ask(t, labCommand{Action: "ready", Peer: b.ID}); !s.Ready || s.Connection != oldA {
			t.Fatal("fixture no longer shows the original session as online")
		}
	}
	a.ask(t, labCommand{Action: "send", Scenario: scenario, FileSize: tc.size})
	if tc.name == "resume" {
		// A successful HTTP PUT alone cannot prove the receiver used Relay.
		// Wait for the assembly to publish verified progress on the tail.
		labUntil(t, 9*time.Second, "verified Relay tail during P2P stall", func() bool {
			recv := b.ask(t, labCommand{Action: "snapshot"})
			row.BeforeResume = recv.Continuation.Receiving
			return row.BeforeResume != nil && row.BeforeResume.PartIndex == 3 &&
				row.BeforeResume.BytesReceived == row.BeforeResume.TotalBytes-2*int64(tc.chunkSize) &&
				recv.History == initial && slices.Equal(recv.Continuation.Recorded, []int{0})
		})
		a.ask(t, labCommand{Action: "unblock"})
	}
	if tc.name == "cooldown" || strings.HasPrefix(tc.name, "reject_") || tc.name == "relay_timeout" {
		labUntil(t, 9*time.Second, "Relay response during blocked P2P chunk", func() bool {
			return len(fixture.snapshot().CreateStatuses) == 1
		})
		a.ask(t, labCommand{Action: "unblock"})
	}
	if tc.name == "cooldown" {
		// Finish both in-flight bodies on the original stream before Relay
		// publishes its last chunk and the receiver reports the commit.
		labUntil(t, 3*time.Second, "cooldown P2P writes and recorded chunks", func() bool {
			send := a.ask(t, labCommand{Action: "snapshot"}).Continuation
			recv := b.ask(t, labCommand{Action: "snapshot"}).Continuation
			return send.ChunkBytes == 3*int64(tc.chunkSize+relaycrypto.GCMTagSize) && slices.Equal(recv.Recorded, []int{0, 1, 2})
		})
		close(fixture.commitGate)
	}
	labUntil(t, 24*time.Second, "receiver history commit", func() bool {
		row.Receiver = b.ask(t, labCommand{Action: "snapshot"})
		row.ReceiverWire = row.Receiver.Continuation
		row.HistoryDelta = row.Receiver.History - initial
		if !row.Sender.Ready {
			row.Sender = a.ask(t, labCommand{Action: "poll_end"})
		}
		if row.Sender.Ready && row.Sender.Target != api.TargetSent {
			row.SenderWire = a.ask(t, labCommand{Action: "snapshot"}).Continuation
			row.Failure = fmt.Sprintf("sender failed before receipt, state=%s code=%s", row.Sender.Target, row.Sender.Code)
			t.Fatal(row.Failure)
		}
		return row.HistoryDelta > 0
	})
	row.CommitObservedAt = time.Now().UnixNano()
	if tc.name == "healthy_final_write" {
		labUntil(t, 4*time.Second, "receiver sent the commit acknowledgment", func() bool {
			return b.ask(t, labCommand{Action: "snapshot"}).Continuation.ClipACKSentAt != 0
		})
		a.ask(t, labCommand{Action: "unblock"})
	}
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
			s.Assemblies == 0 && s.Claims == 0 && s.Pending == 0 && s.Temp == 0 &&
			sender.Temp == 0 && sender.SendWorkers == 0
	})
	row.HistoryDelta = row.Receiver.History - initial
	row.Receiver.Continuation = nil
	if tc.name == "idle_half_open" {
		labUntil(t, 6*time.Second, "authenticated session replacement", func() bool {
			successor := a.ask(t, labCommand{Action: "ready", Peer: b.ID})
			return successor.Ready && successor.Connection != "" && successor.Connection != oldA
		})
	}
	successor := a.ask(t, labCommand{Action: "ready", Peer: b.ID})
	row.SessionReplaced = successor.Ready && successor.Connection != "" && successor.Connection != oldA
	row.SessionRetained = successor.Ready && successor.Connection == oldA
	row.Relay = fixture.snapshot()
	primaryMeasured = true
	if row.Failure = checkPhase2Case(tc, row); row.Failure != "" {
		t.Fatal(row.Failure)
	}
	row.Receiver.ReceiveAudit = b.ask(t, labCommand{Action: "audit_receive"}).ReceiveAudit
	if row.Failure = checkPhase2ReceiveAudit(tc, row); row.Failure != "" {
		t.Fatal(row.Failure)
	}
	if tc.name == "cooldown" {
		checkPhase2Cooldown(t, a, b, fixture, &row)
	}
}

func startPhase2DERP(t *testing.T) (*derpserver.Server, *tailcfg.DERPRegion) {
	t.Helper()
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
	return derp, region
}

func pairPhase2Nodes(t *testing.T, derp *derpserver.Server, a, b labProcess, aKey, bKey key.NodePublic) {
	t.Helper()
	labUntil(t, 12*time.Second, "local DERP registrations", func() bool {
		return derp.IsClientConnectedForTest(aKey) && derp.IsClientConnectedForTest(bKey)
	})
	var ticket string
	labUntil(t, 8*time.Second, "receiver pairing ticket", func() bool {
		ticket = b.ask(t, labCommand{Action: "ticket"}).Ticket
		return ticket != ""
	})
	a.ask(t, labCommand{Action: "join", Peer: ticket})
}

func checkPhase2Cooldown(t *testing.T, a, b labProcess, fixture *phase2RelayFixture, row *phase2Receipt) {
	t.Helper()
	for _, step := range []struct {
		scenario string
		probe    bool
		route    api.TransportRoute
	}{
		{"phase2_during_cooldown", false, api.RouteRelay},
		{"phase2_after_pong", true, api.RouteP2P},
	} {
		a.ask(t, labCommand{Action: "arm", Scenario: step.scenario})
		b.ask(t, labCommand{Action: "arm", Scenario: step.scenario})
		if step.probe {
			row.ProbeLatencyMs = a.ask(t, labCommand{Action: "probe_peer", Peer: b.ID}).LatencyMs
		}
		const size = 128 << 10
		a.ask(t, labCommand{Action: "send", Scenario: step.scenario, FileSize: size})
		sent := a.ask(t, labCommand{Action: "end"})
		row.CooldownSends = append(row.CooldownSends, sent)
		expectedHash := fmt.Sprintf("%x", sha256.Sum256(phase2File(size, step.scenario)))
		labUntil(t, 2*time.Second, "follow-up commit", func() bool {
			return b.ask(t, labCommand{Action: "snapshot"}).Hash == expectedHash && fixture.ref.ActiveTransferCount() == 0
		})
		if sent.Target != api.TargetSent || sent.Route != step.route || time.Duration(sent.Start-row.Sender.End) >= 3*time.Second {
			t.Fatalf("follow-up %s did not use %s during the cooldown: state=%s route=%s", step.scenario, step.route, sent.Target, sent.Route)
		}
	}
	row.CooldownRelayCreates = len(fixture.snapshot().Creates) - len(row.Relay.Creates)
	if row.ProbeLatencyMs == 0 || row.CooldownRelayCreates != 1 {
		t.Fatal("a matched pong did not clear the active cooldown")
	}
}

func checkPhase2ReceiveAudit(tc phase2Case, row phase2Receipt) string {
	audit := row.Receiver.ReceiveAudit
	if audit == nil || audit.Route != string(tc.route) || audit.DeliveryMode != string(api.DeliveryLive) {
		return fmt.Sprintf("missing receive audit evidence for %s live delivery: %+v", tc.route, audit)
	}
	if tc.chunks == 0 && tc.route == api.RouteP2P {
		if audit.Relay != nil || audit.P2P == nil || audit.P2P.Chunks != nil ||
			audit.P2P.Bytes != int64(tc.size) || audit.P2P.DurationMs == nil || *audit.P2P.DurationMs < 0 {
			return "ordinary P2P stream audit must report its body bytes and duration without a chunk count"
		}
		return ""
	}
	envelopes := row.SenderWire.Offers
	if len(envelopes) == 0 {
		envelopes = row.Relay.Creates
	}
	if len(envelopes) == 0 {
		return "missing signed envelope for receive audit"
	}
	envelope := envelopes[0]
	p2p := row.ReceiverWire.Recorded
	if row.ReceiverBeforeRestart != nil {
		p2p = row.ReceiverBeforeRestart.Recorded
	}
	stride := int64(envelope.ChunkSize + relaycrypto.GCMTagSize)
	for _, path := range []struct {
		name    string
		got     *api.AuditReceivePath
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
	if row.Sender.Target != api.TargetSent || row.HistoryDelta != 1 || row.Receiver.Hash != row.ExpectedSHA256 || row.Sender.Route != tc.route {
		return fmt.Sprintf("expected one history entry and route %s, got state=%s stage=%s route=%s code=%s history=%d hash=%s",
			tc.route, row.Sender.Target, row.Sender.Receipt, row.Sender.Route, row.Sender.Code, row.HistoryDelta, row.Receiver.Hash)
	}
	if (tc.route == api.RouteP2P || tc.name == "stall" || tc.name == "slow" || tc.name == "ws") && row.Sender.Receipt != api.ReceiptStageRemoteReceived {
		return "missing authenticated remote commit receipt"
	}
	if tc.route != api.RouteP2P && row.Sender.Receipt != api.ReceiptStageRemoteReceived && row.Sender.Receipt != api.ReceiptStageRelayStored {
		return "missing Relay storage or remote commit receipt"
	}
	sw, rw, relay := row.SenderWire, row.ReceiverWire, row.Relay
	if sw == nil || rw == nil || relay.ReservedCreates != 0 {
		return "missing wire evidence or unexpected Phase 1 create"
	}
	if tc.name == "idle_half_open" {
		elapsed := time.Duration(row.Sender.End - row.Sender.Start)
		if sw.Pings != 1 || rw.DroppedPongs != 1 || len(sw.Offers) != 0 || sw.ClipFrames != 0 || len(relay.Creates) != 1 || elapsed >= 3*time.Second {
			return fmt.Sprintf("idle timeout did not bypass the stalled session promptly: elapsed=%s sender=%+v receiver=%+v Relay=%+v", elapsed, sw, rw, relay)
		}
		if !row.SessionReplaced {
			return "the half-open session was not replaced"
		}
		return ""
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
		puts := tc.uploads
		if tc.name == "resume" {
			// Both uploads started before P2P recovered. Only the tail committed.
			puts = []int{2, 3}
		}
		if len(relay.Creates) != 1 || relay.ACKs != 1 || relay.Deletes != 0 || !slices.Equal(sortIndices(relay.PUTIndices), puts) ||
			!slices.Equal(sortIndices(relay.CommitIndices), tc.uploads) {
			return fmt.Sprintf("Relay did not commit just the missing chunks and consume the transfer: %+v", relay)
		}
		downloads := tc.uploads
		if tc.name == "cooldown" {
			downloads = []int{3}
		}
		if !slices.Equal(sortIndices(relay.GETIndices), downloads) {
			return fmt.Sprintf("receiver downloaded a recorded or unexpected chunk: %+v, expected %v", relay.GETIndices, downloads)
		}
	case strings.HasPrefix(tc.name, "reject_"), tc.name == "relay_timeout":
		status := phase2RejectStatus("phase2_" + tc.name)
		if !slices.Equal(relay.CreateStatuses, []int{status}) || len(relay.PUTIndices) != 0 || len(sw.Offers) != 1 || !row.SessionRetained ||
			sw.BodyGapStartedAt == 0 || sw.BodyGapEndedAt <= sw.BodyGapStartedAt ||
			!slices.Equal(sw.ChunkFrames, []int{0, 1, 2, 3}) || !slices.Equal(rw.Recorded, []int{0, 1, 2, 3}) {
			return "Relay failure did not leave the original P2P window and session active"
		}
		if (tc.name == "reject_429_slow" || tc.name == "relay_timeout") && (sw.PacedRecoveryWrite <= 3*time.Second || sw.ChunkBytes != sw.Offers[0].Ciphertext) {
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
	case "sustained", "slow_relay", "unmeasured":
		if len(sw.ChunkFrameTimes) < 2 || len(rw.ChunkProgress) < 2 || sw.PacedRecoveryWrite <= 3*time.Second || row.Sender.Receipt != api.ReceiptStageRemoteReceived {
			return "expected continuous partial progress through a slow second chunk"
		}
		if tc.name == "sustained" {
			delay := time.Duration(relay.CreatedAt - sw.ChunkFrameTimes[1])
			if delay < 1800*time.Millisecond || delay >= 3*time.Second || !slices.Equal(rw.Recorded, []int{0, 1}) {
				return fmt.Sprintf("expected early Relay help outside the active window, delay=%v", delay)
			}
		}
	case "resume":
		if row.BeforeResume == nil || !row.SessionRetained || sw.BodyGapStartedAt == 0 || sw.BodyGapEndedAt <= sw.BodyGapStartedAt ||
			row.Sender.Receipt != api.ReceiptStageRemoteReceived || len(sw.Offers) != 1 ||
			!slices.Equal(sw.ChunkFrames, []int{0, 1, 2}) || !slices.Equal(rw.Recorded, sw.ChunkFrames) {
			return "original P2P window did not finish only the remaining chunks after Relay progress"
		}
	case "stall", "ws":
		if sw.BodyGapStartedAt == 0 || sw.BodyGapEndedAt != 0 || !slices.Equal(sw.ChunkFrames, []int{0, 1}) || !slices.Equal(rw.Recorded, []int{0}) {
			return "Relay did not cover the remaining chunks while the P2P body stayed blocked"
		}
	case "cooldown":
		if !row.SessionRetained || sw.BodyGapStartedAt == 0 || sw.BodyGapEndedAt <= sw.BodyGapStartedAt ||
			!slices.Equal(sw.ChunkFrames, []int{0, 1, 2}) || !slices.Equal(rw.Recorded, []int{0, 1, 2}) || !slices.Equal(rw.DroppedACK, []int{1, 2}) {
			return "cooldown did not retain the original P2P session after a body stall"
		}
	case "healthy_medium":
		if len(sw.ChunkFrameTimes) < 2 || rw.FirstACKForwardedAt == 0 || sw.ChunkFrameTimes[1] >= rw.FirstACKForwardedAt {
			return "the second chunk did not start before the first ACK"
		}
	case "healthy_final_write":
		if rw.ClipACKSentAt == 0 || sw.LastWriteReturnedAt <= rw.ClipACKSentAt || !row.SessionRetained {
			return "P2P success did not preserve the session while the final write was returning"
		}
	case "high_rtt":
		if row.ProbeLatencyMs < 200 || sw.PathProbes != 1 {
			return "healthy high-RTT delivery did not use the seeded path status"
		}
	case "cumulative_ack":
		if !slices.Equal(rw.DroppedACK, []int{0}) {
			return "the fixture did not drop the first ACK"
		}
	case "idle_healthy":
		if sw.Pings != 1 || rw.Pongs != 1 || row.SessionReplaced {
			return "idle health check did not keep the authenticated session"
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
